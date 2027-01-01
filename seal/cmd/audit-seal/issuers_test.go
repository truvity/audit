package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/socket/sockettest"

	"github.com/truvity/audit/seal"
)

// The canonical names of the tests of a list of issuers (record 0038): the writer of example-a in the seal host's cluster, an emitter in
// another cluster vouched for by a cloud's issuer, and the seal host itself.
const (
	writerName   = "spiffe://example.org/k8s/dev-1/ns/example-a/sa/audit-writer"
	emitterName  = "spiffe://example.org/k8s/dev-2/ns/example-c/sa/app"
	selfName     = "spiffe://example.org/k8s/dev-1/ns/example-a/sa/audit-seal"
	writerSub    = "system:serviceaccount:example-a:audit-writer"
	emitterSub   = "0000-app"
	listAudience = audienceA
)

// listEnv is a seal host on the network with a list of two issuers: the cluster's own (RS256 and ES256, a cap of 600 s, its key set by
// discovery) and a cloud's (ES256 only, the default cap of 300 s, its key set by URL); and a third issuer that is on no list.
type listEnv struct {
	*netEnv
	cloud, stranger *sockettest.Issuer
}

func newListEnv(t *testing.T) *listEnv {
	t.Helper()
	return &listEnv{netEnv: newNetEnv(t), cloud: sockettest.NewIssuer(t), stranger: sockettest.NewIssuer(t)}
}

// listArgs are the flags of audit-seal serve with the list of issuers, its subjects and the callers.
func (e *listEnv) listArgs() []string {
	return []string{"--listen", e.listen, "--tls-cert", e.cert, "--tls-key", e.key, "--token-audience", listAudience,
		"--issuer", "name=cluster,iss=" + e.iss.URL + ",jwks-ca=" + e.iss.CAFile + ",allow-private=true,alg=RS256,alg=ES256,max-lifetime=600s",
		"--issuer", "name=cloud,iss=" + e.cloud.URL + ",jwks-url=" + e.cloud.JWKSURL() + ",jwks-ca=" + e.cloud.CAFile + ",allow-private=true,alg=ES256",
		"--issuer-subject", "cluster:" + writerSub + "=" + writerName,
		"--issuer-subject", "cloud:" + emitterSub + "=" + emitterName,
		"--caller", writerName + "=writer:project-a", "--caller", emitterName + "=emitter:project-c",
		"--self", selfName, "--health-listen", e.health,
		"--installation", "example-a", "--scope", testScope, "--pseudonym-label", "project-c=example-pseudonym-v1", "--key-driver", "software", "--key-dir", e.keyDir, "--store-driver", "socket", "--store-socket", e.storeSock, "--config-dir", e.configDir, "--no-recovery-key"}
}

// startList runs audit-seal serve with the list and waits until its health port answers and its listener accepts.
func (e *listEnv) startList(t *testing.T) *server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &server{cancel: cancel, done: make(chan struct{}), stderr: &syncBuffer{}}
	go func() {
		s.code = run(ctx, append([]string{"serve"}, e.listArgs()...), io.Discard, s.stderr)
		close(s.done)
	}()
	t.Cleanup(func() { s.stop() })
	deadline := time.Now().Add(20 * time.Second)
	for {
		select {
		case <-s.done:
			t.Fatalf("audit-seal ended before it served: exit %d: %s", s.code, s.stderr.String())
		default:
		}
		if code, _ := e.probe(t, "/livez"); code == http.StatusOK {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("audit-seal does not serve: %s", s.stderr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// mintFile writes a token of the issuer for the subject, issued now and living life, after change edits its claims, and returns the
// file; kid "" is the issuer's RSA key.
func (e *listEnv) mintFile(t *testing.T, iss *sockettest.Issuer, kid, sub string, life time.Duration, change func(map[string]any)) string {
	t.Helper()
	now := time.Now()
	claims := map[string]any{"iss": iss.URL, "aud": listAudience, "sub": sub, "iat": now.Unix(), "nbf": now.Unix(),
		"exp": now.Add(life).Unix(), "jti": "jti-" + sub}
	if change != nil {
		change(claims)
	}
	f := filepath.Join(e.tokenDir, fmt.Sprintf("token-%d", time.Now().UnixNano()))
	sockettest.WriteFile(t, f, []byte(iss.Mint(t, sockettest.Token{Kid: kid, Claims: claims})))
	return f
}

// TestServeWithAListOfIssuers runs audit-seal end to end with a list of issuers (record 0038): the writer, vouched for by the cluster's
// issuer under its cap of 600 s, signs and seals and never opens; an emitter, vouched for by a cloud's issuer under the default cap of 300
// s, hashes. A verified subject that its issuer does not list (the cluster's writer's subject from the cloud) is refused with the reason
// caller; a token of another audience or of a cloud's default audience, of an issuer not on the list, longer than its issuer's cap,
// expired, with a bad signature, or signed with an algorithm the issuer's entry does not list is refused with the reason token. The audience
// is the seal host's own for every issuer.
//
// verifies: REQ-AUDIT-263, REQ-AUDIT-280, REQ-AUDIT-281, REQ-AUDIT-282
func TestServeWithAListOfIssuers(t *testing.T) {
	e := newListEnv(t)
	s := e.startList(t)
	e.waitReady(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	w := e.client(t, sealHost, e.mintFile(t, e.iss, "", writerSub, 600*time.Second, nil))
	if _, err := w.PublicKey(ctx, connect.NewRequest(&sealv1.PublicKeyRequest{Purpose: seal.PurposeLog})); err != nil {
		t.Fatal(err)
	}
	addr := addrOf("example-a")
	sealed, err := w.Seal(ctx, connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: "example-a", Address: addr, Plaintext: []byte("r")}))
	if err != nil {
		t.Fatal(err)
	}
	evidence := sealed.Msg.GetEnvelope()
	checkCalls(t, "writer by the cluster", w, evidence, map[string]string{"sign/log": "ok", "public_key/log": "ok", "seal/evidence": "ok"})
	checkCalls(t, "writer by the cluster, ES256", e.client(t, sealHost, e.mintFile(t, e.iss, "ec-1", writerSub, 60*time.Second, nil)),
		evidence, map[string]string{"sign/log": "ok", "public_key/log": "ok", "seal/evidence": "ok"})
	checkCalls(t, "emitter by the cloud", e.client(t, sealHost, e.mintFile(t, e.cloud, "ec-1", emitterSub, 300*time.Second, nil)),
		evidence, map[string]string{"mac/pseudonym": "ok"})

	// Verified tokens whose subject the issuer's entry does not list: refused before the rules, with the reason caller.
	for _, tc := range []struct{ name, file string }{
		{"the writer's subject from the cloud", e.mintFile(t, e.cloud, "ec-1", writerSub, time.Minute, nil)},
		{"the emitter's subject from the cluster", e.mintFile(t, e.iss, "", emitterSub, time.Minute, nil)},
		{"another subject of the cluster", e.mintFile(t, e.iss, "", "system:serviceaccount:example-a:someone", time.Minute, nil)},
	} {
		checkCalls(t, tc.name, e.client(t, sealHost, tc.file), evidence, everyCall("permission_denied/caller"))
	}

	// Tokens the verifier refuses before the callers are read.
	e.iss.AddKey(t, "rsa-unpublished", "RS256")
	e.iss.Unpublish("rsa-unpublished")
	badSig := filepath.Join(e.tokenDir, "bad-signature")
	sockettest.WriteFile(t, badSig, []byte(e.iss.Mint(t, sockettest.Token{Kid: "rsa-unpublished", Header: map[string]any{"kid": "rsa-1"},
		Claims: map[string]any{"iss": e.iss.URL, "aud": listAudience, "sub": writerSub, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix()}})))
	aud := func(v any) func(map[string]any) { return func(c map[string]any) { c["aud"] = v } }
	expired := func(c map[string]any) {
		old := time.Now().Add(-time.Hour)
		c["iat"], c["nbf"], c["exp"] = old.Unix(), old.Unix(), old.Add(time.Minute).Unix()
	}
	for _, tc := range []struct{ name, file string }{
		{"another project's audience", e.mintFile(t, e.iss, "", writerSub, time.Minute, aud(audienceB))},
		{"a cloud's default audience", e.mintFile(t, e.cloud, "ec-1", emitterSub, time.Minute, aud("sts.amazonaws.com"))},
		{"ours and another audience", e.mintFile(t, e.cloud, "ec-1", emitterSub, time.Minute, aud([]string{listAudience, audienceB}))},
		{"an issuer not on the list", e.mintFile(t, e.stranger, "", writerSub, time.Minute, nil)},
		{"longer than the cloud's cap", e.mintFile(t, e.cloud, "ec-1", emitterSub, 600*time.Second, nil)},
		{"longer than the cluster's", e.mintFile(t, e.iss, "", writerSub, time.Hour, nil)},
		{"expired", e.mintFile(t, e.iss, "", writerSub, time.Minute, expired)},
		{"an algorithm the cloud does not list", e.mintFile(t, e.cloud, "", emitterSub, time.Minute, nil)},
		{"a bad signature", badSig},
	} {
		checkCalls(t, tc.name, e.client(t, sealHost, tc.file), evidence, everyCall("unauthenticated/token"))
	}
	checkCalls(t, "no token", e.clientWithoutToken(t), evidence, everyCall("unauthenticated/token"))

	if code := s.stop(); code != 0 {
		t.Fatalf("audit-seal exited %d: %s", code, s.stderr.String())
	}
}

// TestAListStaysReadyWhileOneIssuerIsDown: each issuer has its own key set (record 0038, choice 2). While the cloud's key set cannot be
// fetched, its callers are answered unavailable with the reason keys and the cluster's callers are served, and the seal host stays ready,
// so that one issuer's outage does not take it out of its Service.
//
// verifies: REQ-AUDIT-263, REQ-AUDIT-283, REQ-AUDIT-285
func TestAListStaysReadyWhileOneIssuerIsDown(t *testing.T) {
	e := newListEnv(t)
	e.cloud.SetFailing(true)
	e.startList(t)
	e.waitReady(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := e.client(t, sealHost, e.mintFile(t, e.cloud, "ec-1", emitterSub, 60*time.Second, nil)).
		Mac(ctx, connect.NewRequest(&sealv1.MacRequest{Purpose: seal.PurposePseudonym, Scope: "example-a", Label: "example-pseudonym-v1",
			Input: []byte("s"), Generation: 202612}))
	if got := refusedFor(err); got != "unavailable/keys" {
		t.Fatalf("the cloud's caller while its key set is down: %s", got)
	}
	_, err = e.client(t, sealHost, e.mintFile(t, e.iss, "", writerSub, 60*time.Second, nil)).
		PublicKey(ctx, connect.NewRequest(&sealv1.PublicKeyRequest{Purpose: seal.PurposeLog}))
	if err != nil {
		t.Fatalf("the cluster's writer while the cloud is down: %v", err)
	}
}

// TestAListIsNotReadyWithoutTheWritersIssuer: the readiness asks for the key set of an issuer that vouches for the writer (here the
// cluster's), not for any issuer's; with the cloud's up and the cluster's down, GET /readyz answers 503. The way back to 200 is not
// tested: it waits on atoom's retry timing of a failed key-set fetch, more than 20 s, which is atoom's to test and too slow here.
//
// verifies: REQ-AUDIT-285
func TestAListIsNotReadyWithoutTheWritersIssuer(t *testing.T) {
	e := newListEnv(t)
	e.iss.SetFailing(true)
	e.startList(t)
	time.Sleep(500 * time.Millisecond)
	if code, _ := e.probe(t, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with the writer's issuer down and the cloud's up: %d", code)
	}
}

// usageCase is one command line of a usage test and a part of the error it wants.
type usageCase struct {
	name string
	args []string
	want string
}

// TestIssuerListUsage holds the refusals at the start of a list of issuers (record 0038, C1 and C3 amended): the flags of the one issuer
// beside the list; callers and --self that are not canonical names; no writer, two writers, or a role for the seal host's own name; a
// subject of an issuer the list does not name, an issuer that vouches for nobody, a subject whose name has no role and a caller no subject
// maps to; an entry without its algorithms, or with one outside RS256, ES256 and ES384; and the list on the socket.
//
// verifies: REQ-AUDIT-265, REQ-AUDIT-266, REQ-AUDIT-279, REQ-AUDIT-280, REQ-AUDIT-284
func TestIssuerListUsage(t *testing.T) {
	e := &listEnv{netEnv: &netEnv{cert: "/tmp/tls.crt", key: "/tmp/tls.key", keyDir: "/tmp/keys", storeSock: "/tmp/store.sock", configDir: "/tmp/config",
		listen: "127.0.0.1:8443", health: "127.0.0.1:8081", iss: &sockettest.Issuer{URL: "https://cluster.example.com", CAFile: "/tmp/issuer.pem"}},
		cloud: &sockettest.Issuer{URL: "https://cloud.example.com", CAFile: "/tmp/cloud.pem"}}
	good := e.listArgs()
	f, err := parseServe(good, io.Discard)
	if err != nil {
		t.Fatalf("the good flags: %v", err)
	}
	if f.issuers.Len() != 2 || !f.callers.Canonical() || f.audience != listAudience || f.tlsCert != e.cert {
		t.Fatalf("the parsed flags: %+v", f)
	}
	with := func(extra ...string) []string { return append(append([]string(nil), good...), extra...) }
	without := func(name, value string) []string {
		var out []string
		for i := 0; i < len(good); i++ {
			if good[i] == name && (value == "" || good[i+1] == value) {
				i++
				continue
			}
			out = append(out, good[i])
		}
		return out
	}
	replace := func(name, value string) []string { return append(without(name, ""), name, value) }
	for _, tc := range []usageCase{
		{"--token-issuer beside the list", with("--token-issuer", "https://x.example"), "--token-issuer is a flag of the one issuer"},
		{"--token-max-lifetime", with("--token-max-lifetime", "1h"), "--token-max-lifetime is a flag of the one issuer"},
		{"--token-jwks-url", with("--token-jwks-url", "https://x.example/jwks"), "--token-jwks-url is a flag of the one issuer"},
		{"no audience", without("--token-audience", ""), "--token-audience is required"},
		{"a cloud audience", replace("--token-audience", "sts.amazonaws.com"), "is not audit-seal.<installation>"},
		{"no tls cert", without("--tls-cert", ""), "--tls-cert is required"},
		{"spiffe", with("--spiffe-trust-domain", "example.org"), "not a certificate"},
		{"a ServiceAccount caller", with("--caller", "sa:example-a/other=emitter:project-c"), "beside a canonical name"},
		{"no self", without("--self", ""), "--self is required"},
		{"a ServiceAccount self", replace("--self", "sa:example-a/audit-seal"), "audit-seal's own canonical name"},
		{"self as a caller", with("--caller", selfName+"=emitter:project-c"), "own canonical name"},
		{"two writers", append(without("--caller", emitterName+"=emitter:project-c"), "--caller", emitterName+"=writer:project-a"), "two writers"},
		{"no writer", append(without("--caller", writerName+"=writer:project-a"), "--caller", writerName+"=emitter:project-c"), "no canonical name is a writer"},
		{"a default ServiceAccount caller", with("--caller", "spiffe://example.org/k8s/dev-1/ns/example-a/sa/default=emitter:project-c"), "default ServiceAccount"},
		{"a wildcard caller", with("--caller", "spiffe://example.org/k8s/dev-1/ns/*/sa/app=emitter:project-c"), "wildcard"},
		{"a subject of no issuer", with("--issuer-subject", "other:sub="+emitterName), "names the issuer other, which no --issuer names"},
		{"an issuer for nobody", with("--issuer", "name=idle,iss=https://idle.example,alg=RS256"), "the issuer idle has no --issuer-subject"},
		{"a subject with no role", without("--caller", emitterName+"=emitter:project-c"), "has no role"},
		{"a caller of no subject", with("--caller", "spiffe://example.org/k8s/dev-3/ns/x/sa/y=emitter:project-c"), "no --issuer-subject maps a subject to it"},
		{"an entry without alg", with("--issuer", "name=more,iss=https://more.example"), "alg= is required"},
		{"an HMAC algorithm", with("--issuer", "name=more,iss=https://more.example,alg=HS256"), "RS256, ES256 or ES384"},
		{"a cap above an hour", with("--issuer", "name=long,iss=https://long.example,alg=RS256,max-lifetime=2h"), "is above 1h0m0s"},
		{"a jwks-url twice", with("--issuer", "name=dup,iss=https://dup.example,alg=ES256,jwks-url="+e.cloud.JWKSURL()), "jwks-url " + e.cloud.JWKSURL() + " is given twice"},
		{"two clusters of one issuer", with("--issuer-subject", "cluster:system:serviceaccount:example-b:app=spiffe://example.org/k8s/dev-2/ns/example-b/sa/app"),
			"the issuer cluster vouches for the cluster dev-1 of example.org; the subject system:serviceaccount:example-b:app maps to the cluster dev-2"},
		{"the seal host's account in another cluster", with("--issuer-subject",
			"cloud:system:serviceaccount:example-a:audit-seal=spiffe://example.org/k8s/dev-2/ns/example-a/sa/audit-seal"), "the seal host's own (--self"},
		{"a default ServiceAccount subject", with("--issuer-subject", "cluster:system:serviceaccount:example-a:default="+writerName), "default ServiceAccount"},
		{"a subject of another account", with("--issuer-subject", "cluster:system:serviceaccount:example-a:audit-seal="+writerName), "maps only to its own namespace"},
		{"a subject twice", with("--issuer-subject", "cluster:"+writerSub+"="+writerName), "given twice"},
		{"an issuer twice", with("--issuer", "name=again,iss="+e.cloud.URL+",alg=ES256"), "given twice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			code := run(context.Background(), append([]string{"serve"}, tc.args...), io.Discard, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, %q; want 2 and %q", code, stderr.String(), tc.want)
			}
		})
	}

	// The one issuer refuses canonical callers and subjects.
	one := (&netEnv{cert: "/tmp/tls.crt", key: "/tmp/tls.key", keyDir: "/tmp/keys", storeSock: "/tmp/store.sock", listen: "127.0.0.1:8443",
		health: "127.0.0.1:8081", iss: &sockettest.Issuer{URL: "https://issuer.example.com", CAFile: "/tmp/issuer.pem"}}).args(writerSA + "=writer:project-a")
	if _, err := parseServe(append(append([]string(nil), one...), "--caller", emitterName+"=emitter:project-c"), io.Discard); err == nil ||
		!strings.Contains(err.Error(), "beside a ServiceAccount") {
		t.Errorf("a canonical caller with --token-issuer: %v", err)
	}
	// Canonical callers alone, with no ServiceAccount beside them, reach the refusal of the one issuer's own check.
	canonicalOnly := (&netEnv{cert: "/tmp/tls.crt", key: "/tmp/tls.key", keyDir: "/tmp/keys", storeSock: "/tmp/store.sock", listen: "127.0.0.1:8443",
		health: "127.0.0.1:8081", iss: &sockettest.Issuer{URL: "https://issuer.example.com", CAFile: "/tmp/issuer.pem"}}).args(writerName + "=writer:project-a")
	if _, err := parseServe(canonicalOnly, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "a canonical name is a caller of a list of issuers (--issuer): with --token-issuer the callers are sa:") {
		t.Errorf("canonical callers alone with --token-issuer: %v", err)
	}

	// The socket refuses the list.
	sock := []string{"--socket", "/tmp/x.sock", "--installation", "example-a", "--scope", testScope, "--pseudonym-label", "project-c=example-pseudonym-v1", "--key-driver", "software", "--key-dir", "/tmp/keys", "--no-recovery-key",
		"--store-driver", "socket", "--store-socket", "/tmp/store.sock", "--config-dir", "/tmp/config", "--caller", "10001=writer:project-a"}
	onSocket := func(extra ...string) []string { return append(append([]string(nil), sock...), extra...) }
	for _, tc := range []usageCase{
		{"--issuer on the socket", onSocket("--issuer", "name=x,iss=https://x.example,alg=RS256"), "--issuer goes with --listen"},
		{"--issuer-subject on the socket", onSocket("--issuer-subject", "x:sub="+writerName), "--issuer-subject goes with --listen"},
		{"a canonical caller", append(sock[:len(sock)-2:len(sock)-2], "--caller", writerName+"=writer:project-a"), "by uid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			code := run(context.Background(), append([]string{"serve"}, tc.args...), io.Discard, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, %q; want 2 and %q", code, stderr.String(), tc.want)
			}
		})
	}
}
