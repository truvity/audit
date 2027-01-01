package writerd

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	audit "github.com/truvity/audit/emitter"
)

// The usage part of a message (records 0006, 0007, 0017, 0021, 0022 and 0028; docs/reference/usage-event.md). The emitter sends a
// message with usage events as the envelope of record 0022, which the writer splits with the emitter module's SplitPayload. Each
// event is checked here against the record it came with, the catalogue's meters of the record's action and the Meter documents. A
// usage part that fails any check fails its whole message, the security part included: the message is refused with the reason
// usage and quarantined (REQ-AUDIT-109, 193 to 195, 132, 241).

// usageEvent is what the writer keeps of a usage event that passed its checks: its id, its meter and the bytes it seals.
type usageEvent struct {
	id, meter string
	raw       []byte
}

// The members a usage event may hold, and those of its data: a closed set, so that no member carries what record 0006 keeps out of a
// usage event (personal data, free text).
var (
	usageMembers = []string{"data", "datacontenttype", "id", "source", "specversion", "subject", "time", "type"}
	dataMembers  = []string{"amount", "customer_id", "organization_id", "original_id", "product_id", "request_id", "unit"}
)

// The forms of the values of a usage event, those the emitters build (the emitter module's usage.go): an identifier is never
// text, and never in the shape of an e-mail address or of a pseudonym. emitter/vectors/usage-names.json holds the names to one form
// everywhere (record 0049).
var (
	// usageIdentRE is a request id and a subject: the value type ident of the action table.
	usageIdentRE = regexp.MustCompile(`^[A-Za-z0-9._:/+=@~*-]{1,256}$`)
	// usagePayerRE is a customer and an organisation.
	usagePayerRE = regexp.MustCompile(`^[A-Za-z0-9._:+=@~*-]{1,128}$`)
	// usageProductRE is a product.
	usageProductRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	// usageEmailRE is any value that holds an "@" between two non-empty parts, a dot after it or not: an address of a local
	// domain is personal data too.
	usageEmailRE = regexp.MustCompile(`[^@\s]+@[^@\s]+`)
	// pseudonymRE is the form of a pseudonym (docs/reference/record-format.md, "Pseudonyms"): p1.<YYYYMM>.<128 bits in base64url>,
	// anywhere in the value, so that a prefix such as "x:" does not hide one.
	pseudonymRE = regexp.MustCompile(`p1\.[0-9]{6}\.[A-Za-z0-9_-]{22}`)
)

// maxAmount is the bound of an amount, plus or minus (2^53 - 1) (record 0022, E1).
const maxAmount = 1<<53 - 1

// statusOutcome is the outcome word of a record's status_id (OCSF: 1 success, 2 failure).
func statusOutcome(statusID int64) string {
	switch statusID {
	case 1:
		return "success"
	case 2:
		return "failure"
	}
	return ""
}

// records says whether a meter records an action of the outcome: only a listed outcome becomes usage evidence, and the default is
// success (record 0007).
func (m MeterDecl) records(outcome string) bool {
	if len(m.Outcomes) == 0 {
		return outcome == "success"
	}
	return slices.Contains(m.Outcomes, outcome)
}

// usageIdent says whether s may be an identifier of a usage event: of its form, and not the shape of an e-mail address or of a
// pseudonym (REQ-AUDIT-132).
func usageIdent(form *regexp.Regexp, s string) bool {
	return form.MatchString(s) && !usageEmailRE.MatchString(s) && !pseudonymRE.MatchString(s)
}

// checkUsage checks the usage events of a message against its record, which passed its own checks (info). It returns the events
// in order, or the first refusal, whose path names the member at fault and never a value.
func (c checker) checkUsage(info recordInfo, events [][]byte) ([]usageEvent, *rejection) {
	if len(events) == 0 {
		return nil, nil
	}
	if len(events) > audit.MaxUsageEvents { // SplitPayload refuses it; the bound is the writer's too (record 0022)
		return nil, &rejection{reasonUsage, "usage"}
	}
	component, ok := strings.CutSuffix(info.actorUID, "@"+c.scope)
	if !ok || component == "" {
		return nil, &rejection{reasonUsage, "usage"}
	}
	when := time.UnixMilli(info.timeMS).UTC().Format("2006-01-02T15:04:05.000Z")
	outcome := statusOutcome(info.statusID)
	allowed := c.actionMeters[info.event]
	out := make([]usageEvent, 0, len(events))
	for i, raw := range events {
		p := "usage[" + strconv.Itoa(i) + "]"
		bad := func(member string) *rejection {
			if member == "" {
				return &rejection{reasonUsage, p}
			}
			return &rejection{reasonUsage, p + "." + member}
		}
		v, err := parseStrict(raw)
		if err != nil {
			return nil, bad("")
		}
		if canon, err := audit.Canonical(v); err != nil || !bytes.Equal(canon, raw) {
			return nil, bad("") // REQ-AUDIT-095: RFC 8785 bytes
		}
		ev, ok := v.(map[string]any)
		if !ok {
			return nil, bad("")
		}
		for k := range ev {
			if !slices.Contains(usageMembers, k) {
				return nil, bad("") // the member's name is not repeated: it may be anything
			}
		}
		if ev["specversion"] != "1.0" {
			return nil, bad("specversion")
		}
		if ev["datacontenttype"] != "application/json" {
			return nil, bad("datacontenttype")
		}
		// REQ-AUDIT-110, REQ-AUDIT-190: the id is the record's uid and the event's position, and the source is the emitting component.
		id := info.uid + "/" + strconv.Itoa(i)
		if ev["id"] != id {
			return nil, bad("id")
		}
		if ev["source"] != component {
			return nil, bad("source")
		}
		// REQ-AUDIT-109: a meter that the action's catalogue entry names and a Meter document declares, not retired, and recording the
		// outcome of the record.
		meter, _ := ev["type"].(string)
		decl, declared := c.meters[meter]
		if meter == "" || !slices.Contains(allowed, meter) || !declared || decl.Retired || !decl.records(outcome) {
			return nil, bad("type")
		}
		if ev["time"] != when {
			return nil, bad("time")
		}
		if sub, present := ev["subject"]; present {
			if s, ok := sub.(string); !ok || !usageIdent(usageIdentRE, s) {
				return nil, bad("subject")
			}
		}
		data, ok := ev["data"].(map[string]any)
		if !ok {
			return nil, bad("data")
		}
		for k := range data {
			if !slices.Contains(dataMembers, k) {
				return nil, bad("data")
			}
		}
		if data["unit"] != decl.Unit {
			return nil, bad("data.unit")
		}
		if n, ok := data["amount"].(int64); !ok || n > maxAmount || n < -maxAmount {
			return nil, bad("data.amount")
		}
		// REQ-AUDIT-193 to 195: the customer and the product are required; the organisation may be absent, never empty.
		for _, f := range []struct {
			name     string
			form     *regexp.Regexp
			required bool
		}{
			{"customer_id", usagePayerRE, true}, {"product_id", usageProductRE, true},
			{"organization_id", usagePayerRE, false}, {"request_id", usageIdentRE, false},
		} {
			x, present := data[f.name]
			if !present && !f.required {
				continue
			}
			if s, ok := x.(string); !ok || !usageIdent(f.form, s) {
				return nil, bad("data." + f.name)
			}
		}
		// Record 0050: the original_id of a repair is absent, or a UUIDv7 older than the message id, as the emitters write it.
		if x, present := data["original_id"]; present {
			if s, ok := x.(string); !ok || audit.CheckOriginalID(s, info.uid) != nil {
				return nil, bad("data.original_id")
			}
		}
		out = append(out, usageEvent{id: id, meter: meter, raw: raw})
	}
	return out, nil
}

// place sets the position of the log key in the document.
func (d *stateDoc) place(key string, t treeState) {
	d.Logs[key] = logSize{Size: t.size, Root: base64.StdEncoding.EncodeToString(t.root[:])}
}

// heldAfter is the list of held usage events after a batch or a start: the previous list without the ids whose message was stored
// (done), with the ids a start adopted without their record (add), and without the ids older than the cutoff, as the hot ids
// are forgotten.
func heldAfter(prev, add []string, done map[string]bool, cutoff int64) []string {
	var out []string
	for _, id := range append(slices.Clone(prev), add...) {
		uid, _, _ := strings.Cut(id, "/")
		if done[uid] || slices.Contains(out, id) {
			continue
		}
		if ms, ok := uidTime(uid); !ok || ms < cutoff {
			continue
		}
		out = append(out, id)
	}
	return out
}

// held is the set of the held usage events of the state (stateDoc.UsageHeld).
func (s *writerState) held() map[string]bool {
	out := make(map[string]bool, len(s.doc.UsageHeld))
	for _, id := range s.doc.UsageHeld {
		out[id] = true
	}
	return out
}
