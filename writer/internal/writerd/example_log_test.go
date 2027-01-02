package writerd

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	audit "github.com/truvity/audit/emitter"
)

// The example log of docs/examples/log is the log of docs/examples/a-log.md: a few made-up records that this writer wrote, with
// the public half of the log key. The keys are made for the one run that writes it and are kept nowhere.
//
// To make it again, from the writer module, then bring docs/examples/a-log.md up to date (TestTheExamplePagesSayWhatTheProgramSays
// in cmd/audit-writer says where it differs):
//
//	go test -run TestWriteTheExampleLog -count=1 ./internal/writerd -write-example-log
var writeExampleLog = flag.Bool("write-example-log", false, "write docs/examples/log again")

const (
	exampleLogDir    = "../../../docs/examples/log"
	exampleLogOrigin = "audit.example.com/dev/example/audit/main"
)

func TestWriteTheExampleLog(t *testing.T) {
	if !*writeExampleLog {
		t.Skip("-write-example-log is not given")
	}
	const create, update = "example.thing.create", "example.thing.update"
	row := func(name string) audit.Row {
		return audit.Row{Name: name, Component: "key", Class: 6003, Activities: []audit.Activity{{ID: 99, Name: "Sign"}},
			Outcomes: []audit.Status{audit.StatusSuccess, audit.StatusFailure}}
	}
	table, err := audit.NewTable([]audit.Row{row(create), row(update)}, map[string]string{
		audit.DefsName: `{}`, create + ".schema.json": `{"type":"object"}`, update + ".schema.json": `{"type":"object"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	em, err := audit.New(audit.Config{Product: testProject, Component: "key", Scope: testScope, Release: "1.0.0",
		Transport: dummyTransport{}, Table: table})
	if err != nil {
		t.Fatal(err)
	}

	e := newEnv(t)
	e.docs.log.Logs = []LogDecl{{Kind: "audit", ID: "main", Origin: exampleLogOrigin}}
	e.docs.cat = openCatalogue("1.0.0", create, update)
	// Two batches: three records, then two. Each batch gets a seal entry of the writer and a checkpoint.
	for _, m := range []struct{ action, tenant string }{{create, "acme"}, {update, "acme"}, {create, "globex"}} {
		e.push(newMessage(t, em, m.action, m.tenant))
	}
	r := e.start()
	wait(t, "the first batch", func() bool { return e.tr.ackedCount() == 3 })
	for _, m := range []struct{ action, tenant string }{{update, "globex"}, {create, "acme"}} {
		e.push(newMessage(t, em, m.action, m.tenant))
	}
	wait(t, "the second batch", func() bool { return e.tr.ackedCount() == 5 })
	if err := r.stop(t); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	vkey := e.key.verifier(t, exampleLogOrigin)
	if _, err := verifyLog(e.logDir(), vkey); err != nil {
		t.Fatal(err)
	}

	if err := os.RemoveAll(exampleLogDir); err != nil {
		t.Fatal(err)
	}
	if err := fs.WalkDir(os.DirFS(e.root), "audit/main", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(filepath.Join(e.root, p)) //nolint:gosec // the test's own directory
		if err != nil {
			return err
		}
		to := filepath.Join(exampleLogDir, p)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil { //nolint:gosec // a folder of the repository
			return err
		}
		return os.WriteFile(to, b, 0o644) //nolint:gosec // a file of the repository
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exampleLogDir, "log.vkey"), []byte(vkey+"\n"), 0o644); err != nil { //nolint:gosec // a public key
		t.Fatal(err)
	}
}
