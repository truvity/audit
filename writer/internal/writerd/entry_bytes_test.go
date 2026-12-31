package writerd

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"testing"

	audit "github.com/truvity/audit/emitter"
	"golang.org/x/mod/sumdb/tlog"
)

// The bytes of an entry are a format that readers of ten years from now depend on (docs/reference/record-format.md, "The bytes of an
// entry"). testdata/entry-vectors.json holds one example of each kind, with the data key that opens the sealed ones. A change of the
// writer that changes a byte fails here. Do not make the vectors again to get past a failure: a log that exists keeps its bytes, so a
// changed entry needs a decision record.
//
// To add a vector: go test ./internal/writerd -run TestTheBytesOfAnEntry -write-entry-vectors, and read the diff: the lines of the
// vectors that were there must not change.
var writeEntryVectors = flag.Bool("write-entry-vectors", false, "write testdata/entry-vectors.json")

const entryVectorsFile = "testdata/entry-vectors.json"

// sealDomain is the domain of the authenticated data of audit-seal's envelopes: atoom's default (atoom.id/blocks/seal,
// DefaultSealDomain). A test of audit-seal holds that the default is still this.
const sealDomain = "atoom-seal-v1"

type entryVector struct {
	Name string `json:"name"`
	// Entry is the entry as text: its bytes are the UTF-8 of this string.
	Entry string `json:"entry"`
	// BundleHex starts the entry in its bundle: the two octets of its length.
	BundleHex string `json:"bundle_length_hex"`
	// LeafHash is the hash of the entry in the tree, in base64.
	LeafHash string `json:"leaf_hash"`
	// The rest is there for a sealed entry only.
	Address   []string `json:"address,omitempty"`
	Plaintext string   `json:"plaintext,omitempty"`
}

type entryVectors struct {
	Comment    string        `json:"comment"`
	SealDomain string        `json:"seal_domain"`
	DataKeyHex string        `json:"data_key_hex"`
	Vectors    []entryVector `json:"vectors"`
}

// vectorAAD is the authenticated data of an envelope, written from the page and not from atoom's code: the domain, the six octets of the
// envelope's header, and each part of the address after its length in two octets.
func vectorAAD(header []byte, address []string) []byte {
	b := append([]byte(sealDomain), header...)
	for _, p := range address {
		b = binary.BigEndian.AppendUint16(b, uint16(len(p))) //nolint:gosec // the parts of the test are short
		b = append(b, p...)
	}
	return b
}

func vectorAEAD(t *testing.T, key []byte) cipher.AEAD {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return aead
}

// makeEntryVectors builds the examples with the writer's own functions, over a fixed key, fixed nonces and fixed times.
func makeEntryVectors(t *testing.T) entryVectors {
	t.Helper()
	const (
		instance = "writer-0"
		uid      = "019b76da-a800-7000-8000-000000000001"
		used     = int64(1767225600000) // 2026-01-01T00:00:00Z
		recorded = used + 1500
	)
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	aead := vectorAEAD(t, key)
	seal := func(n byte, address []string, plaintext []byte) []byte {
		header := []byte{0x01, 0x02, 0, 0, 0, 1} // version 1, the code of evidence, generation 1
		nonce := bytes.Repeat([]byte{n}, aead.NonceSize())
		return aead.Seal(append(bytes.Clone(header), nonce...), nonce, plaintext, vectorAAD(header, address))
	}
	canonical := func(v map[string]any) []byte {
		b, err := audit.Canonical(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	info := recordInfo{uid: uid, timeMS: used, classUID: 6003, activityID: 1, statusID: 1, actorTypeID: 1}
	out := entryVectors{
		Comment:    "One example of each kind of entry. The key, the nonces and the content are made up. See docs/reference/record-format.md.",
		SealDomain: sealDomain, DataKeyHex: hex.EncodeToString(key),
	}
	add := func(name string, entry []byte, err error, address []string, plaintext []byte) {
		if err != nil {
			t.Fatal(err)
		}
		leaf := tlog.RecordHash(entry)
		out.Vectors = append(out.Vectors, entryVector{Name: name, Entry: string(entry), BundleHex: hex.EncodeToString(bundle([][]byte{entry})[:2]),
			LeafHash: base64.StdEncoding.EncodeToString(leaf[:]), Address: address, Plaintext: string(plaintext)})
	}

	// The plaintexts are shorter than a real record and a real event: the entry does not depend on what they hold.
	event := canonical(map[string]any{"id": uid + "/0", "type": "example.requests"})
	for i, tenant := range []string{"example-tenant", ""} {
		suffix := []string{"", "-no-tenant"}[i]
		md := map[string]any{"uid": uid}
		if tenant != "" {
			md["tenant_uid"] = tenant
		}
		record := canonical(map[string]any{"metadata": md, "time": used})
		addr := SealAddress("dev", tenant, SealKind, SealID("example-a", auditKind, "main", uid))
		e, err := recordEntry(info, tenant, seal(byte(1+2*i), addr, record), instance, recorded)
		add("record"+suffix, e, err, addr, record)
		addr = SealAddress("dev", tenant, SealKind, SealID("example-a", usageKind, "main", uid+"/0"))
		e, err = usageEntry(info, usageEvent{id: uid + "/0", meter: "example.requests"}, tenant, seal(byte(2+2*i), addr, event), instance, recorded)
		add("usage"+suffix, e, err, addr, event)
	}
	clock := clockObservation{Observed: true, Synced: true, OffsetMicros: -12}
	e, err := sealEntry(batchCounts{records: 1, timeChecks: map[string]any{"run": true}}, instance, 0, recorded, clock)
	add("seal", e, err, nil, nil)
	e, err = sealEntry(batchCounts{records: 1, duplicates: 2, refused: 3, reasons: map[string]int{reasonStale: 1, reasonRelease: 2},
		timeChecks: map[string]any{"run": true}}, instance, 2, recorded, clock)
	add("seal-lease-refusals", e, err, nil, nil)
	e, err = sealEntry(batchCounts{timeChecks: map[string]any{"run": false, "why": "unobserved"}, void: []string{uid + "/0"}}, instance, 2, recorded, clockObservation{})
	add("seal-void-no-clock", e, err, nil, nil)
	return out
}

func TestTheBytesOfAnEntry(t *testing.T) {
	made := makeEntryVectors(t)
	if *writeEntryVectors {
		b, err := json.MarshalIndent(made, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(entryVectorsFile, append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(entryVectorsFile)
	if err != nil {
		t.Fatal(err)
	}
	var want entryVectors
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(want.Vectors) != len(made.Vectors) {
		t.Fatalf("%d vectors in the file, the writer makes %d", len(want.Vectors), len(made.Vectors))
	}
	key, err := hex.DecodeString(want.DataKeyHex)
	if err != nil {
		t.Fatal(err)
	}
	aead := vectorAEAD(t, key)
	for i, v := range want.Vectors {
		got := made.Vectors[i]
		if got.Name != v.Name || got.Entry != v.Entry || got.BundleHex != v.BundleHex || got.LeafHash != v.LeafHash {
			t.Errorf("%s: the writer makes other bytes than the published example\n got %s\nwant %s", v.Name, got.Entry, v.Entry)
		}
		if v.Address == nil {
			continue
		}
		// What a reader does: take the envelope out of the entry and open it at the entry's address, and at no other.
		var entry struct {
			Sealed []byte `json:"sealed"`
		}
		if err := json.Unmarshal([]byte(v.Entry), &entry); err != nil {
			t.Fatal(err)
		}
		header, nonce, box := entry.Sealed[:6], entry.Sealed[6:18], entry.Sealed[18:]
		if pt, err := aead.Open(nil, nonce, box, vectorAAD(header, v.Address)); err != nil || string(pt) != v.Plaintext {
			t.Errorf("%s: the sealed part does not open to its plaintext: %q, %v", v.Name, pt, err)
		}
		other := append([]string{"another-scope"}, v.Address[1:]...)
		if _, err := aead.Open(nil, nonce, box, vectorAAD(header, other)); err == nil {
			t.Errorf("%s: the sealed part opens at another address", v.Name)
		}
	}
}
