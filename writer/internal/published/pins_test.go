package published

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func spkiOf(t *testing.T, curve elliptic.Curve) []byte {
	t.Helper()
	k, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// The pins file is sluis's publishers block: a publisher and a co-signer are read with their kids and the kinds the co-signer
// signs, and every rule of the block refuses its fault by path and rule, never by value.
//
// verifies: REQ-AUDIT-225
func TestThePinsFileIsSluissPublishersBlock(t *testing.T) {
	a, b := pinEntry("publisher-1", spkiOf(t, elliptic.P384())), pinEntry("regulator", spkiOf(t, elliptic.P384()))
	b["co_signs"] = []string{"AuditCatalogue", "key-plan"}
	good, _ := json.Marshal(map[string]any{"publishers": []any{a, b}})
	ps, err := ParsePins(good)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || ps[0].KID != "publisher-1" || len(ps[0].CoSigns) != 0 || ps[1].KID != "regulator" || strings.Join(ps[1].CoSigns, ",") != "AuditCatalogue,key-plan" {
		t.Fatalf("publishers = %+v", ps)
	}

	with := func(f func(e map[string]any)) string {
		e := pinEntry("publisher-1", spkiOf(t, elliptic.P384()))
		f(e)
		out, _ := json.Marshal(map[string]any{"publishers": []any{e}})
		return string(out)
	}
	p256 := pinEntry("publisher-1", spkiOf(t, elliptic.P256()))
	p256b, _ := json.Marshal(map[string]any{"publishers": []any{p256}})
	two, _ := json.Marshal(map[string]any{"publishers": []any{a, a}})
	for name, tc := range map[string]struct{ file, want string }{
		"not JSON":                  {"publishers: []", "not plain JSON"},
		"trailing data":             {string(good) + "{}", "not plain JSON"},
		"a duplicate key":           {`{"publishers":[],"publishers":[]}`, "not plain JSON"},
		"another top-level key":     {`{"publishers":[],"boundary":"dev"}`, "<key>: unknown key"},
		"no publisher":              {`{"publishers":[]}`, "at least one"},
		"an unknown key":            {with(func(e map[string]any) { e["spki"] = "x" }), "publishers[0].<key>: unknown key"},
		"a kid of capitals":         {with(func(e map[string]any) { e["kid"] = "Publisher" }), "publishers[0].kid"},
		"a kid too long":            {with(func(e map[string]any) { e["kid"] = "p" + strings.Repeat("a", 32) }), "publishers[0].kid"},
		"a kid twice":               {string(two), "publishers[1].kid: not unique"},
		"a pin that is not it":      {with(func(e map[string]any) { e["spki_sha384"] = strings.Repeat("0", 96) }), "spki_sha384: does not match the key"},
		"no pin":                    {with(func(e map[string]any) { delete(e, "spki_sha384") }), "spki_sha384: must be a string"},
		"text before the key":       {with(func(e map[string]any) { e["public_key"] = "x\n" + e["public_key"].(string) }), "public_key: must be one PEM"},
		"text after the key":        {with(func(e map[string]any) { e["public_key"] = e["public_key"].(string) + "x" }), "public_key: must be one PEM"},
		"a P-256 key":               {string(p256b), "not an EC P-384"},
		"co_signs not a list":       {with(func(e map[string]any) { e["co_signs"] = "AuditCatalogue" }), "co_signs: must be a list"},
		"co_signs of a non-name":    {with(func(e map[string]any) { e["co_signs"] = []any{1} }), "co_signs[0]"},
		"co_signs empty":            {with(func(e map[string]any) { e["co_signs"] = []any{} }), "co_signs: must be a list of at least one kind"},
		"co_signs of another kind":  {with(func(e map[string]any) { e["co_signs"] = []any{"Boundary"} }), "co_signs[0]: must be one of audit's kinds"},
		"co_signs of an empty name": {with(func(e map[string]any) { e["co_signs"] = []any{"AuditLog", ""} }), "co_signs[1]"},
		"an entry not a mapping":    {`{"publishers":["publisher-1"]}`, "must be a mapping"},
		"the file not a mapping":    {`["publisher-1"]`, "not a mapping"},
		"publishers not a list":     {`{"publishers":{}}`, "at least one"},
		"a key of another format": {with(func(e map[string]any) {
			e["public_key"] = "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"
		}), "not an EC P-384"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParsePins([]byte(tc.file))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// A pins file that group or others can write, or that is not a regular file, is refused, as sluis refuses such a bootstrap file; and
// only root's or the process's own uid may own it.
//
// verifies: REQ-AUDIT-226, REQ-AUDIT-230
func TestAPinsFileThatOthersCanWriteIsRefused(t *testing.T) {
	good, _ := json.Marshal(map[string]any{"publishers": []any{pinEntry("publisher-1", spkiOf(t, elliptic.P384()))}})
	p := filepath.Join(t.TempDir(), "pins")
	if err := os.WriteFile(p, good, 0o600); err != nil {
		t.Fatal(err)
	}
	for mode, ok := range map[os.FileMode]bool{0o600: true, 0o644: true, 0o640: true, 0o660: false, 0o602: false, 0o666: false} {
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadPins(p); (err == nil) != ok {
			t.Errorf("mode %o: %v, want ok=%v", mode, err, ok)
		}
	}
	if _, err := ReadPins(filepath.Dir(p)); err == nil {
		t.Error("a directory was read as a pins file")
	}
	for _, c := range []struct {
		uid, self uint32
		ok        bool
	}{{0, 1000, true}, {1000, 1000, true}, {1001, 1000, false}, {0, 0, true}, {1000, 0, false}} {
		if OwnerOK(c.uid, c.self) != c.ok {
			t.Errorf("a file of uid %d for a process of uid %d: want ok=%v", c.uid, c.self, c.ok)
		}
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
