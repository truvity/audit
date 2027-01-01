package main

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/truvity/audit/config"
)

func runArgs(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String() + errb.String()
}

const (
	testProject = "example-a"
	testScope   = "dev"
)

func auditLogItem() map[string]any {
	return map[string]any{
		"project": testProject,
		"scope":   testScope,
		"bucket":  map[string]any{"driver": "s3", "name": "example-a-audit", "lock_mode": "compliance", "bucket_guard": "require"},
		"logs": []any{map[string]any{
			"kind": "audit", "id": "main", "origin": "audit.example.com/dev/example-a/audit/main", "retention_days": 400, "floors": "report",
		}},
		"products": []string{testProject},
	}
}

func catalogueItem() map[string]any {
	return map[string]any{
		"release": "1.4.0",
		"policy":  1,
		"actions": []string{"example.thing.create"},
		"schemas": []any{
			map[string]any{"name": "defs.schema.json", "json": `{"$defs":{}}`},
			map[string]any{"name": "example.thing.create.schema.json", "json": `{"type":"object"}`},
		},
	}
}

// files is a directory of the test: payloads, and the config directory that the documents are written to.
type files struct {
	t   *testing.T
	dir string // the payloads
	cfg string // the plain documents, <name>.json
}

func newFiles(t *testing.T) *files {
	t.Helper()
	return &files{t: t, dir: t.TempDir(), cfg: t.TempDir()}
}

// write writes the JSON of v as the file name and returns its path.
func (f *files) write(name string, v any) string {
	f.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.writeBytes(name, b)
}

func (f *files) writeBytes(name string, b []byte) string {
	f.t.Helper()
	p := filepath.Join(f.dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		f.t.Fatal(err)
	}
	return p
}

// doc is where the document of kind is read from the config directory.
func (f *files) doc(kind config.Kind) string { return filepath.Join(f.cfg, kind.Name()+".json") }

// load starts the writer's loader over the config directory, as audit-writer does: AuditLog and AuditCatalogue.
func (f *files) load() (*config.Loader, error) {
	f.t.Helper()
	src, stop, err := config.OpenSource(config.SourceOptions{ConfigDir: f.cfg})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(stop)
	return config.New(context.Background(), config.Options{Source: src, Project: testProject, Scope: testScope})
}

// render runs audit-config render with --out and fails the test on an exit status that is not want.
func (f *files) render(want int, kind config.Kind, in string, seq string) string {
	f.t.Helper()
	code, out := runArgs(f.t, "render", "--kind", string(kind), "--in", in, "--seq", seq, "--out", f.doc(kind), "--project", testProject, "--scope", testScope)
	if code != want {
		f.t.Fatalf("render %s: exit %d, want %d: %s", kind, code, want, out)
	}
	return out
}

// What render writes, the writer's loader takes: a plain document with the members kind, seq and payload and nothing else, and a payload
// that reads as it was reviewed.
//
// verifies: REQ-AUDIT-278
func TestARenderedDocumentLoadsInTheWritersLoader(t *testing.T) {
	f := newFiles(t)
	f.render(exitOK, config.KindAuditLog, f.write("audit-log.json", map[string]any{"default": auditLogItem()}), "3")
	f.render(exitOK, config.KindAuditCatalogue, f.write("audit-catalogue.json", map[string]any{"default": catalogueItem()}), "1")

	raw, err := os.ReadFile(f.doc(config.KindAuditLog))
	if err != nil {
		t.Fatal(err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil || len(members) != 3 || string(members["kind"]) != `"AuditLog"` || string(members["seq"]) != "3" {
		t.Fatalf("the document %s (%v)", raw, err)
	}
	l, err := f.load()
	if err != nil {
		t.Fatalf("the writer's loader: %v", err)
	}
	if d, ok := l.Current().Document(config.KindAuditLog); !ok || d.Seq != 3 || l.Current().AuditLog().GetProject() != testProject {
		t.Fatalf("the AuditLog in force: %+v", d)
	}
	if fi, err := os.Stat(f.doc(config.KindAuditLog)); err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("the document's mode: %v, %v", fi, err)
	}
}

// render checks a payload by the loader's rules and the writer's check of a catalogue, and prints the SHA-384 of the payload in compact
// form; a payload that is refused writes no document.
//
// verifies: REQ-AUDIT-278
func TestRenderChecksAPayloadAsTheWriterReadsIt(t *testing.T) {
	f := newFiles(t)
	payload, err := json.Marshal(map[string]any{"default": auditLogItem()})
	if err != nil {
		t.Fatal(err)
	}
	in := f.writeBytes("audit-log.json", append([]byte("\n  "), payload...)) // laid out for review: the digest is of the compact form
	sum := sha512.Sum384(payload)
	code, out := runArgs(t, "render", "--kind", "AuditLog", "--in", in, "--seq", "7", "--project", testProject, "--scope", testScope)
	if code != exitOK || out != "kind: AuditLog\nseq: 7\nsha384: "+hex.EncodeToString(sum[:])+"\n" {
		t.Fatalf("exit %d: %q", code, out)
	}
	if code, out := runArgs(t, "render", "--kind", "Meter", "--in", f.write("meter.json", map[string]any{
		"example.things": map[string]any{"name": "example.things", "unit": "things", "kind": "count"},
	}), "--seq", "1"); code != exitOK {
		t.Fatalf("a Meter: exit %d: %s", code, out)
	}

	cat := catalogueItem()
	cat["policy"] = 99
	unknown := auditLogItem()
	unknown["owner"] = "x"
	notObject := f.writeBytes("list.json", []byte(`["x"]`))
	for name, c := range map[string]struct {
		args []string
		code int
		want string
	}{
		"another project":                 {[]string{"--kind", "AuditLog", "--in", in, "--seq", "1", "--project", "example-b"}, exitRefused, "default.project"},
		"another scope":                   {[]string{"--kind", "AuditLog", "--in", in, "--seq", "1", "--scope", "prod"}, exitRefused, "default.scope"},
		"a member it lacks":               {[]string{"--kind", "AuditLog", "--in", f.write("u.json", map[string]any{"default": unknown}), "--seq", "1"}, exitRefused, "does not fit the kind"},
		"a policy of no writer":           {[]string{"--kind", "AuditCatalogue", "--in", f.write("c.json", map[string]any{"default": cat}), "--seq", "1"}, exitRefused, "policy"},
		"a payload that is not an object": {[]string{"--kind", "AuditLog", "--in", notObject, "--seq", "1"}, exitRefused, "payload is not a JSON object"},
		"another kind":                    {[]string{"--kind", "KeyPlan", "--in", in, "--seq", "1"}, exitUsage, "--kind"},
		"no seq":                          {[]string{"--kind", "AuditLog", "--in", in}, exitUsage, "--seq"},
		"no in":                           {[]string{"--kind", "AuditLog", "--seq", "1"}, exitUsage, "--in"},
	} {
		out := filepath.Join(f.cfg, name)
		code, text := runArgs(t, append(append([]string{"render"}, c.args...), "--out", out)...)
		if code != c.code || !strings.Contains(text, c.want) {
			t.Errorf("%s: exit %d, want %d and %q: %s", name, code, c.code, c.want, text)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: a refused payload wrote a document", name)
		}
		if strings.Contains(text, "example-b") {
			t.Errorf("%s: an error quotes a value", name)
		}
	}
}

// render --document checks a plain document: its form as well as its payload.
//
// verifies: REQ-AUDIT-278
func TestRenderChecksAPlainDocument(t *testing.T) {
	f := newFiles(t)
	item := map[string]any{"default": auditLogItem()}
	good := f.write("good.json", map[string]any{"kind": "AuditLog", "seq": 4, "payload": item})
	if code, out := runArgs(t, "render", "--kind", "AuditLog", "--in", good, "--document", "--project", testProject, "--scope", testScope); code != exitOK ||
		!strings.HasPrefix(out, "kind: AuditLog\nseq: 4\nsha384: ") {
		t.Fatalf("a good document: exit %d: %s", code, out)
	}
	bad := auditLogItem()
	delete(bad, "bucket")
	for name, doc := range map[string]map[string]any{
		"a member besides the three":  {"kind": "AuditLog", "seq": 4, "payload": item, "signatures": []any{}},
		"another kind":                {"kind": "AuditCatalogue", "seq": 4, "payload": item},
		"no seq":                      {"kind": "AuditLog", "payload": item},
		"a seq of zero":               {"kind": "AuditLog", "seq": 0, "payload": item},
		"a payload that does not fit": {"kind": "AuditLog", "seq": 4, "payload": map[string]any{"default": bad}},
	} {
		code, out := runArgs(t, "render", "--kind", "AuditLog", "--in", f.write("bad.json", doc), "--document")
		if code != exitRefused {
			t.Errorf("%s: exit %d, want %d: %s", name, code, exitRefused, out)
		}
	}
	// --document takes the seq from the document.
	if code, out := runArgs(t, "render", "--kind", "AuditLog", "--in", good, "--document", "--seq", "5"); code != exitUsage || !strings.Contains(out, "--document") {
		t.Errorf("--document with --seq: exit %d: %s", code, out)
	}
}

// --previous refuses a document that a host would not take after the one it names: a seq that is not higher, and an AuditErasure that takes
// back a line. A host that starts holds no document to compare with, so the review does it.
//
// verifies: REQ-AUDIT-293
func TestRenderComparesWithThePreviousDocument(t *testing.T) {
	f := newFiles(t)
	list := func(tenants ...string) map[string]any {
		lines := []any{}
		for _, id := range tenants {
			lines = append(lines, map[string]any{"tenant": id, "pseudonym": "2027-02-01"})
		}
		return map[string]any{"default": map[string]any{"scope": testScope, "tenants": lines}}
	}
	prev := f.write("prev.json", map[string]any{"kind": "AuditErasure", "seq": 4, "payload": list("tenant-1", "tenant-2")})
	for name, tc := range map[string]struct {
		payload map[string]any
		seq     string
		scope   string
		want    int
	}{
		"a tenant more": {list("tenant-3", "tenant-2", "tenant-1"), "5", testScope, exitOK},
		"a tenant less": {list("tenant-1"), "5", testScope, exitRefused},
		"nobody":        {list(), "5", testScope, exitRefused},
		"the same seq":  {list("tenant-1", "tenant-2"), "4", testScope, exitRefused},
		"another scope": {list("tenant-1", "tenant-2"), "5", "other", exitRefused},
	} {
		in := f.write("next.json", tc.payload)
		if code, out := runArgs(t, "render", "--kind", "AuditErasure", "--in", in, "--seq", tc.seq, "--scope", tc.scope, "--previous", prev); code != tc.want {
			t.Errorf("%s: exit %d, want %d: %s", name, code, tc.want, out)
		}
	}
	in := f.write("next.json", list("tenant-1", "tenant-2"))
	other := f.write("other.json", map[string]any{"kind": "AuditLog", "seq": 1, "payload": map[string]any{"default": auditLogItem()}})
	if code, out := runArgs(t, "render", "--kind", "AuditErasure", "--in", in, "--seq", "5", "--previous", other); code != exitRefused {
		t.Errorf("a previous document of another kind: exit %d: %s", code, out)
	}
}

// sign and verify are gone with the signature (record 0041).
//
// verifies: REQ-AUDIT-278
func TestSignAndVerifyAreGone(t *testing.T) {
	for _, cmd := range []string{"sign", "verify"} {
		if code, out := runArgs(t, cmd, "--in", "x"); code != exitUsage || !strings.Contains(out, "unknown command") {
			t.Errorf("%s: exit %d: %s", cmd, code, out)
		}
	}
}

func TestUsage(t *testing.T) {
	if code, out := runArgs(t, "render", "--kind", "AuditLog", "--in", "x.json", "--seq", "1", "extra"); code != exitUsage || !strings.Contains(out, "unexpected argument") {
		t.Errorf("an argument: exit %d: %s", code, out)
	}
	if code, out := runArgs(t, "render", "--kind", "AuditLog", "--in", "x.json", "--seq", "0"); code != exitUsage {
		t.Errorf("a seq of zero: exit %d: %s", code, out)
	}
	if code, _ := runArgs(t); code != exitUsage {
		t.Errorf("no command: exit %d", code)
	}
	if code, _ := runArgs(t, "nothing"); code != exitUsage {
		t.Errorf("an unknown command: exit %d", code)
	}
	if code, out := runArgs(t, "--version"); code != exitOK || out == "" {
		t.Errorf("--version: exit %d: %s", code, out)
	}
}
