package config

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/truvity/atoom/policy"
)

// b64 is base64url without padding, the encoding of a JWS.
var b64 = base64.RawURLEncoding

// signer signs documents with a P-384 key made for the test and thrown away after it, as a publisher's pipeline does: a JWS in the
// general serialisation with the protected header {alg, kid, seq, kind} and the signature as r then s (atoom's policy loader).
type signer struct {
	kid string
	key *ecdsa.PrivateKey
}

func newSigner(t *testing.T, kid string) signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signer{kid: kid, key: k}
}

func (s signer) publisher(coSigns ...string) policy.Publisher {
	return policy.Publisher{KID: s.kid, Key: &s.key.PublicKey, CoSigns: coSigns}
}

// sign makes a document of the kind with the seq over the payload.
func (s signer) sign(t *testing.T, kind Kind, seq uint64, payload []byte) []byte {
	t.Helper()
	h, err := json.Marshal(map[string]any{"alg": "ES384", "kid": s.kid, "seq": seq, "kind": string(kind)})
	if err != nil {
		t.Fatal(err)
	}
	protected, p64 := b64.EncodeToString(h), b64.EncodeToString(payload)
	d := sha512.Sum384([]byte(protected + "." + p64))
	r, sv, err := ecdsa.Sign(rand.Reader, s.key, d[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 96)
	r.FillBytes(sig[:48])
	sv.FillBytes(sig[48:])
	doc, err := json.Marshal(map[string]any{"payload": p64, "signatures": []map[string]string{{"protected": protected, "signature": b64.EncodeToString(sig)}}})
	if err != nil {
		t.Fatal(err)
	}
	return doc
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
		"products": []string{"example"},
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

// configDir is a directory of signed documents served through atoom's Go source/file, as `--config-dir` is.
type configDir struct {
	t   *testing.T
	dir string
	by  signer
}

func newConfigDir(t *testing.T, by signer) *configDir {
	return &configDir{t: t, dir: t.TempDir(), by: by}
}

// put signs payload as a document of the kind with the seq and writes it in the place of kind's document.
func (c *configDir) put(kind Kind, seq uint64, payload map[string]any) {
	c.t.Helper()
	c.putAs(kind, kind, seq, payload)
}

// putAs signs payload as a document of the kind `signed`, and writes it where the document of `at` is read.
func (c *configDir) putAs(at, signed Kind, seq uint64, payload map[string]any) {
	c.t.Helper()
	c.raw(at, c.by.sign(c.t, signed, seq, mustJSON(c.t, payload)))
}

// raw writes doc where the document of kind is read; the file is replaced, as a mounted ConfigMap's is.
func (c *configDir) raw(kind Kind, doc []byte) {
	c.t.Helper()
	tmp := filepath.Join(c.dir, "."+kind.Name()+".tmp")
	if err := os.WriteFile(tmp, doc, 0o600); err != nil {
		c.t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(c.dir, kind.Name()+".jws")); err != nil {
		c.t.Fatal(err)
	}
}

// writerSet writes the writer's two documents at seq 1.
func (c *configDir) writerSet() {
	c.t.Helper()
	c.put(KindAuditLog, 1, one(auditLogItem()))
	c.put(KindAuditCatalogue, 1, one(catalogueItem()))
}

// options are the options of a writer over the directory, with the signer's key pinned.
func (c *configDir) options() Options {
	c.t.Helper()
	src, stop, err := OpenSource(SourceOptions{ConfigDir: c.dir})
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(stop)
	return Options{Source: src, Publishers: []policy.Publisher{c.by.publisher()}, Project: testProject, Scope: testScope}
}

func (c *configDir) load(opts Options) *Loader {
	c.t.Helper()
	l, err := New(context.Background(), opts)
	if err != nil {
		c.t.Fatalf("New: %v", err)
	}
	return l
}
