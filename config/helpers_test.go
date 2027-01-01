package config

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// plain makes a plain document of the kind with the seq over the payload.
func plain(t *testing.T, kind Kind, seq uint64, payload []byte) []byte {
	t.Helper()
	return mustJSON(t, map[string]any{"kind": string(kind), "seq": seq, "payload": json.RawMessage(payload)})
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const (
	testProject = "example-a"
	testScope   = "dev"
)

// auditLogItem is a valid AuditLog item of the test project, as JSON members that a case may change.
func auditLogItem() map[string]any {
	return map[string]any{
		"project": testProject,
		"scope":   testScope,
		"bucket": map[string]any{
			"driver": "s3", "name": "example-a-audit", "lock_mode": "compliance", "bucket_guard": "require",
			"breakglass_roles": []string{"example-breakglass"},
		},
		"logs": []any{
			map[string]any{
				"kind": "audit", "id": "main", "origin": "audit.example.com/dev/example-a/audit/main",
				"retention_days": 400, "floors": "report",
				"tiers":    []any{map[string]any{"after_days": 30, "storage_class": "GLACIER_IR"}},
				"profiles": []string{"dora"},
			},
			map[string]any{"kind": "usage", "id": "main", "origin": "audit.example.com/dev/example-a/usage/main", "retention_days": 2600},
		},
		"products": []string{testProject},
	}
}

// catalogueItem is a valid AuditCatalogue item with two actions.
func catalogueItem() map[string]any {
	return map[string]any{
		"release": "1.4.0",
		"policy":  1,
		"actions": []string{"example.thing.create", "example.thing.delete"},
		"schemas": []any{
			map[string]any{"name": "defs.schema.json", "json": `{"$defs":{}}`},
			map[string]any{"name": "example.thing.create.schema.json", "json": `{"type":"object"}`},
			map[string]any{"name": "example.thing.delete.schema.json", "json": `{"type":"object"}`},
		},
	}
}

// verifierKey is a C2SP verifier key text of the right form; the key bytes are not a real key.
const verifierKey = "witness.example.com+0a1b2c3d+AhEiM0RVZneImaq7zN3u/w=="

func witnessesItem() map[string]any {
	return map[string]any{
		"witnesses": []any{
			map[string]any{"driver": "external", "verifier_key": verifierKey, "address": "https://witness.example.com"},
		},
		"required": 1,
	}
}

func meterItem(name string) map[string]any {
	return map[string]any{"name": name, "unit": "requests", "kind": "count"}
}

// one is a payload of the one item `default`.
func one(item map[string]any) map[string]any { return map[string]any{DefaultItem: item} }

// configDir is a directory of plain documents served as `--config-dir` serves them.
type configDir struct {
	t   *testing.T
	dir string
}

func newConfigDir(t *testing.T) *configDir {
	return &configDir{t: t, dir: t.TempDir()}
}

// put writes payload as a plain document of the kind with the seq, in the place of kind's document.
func (c *configDir) put(kind Kind, seq uint64, payload map[string]any) {
	c.t.Helper()
	c.putAs(kind, kind, seq, payload)
}

// putAs writes payload as a plain document that names the kind `named`, where the document of `at` is read.
func (c *configDir) putAs(at, named Kind, seq uint64, payload map[string]any) {
	c.t.Helper()
	c.raw(at, plain(c.t, named, seq, mustJSON(c.t, payload)))
}

// raw writes doc where the document of kind is read; the file is replaced, as a mounted ConfigMap's is.
func (c *configDir) raw(kind Kind, doc []byte) {
	c.t.Helper()
	tmp := filepath.Join(c.dir, "."+kind.Name()+".tmp")
	if err := os.WriteFile(tmp, doc, 0o600); err != nil {
		c.t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(c.dir, kind.Name()+".json")); err != nil {
		c.t.Fatal(err)
	}
}

// writerSet writes the writer's two documents at seq 1.
func (c *configDir) writerSet() {
	c.t.Helper()
	c.put(KindAuditLog, 1, one(auditLogItem()))
	c.put(KindAuditCatalogue, 1, one(catalogueItem()))
}

// options are the options of a writer over the directory.
func (c *configDir) options() Options {
	c.t.Helper()
	src, stop, err := OpenSource(SourceOptions{ConfigDir: c.dir})
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(stop)
	return Options{Source: src, Project: testProject, Scope: testScope}
}

func (c *configDir) load(opts Options) *Loader {
	c.t.Helper()
	l, err := New(context.Background(), opts)
	if err != nil {
		c.t.Fatalf("New: %v", err)
	}
	return l
}
