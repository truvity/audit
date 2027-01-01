package writerd

// The fakes below stand in for the host's side of the writer (ports.go): the documents, the seal port, the blob driver and
// the transport. They are test code only. The documents, the seal port and the blob are Go values the writer calls, as an
// in-process block or driver is; the transport is a handler served on atoom's in-process transport, so that the writer
// reaches it with the generated client and TransportClient, as it reaches a driver beside it.

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	blobv1alpha1 "atoom.id/blob/gen/atoom/blob/v1alpha1"
	atoomseal "atoom.id/blocks/seal"
	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/common/call"
	"atoom.id/common/refusal"
	"atoom.id/socket"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
)

// events is an ordered log of what the fakes saw, shared by all of them.
type events struct {
	mu sync.Mutex
	l  []string
}

func (e *events) add(format string, a ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.l = append(e.l, fmt.Sprintf(format, a...))
}

func (e *events) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.l)
}

// index returns the position of the first event with the prefix at or after from, or -1.
func (e *events) index(prefix string, from int) int {
	for i, s := range e.all() {
		if i >= from && strings.HasPrefix(s, prefix) {
			return i
		}
	}
	return -1
}

// ---- the documents

// fakeDocs holds the project's documents as the host gives them, verified. A nil document is one the host does not have.
type fakeDocs struct {
	mu     sync.Mutex
	log    *AuditLog
	cat    *AuditCatalogue
	meters map[string]MeterDecl
}

func (f *fakeDocs) Meters(context.Context) (map[string]MeterDecl, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.meters), nil
}

func (f *fakeDocs) AuditLog(context.Context) (AuditLog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.log == nil {
		return AuditLog{}, errors.New("absent")
	}
	l := *f.log
	l.Logs = slices.Clone(l.Logs)
	return l, nil
}

func (f *fakeDocs) AuditCatalogue(context.Context) (AuditCatalogue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cat == nil {
		return AuditCatalogue{}, errors.New("absent")
	}
	c := *f.cat
	c.Actions = slices.Clone(c.Actions)
	c.Schemas = maps.Clone(c.Schemas)
	c.ActionMeters = maps.Clone(c.ActionMeters)
	return c, nil
}

// ---- the seal port

// fakeKey is the seal port of the writer's seal host: it seals with AES-256-GCM bound to the purpose, the scope and the
// address, and signs as the purpose log does, with a P-256 key made for the test, ES256 over the SHA-256 of the content. It
// refuses a Seal of any purpose but evidence and a Sign or PublicKey of any purpose but log, as the rules of audit's seal host
// do, and keeps every Seal it was asked.
type fakeKey struct {
	ev   *events
	priv *ecdsa.PrivateKey
	aead cipher.AEAD
	mu   sync.Mutex
	// failSign, when set, is returned by Sign.
	failSign error
	// failSeal, when set, is returned by Seal.
	failSeal error
	seals    int
	// asked is every Seal request, accepted or not, in order.
	asked []sealCall
	// maxPlain is the longest plaintext of a Seal request.
	maxPlain int
	erased   map[string]bool // the tenants whose evidence keys are erased
	// onSeal, when set, is called for each Seal before it is answered.
	onSeal func(sealCall)
}

var _ Keys = (*fakeKey)(nil)

// sealCall is what a Seal request named: the purpose, the scope (the tenant) and the address, and whether it presented an
// authorization (a grant).
type sealCall struct {
	purpose, tenant, kind string
	address               []string
	authorized            bool
}

// sealCalls is the Seal requests so far, in order.
func (f *fakeKey) sealCalls() []sealCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

func (f *fakeKey) setFailSeal(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failSeal = err
}

// erase marks the evidence keys of the tenant as erased.
func (f *fakeKey) erase(tenant string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.erased == nil {
		f.erased = map[string]bool{}
	}
	f.erased[tenant] = true
}

func newFakeKey(t *testing.T, ev *events) *fakeKey {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	blk, err := aes.NewCipher(k)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(blk)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeKey{ev: ev, priv: priv, aead: aead}
}

// aad binds the purpose, the scope and every part of the address, each with its length, as the seal block does.
func aad(purpose, scope string, address []string) []byte {
	var b []byte
	for _, p := range append([]string{purpose, scope}, address...) {
		b = binary.BigEndian.AppendUint16(b, uint16(len(p))) //nolint:gosec // a test address is short
		b = append(b, p...)
	}
	return b
}

func (f *fakeKey) PublicKey(_ context.Context, req *connect.Request[sealv1alpha1.PublicKeyRequest]) (*connect.Response[sealv1alpha1.PublicKeyResponse], error) {
	if req.Msg.GetPurpose() != "log" {
		return nil, refusal.New(connect.CodeInvalidArgument, "purpose", "purpose")
	}
	spki, err := x509.MarshalPKIXPublicKey(&f.priv.PublicKey)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sealv1alpha1.PublicKeyResponse{SpkiDer: spki, KeyId: "k", Algorithm: "ES256"}), nil
}

func (f *fakeKey) Sign(_ context.Context, req *connect.Request[sealv1alpha1.SignRequest]) (*connect.Response[sealv1alpha1.SignResponse], error) {
	m := req.Msg
	if m.GetPurpose() != "log" {
		return nil, refusal.New(connect.CodeInvalidArgument, "purpose", "purpose")
	}
	f.mu.Lock()
	failSign := f.failSign
	f.mu.Unlock()
	if failSign != nil {
		return nil, failSign
	}
	// The seal host signs only a checkpoint body under log.
	if _, err := parseCheckpoint(string(m.GetContent())); err != nil {
		return nil, refusal.New(connect.CodeInvalidArgument, "content", "content")
	}
	d := sha256.Sum256(m.GetContent())
	der, err := ecdsa.SignASN1(rand.Reader, f.priv, d[:])
	if err != nil {
		return nil, err
	}
	f.ev.add("key.sign")
	return connect.NewResponse(&sealv1alpha1.SignResponse{SignatureDer: der, KeyId: "k", Algorithm: "ES256"}), nil
}

func (f *fakeKey) Seal(_ context.Context, req *connect.Request[sealv1alpha1.SealRequest]) (*connect.Response[sealv1alpha1.SealResponse], error) {
	m := req.Msg
	c := sealCall{purpose: m.GetPurpose(), tenant: m.GetScope(), address: slices.Clone(m.GetAddress()), authorized: len(m.GetAuthorization()) > 0}
	if len(c.address) == 4 {
		c.kind = c.address[2]
	}
	f.mu.Lock()
	f.asked = append(f.asked, c)
	f.maxPlain = max(f.maxPlain, len(m.GetPlaintext()))
	failSeal := f.failSeal
	onSeal := f.onSeal
	f.mu.Unlock()
	if onSeal != nil {
		onSeal(c)
	}
	f.mu.Lock()
	erased := f.erased[m.GetScope()]
	f.mu.Unlock()
	if m.GetPurpose() != "evidence" || len(c.address) != 4 || c.address[0] != testScope {
		return nil, refusal.New(connect.CodeInvalidArgument, "purpose", "purpose")
	}
	if failSeal != nil {
		return nil, failSeal
	}
	if erased {
		return nil, refusal.New(connect.CodePermissionDenied, "erased", "") // as audit-seal refuses it
	}
	if len(m.GetPlaintext()) > atoomseal.MaxValue { // as the seal block refuses it
		return nil, refusal.New(connect.CodeInvalidArgument, atoomseal.ReasonSize, "plaintext")
	}
	f.mu.Lock()
	f.seals++
	aead := f.aead
	f.mu.Unlock()
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return connect.NewResponse(&sealv1alpha1.SealResponse{
		Envelope: aead.Seal(nonce, nonce, m.GetPlaintext(), aad(m.GetPurpose(), m.GetScope(), m.GetAddress())),
	}), nil
}

// open opens an envelope of the tenant ("" for the scope's own) at the address of the kind and id, as the reader will.
func (f *fakeKey) open(env []byte, tenant, kind, id string) ([]byte, error) {
	f.mu.Lock()
	aead := f.aead
	f.mu.Unlock()
	n := aead.NonceSize()
	if len(env) < n {
		return nil, errors.New("short")
	}
	return aead.Open(nil, env[:n], env[n:], aad("evidence", tenant, SealAddress(testScope, tenant, kind, id)))
}

func (f *fakeKey) sealCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seals
}

// verifier is the verifier key text an auditor would be given.
func (f *fakeKey) verifier(t *testing.T, origin string) string {
	t.Helper()
	spki, err := x509.MarshalPKIXPublicKey(&f.priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	k, err := newLogKey(origin, spki)
	if err != nil {
		t.Fatal(err)
	}
	return k.verifierKey()
}

// ---- the blob

// fakeBlob keeps the objects as files below root, in the layout of the fs driver, so that a verifier reads them as a
// directory. It follows the port: create-if-absent through link, a conditional put only on the two pointers the host
// declares (Pointers), and the entity tag the SHA-384 of the content.
type fakeBlob struct {
	ev   *events
	root string
	mu   sync.Mutex
	// before, when set, is called with the operation and the path before it is done; an error is the answer.
	before func(op, path string) error
}

var _ Blob = (*fakeBlob)(nil)

func (f *fakeBlob) path(p string) (string, error) {
	parts := strings.Split(p, "/")
	for _, s := range parts {
		if s == "" || strings.HasPrefix(s, ".") {
			return "", refusal.New(connect.CodeInvalidArgument, "path", "path")
		}
	}
	return filepath.Join(append([]string{f.root}, parts...)...), nil
}

func etagOf(b []byte) string {
	d := sha512.Sum384(b)
	return hex.EncodeToString(d[:])
}

func (f *fakeBlob) hook(op, p string) error {
	if f.before != nil {
		return f.before(op, p)
	}
	return nil
}

func (f *fakeBlob) link(p string, data []byte) error {
	full, err := f.path(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".tmp-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), full); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return refusal.New(connect.CodeAlreadyExists, "taken", "path")
		}
		return err
	}
	return nil
}

// blobRequestMax is the largest request body a blob driver behind a socket takes (connectrpc's default, 4 MiB).
const blobRequestMax = 4194304

// tooBig is the driver's refusal of a request over its limit, as the real one words it.
func tooBig(n int) error {
	if n <= blobRequestMax {
		return nil
	}
	return connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("request body size exceeds limit %d", blobRequestMax))
}

func (f *fakeBlob) Create(_ context.Context, req *connect.Request[blobv1alpha1.CreateRequest]) (*connect.Response[blobv1alpha1.CreateResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := tooBig(len(req.Msg.GetPath()) + len(req.Msg.GetData()) + 8); err != nil {
		return nil, err
	}
	if err := f.hook("create", req.Msg.GetPath()); err != nil {
		return nil, err
	}
	if err := f.link(req.Msg.GetPath(), req.Msg.GetData()); err != nil {
		return nil, err
	}
	f.ev.add("blob.create:%s", req.Msg.GetPath())
	return connect.NewResponse(&blobv1alpha1.CreateResponse{Etag: etagOf(req.Msg.GetData())}), nil
}

func (f *fakeBlob) Put(_ context.Context, req *connect.Request[blobv1alpha1.PutRequest]) (*connect.Response[blobv1alpha1.PutResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := req.Msg
	if err := tooBig(len(m.GetPath()) + len(m.GetData()) + len(m.GetIfMatch()) + 12); err != nil {
		return nil, err
	}
	if err := f.hook("put", m.GetPath()); err != nil {
		return nil, err
	}
	name := m.GetPath()[strings.LastIndex(m.GetPath(), "/")+1:]
	if !slices.Contains(Pointers, name) {
		return nil, refusal.New(connect.CodePermissionDenied, "rule", "path")
	}
	full, err := f.path(m.GetPath())
	if err != nil {
		return nil, err
	}
	if m.GetIfMatch() == "" {
		if err := f.link(m.GetPath(), m.GetData()); err != nil {
			if connect.CodeOf(err) == connect.CodeAlreadyExists {
				return nil, refusal.New(connect.CodeAborted, "version", "if_match")
			}
			return nil, err
		}
	} else {
		have, err := os.ReadFile(full) //nolint:gosec // a test path under a temporary directory
		if err != nil || etagOf(have) != m.GetIfMatch() {
			return nil, refusal.New(connect.CodeAborted, "version", "if_match")
		}
		tmp := full + ".new"
		if err := os.WriteFile(tmp, m.GetData(), 0o640); err != nil { //nolint:gosec // a test file
			return nil, err
		}
		if err := os.Rename(tmp, full); err != nil {
			return nil, err
		}
	}
	f.ev.add("blob.put:%s", m.GetPath())
	return connect.NewResponse(&blobv1alpha1.PutResponse{Etag: etagOf(m.GetData())}), nil
}

func (f *fakeBlob) Get(_ context.Context, req *connect.Request[blobv1alpha1.BlobGetRequest]) (*connect.Response[blobv1alpha1.BlobGetResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	full, err := f.path(req.Msg.GetPath())
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(full) //nolint:gosec // a test path under a temporary directory
	if err != nil {
		return nil, refusal.New(connect.CodeNotFound, "absent", "path")
	}
	return connect.NewResponse(&blobv1alpha1.BlobGetResponse{Data: b, Etag: etagOf(b)}), nil
}

func (f *fakeBlob) List(_ context.Context, req *connect.Request[blobv1alpha1.BlobListRequest]) (*connect.Response[blobv1alpha1.BlobListResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	_ = filepath.WalkDir(f.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(d.Name(), ".new") {
			return nil
		}
		rel, _ := filepath.Rel(f.root, p)
		if rel = filepath.ToSlash(rel); strings.HasPrefix(rel, req.Msg.GetPrefix()) {
			out = append(out, rel)
		}
		return nil
	})
	slices.Sort(out)
	return connect.NewResponse(&blobv1alpha1.BlobListResponse{Paths: out}), nil
}

// ---- the transport

// fakeTransport is a spool: Emit appends a message, Receive streams the unacknowledged ones in order and, as the
// spool does, starts again from the oldest unacknowledged message on each new stream; one consumer at a time.
type fakeTransport struct {
	transportv1alpha1connect.UnimplementedTransportServiceHandler
	ev      *events
	emitter string
	mu      sync.Mutex
	next    uint64
	pending []*transportv1alpha1.Delivery
	acked   []uint64
	wake    chan struct{}
	busy    bool
	streams int
}

func newFakeTransport(ev *events, emitter string) *fakeTransport {
	return &fakeTransport{ev: ev, emitter: emitter, wake: make(chan struct{}, 1), next: 1}
}

func (f *fakeTransport) push(m *transportv1alpha1.Message) {
	f.mu.Lock()
	f.pending = append(f.pending, &transportv1alpha1.Delivery{DeliveryId: f.next, Emitter: f.emitter, Message: m})
	f.next++
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *fakeTransport) Emit(_ context.Context, req *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	f.push(req.Msg.GetMessage())
	return connect.NewResponse(&transportv1alpha1.EmitResponse{}), nil
}

func (f *fakeTransport) Receive(ctx context.Context, _ *connect.Request[transportv1alpha1.ReceiveRequest], st *connect.ServerStream[transportv1alpha1.ReceiveResponse]) error {
	f.mu.Lock()
	if f.busy {
		f.mu.Unlock()
		return refusal.New(connect.CodeAlreadyExists, "taken", "")
	}
	f.busy = true
	f.streams++
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.busy = false; f.mu.Unlock() }()
	var sent uint64
	for {
		f.mu.Lock()
		var out []*transportv1alpha1.Delivery
		for _, d := range f.pending {
			if d.GetDeliveryId() > sent {
				out = append(out, d)
			}
		}
		f.mu.Unlock()
		if len(out) > 0 {
			sent = out[len(out)-1].GetDeliveryId()
			if err := st.Send(&transportv1alpha1.ReceiveResponse{Deliveries: out}); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-f.wake:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (f *fakeTransport) Ack(_ context.Context, req *connect.Request[transportv1alpha1.AckRequest]) (*connect.Response[transportv1alpha1.AckResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ev.add("transport.ack:%d", len(req.Msg.GetDeliveryIds()))
	for _, id := range req.Msg.GetDeliveryIds() {
		f.pending = slices.DeleteFunc(f.pending, func(d *transportv1alpha1.Delivery) bool { return d.GetDeliveryId() == id })
		f.acked = append(f.acked, id)
	}
	return connect.NewResponse(&transportv1alpha1.AckResponse{}), nil
}

func (f *fakeTransport) ackedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.acked)
}

// idle says that no stream is open: the handler of the last one has returned, so the next Receive is taken.
func (f *fakeTransport) idle() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.busy
}

// waitIdle waits until no stream is open, or ctx ends.
func (f *fakeTransport) waitIdle(ctx context.Context) {
	for !f.idle() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Millisecond):
		}
	}
}

func (f *fakeTransport) pendingCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.pending)
}

// ---- the environment

const (
	testScope   = "dev"
	testProject = "example"
	testOrigin  = "example.test/dev/example/audit/main"
	testTenant  = "acme"
)

// env is one installation of fakes.
type env struct {
	t    *testing.T
	ev   *events
	docs *fakeDocs
	key  *fakeKey
	blob *fakeBlob
	tr   *fakeTransport
	root string // the blob's root directory
	cfg  Config
}

func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "w")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

// testAuditLog is the AuditLog of the test project: its audit log and a usage log the writer does not write yet.
func testAuditLog() *AuditLog {
	return &AuditLog{Scope: testScope, Project: testProject, LockMode: "none", Logs: []LogDecl{
		{Kind: "audit", ID: "main", Origin: testOrigin},
		{Kind: "usage", ID: "main", Origin: "example.test/dev/example/usage/main"},
	}}
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ev := &events{}
	dir := shortDir(t)
	e := &env{t: t, ev: ev, root: filepath.Join(dir, "blob")}
	if err := os.MkdirAll(e.root, 0o750); err != nil {
		t.Fatal(err)
	}
	e.docs = &fakeDocs{log: testAuditLog(), cat: openCatalogue("0.0.0", "key.sign", "store.start")}
	e.key = newFakeKey(t, ev)
	e.blob = &fakeBlob{ev: ev, root: e.root}
	e.tr = newFakeTransport(ev, "key@"+testScope)

	hc, stop := socket.InProcess(transportv1alpha1connect.NewTransportServiceHandler(e.tr))
	t.Cleanup(stop)
	tr := TransportClient(transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...))

	e.cfg = Config{
		Scope: testScope, Project: testProject, Instance: "node-1",
		Documents: e.docs, Keys: e.key, Blob: e.blob, Transport: tr,
		BatchMax: 256, BatchWindow: 100 * time.Millisecond,
		Clock: func() clockObservation { return clockObservation{Observed: true, Synced: true, OffsetMicros: 12} },
	}
	return e
}

// writer builds a writer on the environment; cfg may be adjusted by the caller first.
func (e *env) writer() *Server {
	e.t.Helper()
	s, err := New(e.cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

// running is a writer that Run is serving.
type running struct {
	s        *Server
	cancel   context.CancelFunc
	finished chan struct{} // closed when Run has returned
	err      error         // what Run returned; valid after finished is closed
}

// start runs a writer until the test ends or stop is called.
func (e *env) start() *running {
	e.t.Helper()
	s := e.writer()
	ctx, cancel := context.WithCancel(context.Background())
	r := &running{s: s, cancel: cancel, finished: make(chan struct{})}
	go func() {
		r.err = s.Run(ctx)
		close(r.finished)
	}()
	e.t.Cleanup(func() { _ = r.stop(e.t) })
	return r
}

// stop ends the writer and returns what Run returned.
func (r *running) stop(t *testing.T) error {
	t.Helper()
	r.cancel()
	return r.result(t)
}

// result waits for Run to return, and returns its error.
func (r *running) result(t *testing.T) error {
	t.Helper()
	select {
	case <-r.finished:
		return r.err
	case <-time.After(10 * time.Second):
		t.Error("the writer did not stop")
		return errors.New("timeout")
	}
}

// wait polls until cond holds or the time runs out.
func wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// logDir is the directory of the audit log in the blob, which the verifier takes.
func (e *env) logDir() string { return filepath.Join(e.root, "audit", "main") }

func (e *env) verifier() string { return e.key.verifier(e.t, testOrigin) }

// dummyTransport is the Transport the emitter library requires; Record, which the tests use, never calls it.
type dummyTransport struct {
	transportv1alpha1connect.TransportServiceClient
}
