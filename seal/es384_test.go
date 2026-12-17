package seal_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/truvity/atoom/socket/jwks"

	"github.com/truvity/audit/seal"
)

// TestAuthenticatorES384: an issuer whose entry lists ES384 and whose key set holds a P-384 key has its token accepted, and the subject
// maps to its canonical name (record 0038, choice 1: the algorithms of an entry are RS256, ES256 and ES384). sockettest signs only
// RS256 and ES256, so this issuer is a key set of its own, served over TLS, and the token is signed here.
//
// verifies: REQ-AUDIT-279
func TestAuthenticatorES384(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	raw, err := key.PublicKey.Bytes() // 0x04 || X || Y
	if err != nil {
		t.Fatal(err)
	}
	set, err := json.Marshal(map[string]any{"keys": []map[string]string{{"kty": "EC", "kid": "p384-1", "use": "sig", "alg": "ES384",
		"crv": "P-384", "x": b64(raw[1:49]), "y": b64(raw[49:])}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(set)
	}))
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}

	const iss, sub = "es384.example", "0000-hsm"
	var is seal.Issuers
	if err := is.Add("name=hsm,iss=" + iss + ",jwks-url=" + srv.URL + "/jwks,jwks-ca=" + ca + ",allow-private=true,alg=ES384"); err != nil {
		t.Fatal(err)
	}
	if err := is.AddSubject("hsm:" + sub + "=" + emitterName); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, err := is.NewAuthenticator(ctx, audience, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Start(ctx)
	waitFor(t, func() bool { return a.IssuerReady(iss) })

	// sign makes a token of the entry's issuer under the header alg.
	sign := func(alg string) string {
		now := time.Now()
		header, _ := json.Marshal(map[string]any{"alg": alg, "kid": "p384-1"})
		claims, _ := json.Marshal(map[string]any{"iss": iss, "aud": audience, "sub": sub, "iat": now.Unix(), "nbf": now.Unix(),
			"exp": now.Add(time.Minute).Unix(), "jti": "jti-hsm"})
		input := b64(header) + "." + b64(claims)
		digest := sha512.Sum384([]byte(input))
		r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		sig := make([]byte, 96)
		r.FillBytes(sig[:48])
		s.FillBytes(sig[48:])
		return input + "." + b64(sig)
	}

	w, err := a.Authenticate(ctx, bearer(sign("ES384")), nil)
	if err != nil {
		t.Fatalf("an ES384 token: %v", err)
	}
	if w.Issuer != iss || w.Cluster != "dev-2" || w.Namespace != "example-c" || w.ServiceAccount != "app" {
		t.Errorf("the workload of an ES384 token: %+v", w)
	}
	// The same signature under a header that names another algorithm is not the entry's.
	if _, err := a.Authenticate(ctx, bearer(sign("ES256")), nil); err == nil || err.Error() != string(jwks.ErrAlgorithm) {
		t.Errorf("an ES256 header on an ES384-only entry: %v, want %s", err, jwks.ErrAlgorithm)
	}
}
