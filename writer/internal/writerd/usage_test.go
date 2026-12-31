package writerd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"

	audit "github.com/truvity/audit/emitter"
)

// The usage path of the writer (records 0006, 0007, 0017, 0021, 0022, 0028 and 0029): the checks of a usage part, the usage log
// beside the audit log, the one write of the state that registers both, and a usage event stored once.

const (
	usageOrigin = "example.test/dev/example/usage/main"
	meterCalls  = "example.sign.calls" // a count, which records success
	meterBytes  = "example.sign.bytes" // a gauge
	meterOther  = "example.store.calls"
)

// meteredTable is the action table of the test emitters with meters: key.sign carries two, store.start carries none.
func meteredTable(t testing.TB) *audit.Table {
	t.Helper()
	row := func(name string, meters ...audit.Meter) audit.Row {
		return audit.Row{Name: name, Component: "key", Class: 6003, Activities: []audit.Activity{{ID: 99, Name: "Sign"}},
			Outcomes: []audit.Status{audit.StatusSuccess, audit.StatusFailure}, Meters: meters}
	}
	tb, err := audit.NewTable(
		[]audit.Row{
			row("key.sign", audit.Meter{Name: meterCalls, Unit: "calls", Kind: audit.MeterCount},
				audit.Meter{Name: meterBytes, Unit: "bytes", Kind: audit.MeterGauge, Combine: "max"}),
			row("store.start", audit.Meter{Name: meterOther, Unit: "calls", Kind: audit.MeterCount}),
		},
		map[string]string{audit.DefsName: `{}`, "key.sign.schema.json": `{"type":"object"}`, "store.start.schema.json": `{"type":"object"}`},
	)
	if err != nil {
		t.Fatal(err)
	}
	return tb
}

// metered gives the environment the documents of a metered project: the catalogue names the meters of key.sign and none of
// store.start, and a Meter document declares all three meters.
func (e *env) metered() {
	e.docs.cat = openCatalogue("0.0.0", "key.sign", "store.start")
	e.docs.cat.ActionMeters = map[string][]string{"key.sign": {meterCalls, meterBytes}}
	e.docs.meters = map[string]MeterDecl{
		meterCalls: {Unit: "calls", Kind: "count"},
		meterBytes: {Unit: "bytes", Kind: "gauge"},
		meterOther: {Unit: "calls", Kind: "count"},
	}
}

// usageEmitter makes messages with usage as an actor does, with the emitter library.
func usageEmitter(t *testing.T) *audit.Emitter {
	t.Helper()
	em, err := audit.New(audit.Config{Product: testProject, Component: "key", Scope: testScope, Release: "0.0.0-dev", Transport: dummyTransport{}, Table: meteredTable(t)})
	if err != nil {
		t.Fatal(err)
	}
	return em
}

// usageMessage builds the payload of a key.sign event of the tenant with the uses, the customer cust-1 and the product prod-1, and the
// organisation when org is not nil.
func usageMessage(t *testing.T, em *audit.Emitter, tenant string, org *string, uses ...audit.Use) message {
	t.Helper()
	return actionMessage(t, em, "key.sign", tenant, org, uses...)
}

func actionMessage(t *testing.T, em *audit.Emitter, action, tenant string, org *string, uses ...audit.Use) message {
	t.Helper()
	payload, uid, err := em.Message(context.Background(), audit.Event{
		Action: audit.Action{Name: action, ClassUID: 6003, ActivityID: 99, ActivityName: "Sign"},
		Status: audit.StatusSuccess, Tenant: tenant, Caller: "signer", Operation: "Sign",
		Usage: &audit.Usage{CustomerID: "cust-1", ProductID: "prod-1", OrganizationID: org, Uses: uses},
	})
	if err != nil {
		t.Fatal(err)
	}
	return message{uid, payload}
}

func twoUses() []audit.Use {
	return []audit.Use{{Meter: meterCalls, Amount: 1}, {Meter: meterBytes, Amount: 4096}}
}

// usageDir is the directory of the usage log in the blob.
func (e *env) usageDir() string { return filepath.Join(e.root, "usage", "main") }

// usageEntries reads the usage entries of the usage log, without its seal entries; none when the log was never written.
func usageEntries(t *testing.T, e *env) []map[string]any {
	t.Helper()
	if _, err := os.Stat(filepath.Join(e.usageDir(), "checkpoint")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var out []map[string]any
	for _, en := range logEntries(t, e.usageDir()) {
		if en["entry"] == entryUsage {
			out = append(out, en)
		}
	}
	return out
}

// sealEntriesOf are the seal entries of a log's entries.
func sealEntriesOf(es []map[string]any) []map[string]any {
	var out []map[string]any
	for _, en := range es {
		if en["entry"] == entrySeal {
			out = append(out, en)
		}
	}
	return out
}

// split returns the record and the usage events of a message.
func split(t *testing.T, m message) ([]byte, [][]byte) {
	t.Helper()
	rec, events, err := audit.SplitPayload(m.rec)
	if err != nil {
		t.Fatal(err)
	}
	return rec, events
}

// withEvent returns the message with usage event i changed, written again in RFC 8785 form.
func withEvent(t *testing.T, m message, i int, change func(ev map[string]any)) message {
	t.Helper()
	rec, events := split(t, m)
	v, err := parseStrict(events[i])
	if err != nil {
		t.Fatal(err)
	}
	change(v.(map[string]any))
	if events[i], err = audit.Canonical(v); err != nil {
		t.Fatal(err)
	}
	payload, err := audit.EncodePayload(rec, events)
	if err != nil {
		t.Fatal(err)
	}
	return message{m.uid, payload}
}

// withAmount returns the message with the amount of its first usage event replaced by the number text, which the canonical form
// of the emitter module would refuse to write.
func withAmount(t *testing.T, m message, amount string) message {
	t.Helper()
	rec, events := split(t, m)
	ev := bytes.Replace(events[0], []byte(`"amount":1,`), []byte(`"amount":`+amount+`,`), 1)
	if bytes.Equal(ev, events[0]) {
		t.Fatal("the event has no amount of 1")
	}
	events[0] = ev
	payload, err := audit.EncodePayload(rec, events)
	if err != nil {
		t.Fatal(err)
	}
	return message{m.uid, payload}
}

// withRecord returns the message with its record changed, written again in RFC 8785 form.
func withRecord(t *testing.T, m message, change func(r map[string]any)) message {
	t.Helper()
	rec, events := split(t, m)
	v, err := parseStrict(rec)
	if err != nil {
		t.Fatal(err)
	}
	change(v.(map[string]any))
	if rec, err = audit.Canonical(v); err != nil {
		t.Fatal(err)
	}
	payload, err := audit.EncodePayload(rec, events)
	if err != nil {
		t.Fatal(err)
	}
	return message{m.uid, payload}
}

// rawEnvelope frames a record and events as record 0022 does, without the emitter's bound on the count, and with a count that may
// disagree with the frames.
func rawEnvelope(rec []byte, count uint32, events [][]byte) []byte {
	b := []byte{envelopeV1}
	b = binary.BigEndian.AppendUint32(b, uint32(len(rec))) //nolint:gosec // a test record
	b = append(b, rec...)
	b = binary.BigEndian.AppendUint32(b, count)
	for _, ev := range events {
		b = binary.BigEndian.AppendUint32(b, uint32(len(ev))) //nolint:gosec // a test event
		b = append(b, ev...)
	}
	return b
}

func data(ev map[string]any) map[string]any { return ev["data"].(map[string]any) }

// A message with usage is written to two logs: its record to the audit log and its usage events to the usage log, each with its
// own prefix and checkpoints, and one conditional put of the state registers both. Each usage entry has a clear envelope with the
// event's id, the record's uid and tenant, the time of use, the meter and the writer's stamps, and the event sealed under the
// tenant's evidence key at its own address; the usage log's seal entry counts the usage entries. One log key signs both logs, and a
// checkpoint of one log does not verify as one of the other. A batch without usage leaves the usage log as it is.
//
// verifies: REQ-AUDIT-093, REQ-AUDIT-126, REQ-AUDIT-166, REQ-AUDIT-167, REQ-AUDIT-168, REQ-AUDIT-110, REQ-AUDIT-190, REQ-AUDIT-248
func TestAMessageWithUsageIsWrittenToBothLogsInOneWriteOfTheState(t *testing.T) {
	e := newEnv(t)
	e.metered()
	em := usageEmitter(t)
	bare := newMessage(t, emitterOf(t, e), "key.sign", "globex")
	s := e.direct(t)
	process(t, s, bare)
	if _, err := os.Stat(e.usageDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a batch without usage wrote the usage log: %v", err)
	}

	m := usageMessage(t, em, "acme", nil, twoUses()...)
	before := stateWrites(e)
	process(t, s, m)
	if n := stateWrites(e) - before; n != 1 {
		t.Fatalf("%d puts of the state for one batch with usage, want 1", n)
	}
	doc := readState(t, e)
	if doc.Logs["audit/main"].Size != 4 || doc.Logs["usage/main"].Size != 3 {
		t.Fatalf("the state's positions %v, want audit 4 (two records, two seal entries) and usage 3 (two events and a seal entry)", doc.Logs)
	}

	// Both logs verify, each with its own verifier key of the one log key, and neither with the other's.
	e.mustVerify(t)
	usageKey := e.key.verifier(t, usageOrigin)
	if _, err := verifyLog(e.usageDir(), usageKey); err != nil {
		t.Fatalf("the usage log does not verify: %v", err)
	}
	if _, err := verifyLog(e.usageDir(), e.verifier()); err == nil {
		t.Fatal("the usage log verifies as the audit log")
	}
	if _, err := verifyLog(e.logDir(), usageKey); err == nil {
		t.Fatal("the audit log verifies as the usage log")
	}
	if s.UsageVerifierKey() != usageKey || s.VerifierKey() != e.verifier() {
		t.Fatal("the writer's verifier keys are not the logs'")
	}

	// The audit log holds the record, not the envelope.
	rec, events := split(t, m)
	recs := recordEntries(logEntries(t, e.logDir()))
	if len(recs) != 2 || !bytes.Equal(openEntry(t, e, recs[1]), rec) {
		t.Fatal("the audit log does not hold the message's record")
	}
	ues := usageEntries(t, e)
	if len(ues) != 2 {
		t.Fatalf("%d usage entries, want 2", len(ues))
	}
	recTime := recs[1]["time"]
	for i, ue := range ues {
		id := m.uid + "/" + string(rune('0'+i))
		md := ue["metadata"].(map[string]any)
		w := ue["writer"].(map[string]any)
		if ue["id"] != id || md["uid"] != m.uid || md["tenant_uid"] != "acme" || ue["time"] != recTime ||
			ue["type"] != []string{meterCalls, meterBytes}[i] || w["instance"] != "node-1" || w["recorded_at"] == nil {
			t.Fatalf("usage entry %d: %v", i, ue)
		}
		sealed, err := base64.StdEncoding.DecodeString(ue["sealed"].(string))
		if err != nil {
			t.Fatal(err)
		}
		pt, err := e.key.open(sealed, "acme", SealKind, SealID(testProject, "usage", "main", id))
		if err != nil || !bytes.Equal(pt, events[i]) {
			t.Fatalf("usage entry %d does not open to its event under the tenant's evidence key: %v", i, err)
		}
		if _, err := e.key.open(sealed, "globex", SealKind, SealID(testProject, "usage", "main", id)); err == nil {
			t.Fatal("a usage entry opens under another tenant's key")
		}
		n := e.key.aead.NonceSize()
		if _, err := e.key.aead.Open(nil, sealed[:n], sealed[n:], aad("data", "acme", SealAddress(testScope, "acme", SealKind, SealID(testProject, "usage", "main", id)))); err == nil {
			t.Fatal("a usage entry opens under the tenant's data key")
		}
	}
	seals := sealEntriesOf(logEntries(t, e.usageDir()))
	if len(seals) != 1 || seals[0]["records"] != float64(2) || seals[0]["refused"] != float64(0) {
		t.Fatalf("the usage log's seal entries: %v", seals)
	}
}

// The cases of records 0017 and 0022, and the rest of the writer's checks of a usage part: a usage event without the customer or
// the product, with an empty organisation, with a meter its action does not name or no Meter document declares, a retired meter,
// another unit, an amount out of bounds, an id or a source that is not the record's, another time, a member that is not one of
// the event, a value in the shape of an e-mail address or a pseudonym, and an envelope that is malformed or carries more than 64
// events, is refused with the reason usage, and its whole message with it: the record is not in the audit log, and the message is
// kept whole in the quarantine. A usage event without an organisation, and one with an organisation, are stored.
//
// verifies: REQ-AUDIT-109, REQ-AUDIT-132, REQ-AUDIT-190, REQ-AUDIT-193, REQ-AUDIT-194, REQ-AUDIT-195, REQ-AUDIT-241, REQ-AUDIT-246, REQ-AUDIT-247
func TestTheWriterRefusesAndAcceptsTheUsageCasesOf0017And0022(t *testing.T) {
	org := "org-1"
	empty := ""
	ev0 := func(change func(ev map[string]any)) func(t *testing.T, em *audit.Emitter, e *env) message {
		return func(t *testing.T, em *audit.Emitter, _ *env) message {
			return withEvent(t, usageMessage(t, em, "acme", nil, twoUses()...), 0, change)
		}
	}
	for name, tc := range map[string]struct {
		msg  func(t *testing.T, em *audit.Emitter, e *env) message
		path string // "" for a message that is stored
	}{
		"no organisation is stored": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return usageMessage(t, em, "acme", nil, twoUses()...)
		}},
		"an organisation is stored": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return usageMessage(t, em, "acme", &org, twoUses()...)
		}},
		"a record with no tenant is stored with its usage": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return usageMessage(t, em, "", nil, twoUses()...)
		}},
		"no customer":       {msg: ev0(func(ev map[string]any) { delete(data(ev), "customer_id") }), path: "usage[0].data.customer_id"},
		"no product":        {msg: ev0(func(ev map[string]any) { delete(data(ev), "product_id") }), path: "usage[0].data.product_id"},
		"an empty customer": {msg: ev0(func(ev map[string]any) { data(ev)["customer_id"] = "" }), path: "usage[0].data.customer_id"},
		"an empty organisation": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return withEvent(t, usageMessage(t, em, "acme", &org, twoUses()...), 1, func(ev map[string]any) { data(ev)["organization_id"] = empty })
		}, path: "usage[1].data.organization_id"},
		"a meter the action does not name": {msg: ev0(func(ev map[string]any) { ev["type"] = meterOther }), path: "usage[0].type"},
		"a meter no Meter document declares": {msg: func(t *testing.T, em *audit.Emitter, e *env) message {
			delete(e.docs.meters, meterBytes)
			return usageMessage(t, em, "acme", nil, twoUses()...)
		}, path: "usage[1].type"},
		"a meter of an action with no meters": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return actionMessage(t, em, "store.start", "acme", nil, audit.Use{Meter: meterOther, Amount: 1})
		}, path: "usage[0].type"},
		"a retired meter": {msg: func(t *testing.T, em *audit.Emitter, e *env) message {
			d := e.docs.meters[meterCalls]
			d.Retired = true
			e.docs.meters[meterCalls] = d
			return usageMessage(t, em, "acme", nil, twoUses()...)
		}, path: "usage[0].type"},
		"a meter that does not record the outcome": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return withRecord(t, usageMessage(t, em, "acme", nil, twoUses()...), func(r map[string]any) { r["status_id"] = int64(2) })
		}, path: "usage[0].type"},
		"another unit": {msg: ev0(func(ev map[string]any) { data(ev)["unit"] = "bytes" }), path: "usage[0].data.unit"},
		"an amount of exactly 2^53 - 1 is stored": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return withAmount(t, usageMessage(t, em, "acme", nil, twoUses()...), "9007199254740991")
		}},
		"an amount of exactly -(2^53 - 1) is stored": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return withAmount(t, usageMessage(t, em, "acme", nil, twoUses()...), "-9007199254740991")
		}},
		"a customer with a slash":                  {msg: ev0(func(ev map[string]any) { data(ev)["customer_id"] = "group/cust-1" }), path: "usage[0].data.customer_id"},
		"a product in capitals":                    {msg: ev0(func(ev map[string]any) { data(ev)["product_id"] = "Prod-1" }), path: "usage[0].data.product_id"},
		"an organisation with a slash":             {msg: ev0(func(ev map[string]any) { data(ev)["organization_id"] = "group/org-1" }), path: "usage[0].data.organization_id"},
		"a customer with an @ and no dot after it": {msg: ev0(func(ev map[string]any) { data(ev)["customer_id"] = "someone@localhost" }), path: "usage[0].data.customer_id"},
		"a customer with a pseudonym behind a prefix": {msg: ev0(func(ev map[string]any) {
			data(ev)["customer_id"] = "x:p1.202611.AAAAAAAAAAAAAAAAAAAAAA"
		}), path: "usage[0].data.customer_id"},
		"an amount above the bound": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return withAmount(t, usageMessage(t, em, "acme", nil, twoUses()...), "9007199254740992")
		}, path: "usage[0]"}, // the canonical form bounds an integer before the amount's own check
		"an amount below the bound": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			return withAmount(t, usageMessage(t, em, "acme", nil, twoUses()...), "-9007199254740992")
		}, path: "usage[0]"}, // the canonical form bounds an integer before the amount's own check
		"an amount that is a string":           {msg: ev0(func(ev map[string]any) { data(ev)["amount"] = "1" }), path: "usage[0].data.amount"},
		"no id":                                {msg: ev0(func(ev map[string]any) { delete(ev, "id") }), path: "usage[0].id"},
		"an id of another position":            {msg: ev0(func(ev map[string]any) { ev["id"] = ev["id"].(string)[:36] + "/1" }), path: "usage[0].id"},
		"an id of another message":             {msg: ev0(func(ev map[string]any) { ev["id"] = "0192e8b0-0000-7000-8000-000000000001/0" }), path: "usage[0].id"},
		"no source":                            {msg: ev0(func(ev map[string]any) { delete(ev, "source") }), path: "usage[0].source"},
		"another source":                       {msg: ev0(func(ev map[string]any) { ev["source"] = "store" }), path: "usage[0].source"},
		"another time":                         {msg: ev0(func(ev map[string]any) { ev["time"] = "2026-01-01T00:00:00.000Z" }), path: "usage[0].time"},
		"another specversion":                  {msg: ev0(func(ev map[string]any) { ev["specversion"] = "0.3" }), path: "usage[0].specversion"},
		"another content type":                 {msg: ev0(func(ev map[string]any) { ev["datacontenttype"] = "text/plain" }), path: "usage[0].datacontenttype"},
		"a member of free text":                {msg: ev0(func(ev map[string]any) { ev["comment"] = "the customer called" }), path: "usage[0]"},
		"a member of data that is not one":     {msg: ev0(func(ev map[string]any) { data(ev)["email"] = "x" }), path: "usage[0].data"},
		"a customer that is an e-mail address": {msg: ev0(func(ev map[string]any) { data(ev)["customer_id"] = "someone@example.com" }), path: "usage[0].data.customer_id"},
		"a customer that is a pseudonym": {msg: ev0(func(ev map[string]any) {
			data(ev)["customer_id"] = "p1.202611.AAAAAAAAAAAAAAAAAAAAAA"
		}), path: "usage[0].data.customer_id"},
		"a subject that is an e-mail address": {msg: ev0(func(ev map[string]any) { ev["subject"] = "someone@example.com" }), path: "usage[0].subject"},
		"a request id that is text":           {msg: ev0(func(ev map[string]any) { data(ev)["request_id"] = "a request" }), path: "usage[0].data.request_id"},
		"an event that is not RFC 8785": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			m := usageMessage(t, em, "acme", nil, twoUses()...)
			rec, events := split(t, m)
			events[0] = append([]byte(" "), events[0]...)
			p, err := audit.EncodePayload(rec, events)
			if err != nil {
				t.Fatal(err)
			}
			return message{m.uid, p}
		}, path: "usage[0]"},
		"65 events": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			m := usageMessage(t, em, "acme", nil, twoUses()...)
			rec, events := split(t, m)
			many := make([][]byte, 65)
			for i := range many {
				many[i] = events[0]
			}
			return message{m.uid, rawEnvelope(rec, 65, many)}
		}, path: "usage"},
		"a count that disagrees with the frames": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			m := usageMessage(t, em, "acme", nil, twoUses()...)
			rec, events := split(t, m)
			return message{m.uid, rawEnvelope(rec, 3, events)}
		}, path: "usage"},
		"trailing bytes": {msg: func(t *testing.T, em *audit.Emitter, _ *env) message {
			m := usageMessage(t, em, "acme", nil, twoUses()...)
			return message{m.uid, append(m.rec, 0)}
		}, path: "usage"},
		"no usage log": {msg: func(t *testing.T, em *audit.Emitter, e *env) message {
			e.docs.log.Logs = e.docs.log.Logs[:1]
			return usageMessage(t, em, "acme", nil, twoUses()...)
		}, path: "usage"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.metered()
			em := usageEmitter(t)
			m := tc.msg(t, em, e)
			s := e.direct(t)
			process(t, s, m)
			reports, _ := filepath.Glob(filepath.Join(e.root, "quarantine", "*"))
			recs := recordEntries(logEntries(t, e.logDir()))
			if tc.path == "" {
				_, events := split(t, m)
				if len(reports) != 0 || len(recs) != 1 || len(usageEntries(t, e)) != len(events) {
					t.Fatalf("%d reports, %d records, %d usage entries: the message was not stored whole", len(reports), len(recs), len(usageEntries(t, e)))
				}
				return
			}
			if len(reports) != 1 || len(recs) != 0 || len(usageEntries(t, e)) != 0 {
				t.Fatalf("%d reports, %d records, %d usage entries: the message was not refused whole", len(reports), len(recs), len(usageEntries(t, e)))
			}
			rep, got := openQuarantine(t, e, reports[0])
			if rep["reason"] != reasonUsage || rep["path"] != tc.path || !bytes.Equal(got.GetPayload(), m.rec) {
				t.Fatalf("report %v, want the reason usage at %s and the message whole", rep, tc.path)
			}
		})
	}
}

// A message with usage that the transport delivers again, in a later batch or in the same one, is a repeat: its record and its
// usage events are stored once.
//
// verifies: REQ-AUDIT-191, REQ-AUDIT-014
func TestARepeatOfAMessageWithUsageStoresItsUsageOnce(t *testing.T) {
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	s := e.direct(t)
	process(t, s, m, m)
	process(t, s, m)
	if recs := recordEntries(logEntries(t, e.logDir())); len(recs) != 1 {
		t.Fatalf("%d records, want 1", len(recs))
	}
	if ues := usageEntries(t, e); len(ues) != 2 {
		t.Fatalf("%d usage entries, want 2", len(ues))
	}
}

// crashRun runs a writer that the hook stops with a fatal error on the message, and checks that nothing was acknowledged.
func crashRun(t *testing.T, e *env, m message, hook func(op, p string) error) {
	t.Helper()
	e.blob.before = hook
	r := e.start()
	e.push(m)
	if err := r.result(t); !errors.As(err, new(*fatalError)) {
		t.Fatalf("Run returned %v, want a fatal error", err)
	}
	if e.tr.ackedCount() != 0 {
		t.Fatal("something was acknowledged before its checkpoints")
	}
}

// storedOnce checks that the logs hold the message's record and its usage events once each, that both verify, and that the state
// holds no held event.
func storedOnce(t *testing.T, e *env, m message, events int) {
	t.Helper()
	e.mustVerify(t)
	if _, err := verifyLog(e.usageDir(), e.key.verifier(t, usageOrigin)); err != nil {
		t.Fatalf("the usage log does not verify: %v", err)
	}
	recs := recordEntries(logEntries(t, e.logDir()))
	if len(recs) != 1 || recs[0]["metadata"].(map[string]any)["uid"] != m.uid {
		t.Fatalf("%d records, want the message's once", len(recs))
	}
	ues := usageEntries(t, e)
	if len(ues) != events {
		t.Fatalf("%d usage entries, want %d", len(ues), events)
	}
	for i, ue := range ues {
		if ue["id"] != m.uid+"/"+string(rune('0'+i)) {
			t.Fatalf("usage entry %d is %v", i, ue["id"])
		}
	}
	if held := readState(t, e).UsageHeld; len(held) != 0 {
		t.Fatalf("the state still holds %v", held)
	}
}

// A crash after the usage log is written and before the audit log is (record 0029): the next start adopts the usage events and,
// since their record is not in the audit log, holds them in the state. The transport delivers the message again: its record is
// stored, its usage events are not written again, and the held ids are done. Exactly one usage record of each event.
//
// verifies: REQ-AUDIT-166, REQ-AUDIT-191, REQ-AUDIT-014, REQ-AUDIT-244, REQ-AUDIT-245, REQ-AUDIT-248
func TestACrashBetweenTheUsageLogAndTheAuditLogStoresTheUsageOnce(t *testing.T) {
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	crashRun(t, e, m, crashOnce(func(op, p string) bool { return op == "create" && strings.HasPrefix(p, "audit/main/tile/entries") }))
	if _, err := os.Stat(filepath.Join(e.usageDir(), "tile", "entries")); err != nil {
		t.Fatalf("the usage log was not written before the audit log: %v", err)
	}

	s := e.direct(t)
	if held := readState(t, e).UsageHeld; len(held) != 2 || held[0] != m.uid+"/0" || held[1] != m.uid+"/1" {
		t.Fatalf("the state holds %v, want the two events of the message", held)
	}
	if err := s.processBatch(context.Background(), e.tr.pendingDeliveries()); err != nil {
		t.Fatal(err)
	}
	storedOnce(t, e, m, 2)
	// The repeat wrote no usage, so the usage log holds the crashed batch alone, with its seal entry.
	if seals := sealEntriesOf(logEntries(t, e.usageDir())); len(seals) != 1 {
		t.Fatalf("%d seal entries in the usage log, want 1", len(seals))
	}
}

// A crash after both logs are written and before the state is put: the next start adopts the entries of both logs in one put of the
// state, and the repeat of the message is dropped.
//
// verifies: REQ-AUDIT-166, REQ-AUDIT-191, REQ-AUDIT-244
func TestACrashBetweenTheLogsAndTheStateAdoptsBoth(t *testing.T) {
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	crashRun(t, e, m, crashOnce(func(op, p string) bool { return op == "put" && strings.HasSuffix(p, "writer-state") }))
	e.start()
	wait(t, "the message to be acknowledged after the restart", func() bool { return e.tr.ackedCount() == 1 })
	storedOnce(t, e, m, 2)
	doc := readState(t, e)
	if doc.Logs["usage/main"].Size != 3 || doc.Logs["audit/main"].Size != 2 {
		t.Fatalf("the state's positions %v", doc.Logs)
	}
}

// A crash after the state and before the checkpoints: the next start signs the checkpoints of both logs, and the repeat is dropped.
//
// verifies: REQ-AUDIT-166, REQ-AUDIT-167, REQ-AUDIT-244
func TestACrashBetweenTheStateAndTheCheckpointsIsFinishedForBothLogs(t *testing.T) {
	e := newEnv(t)
	e.metered()
	m := usageMessage(t, usageEmitter(t), "acme", nil, twoUses()...)
	crashRun(t, e, m, crashOnce(func(op, p string) bool { return op == "create" && strings.Contains(p, "checkpoints/") }))
	e.start()
	wait(t, "the message to be acknowledged after the restart", func() bool { return e.tr.ackedCount() == 1 })
	storedOnce(t, e, m, 2)
}

// pendingDeliveries are the deliveries the transport has not seen acknowledged, as a new stream would send them.
func (f *fakeTransport) pendingDeliveries() []*transportv1alpha1.Delivery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*transportv1alpha1.Delivery(nil), f.pending...)
}
