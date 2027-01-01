package writerd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	audit "github.com/truvity/audit/emitter"
)

// The go-writer fixture (testdata/go-writer) is a log this writer made, for the interoperability test of sluis's Rust
// indexer (audit's record 0020, "What moves"): the writer's real bundles, tiles, signed notes, sealed entries and seal
// entries. It keeps sluis's names (the project sluis, the origin sluis.local.test/dev/sluis/audit/main), so that the indexer
// reads it as it read the fixture sluis's writer made. sluis copies it, and a test of sluis fails when its copy differs
// from this one (sluis's follow-up).
//
// What the fixture holds: audit/main (the log's blob), vkey (the verifier key), and opened.json, what the writer's stand-in
// for the seal port opens each entry to, at the address it was sealed at. The key that sealed the entries is not kept:
// opened.json is the stand-in for the seal port in the indexer's test, and the entries stay sealed.
//
// To make it again: WRITER_FIXTURE_DIR=<an empty directory> go test -run TestExportFixture -count=1 ./internal/writerd, from
// the writer module, and copy what the directory holds to testdata/go-writer.

const (
	fixtureDir     = "testdata/go-writer"
	fixtureProject = "sluis"
	fixtureOrigin  = "sluis.local.test/dev/sluis/audit/main"
)

// opened is one entry of opened.json.
type opened struct {
	Envelope, Tenant, Kind, ID, Plaintext string
	// Address is the address of the seal port the entry is bound to (SealAddress).
	Address []string
}

func TestExportFixture(t *testing.T) {
	out := os.Getenv("WRITER_FIXTURE_DIR")
	if out == "" {
		t.Skip("WRITER_FIXTURE_DIR is not set")
	}
	e := newEnv(t)
	e.cfg.BatchMax = 10
	e.cfg.Project = fixtureProject
	e.docs.log.Project = fixtureProject
	e.docs.log.Logs[0].Origin = fixtureOrigin
	em, err := audit.New(audit.Config{Product: fixtureProject, Component: "key", Scope: testScope, Release: "0.0.0-dev", Transport: dummyTransport{}, Table: openAuditTable(t)})
	if err != nil {
		t.Fatal(err)
	}
	e.start()
	const n = 40
	for i := range n {
		tenant := []string{"acme", "globex", ""}[i%3]
		action := []string{"key.sign", "store.start"}[i%2]
		e.push(newMessage(t, em, action, tenant))
	}
	wait(t, "all messages", func() bool { return e.tr.ackedCount() == n })
	vkey := e.key.verifier(t, fixtureOrigin)
	if _, err := verifyLog(e.logDir(), vkey); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("cp", "-r", filepath.Join(e.root, "audit"), filepath.Join(out, "audit")).CombinedOutput(); err != nil { //nolint:gosec // a test copies its own temporary directory
		t.Fatalf("%v: %s", err, b)
	}
	if err := os.WriteFile(filepath.Join(out, "vkey"), []byte(vkey), 0o600); err != nil { //nolint:gosec // the directory the person running the test names
		t.Fatal(err)
	}
	var all []opened
	for _, en := range recordEntries(logEntries(t, e.logDir())) {
		md := en["metadata"].(map[string]any)
		tenant, _ := md["tenant_uid"].(string)
		sealed, _ := base64.StdEncoding.DecodeString(en["sealed"].(string))
		id := SealID(fixtureProject, "audit", "main", md["uid"].(string))
		pt, err := e.key.open(sealed, tenant, SealKind, id)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, opened{en["sealed"].(string), tenant, SealKind, id, base64.StdEncoding.EncodeToString(pt), SealAddress(testScope, tenant, SealKind, id)})
	}
	b, _ := json.Marshal(all)
	if err := os.WriteFile(filepath.Join(out, "opened.json"), b, 0o600); err != nil { //nolint:gosec // the directory the person running the test names
		t.Fatal(err)
	}
}

// The fixture in the tree is still a log of this writer: it verifies with its key, its checkpoints open with the writer's
// own reader, and opened.json names every record entry of the log, at the address the writer seals it at, with a plaintext
// that is a canonical record of that id.
//
// verifies: REQ-SEC-018, REQ-AUDIT-026
func TestTheGoWriterFixtureIsALogOfThisWriter(t *testing.T) {
	vkey, err := os.ReadFile(filepath.Join(fixtureDir, "vkey"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(fixtureDir, "audit", "main")
	if _, err := verifyLog(dir, string(bytes.TrimSpace(vkey))); err != nil {
		t.Fatalf("the fixture does not verify: %v", err)
	}
	var all []opened
	b, err := os.ReadFile(filepath.Join(fixtureDir, "opened.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	recs := recordEntries(logEntries(t, dir))
	if len(recs) != 40 || len(all) != len(recs) {
		t.Fatalf("%d record entries and %d opened, want 40 of each", len(recs), len(all))
	}
	var tenantless int
	for i, en := range recs {
		md := en["metadata"].(map[string]any)
		tenant, _ := md["tenant_uid"].(string)
		id := SealID(fixtureProject, "audit", "main", md["uid"].(string))
		o := all[i]
		if o.Envelope != en["sealed"] || o.Tenant != tenant || o.Kind != SealKind || o.ID != id {
			t.Fatalf("opened %d does not name entry %d", i, i)
		}
		if want := SealAddress(testScope, tenant, SealKind, id); !slices.Equal(o.Address, want) {
			t.Fatalf("opened %d: address %q, want %q", i, o.Address, want)
		}
		pt, err := base64.StdEncoding.DecodeString(o.Plaintext)
		if err != nil {
			t.Fatal(err)
		}
		v, err := parseStrict(pt)
		if err != nil || !bytes.Equal(canonical(t, v), pt) {
			t.Fatalf("opened %d: the plaintext is not a canonical record", i)
		}
		if v.(map[string]any)["metadata"].(map[string]any)["uid"] != md["uid"] {
			t.Fatalf("opened %d: the plaintext is another record", i)
		}
		if tenant == "" {
			tenantless++
		}
	}
	if tenantless == 0 {
		t.Fatal("the fixture holds no record of the scope's own")
	}
}
