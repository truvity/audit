package logverify

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The runbook makes the verifier key from a public key with openssl. The commands of the page run here over a key made
// for the test, as the key service would give it (base64 of the DER SubjectPublicKeyInfo), with no key service.
func TestTheRunbooksVerifierKeyRecipe(t *testing.T) {
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("no openssl")
	}
	page, err := os.ReadFile("../../../docs/runbooks/verify-a-log.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(page), "<!-- verifier-key-recipe -->")
	_, rest, ok2 := strings.Cut(rest, "```sh\n")
	recipe, _, ok3 := strings.Cut(rest, "```")
	if !ok || !ok2 || !ok3 {
		t.Fatal("the runbook has no recipe")
	}

	key := newFixtureKey(t)
	spki, err := x509.MarshalPKIXPublicKey(&key.priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// log-key.b64 is what the page's first command, which is not run here, writes.
	body := strings.Split(string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: spki})), "\n")
	if err := os.WriteFile(filepath.Join(dir, "log-key.b64"), []byte(strings.Join(body[1:len(body)-2], "")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-eu", "-c", recipe) //nolint:gosec // the page of this repository
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "ORIGIN="+fixtureOrigin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "log.vkey")) //nolint:gosec // a test directory
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != key.vkey {
		t.Fatalf("the recipe makes %q, want %q", got, key.vkey)
	}
}
