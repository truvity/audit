package emitter

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

type pseudonymFile struct {
	KeyHex string `json:"key_hex"`
	Cases  []struct {
		Name, Scope, Tenant, Kind, Identifier, Month, Pseudonym string
		InputHex                                                string `json:"input_hex"`
		MacHex                                                  string `json:"mac_hex"`
	} `json:"cases"`
	Forms []struct {
		Pseudonym string `json:"pseudonym"`
		OK        bool   `json:"ok"`
	} `json:"forms"`
	Months []struct {
		Name       string `json:"name"`
		TimeMS     int64  `json:"time_ms"`
		Month      string `json:"month"`
		OriginalID string `json:"original_id"`
		OK         bool   `json:"ok"`
	} `json:"months"`
}

func pseudonymVectors(t *testing.T) pseudonymFile {
	t.Helper()
	b, err := os.ReadFile("vectors/pseudonym-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var f pseudonymFile
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) == 0 || len(f.Forms) == 0 || len(f.Months) == 0 {
		t.Fatal("no cases")
	}
	return f
}

// verifies: REQ-AUDIT-405
//
// The public input and form, from an identifier and a test key to the pseudonym, as the shared file has it.
func TestPseudonymInputAndFormMakeTheSharedPseudonyms(t *testing.T) {
	f := pseudonymVectors(t)
	key, err := hex.DecodeString(f.KeyHex)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		t.Run(c.Name, func(t *testing.T) {
			input := PseudonymInput(c.Scope, c.Tenant, c.Kind, c.Identifier)
			if got := hex.EncodeToString(input); got != c.InputHex {
				t.Fatalf("input %s, want %s", got, c.InputHex)
			}
			h := hmac.New(sha512.New384, key)
			h.Write(input)
			mac := h.Sum(nil)
			if got := hex.EncodeToString(mac); got != c.MacHex {
				t.Fatalf("mac %s, want %s", got, c.MacHex)
			}
			for _, m := range [][]byte{mac, mac[:16]} {
				got, err := FormatPseudonym(c.Month, m)
				if err != nil || got != c.Pseudonym {
					t.Fatalf("pseudonym %q %v, want %q", got, err, c.Pseudonym)
				}
				if !validPseudonym(got) {
					t.Fatalf("%q is not of its own form", got)
				}
			}
		})
	}
	if _, err := FormatPseudonym("202612", make([]byte, 15)); connect.CodeOf(err) != connect.CodeInternal {
		t.Errorf("a short hash: %v", err)
	}
	for _, month := range []string{"", "2026", "202600", "202613", "2026-1", "20261201"} {
		_, err := FormatPseudonym(month, make([]byte, 16))
		refused(t, err, "schema", "subject.pseudonym", month)
	}
}

// verifies: REQ-AUDIT-401
func TestTheFormOfAReadyPseudonym(t *testing.T) {
	for _, c := range pseudonymVectors(t).Forms {
		if got := validPseudonym(c.Pseudonym); got != c.OK {
			t.Errorf("%q: %v, want %v", c.Pseudonym, got, c.OK)
		}
	}
}

// verifies: REQ-AUDIT-402, REQ-AUDIT-403
func TestTheMonthOfAReadyPseudonym(t *testing.T) {
	for _, c := range pseudonymVectors(t).Months {
		err := checkPseudonymMonth("p1."+c.Month+"."+strings.Repeat("A", 22), c.TimeMS, c.OriginalID)
		if (err == nil) != c.OK {
			t.Errorf("%s: %v, want ok %v", c.Name, err, c.OK)
		}
		if err != nil {
			refused(t, err, "schema", "subject.pseudonym", c.Month)
		}
	}
}

const readyPseudonym = "p1.202611.AAECAwQFBgcICQoLDA0ODw" // the month of fixedNow

func readyEvent(s Subject) Event {
	ev := signEvent
	ev.Tenant = "acme"
	ev.Subject = &s
	return ev
}

// verifies: REQ-AUDIT-404
//
// A ready pseudonym is written as it is, the Mac is not asked, and an emitter with no Pseudonyms serves it.
func TestAReadyPseudonymIsWrittenAsItIs(t *testing.T) {
	ready := Subject{Tenant: "acme", Kind: "person", Pseudonym: readyPseudonym}
	keys := &fakeKeys{mac: testMAC()}
	for name, e := range map[string]*Emitter{
		"with a key host":    newTestEmitter(t, &fakeTransport{}, keys),
		"without a key host": newTestEmitter(t, &fakeTransport{}, nil),
	} {
		rec, _, err := e.Record(context.Background(), readyEvent(ready))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(string(rec), `"resources":[{"type":"person","uid":"`+readyPseudonym+`"}]`) {
			t.Errorf("%s: %s", name, rec)
		}
		if _, _, err := e.Message(context.Background(), readyEvent(ready)); err != nil {
			t.Errorf("%s: Message: %v", name, err)
		}
	}
	if len(keys.reqs) != 0 {
		t.Errorf("the Mac was asked %d times", len(keys.reqs))
	}

	// The same pseudonym as the emitter makes itself of the identifier gives the same bytes.
	e := newTestEmitter(t, &fakeTransport{}, hmacKeys{key: []byte("test key")})
	byValue := readyEvent(Subject{Tenant: "acme", Kind: "person", Value: "person-123"})
	byValue.MessageID = NewUUIDv7(fixedNow)
	made, _, err := e.Record(context.Background(), byValue)
	if err != nil {
		t.Fatal(err)
	}
	h := hmac.New(sha512.New384, []byte("test key"))
	h.Write(PseudonymInput("dev", "acme", "person", "person-123"))
	p, err := FormatPseudonym("202611", h.Sum(nil))
	if err != nil {
		t.Fatal(err)
	}
	byPseudonym := readyEvent(Subject{Tenant: "acme", Kind: "person", Pseudonym: p})
	byPseudonym.MessageID = byValue.MessageID
	taken, _, err := e.Record(context.Background(), byPseudonym)
	if err != nil {
		t.Fatal(err)
	}
	if string(made) != string(taken) {
		t.Errorf("made  %s\ntaken %s", made, taken)
	}

	// The pure serialiser writes it too, and holds it to the month.
	in := RecordInput{
		Product: "example", Component: "key", Scope: "dev", Release: "1.0.0", UID: NewUUIDv7(fixedNow), TimeMS: fixedNow.UnixMilli(),
		Pseudonym: "p1.202611.BBBBBBBBBBBBBBBBBBBBBA", Event: readyEvent(ready),
	}
	rec, err := BuildRecord(in)
	if err != nil || !strings.Contains(string(rec), readyPseudonym) {
		t.Fatalf("BuildRecord: %s %v", rec, err)
	}
	in.TimeMS = time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	_, err = BuildRecord(in)
	refused(t, err, "schema", "subject.pseudonym", readyPseudonym)
}

// verifies: REQ-AUDIT-400, REQ-AUDIT-401
func TestASubjectHasAValueOrAPseudonym(t *testing.T) {
	const value = "person-123456789"
	e := newTestEmitter(t, &fakeTransport{}, &fakeKeys{mac: testMAC()})
	for name, c := range map[string]struct {
		subject     Subject
		reason      string
		path, value string
	}{
		"both":    {Subject{Kind: "person", Value: value, Pseudonym: readyPseudonym}, "schema", "subject", value},
		"neither": {Subject{Kind: "person"}, "schema", "subject", ""},
		"no kind": {Subject{Pseudonym: readyPseudonym}, "schema", "subject.kind", readyPseudonym},
		"no form": {Subject{Kind: "person", Pseudonym: value}, "schema", "subject.pseudonym", value},
		"too long": {Subject{Kind: "person", Pseudonym: strings.Repeat("x", StringMax+1)}, "bound", "subject.pseudonym",
			strings.Repeat("x", StringMax+1)},
		"another month": {Subject{Kind: "person", Pseudonym: "p1.202609.AAECAwQFBgcICQoLDA0ODw"}, "schema", "subject.pseudonym",
			"p1.202609.AAECAwQFBgcICQoLDA0ODw"},
		"a tenant that is none": {Subject{Tenant: "No Tenant", Kind: "person", Pseudonym: readyPseudonym}, "schema", "subject.tenant", readyPseudonym},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := e.Record(context.Background(), readyEvent(c.subject))
			refused(t, err, c.reason, c.path, c.value)
			if strings.Contains(err.Error(), readyPseudonym) || strings.Contains(err.Error(), value) {
				t.Errorf("the refusal holds a value: %v", err)
			}
			if kind := RefusalKindOf(err); kind != KindRowWrong {
				t.Errorf("kind %s", kind)
			}
			// A refusal that may leave its subject out does not leave out a wrong one.
			ev := readyEvent(c.subject)
			ev.Status, ev.SubjectBestEffort = StatusFailure, true
			_, _, err = e.Record(context.Background(), ev)
			refused(t, err, c.reason, c.path, c.value)
		})
	}
	// A value with no key host is refused as before.
	_, _, err := newTestEmitter(t, &fakeTransport{}, nil).Record(context.Background(), readyEvent(Subject{Kind: "person", Value: value}))
	if r, _ := refusal.Reason(err); r != "keys" {
		t.Errorf("a value without a key host: %v", err)
	}
}

// verifies: REQ-AUDIT-402, REQ-AUDIT-403
//
// The month is that of the record's time, which is the time of the action when the event says it, and a repair may keep the
// month of the old id.
func TestTheMonthFollowsTheRecordsTime(t *testing.T) {
	e := newTestEmitter(t, &fakeTransport{}, nil)
	october := "p1.202610.AAECAwQFBgcICQoLDA0ODw"
	ev := readyEvent(Subject{Kind: "person", Pseudonym: october})
	at := fixedNow.Add(-5 * 24 * time.Hour) // 30 October
	ev.MessageID, ev.OccurredAt = NewUUIDv7(at), at
	if _, _, err := e.Record(context.Background(), ev); err != nil {
		t.Fatalf("a row of last month, sent later: %v", err)
	}
	now := readyEvent(Subject{Kind: "person", Pseudonym: october})
	_, _, err := e.Record(context.Background(), now)
	refused(t, err, "schema", "subject.pseudonym", october)
	now.OriginalID = NewUUIDv7(at)
	if _, _, err := e.Record(context.Background(), now); err != nil {
		t.Fatalf("a repair with the old pseudonym: %v", err)
	}
}
