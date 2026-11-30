package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	"github.com/truvity/atoom/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"github.com/truvity/atoom/socket"
	"github.com/truvity/atoom/socket/satoken"
	"github.com/truvity/atoom/socket/sockettest"
)

// The seal host of the tests' project on the network (record 0031): its Service's name, the audience of its tokens, and the writer's
// ServiceAccount, the one caller it admits.
const (
	testSealHost = "audit-seal.example.svc"
	testAudience = "audit-seal.example"
	testWriterSA = "sa:example/audit-writer"
)

// netSeal is a seal host on atoom's network listener, as audit-seal serves it on Kubernetes: TLS with a certificate of a TEST ONLY CA,
// projected tokens of a fake issuer verified against its key set, and the writer's ServiceAccount the only caller admitted. It records
// the callers it admitted.
type netSeal struct {
	ca   *sockettest.CA
	iss  *sockettest.Issuer
	addr string

	mu      sync.Mutex
	callers []string
}

// serveSealOnTheNetwork serves the fake seal host on the network listener and the blob driver on its socket until the test ends.
func (d *docs) serveSealOnTheNetwork(t *testing.T) *netSeal {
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
	n := &netSeal{ca: sockettest.NewCA(t, "audit writer test CA"), iss: sockettest.NewIssuer(t)}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	n.addr = ln.Addr().String()
	_ = ln.Close()
	v, err := satoken.New(ctx, satoken.Options{Issuer: n.iss.URL, Audience: testAudience, JWKSCAFile: n.iss.CAFile})
	if err != nil {
		t.Fatal(err)
	}
	cert, key := n.ca.ServerFiles(t, testSealHost)
	cfg := socket.TLSConfig{Listen: n.addr, CertFile: cert, KeyFile: key, Authenticator: socket.TokenAuthenticator(v),
		Allow: socket.AllowCaller(func(c socket.Caller, _ string) string {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.callers = append(n.callers, c.Workload.String())
			if c.Workload.String() != testWriterSA {
				return socket.ReasonCaller
			}
			return ""
		})}
	sp, sh := sealv1alpha1connect.NewSealServiceHandler(fakeSeal{spki: spki})
	bp, bh := blobv1alpha1connect.NewBlobServiceHandler(emptyBlob{})
	go func() { _ = socket.ServeTLS(ctx, cfg, sp, sh) }()
	go func() { _ = socket.Serve(ctx, socket.Config{Socket: filepath.Join(d.dir, "b.sock")}, bp, bh) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, serr := os.Stat(filepath.Join(d.dir, "b.sock"))
		c, derr := (&net.Dialer{Timeout: 200 * time.Millisecond}).DialContext(ctx, "tcp", n.addr)
		if derr == nil {
			_ = c.Close()
		}
		if serr == nil && derr == nil && cfg.Ready() {
			return n
		}
		if time.Now().After(deadline) {
			t.Fatal("the seal host on the network or the blob driver is not served")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// token writes a projected token of the account for the audience, as the kubelet does, and returns its file.
func (n *netSeal) token(t *testing.T, aud, namespace, name string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "token")
	sockettest.WriteFile(t, f, []byte(n.iss.Mint(t, sockettest.Token{Claims: n.iss.Claims(aud, namespace, name, time.Now())})))
	return f
}

// flags are the writer's flags with the seal host on the network in place of its socket.
func (n *netSeal) flags(t *testing.T, d *docs, tokenFile, serverName string) []string {
	t.Helper()
	return append(without(d.flags(t), "--seal-socket"), "--seal-url", "https://"+n.addr, "--seal-ca", n.ca.File(),
		"--seal-token-file", tokenFile, "--seal-tls-server-name", serverName)
}

func (n *netSeal) seen() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.callers...)
}

// The writer reaches its project's seal host on the network (record 0031): over TLS, the server's certificate checked against the CA
// file and the Service's name, with its projected token, read from its file. check asks the seal host for the log key, and the seal
// host admitted the writer's ServiceAccount. A token of another project's audience or of another ServiceAccount is refused, and the
// writer refuses a server whose certificate is of another CA or for another name: the writer does not start.
//
// verifies: REQ-AUDIT-264
func TestTheWriterReachesItsSealHostOverTLS(t *testing.T) {
	d := newDocs(t)
	d.put(t, "AuditLog", auditLogItem(), 1)
	d.put(t, "AuditCatalogue", catalogueItem(), 1)
	n := d.serveSealOnTheNetwork(t)
	good := n.token(t, testAudience, "example", "audit-writer")
	if code, out := d.check(t, n.flags(t, d, good, testSealHost)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out)
	}
	if got := n.seen(); len(got) == 0 || got[0] != testWriterSA {
		t.Fatalf("the seal host saw %v, want %s", got, testWriterSA)
	}
	for name, args := range map[string][]string{
		"another project's audience": n.flags(t, d, n.token(t, "audit-seal.other", "example", "audit-writer"), testSealHost),
		"another ServiceAccount":     n.flags(t, d, n.token(t, testAudience, "example", "someone"), testSealHost),
		"another server name":        n.flags(t, d, good, "audit-seal.other.svc"),
		"another CA":                 append(without(n.flags(t, d, good, testSealHost), "--seal-ca"), "--seal-ca", sockettest.NewCA(t, "another CA").File()),
	} {
		t.Run(name, func(t *testing.T) {
			if code, out := d.check(t, args); code != exitRefused {
				t.Fatalf("exit %d, want %d: %s", code, exitRefused, out)
			}
		})
	}
}

// The seal switch is exactly one: the socket, or the seal host on the network with its CA file and token file, at an https URL of a host
// and a port; the network's flags go with --seal-url only.
//
// verifies: REQ-AUDIT-264
func TestTheSealSwitchIsExactlyOne(t *testing.T) {
	b := base(t)
	onNet := append(without(b, "--seal-socket"), "--seal-url", "https://audit-seal.example.svc:8443", "--seal-ca", "ca.pem", "--seal-token-file", "token")
	f, err := parse("serve", onNet, &bytes.Buffer{})
	if err != nil || f.sealAddress != "audit-seal.example.svc:8443" {
		t.Fatalf("the network switch: %+v, %v", f, err)
	}
	if _, err := parse("serve", append(onNet, "--seal-tls-server-name", "audit-seal.example.svc"), &bytes.Buffer{}); err != nil {
		t.Fatalf("a server name: %v", err)
	}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no seal":                   {without(b, "--seal-socket"), "one of --seal-socket and --seal-url"},
		"both":                      {append(onNet, "--seal-socket", "s.sock"), "exclusive"},
		"no CA":                     {without(onNet, "--seal-ca"), "needs --seal-ca"},
		"no token":                  {without(onNet, "--seal-token-file"), "needs --seal-token-file"},
		"http":                      {append(without(onNet, "--seal-url"), "--seal-url", "http://audit-seal.example.svc:8443"), "https://HOST:PORT"},
		"no port":                   {append(without(onNet, "--seal-url"), "--seal-url", "https://audit-seal.example.svc"), "https://HOST:PORT"},
		"a path":                    {append(without(onNet, "--seal-url"), "--seal-url", "https://audit-seal.example.svc:8443/x"), "https://HOST:PORT"},
		"a user":                    {append(without(onNet, "--seal-url"), "--seal-url", "https://u@audit-seal.example.svc:8443"), "https://HOST:PORT"},
		"a CA with the socket":      {append(b, "--seal-ca", "ca.pem"), "go with --seal-url"},
		"a token with the socket":   {append(b, "--seal-token-file", "token"), "go with --seal-url"},
		"a name with the socket":    {append(b, "--seal-tls-server-name", "x"), "go with --seal-url"},
		"a url that does not parse": {append(without(onNet, "--seal-url"), "--seal-url", "https://[::1"), "https://HOST:PORT"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parse("serve", tc.args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}
