package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	blobv1alpha1 "github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1"
	"github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	sealv1alpha1 "github.com/truvity/atoom/blocks/seal/gen/atoom/seal/v1alpha1"
	"github.com/truvity/atoom/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"github.com/truvity/atoom/socket"

	configv1alpha1 "github.com/truvity/audit/config/gen/audit/config/v1alpha1"
	"github.com/truvity/audit/writer/internal/published"
)

// docs is a directory of signed documents, as --config-dir reads it, and the file of the pins of the key that signed them.
type docs struct {
	dir string // short, so that the sockets beside it fit a socket path
	key *ecdsa.PrivateKey
}

func newDocs(t *testing.T) *docs {
	t.Helper()
	dir, err := os.MkdirTemp("", "aw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Mkdir(filepath.Join(dir, "c"), 0o700); err != nil {
		t.Fatal(err)
	}
	k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	d := &docs{dir: dir, key: k}
	d.pins(t, "pins", &k.PublicKey)
	return d
}

// pins writes a file of publisher pins with the one key, as publisher-1.
func (d *docs) pins(t *testing.T, name string, pub *ecdsa.PublicKey) string {
	t.Helper()
	return d.pinsNamed(t, name, "publisher-1", pub)
}

// pinsAs replaces the pins with one key under the kid.
func (d *docs) pinsAs(t *testing.T, kid string, pub *ecdsa.PublicKey) {
	t.Helper()
	d.pinsNamed(t, "pins", kid, pub)
}

// pinsNamed writes a file of publisher pins with one key under the kid.
func (d *docs) pinsNamed(t *testing.T, name, kid string, pub *ecdsa.PublicKey) string {
	t.Helper()
	spki, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"publishers": []any{pinEntry(kid, spki)}})
	p := filepath.Join(d.dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// put signs the item as the one item `default` of a document of the kind, as a publisher's pipeline does: a JWS in the general
// serialisation whose protected header names the kind and the seq (atoom's policy loader).
func (d *docs) put(t *testing.T, kind string, item map[string]any, seq uint64) {
	t.Helper()
	d.putItems(t, kind, map[string]any{"default": item}, seq)
}

// putMeters signs a Meter document of the items, by name; none is the document of a project with no meter.
func (d *docs) putMeters(t *testing.T, items map[string]any, seq uint64) {
	t.Helper()
	if items == nil {
		items = map[string]any{}
	}
	d.putItems(t, "Meter", items, seq)
}

// putItems signs a document of the kind whose payload maps each item's id to the item.
func (d *docs) putItems(t *testing.T, kind string, items map[string]any, seq uint64) {
	t.Helper()
	b64 := base64.RawURLEncoding
	h, _ := json.Marshal(map[string]any{"alg": "ES384", "kid": "publisher-1", "seq": seq, "kind": kind})
	payload, _ := json.Marshal(items)
	protected, p64 := b64.EncodeToString(h), b64.EncodeToString(payload)
	sum := sha512.Sum384([]byte(protected + "." + p64))
	r, s, err := ecdsa.Sign(rand.Reader, d.key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 96)
	r.FillBytes(sig[:48])
	s.FillBytes(sig[48:])
	doc, _ := json.Marshal(map[string]any{"payload": p64, "signatures": []map[string]string{{"protected": protected, "signature": b64.EncodeToString(sig)}}})
	name := map[string]string{"AuditLog": "audit-log", "AuditCatalogue": "audit-catalogue", "Meter": "meter"}[kind]
	if err := os.WriteFile(filepath.Join(d.dir, "c", name+".jws"), doc, 0o600); err != nil {
		t.Fatal(err)
	}
}

// flags are the flags of a writer over the directory, with the sockets beside it.
func (d *docs) flags(t *testing.T) []string {
	t.Helper()
	return []string{"--project", "example", "--scope", "dev", "--instance", "writer-0",
		"--transport-socket", filepath.Join(d.dir, "t.sock"), "--blob-socket", filepath.Join(d.dir, "b.sock"),
		"--config-dir", filepath.Join(d.dir, "c"), "--seal-socket", filepath.Join(d.dir, "s.sock"),
		"--publisher-pins", filepath.Join(d.dir, "pins")}
}

// auditLogItem is a valid AuditLog item of the project example in the scope dev.
func auditLogItem() map[string]any {
	return map[string]any{
		"project": "example", "scope": "dev",
		"bucket": map[string]any{"driver": "s3", "name": "example-audit", "lock_mode": "compliance"},
		"logs": []any{
			map[string]any{"kind": "audit", "id": "main", "origin": "audit.example.com/dev/example/audit/main", "retention_days": 400},
		},
		"products": []string{"example"},
	}
}

// catalogueItem is a valid AuditCatalogue item with one action.
func catalogueItem() map[string]any {
	return map[string]any{
		"release": "1.4.0", "policy": 1, "actions": []string{"example.thing.create"},
		"schemas": []any{
			map[string]any{"name": "defs.schema.json", "json": `{"$defs":{}}`},
			map[string]any{"name": "example.thing.create.schema.json", "json": `{"type":"object"}`},
		},
	}
}

// fakeSeal answers PublicKey under log with a P-256 key, as the writer's seal host does.
type fakeSeal struct {
	sealv1alpha1connect.UnimplementedSealServiceHandler
	spki []byte
}

func (f fakeSeal) PublicKey(_ context.Context, req *connect.Request[sealv1alpha1.PublicKeyRequest]) (*connect.Response[sealv1alpha1.PublicKeyResponse], error) {
	if req.Msg.GetPurpose() != "log" {
		return nil, connect.NewError(connect.CodeInvalidArgument, nil)
	}
	return connect.NewResponse(&sealv1alpha1.PublicKeyResponse{SpkiDer: f.spki, KeyId: "k", Algorithm: "ES256"}), nil
}

// emptyBlob is a blob driver that holds nothing.
type emptyBlob struct {
	blobv1alpha1connect.UnimplementedBlobServiceHandler
}

func (emptyBlob) Get(context.Context, *connect.Request[blobv1alpha1.BlobGetRequest]) (*connect.Response[blobv1alpha1.BlobGetResponse], error) {
	return nil, connect.NewError(connect.CodeNotFound, nil)
}

// serveBeside serves the seal host and the blob driver on the sockets of the flags until the test ends.
func (d *docs) serveBeside(t *testing.T) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	sp, sh := sealv1alpha1connect.NewSealServiceHandler(fakeSeal{spki: spki})
	bp, bh := blobv1alpha1connect.NewBlobServiceHandler(emptyBlob{})
	go func() { _ = socket.Serve(ctx, socket.Config{Socket: filepath.Join(d.dir, "s.sock")}, sp, sh) }()
	go func() { _ = socket.Serve(ctx, socket.Config{Socket: filepath.Join(d.dir, "b.sock")}, bp, bh) }()
	for _, s := range []string{"s.sock", "b.sock"} {
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(d.dir, s)); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s is not served", s)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// check runs the check command and returns its exit status and output.
func (d *docs) check(t *testing.T, args []string) (int, string) {
	t.Helper()
	return runArgs(t, append([]string{"check"}, args...)...)
}

// A writer starts on the documents of its source when they verify under its pins, name its project and scope, and hold a catalogue it
// can compile: check reads them through audit's loader, asks the seal host for the log key and reads the state, and passes.
func TestCheckPassesOnSignedDocumentsOfItsProject(t *testing.T) {
	d := newDocs(t)
	d.put(t, "AuditLog", auditLogItem(), 1)
	d.put(t, "AuditCatalogue", catalogueItem(), 1)
	d.serveBeside(t)
	if code, out := d.check(t, d.flags(t)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out)
	}
}

// No writer starts on documents it cannot take: signed by a key the pins do not name, of another project or scope, with a catalogue
// that does not compile, or with a bucket that is not the one of the blob switch. The loader refuses the set, says at which step and
// which field, and the writer does not start.
//
// verifies: REQ-AUDIT-221, REQ-AUDIT-229
func TestNoWriterStartsOnDocumentsItCannotTake(t *testing.T) {
	otherKey := func(t *testing.T) *ecdsa.PublicKey {
		t.Helper()
		k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return &k.PublicKey
	}
	withLog := func(edit func(al map[string]any)) func(t *testing.T, d *docs) {
		return func(t *testing.T, d *docs) {
			al := auditLogItem()
			edit(al)
			d.put(t, "AuditLog", al, 1)
		}
	}
	for name, tc := range map[string]struct {
		edit  func(t *testing.T, d *docs)
		flags func(args []string) []string
		want  string
	}{
		"the pinned kid with another key": {edit: func(t *testing.T, d *docs) { d.pinsAs(t, "publisher-1", otherKey(t)) },
			want: "AuditLog: policy: signed document: step 4: a signature does not verify"},
		"a kid that is not pinned": {edit: func(t *testing.T, d *docs) { d.pinsAs(t, "publisher-2", otherKey(t)) },
			want: "AuditLog: policy: signed document: step 3: a kid is not pinned"},
		"another project": {edit: withLog(func(al map[string]any) {
			al["project"] = "billing"
			al["logs"] = []any{map[string]any{"kind": "audit", "id": "main", "origin": "audit.example.com/dev/billing/audit/main", "retention_days": 400}}
		}), want: `AuditLog item "default": project: is not the host's project`},
		"another scope": {edit: withLog(func(al map[string]any) {
			al["scope"] = "prod"
			al["logs"] = []any{map[string]any{"kind": "audit", "id": "main", "origin": "audit.example.com/prod/example/audit/main", "retention_days": 400}}
		}), want: `AuditLog item "default": scope: is not the host's scope`},
		"a catalogue that does not compile": {edit: func(t *testing.T, d *docs) {
			c := catalogueItem()
			c["schemas"] = []any{
				map[string]any{"name": "defs.schema.json", "json": `{"$defs":{}}`},
				map[string]any{"name": "example.thing.create.schema.json", "json": `{"type":"nonsense"}`},
			}
			d.put(t, "AuditCatalogue", c, 1)
		}, want: "the host's check: auditcatalogue: the schemas do not compile"},
		"another bucket than --blob-s3": {flags: func(args []string) []string {
			return append(without(args, "--blob-socket"), "--blob-s3", "example-other")
		}, want: "the host's check: auditlog: bucket: the bucket is not the one of --blob-s3"},
		"another driver than --blob-s3": {edit: withLog(func(al map[string]any) {
			al["bucket"] = map[string]any{"driver": "fs", "name": "example-audit", "lock_mode": "compliance"}
		}), flags: func(args []string) []string {
			return append(without(args, "--blob-socket"), "--blob-s3", "example-audit")
		}, want: "the host's check: auditlog: bucket: the bucket is not the one of --blob-s3"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDocs(t)
			d.put(t, "AuditLog", auditLogItem(), 1)
			d.put(t, "AuditCatalogue", catalogueItem(), 1)
			if tc.edit != nil {
				tc.edit(t, d)
			}
			d.serveBeside(t)
			args := d.flags(t)
			if tc.flags != nil {
				args = tc.flags(args)
			}
			code, out := d.check(t, args)
			if code != exitFailure || !strings.Contains(out, "the documents: config: no valid set at start: config: "+tc.want) {
				t.Fatalf("exit %d, want %d and %q: %s", code, exitFailure, tc.want, out)
			}
		})
	}
}

// pinEntry is one entry of sluis's publishers block for a key: its kid, its PEM PUBLIC KEY and its pin.
func pinEntry(kid string, spki []byte) map[string]any {
	sum := sha512.Sum384(spki)
	return map[string]any{
		"kid":         kid,
		"public_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki})),
		"spki_sha384": hex.EncodeToString(sum[:]),
	}
}

// A file of pins that is not one is a usage error.
func TestAPinsFileThatIsNotOneIsAUsageError(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":     "pins",
		"no publisher": `{"publishers":[]}`,
		"no kid":       `{"publishers":[{"public_key":"x","spki_sha384":"x"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			d := newDocs(t)
			if err := os.WriteFile(filepath.Join(d.dir, "pins"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if code, out := d.check(t, d.flags(t)); code != exitUsage {
				t.Fatalf("exit %d, want %d: %s", code, exitUsage, out)
			}
		})
	}
}

// The writer's documents carry the meters: the catalogue's action_meters (record 0028) and the Meter items, by name, with their unit,
// kind, outcomes and whether retired. A check passes on a metered catalogue and its Meter document. The Meter document is required
// when the AuditLog declares a usage log, and optional otherwise.
//
// verifies: REQ-AUDIT-109, REQ-AUDIT-249
func TestTheDocumentsCarryTheMetersOfEachAction(t *testing.T) {
	d := newDocs(t)
	d.put(t, "AuditLog", auditLogItem(), 1)
	c := catalogueItem()
	c["action_meters"] = []any{map[string]any{"action": "example.thing.create", "meters": []string{"example.things"}}}
	d.put(t, "AuditCatalogue", c, 1)
	d.putMeters(t, map[string]any{
		"example.things": map[string]any{"name": "example.things", "unit": "things", "kind": "count"},
		"example.bytes":  map[string]any{"name": "example.bytes", "unit": "bytes", "kind": "gauge", "combine": "max", "outcomes": []string{"success", "failure"}, "retired": true},
	}, 1)
	d.serveBeside(t)
	if code, out := d.check(t, d.flags(t)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out)
	}

	cat := published.CatalogueOf(&configv1alpha1.AuditCatalogue{Release: "1.4.0", Policy: 1, Actions: []string{"example.thing.create"},
		ActionMeters: []*configv1alpha1.ActionMeters{{Action: "example.thing.create", Meters: []string{"example.things"}}}})
	if got := cat.ActionMeters["example.thing.create"]; len(got) != 1 || got[0] != "example.things" {
		t.Fatalf("action meters %v", cat.ActionMeters)
	}
	ms := published.MetersOf(map[string]*configv1alpha1.Meter{
		"example.bytes": {Name: "example.bytes", Unit: "bytes", Kind: "gauge", Combine: "max", Outcomes: []string{"success", "failure"}, Retired: true},
	})
	if m := ms["example.bytes"]; m.Unit != "bytes" || m.Kind != "gauge" || len(m.Outcomes) != 2 || !m.Retired {
		t.Fatalf("meters %v", ms)
	}

	// Without a Meter document, a project with no usage log starts, and one with a usage log does not.
	if err := os.Remove(filepath.Join(d.dir, "c", "meter.jws")); err != nil {
		t.Fatal(err)
	}
	if code, out := d.check(t, d.flags(t)); code != exitOK {
		t.Fatalf("no usage log and no Meter document: exit %d: %s", code, out)
	}
	al := auditLogItem()
	al["logs"] = append(al["logs"].([]any), map[string]any{"kind": "usage", "id": "main", "origin": "audit.example.com/dev/example/usage/main", "retention_days": 400})
	d.put(t, "AuditLog", al, 2)
	if code, out := d.check(t, d.flags(t)); code != exitFailure || !strings.Contains(out, "the AuditLog declares a usage log, and no Meter document is served") {
		t.Fatalf("a usage log and no Meter document: exit %d: %s", code, out)
	}
}
