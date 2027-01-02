package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/encoding/protojson"

	blobv1alpha1 "atoom.id/blob/gen/atoom/blob/v1alpha1"
	"atoom.id/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/refusal"
	"atoom.id/socket"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	atoomnats "atoom.id/transport/nats"
)

// memBlob is a blob driver that keeps its objects in memory: create-if-absent, and a conditional put for the pointers.
type memBlob struct {
	blobv1alpha1connect.UnimplementedBlobServiceHandler
	mu sync.Mutex
	m  map[string][]byte
}

func etag(b []byte) string { d := sha512.Sum384(b); return hex.EncodeToString(d[:]) }

func (f *memBlob) Create(_ context.Context, req *connect.Request[blobv1alpha1.CreateRequest]) (*connect.Response[blobv1alpha1.CreateResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.m[req.Msg.GetPath()]; ok {
		return nil, refusal.New(connect.CodeAlreadyExists, "taken", "path")
	}
	f.m[req.Msg.GetPath()] = req.Msg.GetData()
	return connect.NewResponse(&blobv1alpha1.CreateResponse{Etag: etag(req.Msg.GetData())}), nil
}

func (f *memBlob) Put(_ context.Context, req *connect.Request[blobv1alpha1.PutRequest]) (*connect.Response[blobv1alpha1.PutResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	have, ok := f.m[req.Msg.GetPath()]
	if match := req.Msg.GetIfMatch(); (match == "" && ok) || (match != "" && (!ok || etag(have) != match)) {
		return nil, refusal.New(connect.CodeAborted, "version", "if_match")
	}
	f.m[req.Msg.GetPath()] = req.Msg.GetData()
	return connect.NewResponse(&blobv1alpha1.PutResponse{Etag: etag(req.Msg.GetData())}), nil
}

func (f *memBlob) Get(_ context.Context, req *connect.Request[blobv1alpha1.BlobGetRequest]) (*connect.Response[blobv1alpha1.BlobGetResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.m[req.Msg.GetPath()]
	if !ok {
		return nil, refusal.New(connect.CodeNotFound, "absent", "path")
	}
	return connect.NewResponse(&blobv1alpha1.BlobGetResponse{Data: b, Etag: etag(b)}), nil
}

func (f *memBlob) List(_ context.Context, req *connect.Request[blobv1alpha1.BlobListRequest]) (*connect.Response[blobv1alpha1.BlobListResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, p := range slices.Sorted(maps.Keys(f.m)) {
		if strings.HasPrefix(p, req.Msg.GetPrefix()) {
			out = append(out, p)
		}
	}
	return connect.NewResponse(&blobv1alpha1.BlobListResponse{Paths: out}), nil
}

// audited is the number of times the id of a record is in the entry bundles of the audit log, the widest bundle of each index.
func (f *memBlob) audited(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	widest := map[string]string{}
	for _, p := range slices.Sorted(maps.Keys(f.m)) {
		if !strings.Contains(p, "audit/main/tile/entries/") {
			continue
		}
		index, _, _ := strings.Cut(p, ".p/")
		// A full bundle has the index as its path; of the partial ones the widest is the longest.
		if have, ok := widest[index]; !ok || (have != index && (p == index || len(f.m[p]) > len(f.m[have]))) {
			widest[index] = p
		}
	}
	n := 0
	for _, p := range widest {
		n += bytes.Count(f.m[p], []byte(`"uid":"`+id+`"`))
	}
	return n
}

// signingSeal is a seal host that seals nothing and signs with a P-256 key.
type signingSeal struct {
	sealv1alpha1connect.UnimplementedSealServiceHandler
	key *ecdsa.PrivateKey
}

func (s signingSeal) PublicKey(context.Context, *connect.Request[sealv1alpha1.PublicKeyRequest]) (*connect.Response[sealv1alpha1.PublicKeyResponse], error) {
	spki, err := x509.MarshalPKIXPublicKey(&s.key.PublicKey)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sealv1alpha1.PublicKeyResponse{SpkiDer: spki, KeyId: "k", Algorithm: "ES256"}), nil
}

func (s signingSeal) Sign(_ context.Context, req *connect.Request[sealv1alpha1.SignRequest]) (*connect.Response[sealv1alpha1.SignResponse], error) {
	d := sha256.Sum256(req.Msg.GetContent())
	der, err := ecdsa.SignASN1(rand.Reader, s.key, d[:])
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sealv1alpha1.SignResponse{SignatureDer: der, KeyId: "k", Algorithm: "ES256"}), nil
}

func (s signingSeal) Seal(_ context.Context, req *connect.Request[sealv1alpha1.SealRequest]) (*connect.Response[sealv1alpha1.SealResponse], error) {
	return connect.NewResponse(&sealv1alpha1.SealResponse{Envelope: req.Msg.GetPlaintext()}), nil
}

// logins is the server's check of a login: the writer's token is refused while refuse is set, the test's own never.
type logins struct {
	refuse  atomic.Bool
	refused atomic.Int32
}

func (l *logins) Check(c natsserver.ClientAuthentication) bool {
	switch c.GetOpts().Token {
	case "test":
		return true
	case "writer":
		if !l.refuse.Load() {
			return true
		}
		l.refused.Add(1)
	}
	return false
}

// await waits until done says so.
func await(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.After(40 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !done() {
		select {
		case <-deadline:
			t.Fatalf("waited too long for %s", what)
		case <-tick.C:
		}
	}
}

// natsWriter is a writer on an embedded NATS server with JetStream, and what a test does around it.
type natsWriter struct {
	srv    *natsserver.Server
	logins *logins
	blob   *memBlob
	host   *host
	emit   func(t *testing.T) string
	acked  func() uint64
	own    *natsgo.Conn // the test's own connection
}

func newNATSWriter(t *testing.T) *natsWriter {
	t.Helper()
	l := &logins{}
	srv := startNATS(t, &natsserver.Options{Host: "127.0.0.1", Port: natsserver.RANDOM_PORT, JetStream: true,
		StoreDir: t.TempDir(), NoLog: true, NoSigs: true, CustomClientAuthentication: l})
	w := newNATSWriterOn(t, srv, "test")
	w.logins = l
	return w
}

// startNATS runs an embedded NATS server until the test ends.
func startNATS(t *testing.T, opts *natsserver.Options) *natsserver.Server {
	t.Helper()
	srv, err := natsserver.NewServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("the NATS server did not come up")
	}
	t.Cleanup(func() { srv.Shutdown(); srv.WaitForShutdown() })
	return srv
}

// newNATSWriterOn builds the writer on the server. The test's own connection, without TLS, logs in with testToken. The writer's
// token is "writer": from the file of --nats-token-file in more, or set past the flags' check, which asks for TLS with a token.
func newNATSWriterOn(t *testing.T, srv *natsserver.Server, testToken string, more ...string) *natsWriter {
	t.Helper()
	w := &natsWriter{srv: srv, blob: &memBlob{m: map[string][]byte{}}}
	url := fmt.Sprintf("nats://%s", srv.Addr())

	nc, err := natsgo.Connect(url, natsgo.Token(testToken))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	w.own = nc
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "AUDIT", Subjects: []string{"audit.example"}}); err != nil {
		t.Fatal(err)
	}
	c, err := js.CreateConsumer(ctx, "AUDIT", jetstream.ConsumerConfig{Durable: "audit-writer", AckPolicy: jetstream.AckExplicitPolicy, AckWait: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	w.acked = func() uint64 {
		info, err := c.Info(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return info.AckFloor.Stream
	}
	driver, err := atoomnats.New(atoomnats.Options{JetStream: js, Stream: "AUDIT", Subject: "audit.example", Consumer: "unused", Emitter: "key@dev"})
	if err != nil {
		t.Fatal(err)
	}
	w.emit = func(t *testing.T) string {
		t.Helper()
		d := &transportv1alpha1.Delivery{}
		if err := protojson.Unmarshal([]byte(delivery(t, product{}, "key@dev")), d); err != nil {
			t.Fatal(err)
		}
		if _, err := driver.Emit(ctx, connect.NewRequest(&transportv1alpha1.EmitRequest{Message: d.Message})); err != nil {
			t.Fatal(err)
		}
		return d.Message.Id
	}

	// The seal host and the blob driver beside the writer.
	docs := tryDocuments(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sctx, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	sp, sh := sealv1alpha1connect.NewSealServiceHandler(signingSeal{key: key})
	bp, bh := blobv1alpha1connect.NewBlobServiceHandler(w.blob)
	go func() { _ = socket.Serve(sctx, socket.Config{Socket: filepath.Join(docs.dir, "s.sock")}, sp, sh) }()
	go func() { _ = socket.Serve(sctx, socket.Config{Socket: filepath.Join(docs.dir, "b.sock")}, bp, bh) }()
	await(t, "the sockets", func() bool {
		_, serr := os.Stat(filepath.Join(docs.dir, "s.sock"))
		_, berr := os.Stat(filepath.Join(docs.dir, "b.sock"))
		return serr == nil && berr == nil
	})

	args := append(without(docs.flags(t), "--transport-socket"), "--transport-nats", url, "--nats-stream", "AUDIT",
		"--nats-consumer", "audit-writer")
	args = append(args, more...)
	f, err := parse("serve", args, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	// The options of the connection are the writer's own.
	if f.natsTokenFile == "" {
		f.natsTokenFile = tokenFile(t)
	}
	// Short windows, so that the test does not take the seconds of the defaults.
	oldWindow, oldWait := batchWindow, pullWait
	batchWindow, pullWait = 100*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { batchWindow, pullWait = oldWindow, oldWait })
	old := dialNATS
	dialNATS = func(url string, opts ...natsgo.Option) (jetstream.JetStream, func(), error) {
		// A short wait between the attempts, so that the test does not take the seconds of the default.
		return old(url, append(opts, natsgo.ReconnectWait(20*time.Millisecond), natsgo.ReconnectJitter(time.Millisecond, time.Millisecond))...)
	}
	t.Cleanup(func() { dialNATS = old })
	w.host, err = build(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.host.close)
	return w
}

// tokenFile is a file that holds the writer's token.
func tokenFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte("writer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// start runs the writer until the test ends, and gives what it ended with.
func (w *natsWriter) start(t *testing.T) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ended <- w.host.run(ctx)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return ended
}

// drop ends the writer's connection at the server.
func (w *natsWriter) drop(t *testing.T) {
	t.Helper()
	conns, err := w.srv.Connz(&natsserver.ConnzOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range conns.Conns {
		if c.Name == "audit-writer" {
			if err := w.srv.DisconnectClientByID(c.Cid); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("the writer is not connected: %s", fmt.Sprint(conns.Conns))
}

// A login refused for a while, as while it is renewed, and then good again: the writer goes on reading, and each record is in the
// log once. nats.go by default closes the connection for ever at the second refusal in a row.
//
// verifies: REQ-AUDIT-191, REQ-AUDIT-412
func TestTheWriterGoesOnAfterItsNATSLoginWasRefused(t *testing.T) {
	w := newNATSWriter(t)
	ended := w.start(t)
	ids := []string{w.emit(t)}
	await(t, "the first record to be acknowledged", func() bool { return w.acked() == 1 })

	w.logins.refuse.Store(true)
	w.drop(t)
	await(t, "several refused logins", func() bool {
		select {
		case err := <-ended:
			t.Fatalf("the writer ended while its login was refused: %v", err)
		default:
		}
		return w.logins.refused.Load() >= 3
	})
	ids = append(ids, w.emit(t), w.emit(t))
	w.logins.refuse.Store(false)

	await(t, "the records sent meanwhile to be acknowledged", func() bool { return w.acked() == 3 })
	for _, id := range ids {
		if n := w.blob.audited(id); n != 1 {
			t.Errorf("the record %s is %d times in the log", id, n)
		}
	}
}

// A connection that is closed for ever all the same ends the writer with an error, so that what runs the process starts it again.
//
// verifies: REQ-AUDIT-412
func TestTheWriterEndsWhenItsNATSConnectionIsClosedForEver(t *testing.T) {
	w := newNATSWriter(t)
	ended := w.start(t)
	w.emit(t)
	await(t, "the first record to be acknowledged", func() bool { return w.acked() == 1 })

	w.host.js.Conn().Close()
	select {
	case err := <-ended:
		if !errors.Is(err, errNATSClosed) {
			t.Fatalf("the writer ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the writer goes on although its connection is closed for ever")
	}
}
