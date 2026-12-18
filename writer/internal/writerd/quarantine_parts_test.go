package writerd

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	atoomseal "github.com/truvity/atoom/blocks/seal"
	transportv1alpha1 "github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1"
)

// The writer cuts a refused message at the seal block's own limit, so a part is never refused for its size.
func TestQuarantinePartIsTheSealLimit(t *testing.T) {
	if quarantinePart != atoomseal.MaxValue {
		t.Fatalf("quarantinePart = %d, want atoom's seal.MaxValue %d", quarantinePart, atoomseal.MaxValue)
	}
}

// refusedOfSize is a message that the writer refuses as canonical (its payload begins with a space) and whose deterministic
// encoding is exactly size bytes.
func refusedOfSize(t *testing.T, uid string, size int) *transportv1alpha1.Message {
	t.Helper()
	m := &transportv1alpha1.Message{Id: uid}
	n := size
	for range 4 { // the length prefix of the payload grows with it; a few rounds settle it
		m.Payload = append([]byte(" "), bytes.Repeat([]byte("x"), max(n-1, 0))...)
		n += size - proto.Size(m)
	}
	if got := proto.Size(m); got != size {
		t.Fatalf("a message of %d bytes was asked for, got %d", size, got)
	}
	return m
}

// quarantineReports is the report objects of the environment: the files directly below quarantine/, not the parts below
// quarantine/parts/.
func quarantineReports(t *testing.T, e *env) []string {
	t.Helper()
	all, err := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
	if err != nil {
		t.Fatal(err)
	}
	var reports []string
	for _, p := range all {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			reports = append(reports, p)
		}
	}
	return reports
}

// quarantinedBytes reads the one quarantine report of the environment, opens what it seals and returns the report and the message's
// bytes: the one envelope of "sealed", or the part objects that "parts" lists, opened each at its own address and joined in order.
// It fails the test on a part out of order, a part object missing or extra, or a part whose size or SHA-384 is not the report's.
func quarantinedBytes(t *testing.T, e *env) (map[string]any, []byte) {
	t.Helper()
	reports := quarantineReports(t, e)
	if len(reports) != 1 {
		t.Fatalf("reports = %v", reports)
	}
	b, err := os.ReadFile(reports[0])
	if err != nil {
		t.Fatal(err)
	}
	var rep map[string]any
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	if filepath.Base(reports[0]) != rep["sha384"] {
		t.Fatalf("the object %s is not named by the report's digest %v", reports[0], rep["sha384"])
	}
	tenant, _ := rep["tenant"].(string)
	id := SealID(testProject, "quarantine", "main", rep["sha384"].(string))
	open := func(env []byte, at string) []byte {
		t.Helper()
		pt, err := e.key.open(env, tenant, quarantineKind, at)
		if err != nil {
			t.Fatalf("an envelope of the quarantine does not open at %s: %v", at, err)
		}
		return pt
	}
	if sealed, one := rep["sealed"]; one {
		if _, both := rep["parts"]; both {
			t.Fatalf("the report has both sealed and parts: %s", b)
		}
		env, err := base64.StdEncoding.DecodeString(sealed.(string))
		if err != nil {
			t.Fatal(err)
		}
		return rep, open(env, id)
	}
	parts, ok := rep["parts"].([]any)
	if !ok || len(parts) < 2 {
		t.Fatalf("the report has neither sealed nor two parts or more: %s", b)
	}
	var whole []byte
	if objs, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "parts", rep["sha384"].(string), "*")); len(objs) != len(parts) {
		t.Fatalf("%d part objects, the report lists %d", len(objs), len(parts))
	}
	for i, p := range parts {
		part := p.(map[string]any)
		if part["n"] != float64(i) {
			t.Fatalf("part %d of the list is numbered %v", i, part["n"])
		}
		if _, inline := part["sealed"]; inline {
			t.Fatalf("part %d carries its envelope in the report", i)
		}
		env, err := os.ReadFile(filepath.Join(e.root, filepath.FromSlash(quarantinePartPath(rep["sha384"].(string), i))))
		if err != nil {
			t.Fatalf("part %d: %v", i, err)
		}
		pt := open(env, quarantinePartID(id, i))
		sum := sha512.Sum384(pt)
		if part["size"] != float64(len(pt)) || part["sha384"] != hex.EncodeToString(sum[:]) {
			t.Fatalf("part %d holds %d bytes, its entry says size %v and sha384 %v", i, len(pt), part["size"], part["sha384"])
		}
		whole = append(whole, pt...)
	}
	return rep, whole
}

// A refused message larger than one seal is kept whole: sealed in parts of the seal's limit at the addresses <id>/<n>, each part in
// an object of its own, listed in order in its one report, and joined they are the message, with the size and the SHA-384 the report
// holds. One of exactly the limit is still one seal. No object is much larger than one seal, so no blob driver's limit refuses it.
// verifies: REQ-AUDIT-286
func TestARefusedMessageLargerThanASealIsQuarantinedInParts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		size  int
		parts []int // the sizes of the parts; none for one seal
	}{
		{name: "exactly one seal", size: quarantinePart},
		{name: "one byte over", size: quarantinePart + 1, parts: []int{quarantinePart, 1}},
		{name: "several MiB", size: 3*quarantinePart + 17, parts: []int{quarantinePart, quarantinePart, quarantinePart, 17}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			em := emitterOf(t, e)
			e.start()
			sent := refusedOfSize(t, newMessage(t, em, "key.sign", "acme").uid, tc.size)
			e.tr.push(sent)
			wait(t, "the refusal to be acknowledged", func() bool { return e.tr.ackedCount() == 1 })

			rep, whole := quarantinedBytes(t, e)
			sum := sha512.Sum384(whole)
			if len(whole) != tc.size || rep["size"] != float64(tc.size) || rep["sha384"] != hex.EncodeToString(sum[:]) {
				t.Fatalf("joined: %d bytes; the report says size %v and sha384 %v", len(whole), rep["size"], rep["sha384"])
			}
			if rep["reason"] != reasonCanonical || rep["uid"] != sent.GetId() {
				t.Fatalf("report: reason %v, uid %v", rep["reason"], rep["uid"])
			}
			// Not lost: the joined bytes are the message the transport delivered.
			var m transportv1alpha1.Message
			if err := proto.Unmarshal(whole, &m); err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(&m, sent) {
				t.Fatal("the quarantined message is not the message that was delivered")
			}

			var got []int
			if parts, ok := rep["parts"].([]any); ok {
				for _, p := range parts {
					got = append(got, int(p.(map[string]any)["size"].(float64)))
				}
			}
			if !slices.Equal(got, tc.parts) {
				t.Fatalf("part sizes = %v, want %v", got, tc.parts)
			}
			// One Seal request for each part, or the one.
			var seals int
			for _, c := range e.key.sealCalls() {
				if c.kind == quarantineKind {
					seals++
				}
			}
			if want := max(len(tc.parts), 1); seals != want {
				t.Fatalf("%d quarantine seals, want %d", seals, want)
			}
			_ = filepath.WalkDir(filepath.Join(e.root, "quarantine"), func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				if fi, err := d.Info(); err == nil && fi.Size() > 2*quarantinePart {
					t.Errorf("%s holds %d bytes, more than two seals' worth", p, fi.Size())
				}
				return nil
			})
		})
	}
}

// A writer that stops after some parts are written and before the report gives the batch back, unacknowledged: no report names
// parts that are not all there. When the message comes again, the parts already written are kept, the missing ones and the report
// are written, and the message is whole.
// verifies: REQ-AUDIT-286
func TestARefusedMessageInPartsSurvivesAStopBeforeItsReport(t *testing.T) {
	e := newEnv(t)
	em := emitterOf(t, e)
	sent := refusedOfSize(t, newMessage(t, em, "key.sign", "acme").uid, 2*quarantinePart+5)
	d := func() []*transportv1alpha1.Delivery {
		return []*transportv1alpha1.Delivery{{DeliveryId: deliverySeq.Add(1), Emitter: "key@" + testScope, Message: sent}}
	}

	e.blob.before = crashOnce(func(op, p string) bool { return op == "create" && p == quarantinePartPath(digestOf(t, sent), 2) })
	if err := e.direct(t).processBatch(context.Background(), d()); err == nil {
		t.Fatal("the batch was taken although its last part was not written")
	}
	e.blob.before = nil
	if r := quarantineReports(t, e); len(r) != 0 {
		t.Fatalf("a report was written before all its parts: %v", r)
	}
	if objs, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "parts", digestOf(t, sent), "*")); len(objs) != 2 {
		t.Fatalf("part objects after the stop = %v, want parts 0 and 1", objs)
	}

	if err := e.direct(t).processBatch(context.Background(), d()); err != nil {
		t.Fatalf("the message delivered again: %v", err)
	}
	_, whole := quarantinedBytes(t, e)
	var m transportv1alpha1.Message
	if err := proto.Unmarshal(whole, &m); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(&m, sent) {
		t.Fatal("the message is not whole after it came again")
	}
}

// digestOf is the SHA-384 of a message's deterministic encoding, lower-case hex: the name of its quarantine report.
func digestOf(t *testing.T, m *transportv1alpha1.Message) string {
	t.Helper()
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum384(raw)
	return hex.EncodeToString(sum[:])
}
