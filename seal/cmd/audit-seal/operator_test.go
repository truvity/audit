package main

// The two commands of an operator (record 0051), end to end: the software key driver, a store and a bucket and a queue on sockets, and
// a running audit-seal that gives the pseudonym of the person. For every refusal the tests hold that the private key was not used and
// that nothing was written, and the marked content below is searched for in every line, error and record.

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"filippo.io/torchwood"
	"golang.org/x/mod/sumdb/tlog"

	"github.com/aws/aws-sdk-go-v2/service/sts"

	blobv1alpha1 "atoom.id/blob/gen/atoom/blob/v1alpha1"
	"atoom.id/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	atoomseal "atoom.id/blocks/seal"
	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/common/harden"
	keyv1alpha1 "atoom.id/key/gen/atoom/key/v1alpha1"
	"atoom.id/key/gen/atoom/key/v1alpha1/keyv1alpha1connect"
	atoomsocket "atoom.id/socket"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"

	"github.com/truvity/audit/seal"
)

const (
	// marked stands in every sealed content: it may be in the output of open and nowhere else.
	marked = "MARKED-CONTENT-7f3a"
	// person is the session name of the tests' sign-in: a record names them by a pseudonym alone.
	person = "example-person"

	opProject = "audit"
	entryUID  = "0198c000-0000-7000-8000-00000000000"
	entryMS   = int64(1767225600000)
)

// testQueue is the queue of the operator project.
type testQueue struct {
	transportv1alpha1connect.UnimplementedTransportServiceHandler
	down atomic.Bool
	// onEmit runs before a message is taken, so that a test sees the state at that moment.
	onEmit func(n int)

	mu       sync.Mutex
	payloads [][]byte
	blocking []bool
}

func (q *testQueue) Emit(_ context.Context, req *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	if q.down.Load() {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the queue is down"))
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.onEmit != nil {
		q.onEmit(len(q.payloads))
	}
	q.payloads = append(q.payloads, bytes.Clone(req.Msg.GetMessage().GetPayload()))
	q.blocking = append(q.blocking, req.Msg.GetBlocking())
	return connect.NewResponse(&transportv1alpha1.EmitResponse{}), nil
}

func (q *testQueue) records(t *testing.T) []map[string]any {
	t.Helper()
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []map[string]any
	for _, p := range q.payloads {
		var m map[string]any
		if err := json.Unmarshal(p, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// object is the product object of a record.
func object(r map[string]any) map[string]any {
	u, _ := r["unmapped"].(map[string]any)
	a, _ := u["audit"].(map[string]any)
	return a
}

// testBucket is a project's bucket.
type testBucket struct {
	blobv1alpha1connect.UnimplementedBlobServiceHandler
	mu      sync.Mutex
	objects map[string][]byte
}

func (b *testBucket) Get(_ context.Context, req *connect.Request[blobv1alpha1.BlobGetRequest]) (*connect.Response[blobv1alpha1.BlobGetResponse], error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.objects[req.Msg.GetPath()]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no object"))
	}
	return connect.NewResponse(&blobv1alpha1.BlobGetResponse{Data: data}), nil
}

// putLog writes a log of these entries as the writer lays it out: a checkpoint and the entry bundles.
func (b *testBucket) putLog(kind, log string, entries ...[]byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	prefix := kind + "/" + log + "/"
	b.objects[prefix+"checkpoint"] = fmt.Appendf(nil, "example.com/%s/project-a/%s/%s\n%d\nAAAA\n\n— sig\n", testScope, kind, log, len(entries))
	for n := 0; n*tileWidth < len(entries); n++ {
		part := entries[n*tileWidth : min((n+1)*tileWidth, len(entries))]
		var data []byte
		for _, e := range part {
			data = binary.BigEndian.AppendUint16(data, uint16(len(e))) //nolint:gosec // a test entry is short
			data = append(data, e...)
		}
		b.objects[prefix+torchwood.TilePath(tlog.Tile{H: 8, L: -1, N: int64(n), W: len(part)})] = data
	}
}

// countingKeys counts the uses of the private key in the command.
type countingKeys struct {
	keyv1alpha1connect.KeyStoreServiceClient
	ecdh, ensure *atomic.Int64
}

func (c countingKeys) Ecdh(ctx context.Context, r *connect.Request[keyv1alpha1.EcdhRequest]) (*connect.Response[keyv1alpha1.EcdhResponse], error) {
	c.ecdh.Add(1)
	return c.KeyStoreServiceClient.Ecdh(ctx, r)
}

func (c countingKeys) Ensure(ctx context.Context, r *connect.Request[keyv1alpha1.EnsureRequest]) (*connect.Response[keyv1alpha1.EnsureResponse], error) {
	c.ensure.Add(1)
	return c.KeyStoreServiceClient.Ensure(ctx, r)
}

type world struct {
	t                      *testing.T
	dir, keyDir            string
	store                  *testStore
	storeSock, sealSock    string
	queue                  *testQueue
	bucket                 *testBucket
	queueSock, bucketSock  string
	recoveryFile, recovery string // the file and its label
	secondFile, second     string // another recovery key, which the settings do not name at first
	ecdhCalls, ensureCalls atomic.Int64
	logs                   *syncBuffer
	output                 strings.Builder // everything every command said
	settings               map[string]any
	sealedPlain            map[string][]byte
}

func serveOn(t *testing.T, sock, path string, h http.Handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done, exited := make(chan struct{}), make(chan error, 1)
	go func() {
		exited <- atoomsocket.Serve(ctx, atoomsocket.Config{Socket: sock}, path, h)
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	waitSocket(t, sock, exited)
}

func newWorld(t *testing.T) *world {
	t.Helper()
	// A development shell may set them, and a command refuses to start with either.
	t.Setenv("SSL_CERT_FILE", "")
	t.Setenv("SSL_CERT_DIR", "")
	skipForbiddenUID(t)
	dir := shortDir(t)
	w := &world{
		t: t, dir: dir, keyDir: filepath.Join(dir, "keys"), store: newTestStore(storev1alpha1.Durability_DURABILITY_STRICT),
		storeSock: filepath.Join(dir, "store.sock"), sealSock: filepath.Join(dir, "seal.sock"), queueSock: filepath.Join(dir, "queue.sock"),
		bucketSock: filepath.Join(dir, "bucket.sock"), queue: &testQueue{}, bucket: &testBucket{objects: map[string][]byte{}},
		logs: &syncBuffer{}, sealedPlain: map[string][]byte{},
	}
	if err := os.Mkdir(w.keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	serveStore(t, w.store, w.storeSock)
	p, h := transportv1alpha1connect.NewTransportServiceHandler(w.queue)
	serveOn(t, w.queueSock, p, h)
	p, h = blobv1alpha1connect.NewBlobServiceHandler(w.bucket)
	serveOn(t, w.bucketSock, p, h)
	startSeal(t, w.sealSock, "--installation", "example-a", "--scope", testScope, "--key-driver", "software", "--key-dir", w.keyDir,
		"--store-driver", "socket", "--store-socket", w.storeSock, "--config-dir", erasedDir(t, 1), "--no-recovery-key",
		"--caller", ownUID()+"="+"emitter:"+opProject, "--pseudonym-label", opProject+"=example-operators")

	w.recoveryFile, w.recovery = recoveryKey(t, filepath.Join(dir, "recovery.pem"))
	w.secondFile, w.second = recoveryKey(t, filepath.Join(dir, "second.pem"))

	w.settings = map[string]any{
		"installation": "example-a", "scope": testScope, "key_driver": "software", "key_dir": w.keyDir,
		"store_driver": "socket", "store_socket": w.storeSock, "no_recovery_key": true, "config_dir": guardedErasedDir(t, 1),
		"seal_host": map[string]any{"socket": w.sealSock}, "pseudonym_label": "example-operators",
		"operator_log": map[string]any{"socket": w.queueSock},
		"logs":         map[string]any{"project-a": map[string]any{"blob_socket": w.bucketSock}},
	}

	oldLog, oldKeys, oldSTS, oldOwner, oldSoftware := slog.Default(), wrapKeys, newSTS, trustedOwner, softwareKeysAllowed
	slog.SetDefault(slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	wrapKeys = func(c keyv1alpha1connect.KeyStoreServiceClient) keyv1alpha1connect.KeyStoreServiceClient {
		return countingKeys{c, &w.ecdhCalls, &w.ensureCalls}
	}
	signedInAs(person)
	// The tests' files are their own account's, and the tests have no key service.
	trustedOwner, softwareKeysAllowed = uint32(os.Getuid()), true //nolint:gosec // a uid
	t.Cleanup(func() {
		slog.SetDefault(oldLog)
		wrapKeys, newSTS, trustedOwner, softwareKeysAllowed = oldKeys, oldSTS, oldOwner, oldSoftware
	})
	t.Cleanup(w.checkNoLeak)
	return w
}

// signedInAs makes the platform's sign-in a session of this name.
func signedInAs(name string) {
	newSTS = func(context.Context) (stsAPI, error) {
		return fakeSTS("arn:aws:sts::000000000000:assumed-role/audit-operator/" + name), nil
	}
}

func recoveryKey(t *testing.T, file string) (string, string) {
	t.Helper()
	k, err := ecdh.P384().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(k.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return file, seal.Fingerprint(k.PublicKey())
}

// guardedErasedDir is erasedDir with the modes of a directory that the administrator installs, whatever the tests' umask.
func guardedErasedDir(t *testing.T, seq uint64, tenants ...erased) string {
	t.Helper()
	dir := erasedDir(t, seq, tenants...)
	for path, mode := range map[string]fs.FileMode{dir: 0o755, filepath.Join(dir, erasureFile): 0o644, filepath.Dir(dir): 0o700} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// emptyDir is a guarded directory with no list in it.
func emptyDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for path, mode := range map[string]fs.FileMode{dir: 0o755, filepath.Dir(dir): 0o700} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// checkNoLeak searches every line, error and record for the marked content and for the person's name.
func (w *world) checkNoLeak() {
	var all strings.Builder
	all.WriteString(w.logs.String())
	all.WriteString(w.output.String())
	w.queue.mu.Lock()
	defer w.queue.mu.Unlock()
	for _, p := range w.queue.payloads {
		all.Write(p)
		if bytes.Contains(p, []byte(person)) {
			w.t.Errorf("a record names the person: %s", p)
		}
	}
	if s := all.String(); strings.Contains(s, marked) || strings.Contains(s, base64.StdEncoding.EncodeToString([]byte(marked))) {
		w.t.Errorf("the marked content is in a log, an error or a record")
	}
}

// run runs audit-seal with the command and the settings file of the world.
func (w *world) run(command string, args ...string) (code int, stdout, stderr string) {
	w.t.Helper()
	data, err := json.Marshal(w.settings)
	if err != nil {
		w.t.Fatal(err)
	}
	file := filepath.Join(w.dir, "settings.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		w.t.Fatal(err)
	}
	var o, e bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	code = run(ctx, append([]string{command, "--config", file}, args...), &o, &e)
	// The content that open shows on a terminal is the one place it may be.
	if !slices.Contains(args, "--terminal") {
		w.output.Write(o.Bytes())
	}
	w.output.Write(e.Bytes())
	return code, o.String(), e.String()
}

// sealAs seals one content as the writer of the installation does, wrapped for the recipients given besides the own key.
func (w *world) sealAs(tenant string, address []string, plaintext []byte, recovery bool) []byte {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	f := serveFlags{keyDriver: keySoftware, keyDir: w.keyDir, storeDriver: storeOnSocket, storeSocket: w.storeSock, kmsKeys: map[string]string{}}
	keys, stopKeys, err := openKeys(ctx, f)
	if err != nil {
		w.t.Fatal(err)
	}
	defer stopKeys()
	items, stopItems, err := openStore(ctx, f)
	if err != nil {
		w.t.Fatal(err)
	}
	defer stopItems()
	res, err := keys.PublicKey(ctx, connect.NewRequest(&keyv1alpha1.PublicKeyRequest{Purpose: atoomseal.DefaultWrappingPurpose}))
	if err != nil {
		w.t.Fatal(err)
	}
	own, err := seal.ParsePublicKey(res.Msg.GetSpkiDer())
	if err != nil {
		w.t.Fatal(err)
	}
	list := []*ecdh.PublicKey{own}
	if recovery {
		rec, err := seal.ReadRecoveryKeys([]string{w.recoveryFile})
		if err != nil {
			w.t.Fatal(err)
		}
		list = append(list, rec[0].Public)
	}
	block, err := atoomseal.New(ctx, atoomseal.Options{
		Keys: keys, Items: items, Purposes: []atoomseal.Purpose{{Name: seal.PurposeEvidence, Use: atoomseal.UseSeal, Code: seal.EvidenceCode}},
		Rules:        atoomseal.AllowAll(),
		Installation: "example-a", Wraps: atoomseal.WrapsProven,
		Recipients: func(context.Context) ([]*ecdh.PublicKey, error) { return list, nil },
	})
	if err != nil {
		w.t.Fatal(err)
	}
	defer block.Close()
	sealed, err := block.Seal(ctx, connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: tenant, Address: address, Plaintext: plaintext}))
	if err != nil {
		w.t.Fatal(err)
	}
	return sealed.Msg.GetEnvelope()
}

// record makes the entry of one record, as the writer lays it out, and keeps its content.
func (w *world) record(log string, n int, tenant string) []byte {
	w.t.Helper()
	uid := entryUID + fmt.Sprint(n)
	md := map[string]any{"uid": uid}
	addressTenant := "-"
	if tenant != "" {
		md["tenant_uid"], addressTenant = tenant, tenant
	}
	envelope := map[string]any{
		"time": entryMS, "class_uid": 6003, "activity_id": 1, "status_id": 1, "actor": map[string]any{"user": map[string]any{"type_id": 1}}, "metadata": md,
	}
	content := maps.Clone(envelope)
	content["note"] = marked
	plain, err := json.Marshal(content)
	if err != nil {
		w.t.Fatal(err)
	}
	w.sealedPlain[uid] = plain
	sealed := w.sealAs(tenant, []string{testScope, addressTenant, entrySealKind, "project-a/audit/" + log + "/" + uid}, plain, false)
	envelope["entry"], envelope["sealed"], envelope["writer"] = "record", base64.StdEncoding.EncodeToString(sealed), map[string]any{"instance": "w"}
	data, err := json.Marshal(envelope)
	if err != nil {
		w.t.Fatal(err)
	}
	return data
}

// snapshot is every item of the store.
func (w *world) snapshot() map[string]string {
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	out := map[string]string{}
	for k, v := range w.store.items {
		out[k] = fmt.Sprintf("%d %x", v.GetVersion(), v.GetValue())
	}
	return out
}

// wraps is the number of proven wraps for a recipient under a scope ("" is every scope).
func (w *world) wraps(scope, recipient string) int {
	n := 0
	for k := range w.snapshot() {
		ref, r, proven, ok := parseWrapItem(k)
		if ok && proven && r == recipient && (scope == "" || ref.scope == scope) {
			n++
		}
	}
	return n
}

// data is the items of a snapshot without the installation's own pseudonym keys: the seal host makes the operator's one when it is
// first asked for a person's pseudonym, which comes before the record.
func data(s map[string]string) map[string]string {
	s = maps.Clone(s)
	maps.DeleteFunc(s, func(k, _ string) bool { return strings.Contains(k, "/-/pseudonym/") })
	return s
}

// untouched fails when the private key was used or the store changed since before.
func (w *world) untouched(before map[string]string) {
	w.t.Helper()
	if n := w.ecdhCalls.Load(); n != 0 {
		w.t.Errorf("the private key was used %d times", n)
	}
	if !maps.Equal(data(before), data(w.snapshot())) {
		w.t.Error("the store changed")
	}
}

var why = []string{"--reason", "fault", "--ticket", "OPS-12"}

func withWhy(args ...string) []string { return append(args, why...) }

// verifies: REQ-AUDIT-385, REQ-AUDIT-397
func TestRewrapShowsAndDoesNothing(t *testing.T) {
	w := newWorld(t)
	w.record("default", 0, "t1")
	w.record("default", 1, "t2")
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	before := w.snapshot()
	code, out, stderr := w.run("rewrap")
	// Two tenants' evidence keys, and the pseudonym key of the operator project is not made before a command needs it.
	if code != 0 || !strings.Contains(out, w.recovery) || !strings.Contains(out, "2 wraps to write") || !strings.Contains(out, "nothing was changed") {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	w.untouched(before)
	if n := len(w.queue.records(t)); n != 0 {
		t.Errorf("%d records of a showing, which opens nothing", n)
	}
}

// verifies: REQ-AUDIT-384
func TestRewrapYes(t *testing.T) {
	w := newWorld(t)
	w.record("default", 0, "t1")
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	// The first record is stored before the private key is used.
	w.queue.onEmit = func(n int) {
		if n == 0 && w.ecdhCalls.Load() != 0 {
			t.Error("a key was opened before the first record")
		}
	}
	code, out, stderr := w.run("rewrap", withWhy("--yes")...)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	if w.wraps("t1", w.recovery) != 1 {
		t.Fatal("no wrap for the recovery key")
	}
	r := w.queue.records(t)
	if len(r) != 2 {
		t.Fatalf("%d records", len(r))
	}
	first, second := object(r[0]), object(r[1])
	if first["reason"] != "fault" || first["ticket"] != "OPS-12" || second["outcome"] != outcomeRewrapped ||
		second["request_id"] != r[0]["metadata"].(map[string]any)["uid"] {
		t.Fatalf("%v\n%v", r[0], r[1])
	}
	if !w.queue.blocking[0] {
		t.Error("the first record did not wait to be durable")
	}
	// Nothing left: no key is opened and no record made.
	w.ecdhCalls.Store(0)
	before := w.snapshot()
	code, out, stderr = w.run("rewrap", withWhy("--yes")...)
	if code != 0 || !strings.Contains(out, "nothing to change") {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	w.untouched(before)
	if len(w.queue.records(t)) != 2 {
		t.Error("a record of nothing")
	}
}

// verifies: REQ-AUDIT-384
func TestRewrapRemovesOnlyByName(t *testing.T) {
	w := newWorld(t)
	_ = w.sealAs("t1", []string{"x"}, []byte(marked), true) // wrapped for the recovery key, which the settings no longer name
	var own string
	for k := range w.snapshot() {
		if _, r, _, ok := parseWrapItem(k); ok && r != w.recovery {
			own = r
		}
	}
	before := w.snapshot()
	// Without --remove it stays.
	code, out, stderr := w.run("rewrap", withWhy("--yes")...)
	if code != 0 || !strings.Contains(out, "left in place") {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	w.untouched(before)
	for name, label := range map[string]string{"own key": own, "a label with no wrap": strings.Repeat("a", 52), "no label": "nonsense"} {
		if code, out, stderr := w.run("rewrap", withWhy("--yes", "--remove", label)...); code == 0 {
			t.Errorf("%s was accepted: %s%s", name, out, stderr)
		}
		w.untouched(before)
	}
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	delete(w.settings, "no_recovery_key")
	if code, _, stderr := w.run("rewrap", withWhy("--yes", "--remove", w.recovery)...); code == 0 || !strings.Contains(stderr, "of the configuration") {
		t.Errorf("a listed recipient was accepted: %d %s", code, stderr)
	}
	w.untouched(before)
	if len(w.queue.records(t)) != 0 {
		t.Error("a refusal before the first record made one")
	}

	w.settings["recovery_keys"] = []string{w.secondFile}
	code, out, stderr = w.run("rewrap", withWhy("--yes", "--remove", w.recovery)...)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	if w.wraps("", w.recovery) != 0 || w.wraps("t1", own) != 1 {
		t.Fatalf("recovery %d, own %d", w.wraps("", w.recovery), w.wraps("t1", own))
	}
	r := w.queue.records(t)
	if len(r) != 2 || fmt.Sprint(object(r[0])["removed"]) != "["+w.recovery+"]" || object(r[1])["outcome"] != outcomeRewrapped {
		t.Fatalf("%v", r)
	}
}

// verifies: REQ-AUDIT-381
func TestRewrapLeavesErasedTenantsAlone(t *testing.T) {
	w := newWorld(t)
	w.record("default", 0, "t1")
	w.record("default", 1, "gone")
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	w.settings["config_dir"] = guardedErasedDir(t, 2, erased{tenant: "gone", evidence: true})
	gone := func() (out []string) {
		for k, v := range w.snapshot() {
			if strings.Contains(k, "/gone/") {
				out = append(out, k+v)
			}
		}
		slices.Sort(out)
		return out
	}
	before := gone()
	code, out, stderr := w.run("rewrap", withWhy("--yes")...)
	if code != 0 || !strings.Contains(out, "erased tenants, left alone: 1") {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	if !slices.Equal(before, gone()) || w.wraps("t1", w.recovery) != 1 || w.wraps("gone", w.recovery) != 0 {
		t.Fatalf("erased %v, now %v", before, gone())
	}
}

// verifies: REQ-AUDIT-386
func TestRewrapRefusals(t *testing.T) {
	w := newWorld(t)
	w.record("default", 0, "t1")
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	before := w.snapshot()
	refuse := func(name, want string, args ...string) {
		t.Helper()
		code, out, stderr := w.run("rewrap", args...)
		if code == 0 || !strings.Contains(stderr, want) {
			t.Errorf("%s: exit %d, want %q\n%s%s", name, code, want, out, stderr)
		}
		w.untouched(before)
		if len(w.queue.records(t)) != 0 {
			t.Errorf("%s: a record", name)
		}
	}
	refuse("yes without why", "--reason", "--yes")
	refuse("free text as the reason", "--reason is one of", "--yes", "--reason", "John asked", "--ticket", "OPS-1")
	refuse("free text as the ticket", "--ticket", "--yes", "--reason", "drill", "--ticket", "for John")
	refuse("why without yes", "go with --yes", why...)
	refuse("an argument", "no arguments", "now")

	w.queue.down.Store(true)
	refuse("the queue is down", "nothing is opened", withWhy("--yes")...)
	w.queue.down.Store(false)

	good := w.settings["seal_host"]
	w.settings["seal_host"] = map[string]any{"socket": filepath.Join(w.dir, "none.sock")}
	refuse("no seal host", "pseudonym", withWhy("--yes")...)
	w.settings["seal_host"] = good

	newSTS = func(context.Context) (stsAPI, error) { return fakeSTS("arn:aws:iam::000000000000:user/someone"), nil }
	refuse("no sign-in", "who runs", withWhy("--yes")...)
	signedInAs(person)

	w.store.durability = storev1alpha1.Durability_DURABILITY_UNSPECIFIED
	refuse("a lossy store", "store", withWhy("--yes")...)
	w.store.durability = storev1alpha1.Durability_DURABILITY_STRICT

	w.settings["config_dir"] = emptyDir(t)
	refuse("no erasure list", "list of erased tenants", withWhy("--yes")...)
	refuse("no erasure list, showing", "list of erased tenants")
	w.settings["config_dir"] = guardedErasedDir(t, 1)

	w.settings["recipient"] = "typed"
	refuse("an unknown member of the settings", "unknown field")
}

// While an import of wrapped keys is not finished, rewrap says so and changes nothing: it shows no plan and stores no record. A
// marker that appears after that look is met by the seal block, whose reads and conditions pass through the command's view.
func TestRewrapStopsWhileAnImportIsUnfinished(t *testing.T) {
	w := newWorld(t)
	w.record("default", 0, "t1")
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.recoveryFile}
	marker := func() {
		w.store.mu.Lock()
		defer w.store.mu.Unlock()
		w.store.items[importMarker] = &storev1alpha1.DriverItem{Key: []byte(importMarker), Version: 1, Value: []byte("x")}
	}
	marker()
	before := w.snapshot()
	for _, args := range [][]string{nil, withWhy("--yes")} {
		code, out, stderr := w.run("rewrap", args...)
		if code != 1 || !strings.Contains(stderr, "an import of wrapped keys into the store is not finished") || strings.Contains(out, "wraps to write") {
			t.Fatalf("exit %d\n%s%s", code, out, stderr)
		}
		w.untouched(before)
		if n := len(w.queue.records(t)); n != 0 {
			t.Fatalf("%d records", n)
		}
	}

	w.store.mu.Lock()
	delete(w.store.items, importMarker)
	w.store.mu.Unlock()
	wraps := w.wraps("", w.recovery)
	old := blockStore
	blockStore = func(s storev1alpha1connect.ItemServiceClient) storev1alpha1connect.ItemServiceClient {
		marker() // the import begins between the command's look and the block's pass
		return s
	}
	t.Cleanup(func() { blockStore = old })
	code, out, stderr := w.run("rewrap", withWhy("--yes")...)
	if code != 1 || !strings.Contains(out, "written: 0, removed: 0") || !strings.Contains(stderr, "importing") {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	if n := w.wraps("", w.recovery); n != wraps {
		t.Fatalf("%d wraps of the recovery key, %d before", n, wraps)
	}
	if r := w.queue.records(t); len(r) != 2 || object(r[1])["outcome"] != outcomeFailed {
		t.Fatalf("records: %v", r)
	}
}

// Of two recipients that the configuration no longer names, the one that --remove names goes, and the other stays.
func TestRewrapRemovesTheNamedOneAlone(t *testing.T) {
	w := newWorld(t)
	w.sealAs("t1", []string{"x"}, []byte(marked), true)
	// The second: a copy of the first one's wrap under another label, which is all that the removal reads.
	other := strings.Repeat("b", 52)
	w.store.mu.Lock()
	for k, v := range w.store.items {
		if ref, r, proven, ok := parseWrapItem(k); ok && proven && r == w.recovery && ref.scope == "t1" {
			key := strings.TrimSuffix(k, w.recovery) + other
			w.store.items[key] = &storev1alpha1.DriverItem{Key: []byte(key), Version: 1, Value: v.GetValue()}
		}
	}
	w.store.mu.Unlock()
	delete(w.settings, "no_recovery_key")
	w.settings["recovery_keys"] = []string{w.secondFile}
	code, out, stderr := w.run("rewrap", withWhy("--yes", "--remove", w.recovery)...)
	if code != 0 || !strings.Contains(out, "--remove "+other) {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	if w.wraps("t1", w.recovery) != 0 || w.wraps("t1", other) != 1 {
		t.Fatalf("removed %d, other %d", w.wraps("t1", w.recovery), w.wraps("t1", other))
	}
}

// Neither command starts when its memory cannot be protected (record 0051): no key is used and no record is made.
//
// verifies: REQ-AUDIT-392
func TestNoStartWithoutMemoryProtection(t *testing.T) {
	w, _ := openWorld(t)
	old := hardenProcess
	hardenProcess = func() (harden.Report, error) { return harden.Report{}, errors.New("memory can be swapped out") }
	t.Cleanup(func() { hardenProcess = old })
	before := w.snapshot()
	out := filepath.Join(w.dir, "content")
	for command, args := range map[string][]string{"open": openArgs("0", out), "rewrap": withWhy("--yes")} {
		code, _, stderr := w.run(command, args...)
		if code == 0 || !strings.Contains(stderr, "protection of the memory") {
			t.Errorf("%s: %d %s", command, code, stderr)
		}
	}
	w.untouched(before)
	if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a file was written")
	}
	if len(w.queue.records(t)) != 0 {
		t.Error("a record")
	}
}

// openWorld is a world with one log of four entries: a record of t1, one of an erased tenant, a seal entry and one of no tenant.
func openWorld(t *testing.T) (*world, [][]byte) {
	t.Helper()
	w := newWorld(t)
	entries := [][]byte{
		w.record("default", 0, "t1"), w.record("default", 1, "gone"), []byte(`{"entry":"seal","records":2}`), w.record("default", 3, ""),
	}
	w.bucket.putLog("audit", "default", entries...)
	w.settings["config_dir"] = guardedErasedDir(t, 2, erased{tenant: "gone", evidence: true})
	return w, entries
}

func openArgs(number, out string) []string {
	return withWhy("--log", "project-a/audit/default", "--number", number, "--out", out)
}

// verifies: REQ-AUDIT-378, REQ-AUDIT-383, REQ-AUDIT-387, REQ-AUDIT-394
func TestOpen(t *testing.T) {
	w, _ := openWorld(t)
	for _, n := range []string{"0", "3"} {
		w.ecdhCalls.Store(0)
		w.queue.mu.Lock()
		w.queue.payloads, w.queue.blocking = nil, nil
		w.queue.onEmit = func(i int) {
			if i == 0 && w.ecdhCalls.Load() != 0 {
				t.Error("a key was opened before the first record")
			}
		}
		w.queue.mu.Unlock()
		out := filepath.Join(w.dir, "content-"+n)
		before := w.snapshot()
		code, stdout, stderr := w.run("open", openArgs(n, out)...)
		if code != 0 || stdout != "" || !strings.Contains(stderr, "NOT proved") {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
		got, err := os.ReadFile(out) //nolint:gosec // the test's own file
		if err != nil || !bytes.Equal(got, w.sealedPlain[entryUID+n]) {
			t.Fatalf("%s: %v", got, err)
		}
		st, err := os.Stat(out)
		if err != nil || st.Mode().Perm() != fs.FileMode(0o600) {
			t.Fatalf("%v %v", st.Mode(), err)
		}
		// The operator's own pseudonym key is made by the seal host for the record; the command itself writes nothing.
		for k, v := range before {
			if w.snapshot()[k] != v {
				t.Errorf("an item changed: %s", k)
			}
		}
		r := w.queue.records(t)
		if len(r) != 2 {
			t.Fatalf("%d records", len(r))
		}
		first, second := object(r[0]), object(r[1])
		if first["project"] != "project-a" || first["kind"] != "audit" || first["log"] != "default" || fmt.Sprint(first["number"]) != n ||
			second["outcome"] != outcomeOpened || second["agrees"] != true {
			t.Fatalf("%v\n%v", first, second)
		}
		if res, _ := json.Marshal(r[0]["resources"]); !strings.Contains(string(res), "p1.") {
			t.Fatalf("the record's subject is no pseudonym: %s", res)
		}
	}
	if w.ensureCalls.Load() != 0 {
		t.Error("the command asked the key driver to make a key")
	}
}

// verifies: REQ-AUDIT-394
func TestOpenOnTheTerminal(t *testing.T) {
	w, _ := openWorld(t)
	old := isTerminal
	isTerminal = func(io.Writer) bool { return true }
	t.Cleanup(func() { isTerminal = old })
	code, out, stderr := w.run("open", withWhy("--log", "project-a/audit/default", "--number", "0", "--terminal")...)
	if code != 0 || !strings.Contains(out, marked) || strings.Contains(stderr, marked) {
		t.Fatalf("exit %d\n%s%s", code, out, stderr)
	}
	if got := string(printable([]byte("a\x1b[2J\u202eb\xff\n"))); got != "a\\u001b[2J\\u202eb\\xff\\u000a\n" {
		t.Errorf("%q", got)
	}
}

// verifies: REQ-AUDIT-379, REQ-AUDIT-380, REQ-AUDIT-381, REQ-AUDIT-382, REQ-AUDIT-383
func TestOpenRefusals(t *testing.T) {
	w, entries := openWorld(t)
	out := filepath.Join(w.dir, "content")
	// refuse holds that the command failed, said want, used no private key, wrote no file, and left records of the outcomes given.
	refuse := func(name, want string, outcomes []string, args ...string) {
		t.Helper()
		w.queue.mu.Lock()
		w.queue.payloads, w.queue.blocking = nil, nil
		w.queue.mu.Unlock()
		w.ecdhCalls.Store(0)
		code, stdout, stderr := w.run("open", args...)
		if code == 0 || !strings.Contains(stderr, want) || stdout != "" {
			t.Errorf("%s: exit %d, want %q\n%s%s", name, code, want, stdout, stderr)
		}
		if n := w.ecdhCalls.Load(); n != 0 {
			t.Errorf("%s: the private key was used %d times", name, n)
		}
		if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: a file was written", name)
			_ = os.Remove(out)
		}
		var got []string
		for i, r := range w.queue.records(t) {
			if i > 0 {
				got = append(got, fmt.Sprint(object(r)["outcome"], " ", r["status_code"]))
			} else {
				got = append(got, "request")
			}
		}
		if !slices.Equal(got, outcomes) {
			t.Errorf("%s: records %q, want %q", name, got, outcomes)
		}
	}
	none := []string(nil)
	refused := func(code string) []string { return []string{"request", "refused " + code} }
	log := []string{"--log", "project-a/audit/default"}

	refuse("no why", "--reason", none, append(log, "--number", "0", "--out", out)...)
	refuse("no number", "--number", none, withWhy(append(log, "--out", out)...)...)
	refuse("a range", "--number", none, openArgs("0-3", out)...)
	refuse("two entries", "given twice", none, append(openArgs("0", out), "--number", "1")...)
	refuse("a second argument", "one entry", none, append(openArgs("0", out), "1")...)
	refuse("out and terminal", "exactly one", none, append(openArgs("0", out), "--terminal")...)
	refuse("no output", "exactly one", none, withWhy(append(log, "--number", "0")...)...)
	refuse("not a terminal", "not a terminal", none, withWhy(append(log, "--number", "0", "--terminal")...)...)
	refuse("a path in the log", "--log", none, withWhy("--log", "project-a/audit/..", "--number", "0", "--out", out)...)
	refuse("a project with no bucket", "no bucket", none, withWhy("--log", "other/audit/default", "--number", "0", "--out", out)...)

	w.queue.down.Store(true)
	refuse("the queue is down", "nothing is opened", none, openArgs("0", out)...)
	w.queue.down.Store(false)

	good := w.settings["config_dir"]
	w.settings["config_dir"] = emptyDir(t)
	refuse("no erasure list", "list of erased tenants", none, openArgs("0", out)...)
	w.settings["config_dir"] = good

	refuse("an erased tenant", "erased", refused("erased"), openArgs("1", out)...)
	refuse("a seal entry", "ends a batch", refused("no_content"), openArgs("2", out)...)
	refuse("past the end", "no entry 4", refused("no_entry"), openArgs("4", out)...)
	refuse("no log", "no such log", refused("no_log"), withWhy("--log", "project-a/audit/other", "--number", "0", "--out", out)...)

	// An entry of one log copied into another does not open.
	w.bucket.putLog("audit", "moved", entries[0])
	w.queue.mu.Lock()
	w.queue.payloads = nil
	w.queue.mu.Unlock()
	if code, _, stderr := w.run("open", withWhy("--log", "project-a/audit/moved", "--number", "0", "--out", out)...); code == 0 ||
		!strings.Contains(stderr, "does not open") {
		t.Errorf("a moved entry: %d %s", code, stderr)
	}
	if _, err := os.Lstat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a moved entry wrote a file")
	}
	if r := w.queue.records(t); len(r) != 2 || object(r[1])["outcome"] != outcomeFailed {
		t.Errorf("a moved entry: %v", r)
	}

	// A file that exists, or a link, is not written over.
	if err := os.WriteFile(out, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(w.dir, "link")
	if err := os.Symlink(filepath.Join(w.dir, "elsewhere"), link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{out, link} {
		w.ecdhCalls.Store(0)
		if code, _, stderr := w.run("open", openArgs("0", path)...); code == 0 || !strings.Contains(stderr, "exists") || w.ecdhCalls.Load() != 0 {
			t.Errorf("%s: %d %s", path, code, stderr)
		}
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != "mine" { //nolint:gosec // the test's own file
		t.Errorf("%s %v", got, err)
	}
}

// verifies: REQ-AUDIT-395
func TestOpenSaysWhenTheReadablePartDoesNotAgree(t *testing.T) {
	w, entries := openWorld(t)
	changed := bytes.Replace(entries[0], []byte(`"status_id":1`), []byte(`"status_id":2`), 1)
	w.bucket.putLog("audit", "default", changed)
	out := filepath.Join(w.dir, "content")
	code, _, stderr := w.run("open", openArgs("0", out)...)
	if code != 1 || !strings.Contains(stderr, "does NOT agree") || !strings.Contains(stderr, "status_id") {
		t.Fatalf("%d %s", code, stderr)
	}
	r := w.queue.records(t)
	if object(r[1])["agrees"] != false || object(r[1])["outcome"] != outcomeOpened {
		t.Fatalf("%v", r[1])
	}
}

type fakeSTS string

func (f fakeSTS) GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	s := string(f)
	return &sts.GetCallerIdentityOutput{Arn: &s}, nil
}

func TestWhoIsTheSessionOfTheRole(t *testing.T) {
	old := newSTS
	t.Cleanup(func() { newSTS = old })
	for arn, want := range map[string]string{
		"arn:aws:sts::000000000000:assumed-role/audit-open/person@example.com": "person@example.com",
		"arn:aws:iam::000000000000:user/someone":                               "",
		"arn:aws:iam::000000000000:root":                                       "",
		"arn:aws:sts::000000000000:federated-user/someone":                     "",
		"": "",
	} {
		newSTS = func(context.Context) (stsAPI, error) { return fakeSTS(arn), nil }
		got, err := whoRuns(context.Background())
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", arn, got, err)
		}
	}
}

// The catalogue that the command prints lists what it sends.
func TestOperatorCatalogue(t *testing.T) {
	var out, stderr bytes.Buffer
	if code := run(context.Background(), []string{"operator-catalogue", "--release", "1.2.3"}, &out, &stderr); code != 0 {
		t.Fatal(stderr.String())
	}
	for _, want := range []string{`"operator.open"`, `"operator.open.result"`, `"operator.rewrap"`, `"operator.rewrap.result"`, `"1.2.3"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %s", want)
		}
	}
	if _, err := operatorTable(); err != nil {
		t.Fatal(err)
	}
}
