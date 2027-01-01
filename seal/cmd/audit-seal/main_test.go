package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	atoomseal "atoom.id/blocks/seal"
	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/call"
	"atoom.id/common/harden"
	"atoom.id/common/refusal"
	"atoom.id/key/awskms"
	"atoom.id/key/gen/atoom/key/v1alpha1/keyv1alpha1connect"
	"atoom.id/key/software"
	atoomsocket "atoom.id/socket"
	storedyn "atoom.id/store/dynamodb"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"

	"github.com/truvity/audit/seal"
)

// testSelfUID is the uid audit-seal believes it runs as in the tests: not the test's own, so that the end-to-end test may give the
// writer's role to the uid it calls from.
const testSelfUID uint32 = 4000000000

// TestMain replaces the AWS clients, so that no test reaches AWS: a test that needs one installs its own stand-in. It replaces the uid
// of the process (selfUID) and the protection of its memory (hardenProcess), and the lines of the servers go nowhere.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	selfUID = func() uint32 { return testSelfUID }
	newKMS = func(context.Context) (awskms.API, error) { return nil, errors.New("no AWS in the tests") }
	newDynamoDB = func(context.Context) (storedyn.API, error) { return nil, errors.New("no AWS in the tests") }
	hardenProcess = func() (harden.Report, error) { return harden.Report{MemoryPath: harden.MemoryNoSwap}, nil }
	onSwapLoss = func(func(error)) {}
	os.Exit(m.Run())
}

// shortDir is a directory whose socket paths fit the 108 bytes of a UNIX socket address.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "audit-seal")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

// waitSocket waits until a server answers on path, and fails the test when exited says the server ended first.
func waitSocket(t *testing.T, path string, exited <-chan error) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-exited:
			t.Fatalf("the server on %s ended before it served: %v", path, err)
		default:
		}
		if c, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no server on %s", path)
}

// syncBuffer is a bytes.Buffer that the server's goroutine and the test share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// server is an audit-seal serve run in the test's process.
type server struct {
	cancel func()
	done   chan struct{}
	code   int
	stderr *syncBuffer
}

// startSeal runs audit-seal serve with args and waits until it serves on socket.
func startSeal(t *testing.T, socket string, args ...string) *server {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &server{cancel: cancel, done: make(chan struct{}), stderr: &syncBuffer{}}
	exited := make(chan error, 1)
	go func() {
		s.code = run(ctx, append([]string{"serve", "--socket", socket}, args...), io.Discard, s.stderr)
		close(s.done)
		exited <- fmt.Errorf("exit %d: %s", s.code, s.stderr.String())
	}()
	t.Cleanup(func() { s.stop() })
	waitSocket(t, socket, exited)
	return s
}

// stop ends the server and returns its exit status.
func (s *server) stop() int {
	s.cancel()
	<-s.done
	return s.code
}

func sealClient(socket string) sealv1alpha1connect.SealServiceClient {
	return sealv1alpha1connect.NewSealServiceClient(atoomsocket.Client(socket), "http://seal", call.ClientOptions()...)
}

// refusedFor says how a call was refused: the code and the reason, or "ok".
func refusedFor(err error) string {
	if err == nil {
		return "ok"
	}
	r, _ := refusal.Reason(err)
	return connect.CodeOf(err).String() + "/" + r
}

func ownUID() string { return strconv.Itoa(os.Getuid()) }

// skipForbiddenUID skips a test that gives a role to its own uid when that uid may not have one (root, the overflow uid).
func skipForbiddenUID(t *testing.T) {
	t.Helper()
	if u := os.Getuid(); u == int(seal.RootUID) || u == int(seal.OverflowUID) {
		t.Skipf("the test runs as uid %d, which no role may be given", u)
	}
}

// What the tests seal and sign (record 0047): the scope of the installation, a checkpoint of a log of project-a, and the address of a record
// of project-a under the key of a tenant ("" is the scope's own).
const (
	testScope      = "example"
	testCheckpoint = "audit.example.org/example/project-a/audit/main\n1\nroot\n"
)

func addrOf(tenant string) []string {
	if tenant == "" {
		tenant = "-"
	}
	return []string{testScope, tenant, "audit-entry", "project-a/audit/main/record-1"}
}

// calls are one of each call of the block, under each of audit's purposes, as a caller sends them. evidence names the envelope that
// Open is asked to open.
func calls(c sealv1alpha1connect.SealServiceClient, evidence []byte) map[string]func(context.Context) error {
	addr := []string{testScope, "example-a", "audit-entry", "project-a/audit/main/record-1"}
	return map[string]func(context.Context) error{
		"sign/log": func(ctx context.Context) error {
			_, err := c.Sign(ctx, connect.NewRequest(&sealv1.SignRequest{Purpose: seal.PurposeLog, Content: []byte(testCheckpoint)}))
			return err
		},
		"public_key/log": func(ctx context.Context) error {
			_, err := c.PublicKey(ctx, connect.NewRequest(&sealv1.PublicKeyRequest{Purpose: seal.PurposeLog}))
			return err
		},
		"seal/evidence": func(ctx context.Context) error {
			_, err := c.Seal(ctx, connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: "example-a", Address: addr, Plaintext: []byte("r")}))
			return err
		},
		"open/evidence": func(ctx context.Context) error {
			_, err := c.Open(ctx, connect.NewRequest(&sealv1.OpenRequest{Items: []*sealv1.OpenItem{{Purpose: seal.PurposeEvidence, Scope: "example-a", Address: addr, Envelope: evidence}}}))
			return err
		},
		"mac/pseudonym": func(ctx context.Context) error {
			_, err := c.Mac(ctx, connect.NewRequest(&sealv1.MacRequest{Purpose: seal.PurposePseudonym, Scope: "example-a", Label: "example-pseudonym-v1", Input: []byte("s"), Generation: 202611}))
			return err
		},
		"rotate/evidence": func(ctx context.Context) error {
			_, err := c.Rotate(ctx, connect.NewRequest(&sealv1.RotateRequest{Purpose: seal.PurposeEvidence, Scope: "example-a"}))
			return err
		},
		"erase/evidence": func(ctx context.Context) error {
			_, err := c.Erase(ctx, connect.NewRequest(&sealv1.EraseRequest{Scope: "example-a", Purposes: []string{seal.PurposeEvidence}}))
			return err
		},
		"erase/no purpose": func(ctx context.Context) error { // the block takes it as every purpose
			_, err := c.Erase(ctx, connect.NewRequest(&sealv1.EraseRequest{Scope: "example-a"}))
			return err
		},
		"erase/no tenant": func(ctx context.Context) error { // the block takes it as the installation's own keys
			_, err := c.Erase(ctx, connect.NewRequest(&sealv1.EraseRequest{Purposes: []string{seal.PurposePseudonym}}))
			return err
		},
		"erase/pseudonym": func(ctx context.Context) error {
			_, err := c.Erase(ctx, connect.NewRequest(&sealv1.EraseRequest{Scope: "example-a", Purposes: []string{seal.PurposePseudonym}}))
			return err
		},
		"mark_compromised/evidence": func(ctx context.Context) error {
			_, err := c.MarkCompromised(ctx, connect.NewRequest(&sealv1.MarkCompromisedRequest{Purpose: seal.PurposeEvidence, Scope: "example-a", Generation: 1}))
			return err
		},
		"rewrap": func(ctx context.Context) error {
			_, err := c.Rewrap(ctx, connect.NewRequest(&sealv1.RewrapRequest{}))
			return err
		},
	}
}

// checkCalls makes every call of calls and compares how each ended with want ("ok" or code/reason); a call not in want must be refused
// by the rules.
func checkCalls(t *testing.T, role string, c sealv1alpha1connect.SealServiceClient, evidence []byte, want map[string]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for name, fn := range calls(c, evidence) {
		w, ok := want[name]
		if !ok {
			w = "permission_denied/rule"
		}
		if got := refusedFor(fn(ctx)); got != w {
			t.Errorf("%s %s: %s, want %s", role, name, got, w)
		}
	}
}

// TestServeOverASocket runs audit-seal end to end over real UNIX sockets: key/software in its process, and a strict store beside it.
// The writer signs and seals and opens nothing; an emitter hashes and does nothing else; a uid with no role is refused at the socket;
// and what the writer sealed opens under the same keys and wraps, so the wraps were kept in the store.
func TestServeOverASocket(t *testing.T) {
	skipForbiddenUID(t)
	dir := shortDir(t)
	keyDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := newTestStore(storev1alpha1.Durability_DURABILITY_STRICT)
	storeSock := filepath.Join(dir, "store.sock")
	serveStore(t, store, storeSock)
	base := []string{"--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", keyDir,
		"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1), "--no-recovery-key"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	// The writer.
	sock := filepath.Join(dir, "seal.sock")
	w := startSeal(t, sock, append(base, "--caller", ownUID()+"=writer:project-a")...)
	c := sealClient(sock)
	pk, err := c.PublicKey(ctx, connect.NewRequest(&sealv1.PublicKeyRequest{Purpose: seal.PurposeLog}))
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.ParsePKIXPublicKey(pk.Msg.GetSpkiDer())
	if err != nil {
		t.Fatal(err)
	}
	content := []byte(testCheckpoint)
	sig, err := c.Sign(ctx, connect.NewRequest(&sealv1.SignRequest{Purpose: seal.PurposeLog, Content: content}))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(content)
	if ec, ok := pub.(*ecdsa.PublicKey); !ok || !ecdsa.VerifyASN1(ec, digest[:], sig.Msg.GetSignatureDer()) || sig.Msg.GetAlgorithm() != "ES256" {
		t.Fatal("the checkpoint signature does not verify under the log key as ES256")
	}
	sealed := map[string][]byte{}
	for _, scope := range []string{"example-a", ""} {
		res, err := c.Seal(ctx, connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: scope, Address: addrOf(scope), Plaintext: []byte("record of " + scope)}))
		if err != nil {
			t.Fatalf("seal in %q: %v", scope, err)
		}
		sealed[scope] = res.Msg.GetEnvelope()
	}
	if n := store.count(atoomseal.DefaultKeyPrefix + "wrap2/"); n != 2 {
		t.Fatalf("%d proven wraps in the store, want 2 (one per scope)", n)
	}
	if n := store.count(atoomseal.DefaultKeyPrefix + "wrap/"); n != 0 {
		t.Fatalf("%d wraps of the first form in the store, want none", n)
	}
	if res, err := c.Capabilities(ctx, connect.NewRequest(&sealv1.CapabilitiesRequest{})); err != nil || !res.Msg.GetProvenWraps() {
		t.Fatalf("the seal host does not say that its wraps are proven: %v, %v", res, err)
	}
	checkCalls(t, "writer", c, sealed["example-a"], map[string]string{"sign/log": "ok", "public_key/log": "ok", "seal/evidence": "ok"})
	if code := w.stop(); code != 0 {
		t.Fatalf("the writer's audit-seal exited %d: %s", code, w.stderr.String())
	}

	// An emitter, over the same keys and store.
	e := startSeal(t, sock, append(base, "--caller", ownUID()+"=emitter:project-a", "--pseudonym-label", "project-a=example-pseudonym-v1")...)
	mac := func(gen uint32) []byte {
		t.Helper()
		res, err := c.Mac(ctx, connect.NewRequest(&sealv1.MacRequest{Purpose: seal.PurposePseudonym, Scope: "example-a", Label: "example-pseudonym-v1", Input: []byte("subject"), Generation: gen}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetMac()
	}
	if a, b, other := mac(202611), mac(202611), mac(202612); len(a) != 48 || !bytes.Equal(a, b) || bytes.Equal(a, other) {
		t.Fatal("a pseudonym is not 48 octets, not the same within its epoch, or the same across two")
	}
	checkCalls(t, "emitter", c, sealed["example-a"], map[string]string{"mac/pseudonym": "ok"})
	if code := e.stop(); code != 0 {
		t.Fatalf("the emitter's audit-seal exited %d: %s", code, e.stderr.String())
	}

	// A uid with no role: refused at the socket, before the rules.
	other := strconv.Itoa(os.Getuid() + 1)
	o := startSeal(t, sock, append(base, "--caller", other+"=writer:project-a")...)
	checkCalls(t, "no role", c, sealed["example-a"], map[string]string{
		"sign/log": "permission_denied/caller", "public_key/log": "permission_denied/caller", "seal/evidence": "permission_denied/caller",
		"open/evidence": "permission_denied/caller", "mac/pseudonym": "permission_denied/caller", "rotate/evidence": "permission_denied/caller",
		"erase/evidence": "permission_denied/caller", "erase/pseudonym": "permission_denied/caller",
		"erase/no purpose": "permission_denied/caller", "erase/no tenant": "permission_denied/caller",
		"mark_compromised/evidence": "permission_denied/caller", "rewrap": "permission_denied/caller",
	})
	o.stop()

	// What the writer sealed opens under the same key driver and store, for a host whose rules allow it: the wraps were kept.
	opened := openWith(t, keyDir, storeSock, addrOf, sealed)
	for scope, pt := range opened {
		if string(pt) != "record of "+scope {
			t.Fatalf("the envelope of %q opened to another value", scope)
		}
	}
}

// openWith hosts atoom's block over the same key directory and store with rules that allow everything, as the planned indexer's host
// would for its Open, and opens each envelope.
func openWith(t *testing.T, keyDir, storeSock string, addr func(scope string) []string, sealed map[string][]byte) map[string][]byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ks, err := software.New(software.Options{StateDir: keyDir, Purposes: seal.KeyPurposes()})
	if err != nil {
		t.Fatal(err)
	}
	khc, kstop := atoomsocket.InProcess(ks.Handler())
	defer kstop()
	b, err := atoomseal.New(ctx, atoomseal.Options{
		Keys:     keyv1alpha1connect.NewKeyStoreServiceClient(khc, "http://key", call.ClientOptions()...),
		Items:    storev1alpha1connect.NewItemServiceClient(atoomsocket.Client(storeSock), "http://store", call.ClientOptions()...),
		Purposes: seal.Purposes(), Rules: atoomseal.AllowAll(), Installation: "example-a",
		Wraps: atoomseal.WrapsProven,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	hc, stop := atoomsocket.InProcess(b.Handler())
	defer stop()
	c := sealv1alpha1connect.NewSealServiceClient(hc, "http://seal", call.ClientOptions()...)
	out := map[string][]byte{}
	for scope, env := range sealed {
		res, err := c.Open(ctx, connect.NewRequest(&sealv1.OpenRequest{Items: []*sealv1.OpenItem{{Purpose: seal.PurposeEvidence, Scope: scope, Address: addr(scope), Envelope: env}}}))
		if err != nil {
			t.Fatalf("open in %q: %v", scope, err)
		}
		out[scope] = res.Msg.GetPlaintexts()[0]
	}
	return out
}

// TestTheMemoryIsProtectedBeforeAKeyIsOpened: serve does not start on a host where the process cannot be protected, and it has made no key
// by then; the commands that open no key do not ask for the protection; and swap that appears while the process runs ends the serving.
// It replaces the package's hooks, so it does not run in parallel.
func TestTheMemoryIsProtectedBeforeAKeyIsOpened(t *testing.T) {
	skipForbiddenUID(t)
	oldProcess, oldHook := hardenProcess, onSwapLoss
	defer func() { hardenProcess, onSwapLoss = oldProcess, oldHook }()
	dir := shortDir(t)
	keyDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	storeSock, sock := filepath.Join(dir, "store.sock"), filepath.Join(dir, "seal.sock")
	serveStore(t, newTestStore(storev1alpha1.Durability_DURABILITY_STRICT), storeSock)
	args := []string{"--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", keyDir,
		"--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1), "--caller", ownUID() + "=writer:project-a",
		"--no-recovery-key"}

	hardenProcess = func() (harden.Report, error) {
		return harden.Report{}, &harden.StepError{Step: harden.StepMemoryLock, Err: errors.New("this host has swap")}
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), append([]string{"serve", "--socket", sock}, args...), io.Discard, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), harden.StepMemoryLock) {
		t.Fatalf("exit %d, want 1 with the step that failed: %s", code, stderr.String())
	}
	if made, err := os.ReadDir(keyDir); err != nil || len(made) != 0 {
		t.Fatalf("a key was made before the refusal: %v, %v", made, err)
	}
	for _, cmd := range []string{"key-purposes", "version"} {
		if code := run(context.Background(), []string{cmd}, io.Discard, io.Discard); code != 0 {
			t.Errorf("%s asks for the protection of the memory: exit %d", cmd, code)
		}
	}

	hook := make(chan func(error), 1)
	onSwapLoss = func(h func(error)) { hook <- h }
	hardenProcess = func() (harden.Report, error) { return harden.Report{MemoryPath: harden.MemoryNoSwap}, nil }
	s := startSeal(t, sock, args...)
	(<-hook)(errors.New("swap appeared"))
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		t.Fatal("audit-seal still serves after swap appeared")
	}
}

// TestRulesRefuseAPeerWithNoRole holds the rules' own check of the peer, behind a socket whose guard admits every uid: the kernel's
// peer of the call has no role in the rules, so every call is refused with the reason rule, not caller.
func TestRulesRefuseAPeerWithNoRole(t *testing.T) {
	dir := shortDir(t)
	keyDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	storeSock := filepath.Join(dir, "store.sock")
	serveStore(t, newTestStore(storev1alpha1.Durability_DURABILITY_STRICT), storeSock)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ks, err := software.New(software.Options{StateDir: keyDir, Purposes: seal.KeyPurposes()})
	if err != nil {
		t.Fatal(err)
	}
	khc, kstop := atoomsocket.InProcess(ks.Handler())
	defer kstop()
	callers := seal.Callers{}
	if err := callers.Add(strconv.Itoa(os.Getuid()+1) + "=writer:project-a"); err != nil {
		t.Fatal(err)
	}
	b, err := atoomseal.New(ctx, atoomseal.Options{
		Keys:     keyv1alpha1connect.NewKeyStoreServiceClient(khc, "http://key", call.ClientOptions()...),
		Items:    storev1alpha1connect.NewItemServiceClient(atoomsocket.Client(storeSock), "http://store", call.ClientOptions()...),
		Purposes: seal.Purposes(), Rules: callers.Rules(seal.Installation{Scope: testScope}, nil, nil), Installation: "example-a",
		Wraps: atoomseal.WrapsProven,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	sock := filepath.Join(dir, "seal.sock")
	sctx, stop := context.WithCancel(ctx)
	done, exited := make(chan error, 1), make(chan error, 1)
	path, h := b.Handler()
	go func() {
		err := atoomsocket.Serve(sctx, atoomsocket.Config{Socket: sock, Allow: atoomsocket.AllowAnyUID()}, path, h)
		done <- err
		exited <- err
	}()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Errorf("the seal socket: %v", err)
		}
	}()
	waitSocket(t, sock, exited)
	checkCalls(t, "no role in the rules", sealClient(sock), []byte{1}, nil)
}

// TestALossyStoreIsRefused: a store that declares lossy durability, none, or no Capabilities at all is refused at the start, and the
// socket is never served.
func TestALossyStoreIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		store *testStore
		want  string
	}{
		"lossy":           {newTestStore(storev1alpha1.Durability_DURABILITY_LOSSY), "is lossy"},
		"no durability":   {newTestStore(storev1alpha1.Durability_DURABILITY_UNSPECIFIED), "declares no durability"},
		"no capabilities": {&testStore{capabilities: false, items: map[string]*storev1alpha1.DriverItem{}}, "the store's capabilities"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := shortDir(t)
			keyDir := filepath.Join(dir, "keys")
			if err := os.Mkdir(keyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			storeSock := filepath.Join(dir, "store.sock")
			serveStore(t, tc.store, storeSock)
			sock := filepath.Join(dir, "seal.sock")
			var stderr bytes.Buffer
			code := run(context.Background(), []string{"serve", "--socket", sock, "--installation", "example-a", "--scope", testScope, "--caller", "10001=writer:project-a",
				"--key-driver", "software", "--key-dir", keyDir, "--store-driver", "socket", "--store-socket", storeSock, "--config-dir", erasedDir(t, 1),
				"--no-recovery-key"}, io.Discard, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, %q; want 1 and %q", code, stderr.String(), tc.want)
			}
			if _, err := os.Lstat(sock); err == nil {
				t.Fatal("the socket was made")
			}
			if n := tc.store.count(""); n != 0 {
				t.Fatalf("%d items written to the refused store", n)
			}
		})
	}
}

// stubDynamoDB is a DynamoDB client that the tests never let reach AWS: every call fails.
type stubDynamoDB struct{ storedyn.API }

// TestDynamoDBIsLinked: --store-driver dynamodb links store/dynamodb in the process, which declares strict durability, so the host
// starts. The client is a stand-in, and starting calls nothing of DynamoDB.
func TestDynamoDBIsLinked(t *testing.T) {
	skipForbiddenUID(t)
	old := newDynamoDB
	newDynamoDB = func(context.Context) (storedyn.API, error) { return stubDynamoDB{}, nil }
	t.Cleanup(func() { newDynamoDB = old })
	dir := shortDir(t)
	keyDir := filepath.Join(dir, "keys")
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "seal.sock")
	s := startSeal(t, sock, "--installation", "example-a", "--scope", testScope, "--caller", ownUID()+"=writer:project-a", "--key-driver", "software", "--key-dir", keyDir,
		"--store-driver", "dynamodb", "--dynamodb-table", "example-wraps", "--config-dir", erasedDir(t, 1), "--no-recovery-key")
	res, err := sealClient(sock).Capabilities(context.Background(), connect.NewRequest(&sealv1.CapabilitiesRequest{}))
	if err != nil || len(res.Msg.GetPurposes()) != 3 {
		t.Fatalf("capabilities: %v", err)
	}
	if code := s.stop(); code != 0 {
		t.Fatalf("exit %d: %s", code, s.stderr.String())
	}
}

// TestAWSKMSIsLinked: --key-driver awskms asks for the KMS client at the start, and a failure to make it fails the start.
func TestAWSKMSIsLinked(t *testing.T) {
	dir := shortDir(t)
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"serve", "--socket", filepath.Join(dir, "seal.sock"), "--installation", "example-a", "--scope", testScope,
		"--caller", "10001=writer:project-a", "--key-driver", "awskms", "--kms-alias-prefix", "example/audit", "--kms-key", "log=alias/example-log",
		"--store-driver", "socket", "--store-socket", filepath.Join(dir, "store.sock"), "--config-dir", erasedDir(t, 1), "--no-recovery-key"},
		io.Discard, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "aws kms: no AWS in the tests") {
		t.Fatalf("exit %d, %q", code, stderr.String())
	}
}

func TestUsage(t *testing.T) {
	good := []string{"--socket", "/tmp/x.sock", "--installation", "example-a", "--scope", testScope, "--caller", "10001=writer:project-a", "--key-driver", "software",
		"--key-dir", "/tmp/keys", "--store-driver", "socket", "--store-socket", "/tmp/store.sock", "--config-dir", "/tmp/config"}
	with := func(drop []string, add ...string) []string {
		var out []string
		for i := 0; i < len(good); i += 2 {
			skip := false
			for _, d := range drop {
				if good[i] == d {
					skip = true
				}
			}
			if !skip {
				out = append(out, good[i], good[i+1])
			}
		}
		if !slices.Contains(drop, "--no-recovery-key") {
			out = append(out, "--no-recovery-key") // a flag with no value, so it is not in the pairs of good
		}
		return append(out, add...)
	}
	if _, err := parseServe(with(nil), io.Discard); err != nil {
		t.Fatalf("the good flags: %v", err)
	}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no socket":               {with([]string{"--socket"}), "one of --socket and --listen is required"},
		"no installation":         {with([]string{"--installation"}), "--installation is required"},
		"no scope":                {with([]string{"--scope"}), "--scope is required"},
		"a scope of two parts":    {with([]string{"--scope"}, "--scope", "a/b"), "the scope is"},
		"a caller of no project":  {with([]string{"--caller"}, "--caller", "10001=writer"), "names no project"},
		"two writers":             {with(nil, "--caller", "10002=writer:project-a"), "two writers"},
		"an emitter, no label":    {with(nil, "--caller", "10002=emitter:project-a"), "no pseudonym label"},
		"a label, no emitter":     {with(nil, "--pseudonym-label", "project-a=l"), "no emitter"},
		"no limit of calls":       {with(nil, "--caller-calls-per-second", "0"), "at least 1"},
		"no limit of new keys":    {with(nil, "--caller-new-keys-per-hour", "0"), "at least 1"},
		"no caller":               {with([]string{"--caller"}), "at least one --caller"},
		"a planned role":          {with(nil, "--caller", "10002=indexer"), "planned"},
		"an unknown role":         {with(nil, "--caller", "10002=admin"), "unknown role"},
		"a uid twice":             {with(nil, "--caller", "10001=emitter:project-a"), "named twice"},
		"no list of the erased":   {with([]string{"--config-dir"}), "exactly one of --config-dir"},
		"two sources of it":       {with(nil, "--source-appconfig", "example/devel"), "exactly one of --config-dir"},
		"a source of one part":    {with([]string{"--config-dir"}, "--source-appconfig", "example"), "APP/ENV"},
		"no key driver":           {with([]string{"--key-driver"}), "--key-driver is required"},
		"an unknown key driver":   {with([]string{"--key-driver"}, "--key-driver", "yubikey"), "unknown --key-driver"},
		"software without a dir":  {with([]string{"--key-dir"}), "--key-dir is required"},
		"software with kms flags": {with(nil, "--kms-alias-prefix", "example"), "go with --key-driver awskms"},
		"awskms with a key dir":   {with([]string{"--key-driver"}, "--key-driver", "awskms"), "--key-dir goes with"},
		"a kms key of no purpose": {with(nil, "--kms-key", "evidence=alias/x"), "holds no purpose"},
		"no store driver":         {with([]string{"--store-driver"}), "--store-driver is required"},
		"memory store":            {with([]string{"--store-driver"}, "--store-driver", "memory"), "unknown --store-driver"},
		"socket without a path":   {with([]string{"--store-socket"}), "--store-socket is required"},
		"dynamodb without table":  {with([]string{"--store-driver", "--store-socket"}, "--store-driver", "dynamodb"), "--dynamodb-table is required"},
		"socket with a table":     {with(nil, "--dynamodb-table", "t"), "--dynamodb-table goes with"},
		"a bad mode":              {with(nil, "--socket-mode", "999"), "not an octal mode"},
		"an argument":             {with(nil, "extra"), "no arguments"},
		"the writer as self":      {with([]string{"--caller"}, "--caller", "4000000000=writer:project-a"), "own uid"},
		"an emitter as self":      {with(nil, "--caller", "4000000000=emitter:project-a"), "own uid"},
		"root as a caller":        {with(nil, "--caller", "0=emitter:project-a"), "root"},
		"nobody as a caller":      {with(nil, "--caller", "65534=emitter:project-a"), "overflow uid"},
		"a world bit":             {with(nil, "--socket-mode", "0662"), "every user"},
		"a world read bit":        {with(nil, "--socket-mode", "0604"), "every user"},
		"no recovery key, unsaid": {with([]string{"--no-recovery-key"}), "one of --recovery-key and --no-recovery-key is required"},
		"said and not meant":      {with(nil, "--no-recovery-key=false"), "one of --recovery-key and --no-recovery-key is required"},
		"a recovery key and none": {with(nil, "--recovery-key", "/tmp/recovery.pem"), "--recovery-key and --no-recovery-key are exclusive"},
	} {
		t.Run(name, func(t *testing.T) {
			var stderr bytes.Buffer
			code := run(context.Background(), append([]string{"serve"}, tc.args...), io.Discard, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, %q; want 2 and %q", code, stderr.String(), tc.want)
			}
		})
	}
	f, err := parseServe(with(nil, "--socket-gid", "2000"), io.Discard)
	if err != nil || f.socket.GID != 2000 || f.socket.Mode != 0o660 {
		t.Fatalf("--socket-gid: %+v %v", f.socket, err)
	}
	for _, args := range [][]string{nil, {"nonsense"}, {"key-purposes", "extra"}} {
		if code := run(context.Background(), args, io.Discard, io.Discard); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}

func TestKeyPurposesAndVersion(t *testing.T) {
	var out bytes.Buffer
	if code := run(context.Background(), []string{"key-purposes"}, &out, io.Discard); code != 0 {
		t.Fatalf("key-purposes: exit %d", code)
	}
	for _, want := range []string{`"wrapping"`, `"ECDH-P384"`, `"log"`, `"ES256"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("key-purposes lacks %s: %s", want, out.String())
		}
	}
	out.Reset()
	if code := run(context.Background(), []string{"version"}, &out, io.Discard); code != 0 || out.Len() == 0 {
		t.Fatalf("version: exit %d, %q", code, out.String())
	}
}
