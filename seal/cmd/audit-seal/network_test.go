package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/call"
	atoomsocket "atoom.id/socket"
	"atoom.id/socket/sockettest"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"

	"github.com/truvity/audit/seal"
)

// The names of the network tests: the seal host of the project example-a, its Service's name, and the ServiceAccounts of its writer, of
// another project's writer, of an emitter and of the seal host itself.
const (
	sealHost    = "audit-seal.example-a.svc"
	audienceA   = "audit-seal.example-a"
	audienceB   = "audit-seal.example-b"
	selfSA      = "sa:example-a/audit-seal"
	writerSA    = "sa:example-a/audit-writer"
	otherWriter = "sa:example-b/audit-writer"
	emitterSA   = "sa:example-c/app"
)

// netEnv is what a seal host on the network is tested with: a TEST ONLY CA and the server certificate it issued for the Service's name,
// a fake issuer of projected tokens, and the seal host's key directory and strict store.
type netEnv struct {
	ca         *sockettest.CA
	iss        *sockettest.Issuer
	cert, key  string
	keyDir     string
	storeSock  string
	tokenDir   string
	configDir  string
	store      *testStore
	listen     string
	health     string
	extraFlags []string
}

func newNetEnv(t *testing.T) *netEnv {
	t.Helper()
	dir := shortDir(t)
	e := &netEnv{ca: sockettest.NewCA(t, "audit test CA"), iss: sockettest.NewIssuer(t), keyDir: filepath.Join(dir, "keys"),
		storeSock: filepath.Join(dir, "store.sock"), tokenDir: t.TempDir(), listen: freeAddr(t), health: freeAddr(t)}
	e.cert, e.key = e.ca.ServerFiles(t, sealHost)
	if err := os.Mkdir(e.keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	e.configDir, e.store = erasedDir(t, 1), newTestStore(storev1alpha1.Durability_DURABILITY_STRICT)
	serveStore(t, e.store, e.storeSock)
	return e
}

// freeAddr is a loopback address that nothing listens on. The port is below the range that the system gives to outgoing connections and
// to a listener on port 0 (32768 and up on Linux), so that no other test takes it before audit-seal listens on it.
func freeAddr(t *testing.T) string {
	t.Helper()
	var err error
	for range 100 {
		addr := fmt.Sprintf("127.0.0.1:%d", 20000+rand.IntN(12000)) //nolint:gosec // G404: a port of a test, not a secret
		var ln net.Listener
		if ln, err = (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr); err == nil {
			_ = ln.Close()
			return addr
		}
	}
	t.Fatalf("no free port: %v", err)
	return ""
}

// args are the flags of audit-seal serve on the network listener, with the callers.
func (e *netEnv) args(callers ...string) []string {
	out := []string{"--listen", e.listen, "--tls-cert", e.cert, "--tls-key", e.key, "--token-issuer", e.iss.URL,
		"--token-audience", audienceA, "--token-jwks-ca", e.iss.CAFile, "--self", selfSA, "--health-listen", e.health,
		"--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", e.keyDir, "--store-driver", "socket", "--store-socket", e.storeSock, "--config-dir", e.configDir, "--no-recovery-key"}
	for _, c := range callers {
		out = append(out, "--caller", c)
	}
	if strings.Contains(strings.Join(callers, " "), emitterSA+"=") {
		out = append(out, "--pseudonym-label", "project-c=example-pseudonym-v1")
	}
	return append(out, e.extraFlags...)
}

// start runs audit-seal serve on the network listener and waits until its health port answers and its listener accepts.
func (e *netEnv) start(t *testing.T, callers ...string) *server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &server{cancel: cancel, done: make(chan struct{}), stderr: &syncBuffer{}}
	go func() {
		s.code = run(ctx, append([]string{"serve"}, e.args(callers...)...), io.Discard, s.stderr)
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
			if c, err := (&net.Dialer{Timeout: 200 * time.Millisecond}).DialContext(ctx, "tcp", e.listen); err == nil {
				_ = c.Close()
				return s
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("audit-seal does not serve on %s: %s", e.listen, s.stderr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// probe asks the health port for path, and returns the status (0 when nothing answers) and the body.
func (e *netEnv) probe(t *testing.T, path string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+e.health+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := (&http.Client{Timeout: time.Second}).Do(req)
	if err != nil {
		return 0, ""
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// waitReady waits until the seal host's readiness answers 200: it holds the issuer's key set.
func (e *netEnv) waitReady(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if code, _ := e.probe(t, "/readyz"); code == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the seal host never became ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// token writes a projected token of the account (sa:<namespace>/<name>) for the audience to a file, as the kubelet does, after change
// edits its claims; it returns the file.
func (e *netEnv) token(t *testing.T, aud, account string, change func(map[string]any)) string {
	t.Helper()
	ns, name, _ := strings.Cut(strings.TrimPrefix(account, seal.AccountPrefix), "/")
	claims := e.iss.Claims(aud, ns, name, time.Now())
	if change != nil {
		change(claims)
	}
	f := filepath.Join(e.tokenDir, fmt.Sprintf("token-%d", time.Now().UnixNano()))
	sockettest.WriteFile(t, f, []byte(e.iss.Mint(t, sockettest.Token{Claims: claims})))
	return f
}

// client is a caller of the seal host, as the writer dials it: TLS with the CA file and the server name, and the token of the file.
func (e *netEnv) client(t *testing.T, serverName, tokenFile string) sealv1alpha1connect.SealServiceClient {
	t.Helper()
	hc, err := atoomsocket.DialTLS(atoomsocket.DialConfig{Address: e.listen, ServerName: serverName, CAFile: e.ca.File(), TokenFile: tokenFile})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hc.CloseIdleConnections)
	return sealv1alpha1connect.NewSealServiceClient(hc, "https://seal", call.ClientOptions()...)
}

// clientWithoutToken is a caller over the same TLS that sends no token.
func (e *netEnv) clientWithoutToken(t *testing.T) sealv1alpha1connect.SealServiceClient {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AddCert(e.ca.Cert)
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: sealHost}, ForceAttemptHTTP2: true}
	t.Cleanup(tr.CloseIdleConnections)
	return sealv1alpha1connect.NewSealServiceClient(&http.Client{Transport: tr}, "https://"+e.listen, call.ClientOptions()...)
}

// everyCall is the want of checkCalls for a caller refused before the rules: every call ends with code/reason.
func everyCall(codeReason string) map[string]string {
	out := map[string]string{}
	for name := range calls(nil, nil) {
		out[name] = codeReason
	}
	return out
}

// TestServeOverTheNetwork runs audit-seal end to end on the network listener (record 0031): TLS 1.3 with a server certificate for the
// Service's name, and a projected ServiceAccount token on every call, verified against the fake issuer's key set. The writer signs and
// seals and can never Open; an emitter hashes and does nothing else; a ServiceAccount with no role, a default ServiceAccount and the
// seal host's own are refused with the reason caller; a token of another project's audience, of a cloud audience, or expired is refused
// with the reason token before the callers are read, as is a token of another issuer or key, an expired one and none; and a client
// that expects another server name refuses the server.
//
// verifies: REQ-AUDIT-151, REQ-AUDIT-263, REQ-AUDIT-264, REQ-AUDIT-266
func TestServeOverTheNetwork(t *testing.T) {
	e := newNetEnv(t)
	s := e.start(t, writerSA+"=writer:project-a", emitterSA+"=emitter:project-c")
	e.waitReady(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// The writer: Sign, PublicKey and Seal, never Open.
	w := e.client(t, sealHost, e.token(t, audienceA, writerSA, nil))
	pk, err := w.PublicKey(ctx, connect.NewRequest(&sealv1.PublicKeyRequest{Purpose: seal.PurposeLog}))
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.ParsePKIXPublicKey(pk.Msg.GetSpkiDer())
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(testCheckpoint)
	sig, err := w.Sign(ctx, connect.NewRequest(&sealv1.SignRequest{Purpose: seal.PurposeLog, Content: content}))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(content)
	if ec, ok := pub.(*ecdsa.PublicKey); !ok || !ecdsa.VerifyASN1(ec, digest[:], sig.Msg.GetSignatureDer()) {
		t.Fatal("the checkpoint signature does not verify under the log key")
	}
	addr := addrOf("example-a")
	sealed, err := w.Seal(ctx, connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: "example-a", Address: addr, Plaintext: []byte("r")}))
	if err != nil {
		t.Fatal(err)
	}
	evidence := sealed.Msg.GetEnvelope()
	checkCalls(t, "writer", w, evidence, map[string]string{"sign/log": "ok", "public_key/log": "ok", "seal/evidence": "ok"})

	// An emitter of another namespace: Mac only.
	em := e.client(t, sealHost, e.token(t, audienceA, emitterSA, nil))
	checkCalls(t, "emitter", em, evidence, map[string]string{"mac/pseudonym": "ok"})

	// Identities with no role, refused before the rules.
	for name, account := range map[string]string{
		"no role":                    "sa:example-a/someone",
		"a default ServiceAccount":   "sa:example-a/default",
		"the seal host's own":        selfSA,
		"another project's writer":   otherWriter,
		"the writer in another name": "sa:example-b/audit-writer-x",
	} {
		checkCalls(t, name, e.client(t, sealHost, e.token(t, audienceA, account, nil)), evidence, everyCall("permission_denied/caller"))
	}

	// Tokens the verifier refuses, before the callers are read: another project's audience (its writer's token too), a cloud
	// audience, another issuer, an expired token, a token signed by a key the key set does not hold, and no token at all.
	e.iss.AddKey(t, "rsa-unpublished", "RS256")
	e.iss.Unpublish("rsa-unpublished")
	unknownKey := filepath.Join(e.tokenDir, "unknown-key")
	sockettest.WriteFile(t, unknownKey, []byte(e.iss.Mint(t, sockettest.Token{Kid: "rsa-unpublished", Claims: e.iss.Claims(audienceA, "example-a", "audit-writer", time.Now())})))
	for name, file := range map[string]string{
		"the writer's token for project b": e.token(t, audienceB, writerSA, nil),
		"project b's writer":               e.token(t, audienceB, otherWriter, nil),
		"a cloud audience":                 e.token(t, "sts.amazonaws.com", writerSA, nil),
		"another issuer":                   e.token(t, audienceA, writerSA, func(c map[string]any) { c["iss"] = "https://issuer.example.com" }),
		"expired": e.token(t, audienceA, writerSA, func(c map[string]any) {
			old := time.Now().Add(-2 * time.Hour)
			c["iat"], c["nbf"], c["exp"] = old.Unix(), old.Unix(), old.Add(time.Hour).Unix()
		}),
		"an unknown key": unknownKey,
	} {
		checkCalls(t, name, e.client(t, sealHost, file), evidence, everyCall("unauthenticated/token"))
	}
	checkCalls(t, "no token", e.clientWithoutToken(t), evidence, everyCall("unauthenticated/token"))

	// A client that expects another server name refuses the certificate: nothing is sent, the token included.
	_, err = e.client(t, "audit-seal.example-b.svc", e.token(t, audienceA, writerSA, nil)).
		PublicKey(ctx, connect.NewRequest(&sealv1.PublicKeyRequest{Purpose: seal.PurposeLog}))
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("a wrong server name: %v", err)
	}

	if code, body := e.probe(t, "/readyz"); code != http.StatusOK || body != "ok\n" {
		t.Fatalf("readyz: %d %q", code, body)
	}
	if code := s.stop(); code != 0 {
		t.Fatalf("audit-seal exited %d: %s", code, s.stderr.String())
	}
}

// TestOneInstallationServesTwoProjects runs one seal host for two projects (record 0047): each writer seals and signs for its own project,
// and is refused for the other's with the reason rule; both share the tenant's data key; and a caller that has made its share of new data
// keys goes on under those that exist, makes no more, and leaves the other caller's share alone.
//
// verifies: REQ-AUDIT-289, REQ-AUDIT-290, REQ-AUDIT-292
func TestOneInstallationServesTwoProjects(t *testing.T) {
	e := newNetEnv(t)
	e.extraFlags = []string{"--caller-new-keys-per-hour", "2", "--pseudonym-label", "project-a=label-a", "--pseudonym-label", "project-b=label-b"}
	const appA, appB = "sa:example-a/app", "sa:example-b/app"
	e.start(t, writerSA+"=writer:project-a", otherWriter+"=writer:project-b", appA+"=emitter:project-a", appB+"=emitter:project-b")
	e.waitReady(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	a := e.client(t, sealHost, e.token(t, audienceA, writerSA, nil))
	b := e.client(t, sealHost, e.token(t, audienceA, otherWriter, nil))
	emA := e.client(t, sealHost, e.token(t, audienceA, appA, nil))
	emB := e.client(t, sealHost, e.token(t, audienceA, appB, nil))
	hashes := func(c sealv1alpha1connect.SealServiceClient, label string) string {
		_, err := c.Mac(ctx, connect.NewRequest(&sealv1.MacRequest{Purpose: seal.PurposePseudonym, Scope: "tenant-1", Generation: 202612,
			Label: label, Input: []byte("person")}))
		return refusedFor(err)
	}
	seals := func(c sealv1alpha1connect.SealServiceClient, project, tenant string) string {
		_, err := c.Seal(ctx, connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: tenant,
			Address: []string{testScope, tenant, "audit-entry", project + "/audit/main/r1"}, Plaintext: []byte("r")}))
		return refusedFor(err)
	}
	signs := func(c sealv1alpha1connect.SealServiceClient, project string) string {
		_, err := c.Sign(ctx, connect.NewRequest(&sealv1.SignRequest{Purpose: seal.PurposeLog,
			Content: []byte("audit.example.org/" + testScope + "/" + project + "/audit/main\n1\nroot\n")}))
		return refusedFor(err)
	}
	for _, tc := range []struct{ name, got, want string }{
		{"a signs its own", signs(a, "project-a"), "ok"},
		{"a signs b's", signs(a, "project-b"), "permission_denied/rule"},
		{"b signs its own", signs(b, "project-b"), "ok"},
		{"b signs a's", signs(b, "project-a"), "permission_denied/rule"},
		{"a seals b's", seals(a, "project-b", "tenant-1"), "permission_denied/rule"},
		{"a makes the key of tenant 1", seals(a, "project-a", "tenant-1"), "ok"},
		{"a makes the key of tenant 2", seals(a, "project-a", "tenant-2"), "ok"},
		{"a is at its share of new keys", seals(a, "project-a", "tenant-3"), "permission_denied/create"},
		{"a goes on under a key that exists", seals(a, "project-a", "tenant-1"), "ok"},
		{"b seals under the key a made", seals(b, "project-b", "tenant-2"), "ok"},
		{"b makes the key of tenant 3", seals(b, "project-b", "tenant-3"), "ok"},
		{"a seals under the key b made", seals(a, "project-a", "tenant-3"), "ok"},
		{"a hashes under its label", hashes(emA, "label-a"), "ok"},
		{"a hashes under b's label", hashes(emA, "label-b"), "permission_denied/rule"},
		{"b hashes under its label", hashes(emB, "label-b"), "ok"},
		{"b hashes under a's label", hashes(emB, "label-a"), "permission_denied/rule"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, tc.got, tc.want)
		}
	}
}

// TestNotReadyWithoutTheKeySet: while the issuer's key set cannot be fetched, the readiness probe answers 503 and a call with a good token
// is answered unavailable with the reason keys, so that the client retries; the liveness probe answers 200.
//
// verifies: REQ-AUDIT-263
func TestNotReadyWithoutTheKeySet(t *testing.T) {
	e := newNetEnv(t)
	e.iss.SetFailing(true)
	e.start(t, writerSA+"=writer:project-a")
	if code, _ := e.probe(t, "/readyz"); code != http.StatusServiceUnavailable {
		t.Fatalf("readyz without a key set: %d", code)
	}
	if code, _ := e.probe(t, "/livez"); code != http.StatusOK {
		t.Fatalf("livez: %d", code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := e.client(t, sealHost, e.token(t, audienceA, writerSA, nil)).
		PublicKey(ctx, connect.NewRequest(&sealv1.PublicKeyRequest{Purpose: seal.PurposeLog}))
	if got := refusedFor(err); got != "unavailable/keys" {
		t.Fatalf("a call without a key set: %s", got)
	}
}

// TestNetworkUsage holds record 0031's refusals at the start (C1 to C3): exactly one of the socket and the network listener; the TLS pair,
// the issuer and an audience of audit-seal.<installation>; no SPIFFE certificates; the seal host's own ServiceAccount named and given no role;
// no default ServiceAccount, no wildcard; callers by ServiceAccount on the network and by uid on the socket; at least one writer, and one for each project.
//
// verifies: REQ-AUDIT-265, REQ-AUDIT-266
func TestNetworkUsage(t *testing.T) {
	e := &netEnv{cert: "/tmp/tls.crt", key: "/tmp/tls.key", keyDir: "/tmp/keys", storeSock: "/tmp/store.sock", configDir: "/tmp/config", listen: "127.0.0.1:8443",
		health: "127.0.0.1:8081", iss: &sockettest.Issuer{URL: "https://issuer.example.com", CAFile: "/tmp/issuer.pem"}}
	good := e.args(writerSA+"=writer:project-a", emitterSA+"=emitter:project-c")
	if _, err := parseServe(good, io.Discard); err != nil {
		t.Fatalf("the good flags: %v", err)
	}
	set := func(name, value string) []string {
		out := append([]string(nil), good...)
		for i := 0; i < len(out)-1; i++ {
			if out[i] == name {
				out[i+1] = value
				return out
			}
		}
		return append(out, name, value)
	}
	drop := func(name string) []string {
		var out []string
		for i := 0; i < len(good); i++ {
			if good[i] == name {
				i++
				continue
			}
			out = append(out, good[i])
		}
		return out
	}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"both switches":          {append(append([]string(nil), good...), "--socket", "/tmp/x.sock"), "exclusive"},
		"no tls cert":            {drop("--tls-cert"), "--tls-cert is required"},
		"no tls key":             {drop("--tls-key"), "--tls-key is required"},
		"no issuer":              {drop("--token-issuer"), "--token-issuer is required"},
		"no audience":            {drop("--token-audience"), "--token-audience is required"},
		"a bare audience":        {set("--token-audience", "audit-seal"), "is not audit-seal.<installation>"},
		"a cloud audience":       {set("--token-audience", "sts.amazonaws.com"), "is not audit-seal.<installation>"},
		"a socket group":         {set("--socket-gid", "2000"), "go with --socket"},
		"no self":                {drop("--self"), "--self is required"},
		"a self that is no SA":   {set("--self", "audit-seal"), "--self"},
		"self as a caller":       {append(append([]string(nil), good...), "--caller", selfSA+"=emitter:project-c"), "own ServiceAccount"},
		"a default SA":           {append(append([]string(nil), good...), "--caller", "sa:example-c/default=emitter:project-c"), "default ServiceAccount"},
		"a default SA as writer": {append(drop("--caller"), "--caller", "sa:example-a/default=writer:project-a"), "default ServiceAccount"},
		"a wildcard":             {append(append([]string(nil), good...), "--caller", "sa:example-c/*=emitter:project-c"), "wildcard"},
		"a namespace wildcard":   {append(append([]string(nil), good...), "--caller", "sa:*/app=emitter:project-c"), "wildcard"},
		"a second writer":        {append(append([]string(nil), good...), "--caller", otherWriter+"=writer:project-a"), "two writers"},
		"another audience":       {set("--token-audience", audienceB), "names another installation"},
		"no writer":              {append(drop("--caller"), "--caller", emitterSA+"=emitter:project-c"), "no ServiceAccount is a writer"},
		"a uid on the network":   {append(drop("--caller"), "--caller", "10001=writer:project-a"), "by ServiceAccount"},
		"a uid beside an SA":     {append(append([]string(nil), good...), "--caller", "10001=emitter:project-c"), "beside a ServiceAccount"},
	} {
		t.Run(name, func(t *testing.T) {
			var stderr bytes.Buffer
			code := run(context.Background(), append([]string{"serve"}, tc.args...), io.Discard, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, %q; want 2 and %q", code, stderr.String(), tc.want)
			}
		})
	}

	// SPIFFE certificates in place of the token: refused, where atoom's flags offer them.
	if _, err := parseServe(set("--spiffe-trust-domain", "example.com"), io.Discard); err == nil ||
		!strings.Contains(err.Error(), "not a certificate") && !strings.Contains(err.Error(), "not defined") {
		t.Fatalf("spiffe: %v", err)
	}

	// The socket refuses the network's flags and callers.
	sock := []string{"--socket", "/tmp/x.sock", "--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", "/tmp/keys", "--no-recovery-key",
		"--store-driver", "socket", "--store-socket", "/tmp/store.sock", "--config-dir", "/tmp/config"}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"neither switch":          {sock[2:], "one of --socket and --listen"},
		"an SA on the socket":     {append(append([]string(nil), sock...), "--caller", writerSA+"=writer:project-a"), "by uid"},
		"a token on the socket":   {append(append([]string(nil), sock...), "--caller", "10001=writer:project-a", "--token-audience", audienceA), "--token-audience goes with --listen"},
		"self on the socket":      {append(append([]string(nil), sock...), "--caller", "10001=writer:project-a", "--self", selfSA), "--self goes with --listen"},
		"a health port on socket": {append(append([]string(nil), sock...), "--caller", "10001=writer:project-a", "--health-listen", ":8081"), "--health-listen goes with --listen"},
	} {
		t.Run(name, func(t *testing.T) {
			var stderr bytes.Buffer
			code := run(context.Background(), append([]string{"serve"}, tc.args...), io.Discard, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, %q; want 2 and %q", code, stderr.String(), tc.want)
			}
		})
	}
}
