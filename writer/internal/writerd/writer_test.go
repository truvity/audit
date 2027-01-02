package writerd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"atoom.id/common/refusal"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	audit "github.com/truvity/audit/emitter"
)

func TestMain(m *testing.M) {
	// The writer logs what it refuses and what it adopts; the tests read the blob, not the log.
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// ---- helpers

// emitterOf makes the records the way an actor does: with the emitter library. Nothing is sent; the test pushes the
// message to the fake transport, which names the emitter key@dev.
func emitterOf(t *testing.T, _ *env) *audit.Emitter {
	t.Helper()
	// Record builds a message without a transport; the library requires one to be configured, so give it the fake's.
	em, err := audit.New(audit.Config{Product: testProject, Component: "key", Scope: testScope, Release: "0.0.0-dev", Transport: dummyTransport{}, Table: openAuditTable(t)})
	if err != nil {
		t.Fatal(err)
	}
	return em
}

type message struct {
	uid string
	rec []byte
}

// newMessage builds the message of a key.sign event of the tenant ("" for none).
func newMessage(t *testing.T, em *audit.Emitter, action, tenant string) message {
	t.Helper()
	rec, uid, err := em.Record(context.Background(), audit.Event{
		Action: audit.Action{Name: action, ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"},
		Status: audit.StatusSuccess, Tenant: tenant, Caller: "signer", Operation: "Sign",
	})
	if err != nil {
		t.Fatal(err)
	}
	return message{uid, rec}
}

func (e *env) push(m message) {
	e.tr.push(&transportv1alpha1.Message{Id: m.uid, Payload: m.rec})
}

// logEntries reads every entry of the audit log from its files, in order.
func logEntries(t *testing.T, dir string) []map[string]any {
	t.Helper()
	cp, err := os.ReadFile(filepath.Join(dir, "checkpoint")) //nolint:gosec // a test directory
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(cp), "\n")
	size, err := strconv.ParseInt(lines[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for n := int64(0); n*tileWidth < size; n++ {
		w := int(min(tileWidth, size-n*tileWidth))
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(tilePath(-1, n, w)))) //nolint:gosec // a test directory
		if err != nil {
			t.Fatal(err)
		}
		es, err := parseBundle(b)
		if err != nil || len(es) != w {
			t.Fatalf("bundle %d: %v (%d entries, want %d)", n, err, len(es), w)
		}
		for _, e := range es {
			var m map[string]any
			if err := json.Unmarshal(e, &m); err != nil {
				t.Fatal(err)
			}
			out = append(out, m)
		}
	}
	if int64(len(out)) != size {
		t.Fatalf("read %d entries, the checkpoint says %d", len(out), size)
	}
	return out
}

func recordEntries(es []map[string]any) []map[string]any {
	var out []map[string]any
	for _, e := range es {
		if e["entry"] == entryRecord {
			out = append(out, e)
		}
	}
	return out
}

// openEntry opens the sealed record of a record entry and returns the plaintext.
func openEntry(t *testing.T, e *env, entry map[string]any) []byte {
	t.Helper()
	md := entry["metadata"].(map[string]any)
	sealed, err := base64.StdEncoding.DecodeString(entry["sealed"].(string))
	if err != nil {
		t.Fatal(err)
	}
	tenant, _ := md["tenant_uid"].(string)
	pt, err := e.key.open(sealed, tenant, SealKind, SealID(testProject, "audit", "main", md["uid"].(string)))
	if err != nil {
		t.Fatalf("the record does not open at its address: %v", err)
	}
	return pt
}

// ---- tests

// verifies: REQ-SEC-018, REQ-AUDIT-055, REQ-AUDIT-087, REQ-AUDIT-222, REQ-AUDIT-223
func TestWriterWritesALogThatVerifies(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	r := e.start()

	want := []message{
		newMessage(t, em, "key.sign", "acme"),
		newMessage(t, em, "key.sign", "globex"),
		newMessage(t, em, "store.start", ""), // no tenant: the scope's own
		newMessage(t, em, "key.sign", "acme"),
	}
	for _, m := range want {
		e.push(m)
	}
	wait(t, "the first messages to be acknowledged", func() bool { return e.tr.ackedCount() == len(want) })

	// A second life of the writer carries on the same log, from its state.
	_ = r.stop(t)
	more := []message{newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "globex")}
	e.start()
	for _, m := range more {
		e.push(m)
	}
	want = append(want, more...)
	wait(t, "the later messages to be acknowledged", func() bool { return e.tr.ackedCount() == len(want) })

	out := e.mustVerify(t)
	if !strings.Contains(out, "ok: "+testOrigin) {
		t.Fatalf("output = %q", out)
	}

	es := logEntries(t, e.logDir())
	recs := recordEntries(es)
	if len(recs) != len(want) {
		t.Fatalf("%d record entries, want %d", len(recs), len(want))
	}
	for i, m := range want {
		entry := recs[i]
		if got := openEntry(t, e, entry); !bytes.Equal(got, m.rec) {
			t.Fatalf("record %d: the opened bytes are not the bytes the emitter made", i)
		}
		md := entry["metadata"].(map[string]any)
		if md["uid"] != m.uid {
			t.Fatalf("record %d: envelope uid %v, want %s", i, md["uid"], m.uid)
		}
		if _, leaked := entry["unmapped"]; leaked {
			t.Fatal("the envelope holds a field of the record's body")
		}
		w := entry["writer"].(map[string]any)
		if w["instance"] != "node-1" || w["recorded_at"].(float64) <= 0 {
			t.Fatalf("writer stamps = %v", w)
		}
	}
	// A record with no tenant names none in its envelope, and is sealed under the scope's own evidence key, the seal scope that
	// is empty (record 0025).
	if got, named := recs[2]["metadata"].(map[string]any)["tenant_uid"]; named {
		t.Fatalf("the envelope of a tenantless record names tenant %v", got)
	}
	if got := recs[0]["metadata"].(map[string]any)["tenant_uid"]; got != "acme" {
		t.Fatalf("tenant = %v", got)
	}
	// Every batch ends with a seal entry in clear.
	var seals int
	for _, en := range es {
		if en["entry"] == entrySeal {
			seals++
			if en["clock"].(map[string]any)["observed"] != true {
				t.Fatalf("the seal entry holds no clock observation: %v", en)
			}
		}
	}
	if seals < 2 || int64(len(es)) != int64(len(want)+seals) {
		t.Fatalf("%d seal entries among %d entries for %d records", seals, len(es), len(want))
	}
	// A record sealed for one tenant does not open as another's (0029: bound to the tenant).
	sealed, _ := base64.StdEncoding.DecodeString(recs[0]["sealed"].(string))
	if _, err := e.key.open(sealed, "globex", SealKind, SealID(testProject, "audit", "main", want[0].uid)); err == nil {
		t.Fatal("a record opened under another tenant")
	}

	// The writer presented no grant: the seal host admits it by who it is (audit's record 0020).
	for _, c := range e.key.sealCalls() {
		if c.purpose != "evidence" {
			t.Fatalf("a Seal of purpose %q", c.purpose)
		}
	}
}

// flakyTransport is the transport of an emitter whose spool is full while down is set: it refuses, and keeps every
// message it was handed.
type flakyTransport struct {
	transportv1alpha1connect.TransportServiceClient
	down bool
	got  []*transportv1alpha1.EmitRequest
}

func (f *flakyTransport) Emit(_ context.Context, r *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	f.got = append(f.got, r.Msg)
	if f.down {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("spool full"))
	}
	return connect.NewResponse(&transportv1alpha1.EmitResponse{}), nil
}

// A record that carries the count of lost facts (unmapped.<product>.lost, 0030 "The sluis fields") is a record like any
// other for the writer: its bytes are canonical, it is sealed and stored unchanged, its hash is the hash of those bytes,
// and the log, with the record in it, verifies.
//
// verifies: REQ-AUDIT-186, REQ-AUDIT-004
func TestARecordThatCarriesTheCountOfLostFactsIsWrittenUnchangedAndTheLogVerifies(t *testing.T) {
	e := newEnv(t)
	e.start()
	ft := &flakyTransport{down: true}
	em, err := audit.New(audit.Config{Product: testProject, Component: "key", Scope: testScope, Release: "0.0.0-dev", Transport: ft, Table: openAuditTable(t)})
	if err != nil {
		t.Fatal(err)
	}
	ev := audit.Event{Action: audit.Action{Name: "key.sign", ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"}, Status: audit.StatusSuccess, Tenant: "acme", Caller: "signer", Operation: "Sign"}
	for range 2 {
		if err := em.Emit(context.Background(), ev); err == nil {
			t.Fatal("the full spool took a message")
		}
	}
	ft.down = false
	if err := em.Emit(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	// Only the message the transport took reaches the writer; the two refused ones are the lost facts.
	took := ft.got[2].GetMessage()
	e.push(message{took.GetId(), took.GetPayload()})
	wait(t, "the message to be acknowledged", func() bool { return e.tr.ackedCount() == 1 })

	e.mustVerify(t)
	recs := recordEntries(logEntries(t, e.logDir()))
	if len(recs) != 1 {
		t.Fatalf("%d record entries, want 1", len(recs))
	}
	got := openEntry(t, e, recs[0])
	if !bytes.Equal(got, took.GetPayload()) {
		t.Fatal("the stored bytes are not the bytes the emitter made")
	}
	var rec struct {
		Unmapped struct {
			Example struct {
				Lost struct {
					Process      string
					Total, Since int64
				} `json:"lost"`
			} `json:"example"`
		} `json:"unmapped"`
	}
	if err := json.Unmarshal(got, &rec); err != nil {
		t.Fatal(err)
	}
	if l := rec.Unmapped.Example.Lost; l.Total != 2 || l.Since == 0 || len(l.Process) != 16 {
		t.Fatalf("lost = %+v, want a total of 2, the time of the first and a process", l)
	}
}

// verifies: REQ-AUDIT-047
func TestBatchClosesAt256Messages(t *testing.T) {
	e := newEnv(t)
	e.cfg.BatchWindow = time.Hour // only the count can close the batch
	em := emitterOf(t, e)
	e.start()
	for range 300 {
		e.push(newMessage(t, em, "key.sign", "acme"))
	}
	wait(t, "the first 256 to be acknowledged", func() bool { return e.tr.ackedCount() == 256 })
	time.Sleep(200 * time.Millisecond)
	if n := e.tr.ackedCount(); n != 256 {
		t.Fatalf("%d acknowledged, want 256: the rest waits for its window", n)
	}
	es := logEntries(t, e.logDir())
	if len(es) != 257 || es[256]["entry"] != entrySeal || es[256]["records"].(float64) != 256 {
		t.Fatalf("the first batch is %d entries, want 256 records and a seal entry", len(es))
	}
	e.mustVerify(t)
}

// verifies: REQ-AUDIT-047
func TestBatchClosesAfterTheWindow(t *testing.T) {
	e := newEnv(t)
	e.cfg.BatchWindow = 300 * time.Millisecond
	em := emitterOf(t, e)
	e.start()
	start := time.Now()
	e.push(newMessage(t, em, "key.sign", "acme"))
	wait(t, "the message to be acknowledged", func() bool { return e.tr.ackedCount() == 1 })
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Fatalf("the batch closed after %v, before its window", d)
	}
	e.mustVerify(t)
}

// verifies: REQ-SEC-018
func TestManyBatchesCrossBundleAndTileBoundaries(t *testing.T) {
	e := newEnv(t)
	e.cfg.BatchMax = 100
	em := emitterOf(t, e)
	e.start()
	const n = 700
	for range n {
		e.push(newMessage(t, em, "key.sign", "acme"))
	}
	wait(t, "all messages", func() bool { return e.tr.ackedCount() == n })
	out := e.mustVerify(t)
	if !strings.Contains(out, "root") {
		t.Fatalf("output = %q", out)
	}
	es := logEntries(t, e.logDir())
	if got := len(recordEntries(es)); got != n {
		t.Fatalf("%d record entries, want %d", got, n)
	}
	// The tree reaches the second level of tiles, and the verifier reads it: a changed hash of tile/1 is refused.
	l1 := filepath.Join(e.logDir(), filepath.FromSlash(tilePath(1, 0, len(es)>>tileHeight)))
	b, err := os.ReadFile(l1) //nolint:gosec // a test directory
	if err != nil {
		t.Fatalf("no hash tile of level 1: %v", err)
	}
	b[0] ^= 1
	if err := os.WriteFile(l1, b, 0o600); err != nil { //nolint:gosec // a test directory
		t.Fatal(err)
	}
	if out, err := verifyLog(e.logDir(), e.verifier()); err == nil || !strings.Contains(err.Error(), "tile/1/") {
		t.Fatalf("a changed tile of level 1: %v, %q", err, out)
	}
}

// verifies: REQ-AUDIT-034
func TestDuplicatesAreDropped(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.start()
	a := newMessage(t, em, "key.sign", "acme")
	b := newMessage(t, em, "key.sign", "acme")
	e.push(a)
	e.push(a) // twice in one batch
	e.push(b)
	wait(t, "the first three", func() bool { return e.tr.ackedCount() == 3 })
	e.push(a) // again, after it is sealed
	wait(t, "the repeat", func() bool { return e.tr.ackedCount() == 4 })

	recs := recordEntries(logEntries(t, e.logDir()))
	if len(recs) != 2 {
		t.Fatalf("%d record entries, want 2", len(recs))
	}
	e.mustVerify(t)
}

func TestWriteOrderAndAckAfterDurability(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.start()
	for range 3 {
		e.push(newMessage(t, em, "key.sign", "acme"))
	}
	wait(t, "the batch", func() bool { return e.tr.ackedCount() == 3 })

	lastTile := -1
	for i, s := range e.ev.all() {
		if strings.HasPrefix(s, "blob.create:audit/main/tile/") {
			lastTile = i
		}
	}
	cp := e.ev.index("blob.create:audit/main/checkpoints/", 0)
	st := e.ev.index("blob.put:state/writer-state", 0)
	sign := e.ev.index("key.sign", 0)
	ptr := e.ev.index("blob.put:audit/main/checkpoint", 0)
	ack := e.ev.index("transport.ack", 0)
	if lastTile < 0 || cp < 0 || st < 0 || ptr < 0 || ack < 0 || sign < 0 {
		t.Fatalf("events missing: %v", e.ev.all())
	}
	// The state is put before the seal port is asked to sign, so a writer that loses the put never signs.
	if lastTile >= st || st >= sign || sign >= cp || cp >= ptr || ptr >= ack {
		t.Fatalf("order is not tiles, state, signature, checkpoint, pointer, ack: %v", e.ev.all())
	}
	// Bundles come before hash tiles (an object that holds a hash always has its entries behind it).
	firstHash := -1
	lastBundle := -1
	for i, s := range e.ev.all() {
		if strings.HasPrefix(s, "blob.create:audit/main/tile/entries/") {
			lastBundle = i
		} else if strings.HasPrefix(s, "blob.create:audit/main/tile/") && firstHash < 0 {
			firstHash = i
		}
	}
	if lastBundle > firstHash {
		t.Fatalf("a hash tile was written before the last bundle: %v", e.ev.all())
	}
}

// verifies: REQ-SEC-018, REQ-AUDIT-014
func TestNothingIsAcknowledgedWhenTheCheckpointFails(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.key.failSign = connect.NewError(connect.CodeUnavailable, errors.New("the seal host is down"))
	r := e.start()
	e.push(newMessage(t, em, "key.sign", "acme"))
	// The writer stops: it began a write, so its next start recovers.
	if err := r.result(t); !errors.As(err, new(*fatalError)) {
		t.Fatalf("Run returned %v, want a fatal error", err)
	}
	if n := e.tr.ackedCount(); n != 0 {
		t.Fatalf("%d acknowledged without a checkpoint", n)
	}
	if e.tr.pendingCount() != 1 {
		t.Fatal("the message is no longer pending")
	}
}

// openQuarantine opens the sealed message of a quarantine object.
func openQuarantine(t *testing.T, e *env, path string) (map[string]any, *transportv1alpha1.Message) {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // a test path under a temporary directory
	if err != nil {
		t.Fatal(err)
	}
	var rep map[string]any
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	env, err := base64.StdEncoding.DecodeString(rep["sealed"].(string))
	if err != nil {
		t.Fatal(err)
	}
	tenant, _ := rep["tenant"].(string)
	pt, err := e.key.open(env, tenant, quarantineKind, SealID(testProject, "quarantine", "main", rep["sha384"].(string)))
	if err != nil {
		t.Fatalf("the quarantined message does not open at its address: %v", err)
	}
	var m transportv1alpha1.Message
	if err := proto.Unmarshal(pt, &m); err != nil {
		t.Fatal(err)
	}
	return rep, &m
}

func TestAnUnknownActionIsQuarantinedSealedAndReported(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.start()

	bad := newMessage(t, em, "key.nothing", "acme") // not in the catalogue
	e.push(bad)
	wait(t, "the refusal to be acknowledged", func() bool { return e.tr.ackedCount() == 1 })

	reports, err := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	if err != nil || len(reports) != 1 {
		t.Fatalf("reports = %v (%v)", reports, err)
	}
	b, err := os.ReadFile(reports[0])
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("key.nothing")) || bytes.Contains(b, []byte(bad.uid+bad.uid)) {
		t.Fatalf("the object repeats the record in clear: %s", b)
	}
	rep, m := openQuarantine(t, e, reports[0])
	if rep["reason"] != reasonAction || rep["path"] != "metadata.event_code" || rep["uid"] != bad.uid ||
		rep["emitter"] != "key@dev" || rep["tenant"] != "acme" {
		t.Fatalf("report = %s", b)
	}
	// Not lost: an operator who may open the tenant's evidence gets the bytes the emitter made.
	if !bytes.Equal(m.GetPayload(), bad.rec) || m.GetId() != bad.uid {
		t.Fatal("the quarantined message is not the message that was delivered")
	}
	// The seal was made under the evidence key of that tenant.
	if c := e.key.sealCalls(); len(c) != 1 || c[0].purpose != "evidence" || c[0].tenant != "acme" || c[0].kind != quarantineKind {
		t.Fatalf("seals = %+v, want one under acme's evidence key", c)
	}
	// The batch that only refused is sealed: the log is not silent about it (see seal_entry_test.go).
	if seals := sealEntries(logEntries(t, e.logDir())); len(seals) != 1 || seals[0]["records"] != float64(0) || seals[0]["refused"] != float64(1) {
		t.Fatalf("seal entries = %v, want one with 0 records and 1 refused", seals)
	}

	// A good record after it is sealed, and the log verifies.
	good := newMessage(t, em, "key.sign", "acme")
	e.push(good)
	wait(t, "the good record", func() bool { return e.tr.ackedCount() == 2 })
	recs := recordEntries(logEntries(t, e.logDir()))
	if len(recs) != 1 || recs[0]["metadata"].(map[string]any)["uid"] != good.uid {
		t.Fatalf("entries = %v", recs)
	}
	e.mustVerify(t)
}

// A payload that begins with 0x01 is the envelope of a message that carries usage (record 0022). A usage part that fails its
// checks is refused with the reason usage, and the message is kept whole. The record inside it is read with the emitter module's
// SplitPayload, so that the quarantined copy is sealed under the evidence key of the tenant the record names. The cases of the
// checks are in usage_test.go.
func TestAMessageWithAMalformedUsagePartIsQuarantinedWithIt(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.start()
	m := newMessage(t, em, "key.sign", "globex")
	payload, err := audit.EncodePayload(m.rec, [][]byte{[]byte(`{"id":"x/0"}`)})
	if err != nil {
		t.Fatal(err)
	}
	e.tr.push(&transportv1alpha1.Message{Id: m.uid, Payload: payload})
	wait(t, "the message to be acknowledged", func() bool { return e.tr.ackedCount() == 1 })
	reports, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	if len(reports) != 1 {
		t.Fatalf("reports = %v", reports)
	}
	rep, got := openQuarantine(t, e, reports[0])
	if rep["reason"] != reasonUsage || rep["path"] != "usage[0].specversion" || rep["tenant"] != "globex" || !bytes.Equal(got.GetPayload(), payload) {
		t.Fatalf("report = %v, message = %v", rep, got)
	}
	if e.key.sealCount() != 1 {
		t.Fatal("the record was sealed into the log as well")
	}
}

// A payload that is neither a bare record nor an envelope, an empty one included, is no message of an emitter: it is refused as
// canonical, and kept under the scope's own evidence key.
func TestAPayloadThatIsNeitherARecordNorAnEnvelopeIsRefusedAsCanonical(t *testing.T) {
	e := newEnv(t)
	e.start()
	e.tr.push(&transportv1alpha1.Message{Id: "u1", Payload: []byte("\x02{}")})
	e.tr.push(&transportv1alpha1.Message{Id: "u2", Payload: []byte(" {}")})
	wait(t, "the messages to be acknowledged", func() bool { return e.tr.ackedCount() == 2 })
	reports, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	if len(reports) != 2 {
		t.Fatalf("reports = %v", reports)
	}
	for _, r := range reports {
		rep, _ := openQuarantine(t, e, r)
		if _, named := rep["tenant"]; named || rep["reason"] != reasonCanonical || rep["path"] != "record" {
			t.Fatalf("report = %v", rep)
		}
	}
}

// verifies: REQ-AUDIT-223
func TestAMessageWithoutAReadableTenantIsQuarantinedUnderTheScopesOwnKey(t *testing.T) {
	e := newEnv(t)
	e.start()
	e.tr.push(&transportv1alpha1.Message{Id: "u1", Payload: []byte("{not json")})
	wait(t, "the message to be acknowledged", func() bool { return e.tr.ackedCount() == 1 })
	reports, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	if len(reports) != 1 {
		t.Fatalf("reports = %v", reports)
	}
	rep, got := openQuarantine(t, e, reports[0])
	if _, named := rep["tenant"]; named || rep["reason"] != reasonCanonical || string(got.GetPayload()) != "{not json" {
		t.Fatalf("report = %v", rep)
	}
	if c := e.key.sealCalls(); len(c) != 1 || c[0].tenant != "" || c[0].address[1] != NoTenant {
		t.Fatalf("seals = %+v, want one under the scope's own evidence key", c)
	}
}

func TestNothingIsAcknowledgedWhenAQuarantineCannotBeSealed(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.key.setFailSeal(refusal.New(connect.CodePermissionDenied, "rule", ""))
	e.start()
	e.push(newMessage(t, em, "key.nothing", "acme"))
	wait(t, "the seal port to be asked", func() bool { return len(e.key.sealCalls()) > 0 })
	time.Sleep(200 * time.Millisecond)
	if e.tr.ackedCount() != 0 {
		t.Fatal("a refused message was acknowledged without being kept")
	}
	if g, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "*")); len(g) != 0 {
		t.Fatal("a quarantine object was written without a seal")
	}
}

// verifies: REQ-AUDIT-047
func TestAnIdleLogSignsNothing(t *testing.T) {
	e := newEnv(t)
	e.start()
	time.Sleep(500 * time.Millisecond) // several windows
	if i := e.ev.index("key.sign", 0); i >= 0 {
		t.Fatalf("an idle writer asked for a signature: %v", e.ev.all())
	}
	if _, err := os.Stat(filepath.Join(e.logDir(), "checkpoint")); err == nil {
		t.Fatal("an idle writer made a checkpoint")
	}
}

// The seal host refuses the writer (its rules do not admit it, or it is locked): nothing is sealed, written or
// acknowledged, and the message is sealed once the seal host takes the writer again.
func TestWithoutASealNothingIsWrittenOrAcknowledged(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.key.setFailSeal(refusal.New(connect.CodePermissionDenied, "rule", ""))
	e.start()
	e.push(newMessage(t, em, "key.sign", "acme"))
	wait(t, "the seal port to be asked", func() bool { return len(e.key.sealCalls()) > 0 })
	time.Sleep(200 * time.Millisecond)
	if e.key.sealCount() != 0 || e.tr.ackedCount() != 0 {
		t.Fatalf("sealed %d, acknowledged %d, while the seal host refused", e.key.sealCount(), e.tr.ackedCount())
	}
	if _, err := os.Stat(filepath.Join(e.root, "audit")); err == nil {
		t.Fatal("the log was written without a seal")
	}
	// The seal host takes the writer again: the stream is opened again, the message is delivered again and sealed.
	e.key.setFailSeal(nil)
	wait(t, "the message to be sealed after the retry", func() bool { return e.tr.ackedCount() == 1 })
	e.mustVerify(t)
}

// The seal host has an unfinished import of wraps (unavailable, importing): nothing is wrong with a message, so none is
// put into the quarantine or acknowledged, and it is sealed once the import has ended.
func TestWhileTheSealHostImportsTheWriterWaitsAndQuarantinesNothing(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.key.setFailSeal(refusal.New(connect.CodeUnavailable, "importing", ""))
	e.start()
	e.push(newMessage(t, em, "key.sign", "acme"))
	wait(t, "the seal port to be asked twice", func() bool { return len(e.key.sealCalls()) > 1 })
	if e.tr.ackedCount() != 0 || quarantined(t, e) != 0 {
		t.Fatalf("acknowledged %d, quarantined %d, while the seal host imports", e.tr.ackedCount(), quarantined(t, e))
	}
	e.key.setFailSeal(nil)
	wait(t, "the message to be sealed after the import", func() bool { return e.tr.ackedCount() == 1 })
	if n := quarantined(t, e); n != 0 {
		t.Fatalf("quarantined %d", n)
	}
	e.mustVerify(t)
}

// verifies: REQ-AUDIT-007, REQ-AUDIT-050, REQ-ISO-022
func TestASecondWriterCannotFork(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	em := emitterOf(t, e)
	e.start()
	e.push(newMessage(t, em, "key.sign", "acme"))
	wait(t, "the first batch", func() bool { return e.tr.ackedCount() == 1 })

	// B starts from the same state as the running writer A.
	b := e.writer()
	if err := b.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.recover(ctx); err != nil {
		t.Fatal(err)
	}

	// A seals another batch. B, which still holds the old state, then tries a batch of the same width: the same
	// bundle path with other bytes, and create-if-absent refuses it.
	e.push(newMessage(t, em, "key.sign", "acme"))
	wait(t, "the second batch", func() bool { return e.tr.ackedCount() == 2 })
	before := e.mustVerify(t)

	m := newMessage(t, em, "key.sign", "acme")
	err := b.processBatch(ctx, []*transportv1alpha1.Delivery{{DeliveryId: 99, Emitter: "key@dev",
		Message: &transportv1alpha1.Message{Id: m.uid, Payload: m.rec}}})
	var fatal *fatalError
	if !errors.As(err, &fatal) || !errors.Is(err, ErrFence) {
		t.Fatalf("B's batch = %v, want a fatal refusal of the fence", err)
	}
	if after := e.mustVerify(t); after != before {
		t.Fatalf("the log changed: %q then %q", before, after)
	}

	// A batch of another width gets past the bundles; the conditional put of the state then loses.
	c := e.writer()
	if err := c.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.recover(ctx); err != nil {
		t.Fatal(err)
	}
	e.push(newMessage(t, em, "key.sign", "acme"))
	wait(t, "the third batch", func() bool { return e.tr.ackedCount() == 3 })
	stateBefore, _ := os.ReadFile(filepath.Join(e.root, "state", "writer-state"))
	var ds []*transportv1alpha1.Delivery
	for i := range 3 {
		m := newMessage(t, em, "key.sign", "acme")
		ds = append(ds, &transportv1alpha1.Delivery{DeliveryId: uint64(100 + i), Emitter: "key@dev",
			Message: &transportv1alpha1.Message{Id: m.uid, Payload: m.rec}})
	}
	err = c.processBatch(ctx, ds)
	if !errors.Is(err, ErrFence) {
		t.Fatalf("C's batch = %v, want a refusal of the fence", err)
	}
	if stateAfter, _ := os.ReadFile(filepath.Join(e.root, "state", "writer-state")); !bytes.Equal(stateBefore, stateAfter) {
		t.Fatal("a stale writer changed the state")
	}
	if n := e.tr.ackedCount(); n != 3 {
		t.Fatalf("%d acknowledged; the stale writers acknowledged nothing", n)
	}
	// The writer that lost the put never signed: no checkpoint of a fork is in the log.
	e.mustVerify(t)
	if n := len(e.ev.all()); n == 0 {
		t.Fatal("no events")
	}
	signs := 0
	for _, s := range e.ev.all() {
		if s == "key.sign" {
			signs++
		}
	}
	if cps, _ := filepath.Glob(filepath.Join(e.logDir(), "checkpoints", "*")); len(cps) != signs {
		t.Fatalf("%d checkpoints for %d signatures", len(cps), signs)
	}
}

// crashOnce makes the first operation that matches fail, as if the blob went away, and returns the hook.
func crashOnce(match func(op, p string) bool) func(op, p string) error {
	var once sync.Once
	return func(op, p string) error {
		var err error
		if match(op, p) {
			once.Do(func() { err = connect.NewError(connect.CodeUnavailable, errors.New("the blob went away")) })
		}
		return err
	}
}

// verifies: REQ-AUDIT-094
func TestACrashBetweenTheBundlesAndTheStateIsAdopted(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.blob.before = crashOnce(func(op, p string) bool { return op == "put" && strings.HasSuffix(p, "writer-state") })
	r := e.start()
	msgs := []message{newMessage(t, em, "key.sign", "acme"), newMessage(t, em, "key.sign", "globex")}
	for _, m := range msgs {
		e.push(m)
	}
	if err := r.result(t); !errors.As(err, new(*fatalError)) {
		t.Fatalf("Run returned %v, want a fatal error", err)
	}
	if e.tr.ackedCount() != 0 {
		t.Fatal("something was acknowledged before its checkpoint")
	}
	if e.ev.index("key.sign", 0) >= 0 {
		t.Fatal("the seal port signed before the state was put")
	}

	// The next start finds the bundles and no state. The same entries cannot be created again with other
	// contents, so they are adopted; the transport delivers the messages again and they are dropped as repeats.
	e.start()
	wait(t, "the messages to be acknowledged after the restart", func() bool { return e.tr.ackedCount() == len(msgs) })
	e.mustVerify(t)
	recs := recordEntries(logEntries(t, e.logDir()))
	if len(recs) != len(msgs) {
		t.Fatalf("%d record entries, want %d, each once", len(recs), len(msgs))
	}
	for i, m := range msgs {
		if recs[i]["metadata"].(map[string]any)["uid"] != m.uid {
			t.Fatalf("entry %d is not message %d", i, i)
		}
	}
}

// verifies: REQ-SEC-018, REQ-AUDIT-094
func TestACrashBetweenTheStateAndTheCheckpointIsFinished(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.blob.before = crashOnce(func(op, p string) bool { return op == "create" && strings.Contains(p, "checkpoints/") })
	r := e.start()
	m := newMessage(t, em, "key.sign", "acme")
	e.push(m)
	if err := r.result(t); !errors.As(err, new(*fatalError)) {
		t.Fatalf("Run returned %v, want a fatal error", err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "state", "writer-state")); err != nil {
		t.Fatalf("the state was not committed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.logDir(), "checkpoints")); err == nil {
		t.Fatal("a checkpoint exists")
	}
	if e.tr.ackedCount() != 0 {
		t.Fatal("acknowledged without a checkpoint")
	}
	// The state is the commit: the next start signs the checkpoint that is missing instead of refusing.
	e.start()
	wait(t, "the message to be acknowledged", func() bool { return e.tr.ackedCount() == 1 })
	e.mustVerify(t)
	if recs := recordEntries(logEntries(t, e.logDir())); len(recs) != 1 {
		t.Fatalf("%d record entries, want 1", len(recs))
	}
}

func TestStartRefusesWithoutItsDocuments(t *testing.T) {
	for kind, drop := range map[string]func(*fakeDocs){
		"audit-log":       func(d *fakeDocs) { d.log = nil },
		"audit-catalogue": func(d *fakeDocs) { d.cat = nil },
	} {
		t.Run(kind, func(t *testing.T) {
			e := newEnv(t)
			drop(e.docs)
			if err := e.writer().Init(context.Background()); err == nil {
				t.Fatal("started without " + kind)
			}
		})
	}
}

// The writer serves the scope and the project of its flags, and starts on no AuditLog that names others (audit's record
// 0020: the AuditLog names the scope, which the writer checks against its flag).
//
// verifies: REQ-AUDIT-221
func TestStartRefusesTheDocumentsOfAnotherScopeOrProject(t *testing.T) {
	for name, edit := range map[string]func(*AuditLog){
		"another scope":   func(l *AuditLog) { l.Scope = "prod" },
		"no scope":        func(l *AuditLog) { l.Scope = "" },
		"another project": func(l *AuditLog) { l.Project = "billing" },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			edit(e.docs.log)
			if err := e.writer().Init(context.Background()); err == nil {
				t.Fatal("started on it")
			}
		})
	}
}

// verifies: REQ-SEC-018
func TestACheckpointOfAnotherKeyIsRefusedAtStart(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	e.start()
	e.push(newMessage(t, em, "key.sign", "acme"))
	wait(t, "the batch", func() bool { return e.tr.ackedCount() == 1 })

	// A writer whose key is another cannot take the log over: the committed checkpoint does not verify.
	other := newEnv(t)
	other.root = e.root
	other.blob.root = e.root
	other.cfg.Blob = e.blob
	s := other.writer()
	if err := s.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.recover(context.Background()); !errors.Is(err, ErrFence) {
		t.Fatalf("recover = %v, want a refusal of the fence", err)
	}
}

// verifies: REQ-SEC-018
func TestAMovedPointerStopsTheWriter(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	r := e.start()
	e.push(newMessage(t, em, "key.sign", "acme"))
	wait(t, "the first batch", func() bool { return e.tr.ackedCount() == 1 })

	// Another writer moves the pointer.
	b := e.writer()
	ptr := "audit/main/checkpoint"
	have, etag, err := b.blob.get(context.Background(), ptr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.blob.put(context.Background(), ptr, append(have, 'x'), etag); err != nil {
		t.Fatal(err)
	}

	e.push(newMessage(t, em, "key.sign", "acme"))
	if err := r.result(t); !errors.Is(err, ErrFence) {
		t.Fatalf("Run returned %v, want a refusal of the fence", err)
	}
	if e.tr.ackedCount() != 1 {
		t.Fatal("a batch was acknowledged after the pointer was lost")
	}
}
