package emitter

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// The usage part of a message (records 0006, 0007, 0017 and 0021; docs/reference/usage-event.md). One call builds the
// security record and its usage events under one message id: each event is a CloudEvents 1.0 event in structured mode, as
// RFC 8785 JSON, whose id is the record's metadata.uid, a slash and its position in the usage part.

const (
	// MaxUsageEvents is the most usage events one message carries (record 0022).
	MaxUsageEvents = 64
	// EnvelopeVersion is the first byte of a payload that carries usage events: not '{', so a writer tells it apart from a
	// bare record without guessing (docs/reference/emitters.md, "The message").
	EnvelopeVersion byte = 0x01
	// envelopeLenBytes is the width of each length and of the count of the envelope: 4 bytes, big-endian.
	envelopeLenBytes = 4
)

// A MeterKind is the kind of a meter (record 0007): a count adds up over any span, a gauge is an absolute sample.
type MeterKind string

// The kinds of a meter.
const (
	MeterCount MeterKind = "count"
	MeterGauge MeterKind = "gauge"
)

// A Meter is one meter an action may carry, as the action table names it and a Meter document declares it (record 0007,
// docs/reference/config-kinds.md): the CloudEvents type of its events, the unit, the kind, how the samples of a gauge
// combine, the outcomes it records, and whether it is retired.
type Meter struct {
	Name     string    // the CloudEvents type, e.g. "example.requests"
	Unit     string    // a lower-case word, e.g. "requests"
	Kind     MeterKind // count or gauge
	Combine  string    // for a gauge: avg, max or last; empty for a count
	Outcomes []Status  // the outcomes it records; nil is success alone
	Retired  bool      // a retired meter stays in the table and no release emits it
}

// records says whether the meter records an action of the outcome s: only a listed outcome becomes usage evidence, and the
// default is success (record 0007, "Only declared outcomes become usage evidence").
func (m Meter) records(s Status) bool {
	if len(m.Outcomes) == 0 {
		return s == StatusSuccess
	}
	return slices.Contains(m.Outcomes, s)
}

// A Use is one measurement of a usage part: a meter of the action's row and a signed amount within +-(2^53-1).
type Use struct {
	Meter  string
	Amount int64
}

// Usage is the usage part of an event (records 0006, 0017 and 0021). It holds no personal data: the identifiers are opaque
// ids, and a value with the shape of an e-mail address is refused.
type Usage struct {
	// CustomerID is data.customer_id: who pays the product for the use. Required, 1 to 128 characters.
	CustomerID string
	// ProductID is data.product_id: a lower-case letter, then at most 62 of a-z, 0-9 and '-'. Required.
	ProductID string
	// OrganizationID is data.organization_id, in the form of CustomerID: nil when the product does not know the organisation, which is left out. A
	// present and empty value is refused: absent is valid, empty is not (record 0017).
	OrganizationID *string
	// RequestID is data.request_id; "" when there is none.
	RequestID string
	// Key is the CloudEvents subject, the aggregation key: a key of the product's own within the tenant, never personal data.
	// "" is the event's tenant, and with no tenant either the event has no subject.
	Key string
	// Uses are the measurements, one usage event each, in order. At least one and at most MaxUsageEvents.
	Uses []Use
}

// The forms of the names of a usage part (record 0049). vectors/usage-names.json holds values that each takes and refuses; the Rust crate,
// the writer and the configuration loader are held to the same file.
var (
	// identRE is the form of a request id and a key, the value type ident of the action table: an id, never text.
	identRE = regexp.MustCompile(`^[A-Za-z0-9._:/+=@~*-]{1,256}$`)
	// payerRE is the form of a customer and an organisation: an ident without "/", of at most 128 characters.
	payerRE = regexp.MustCompile(`^[A-Za-z0-9._:+=@~*-]{1,128}$`)
	// usageProductRE is the form of the product of a usage event, data.product_id. It is not productRE (names.go), which is the
	// form of Config.Product, the writer's project.
	usageProductRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	// meterRE is the form of a meter's name.
	meterRE = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	// unitRE is the form of a meter's unit.
	unitRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

// pseudonymShapeRE is the form of a pseudonym (record 0011, "Pseudonyms"): p1.<YYYYMM>.<first 128 bits, base64url, no padding>. A usage
// event carries no pseudonym (record 0006), so an identifier that holds one anywhere, behind a prefix such as "x:" too, is refused, as
// the writer refuses it.
var pseudonymShapeRE = regexp.MustCompile(`p1\.[0-9]{6}\.[A-Za-z0-9_-]{22}`)

// usageAtRE is a value with an "@" between two non-empty parts, a dot after it or not: an address of a local domain is personal
// data too. A usage identifier is refused for it, as the writer refuses it; the records keep the e-mail shape of emailShaped.
var usageAtRE = regexp.MustCompile(`[^@\s]+@[^@\s]+`)

// identOK reports whether s is of the form, is not the shape of an address and holds no pseudonym.
func identOK(form *regexp.Regexp, s string) bool {
	return form.MatchString(s) && !usageAtRE.MatchString(s) && !pseudonymShapeRE.MatchString(s)
}

// ValidCustomerID reports whether s may be the customer_id of a usage event, and so also the organization_id, which has the
// same form: 1 to 128 characters of A-Z, a-z, 0-9 and "._:+=@~*-", with no "@" between two non-empty parts and no pseudonym
// (record 0049). An absent organization_id is a nil Usage.OrganizationID; "" is not valid. The same corpus,
// vectors/usage-names.json, runs through the Rust crate; so for ValidProductID, ValidMeter and ValidUnit.
func ValidCustomerID(s string) bool { return identOK(payerRE, s) }

// ValidProductID reports whether s may be the product_id of a usage event: a lower-case letter, then at most 62 of a-z, 0-9
// and '-'. It is not the form of Config.Product.
func ValidProductID(s string) bool { return identOK(usageProductRE, s) }

// ValidMeter reports whether s may be the name of a meter: a lower-case letter, then at most 63 of a-z, 0-9, '_', '.' and
// '-'. It says nothing about whether an action's row declares the meter.
func ValidMeter(s string) bool { return meterRE.MatchString(s) }

// ValidUnit reports whether s may be the unit of a meter: a lower-case letter, then at most 31 of a-z, 0-9 and '_'.
func ValidUnit(s string) bool { return unitRE.MatchString(s) }

// checkIdent refuses a value that identOK does not take.
func checkIdent(form *regexp.Regexp, s, path string) error {
	if !identOK(form, s) {
		return refusal.New(connect.CodeInvalidArgument, "schema", path)
	}
	return nil
}

// validateUsage checks a usage part against the meters of its action's row: the identifiers, and for each use a declared,
// unretired meter and an amount within bounds. The first refusal names its member, never a value.
func validateUsage(u *Usage, meters []Meter) error {
	if len(u.Uses) == 0 {
		return refusal.New(connect.CodeInvalidArgument, "schema", "usage.uses")
	}
	if len(u.Uses) > MaxUsageEvents {
		return refusal.New(connect.CodeInvalidArgument, "bound", "usage.uses")
	}
	if err := checkIdent(payerRE, u.CustomerID, "usage.customer_id"); err != nil {
		return err
	}
	if err := checkIdent(usageProductRE, u.ProductID, "usage.product_id"); err != nil {
		return err
	}
	if u.OrganizationID != nil {
		if err := checkIdent(payerRE, *u.OrganizationID, "usage.organization_id"); err != nil {
			return err
		}
	}
	for _, f := range []struct{ v, path string }{{u.RequestID, "usage.request_id"}, {u.Key, "usage.key"}} {
		if f.v == "" {
			continue
		}
		if err := checkIdent(identRE, f.v, f.path); err != nil {
			return err
		}
	}
	for i, use := range u.Uses {
		p := "usage.uses[" + strconv.Itoa(i) + "]"
		m, ok := meterOf(meters, use.Meter)
		if !ok || m.Retired {
			// Record 0007: the emitter refuses a meter that no Meter document declares, and no release emits a retired one.
			return refusal.New(connect.CodeInvalidArgument, "meter", p+".meter")
		}
		if use.Amount > maxSafeInt || use.Amount < -maxSafeInt {
			return refusal.New(connect.CodeInvalidArgument, "bound", p+".amount")
		}
	}
	return nil
}

func meterOf(meters []Meter, name string) (Meter, bool) {
	for _, m := range meters {
		if m.Name == name {
			return m, true
		}
	}
	return Meter{}, false
}

// A UsageInput is everything the usage events of a message depend on, resolved: BuildUsage takes it, so that the bytes
// depend on no clock.
type UsageInput struct {
	Component string  // the CloudEvents source: the emitting component
	UID       string  // the message id, the record's metadata.uid
	TimeMS    int64   // the time of use, in Unix milliseconds: the record's time
	Tenant    string  // the event's tenant, the subject when Usage.Key is empty
	Status    Status  // the outcome of the action
	Meters    []Meter // the meters of the action's row
	Usage     Usage
	// OriginalID is data.original_id of each event of a repair (record 0050), as Event.OriginalID; "" for none.
	OriginalID string
}

// BuildUsage checks a usage part and lays out its usage events, each as RFC 8785 bytes, in order. Only a use whose meter
// records the outcome becomes an event, so a refusal carries none (record 0007); the position n of an event's id counts the
// events built, from 0. It is the pure builder behind the emitter, for the shared vectors.
func BuildUsage(in UsageInput) ([][]byte, error) {
	if err := validateUsage(&in.Usage, in.Meters); err != nil {
		return nil, err
	}
	if in.OriginalID != "" {
		if err := CheckOriginalID(in.OriginalID, in.UID); err != nil {
			return nil, err
		}
	}
	u := in.Usage
	subject := u.Key
	if subject == "" {
		subject = in.Tenant
	}
	when := time.UnixMilli(in.TimeMS).UTC().Format("2006-01-02T15:04:05.000Z")
	var out [][]byte
	for _, use := range u.Uses {
		m, _ := meterOf(in.Meters, use.Meter)
		if !m.records(in.Status) {
			continue
		}
		data := map[string]any{
			"unit":        m.Unit,
			"amount":      use.Amount,
			"customer_id": u.CustomerID,
			"product_id":  u.ProductID,
		}
		if u.OrganizationID != nil {
			data["organization_id"] = *u.OrganizationID
		}
		if u.RequestID != "" {
			data["request_id"] = u.RequestID
		}
		if in.OriginalID != "" {
			data[originalIDKey] = in.OriginalID
		}
		ev := map[string]any{
			"specversion":     "1.0",
			"id":              in.UID + "/" + strconv.Itoa(len(out)),
			"source":          in.Component,
			"type":            m.Name,
			"time":            when,
			"datacontenttype": "application/json",
			"data":            data,
		}
		if subject != "" {
			ev["subject"] = subject
		}
		b, err := Canonical(ev)
		if err != nil {
			return nil, err
		}
		if len(b) > RecordMax {
			return nil, refusal.New(connect.CodeInvalidArgument, "bound", "usage")
		}
		out = append(out, b)
	}
	return out, nil
}

// EncodePayload is the payload of a message: the bare record when there are no usage events, byte for byte the payload of a
// message without usage; otherwise the versioned envelope of record 0022: the version byte
// 0x01, the record's length and the record, the count of events, and each event's length and the event. Every length and the
// count are 4 bytes, big-endian.
//
// The framing is the one place the envelope's bytes are made, so that a change of it is a change here and in SplitPayload.
func EncodePayload(record []byte, events [][]byte) ([]byte, error) {
	if len(events) == 0 {
		return record, nil
	}
	if len(events) > MaxUsageEvents {
		return nil, refusal.New(connect.CodeInvalidArgument, "bound", "usage")
	}
	n := 1 + envelopeLenBytes + len(record) + envelopeLenBytes
	for _, e := range events {
		n += envelopeLenBytes + len(e)
	}
	b := make([]byte, 0, n)
	b = append(b, EnvelopeVersion)
	b = binary.BigEndian.AppendUint32(b, uint32(len(record))) //nolint:gosec // a record is at most RecordMax bytes
	b = append(b, record...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(events))) //nolint:gosec // at most MaxUsageEvents
	for _, e := range events {
		b = binary.BigEndian.AppendUint32(b, uint32(len(e))) //nolint:gosec // an event is at most RecordMax bytes
		b = append(b, e...)
	}
	return b, nil
}

// SplitPayload reads a payload made by EncodePayload: a bare record (it begins with '{') comes back with no events, and an
// envelope comes back as its record and its events. It refuses an unknown version byte, a length that runs past the end, a
// part above RecordMax, an envelope with no events or more than MaxUsageEvents, a count that disagrees with the frames, and
// trailing bytes. It does not check what the parts hold.
func SplitPayload(payload []byte) (record []byte, events [][]byte, err error) {
	bad := func(what string) error {
		return refusal.New(connect.CodeInvalidArgument, "envelope", what)
	}
	if len(payload) == 0 {
		return nil, nil, bad("payload")
	}
	if payload[0] == '{' {
		return payload, nil, nil
	}
	if payload[0] != EnvelopeVersion {
		return nil, nil, bad("version")
	}
	rest := payload[1:]
	take := func(what string) ([]byte, error) {
		if len(rest) < envelopeLenBytes {
			return nil, bad(what)
		}
		l := binary.BigEndian.Uint32(rest)
		rest = rest[envelopeLenBytes:]
		if l == 0 || l > RecordMax || int(l) > len(rest) {
			return nil, bad(what)
		}
		part := rest[:l]
		rest = rest[l:]
		return part, nil
	}
	record, err = take("record")
	if err != nil {
		return nil, nil, err
	}
	if len(rest) < envelopeLenBytes {
		return nil, nil, bad("count")
	}
	count := binary.BigEndian.Uint32(rest)
	rest = rest[envelopeLenBytes:]
	if count == 0 || count > MaxUsageEvents {
		return nil, nil, bad("count")
	}
	for i := range count {
		e, err := take(fmt.Sprintf("events[%d]", i))
		if err != nil {
			return nil, nil, err
		}
		events = append(events, e)
	}
	if len(rest) != 0 {
		return nil, nil, bad("trailing")
	}
	return record, events, nil
}

// checkMeters refuses the meters of a row that a Meter document could not declare: a name or unit not of its form (record 0049), a kind
// that is not count or gauge, a gauge without avg, max or last, a count with a combination, an outcome other than success and
// failure or one listed twice, and a meter twice in the row.
func checkMeters(action string, meters []Meter) error {
	seen := map[string]bool{}
	for _, m := range meters {
		bad := func(what string) error {
			return fmt.Errorf("audit table: the meter %q of the action %q: %s", m.Name, action, what)
		}
		if !ValidMeter(m.Name) {
			return bad("the name is not a lower-case letter and at most 63 of a-z, 0-9, '_', '.' and '-'")
		}
		if seen[m.Name] {
			return bad("it is twice in the row")
		}
		seen[m.Name] = true
		if !ValidUnit(m.Unit) {
			return bad("the unit is not a lower-case letter and at most 31 of a-z, 0-9 and '_'")
		}
		switch m.Kind {
		case MeterCount:
			if m.Combine != "" {
				return bad("a count has no combination")
			}
		case MeterGauge:
			if m.Combine != "avg" && m.Combine != "max" && m.Combine != "last" {
				return bad("a gauge combines by avg, max or last")
			}
		default:
			return bad("the kind is not count or gauge")
		}
		for i, o := range m.Outcomes {
			if (o != StatusSuccess && o != StatusFailure) || slices.Contains(m.Outcomes[:i], o) {
				return bad("the outcomes are success and failure, each once")
			}
		}
	}
	return nil
}

// sameMeter says whether two declarations of one meter name agree: a meter is one document, whichever rows name it.
func sameMeter(a, b Meter) bool {
	return a.Name == b.Name && a.Unit == b.Unit && a.Kind == b.Kind && a.Combine == b.Combine && a.Retired == b.Retired &&
		a.records(StatusSuccess) == b.records(StatusSuccess) && a.records(StatusFailure) == b.records(StatusFailure)
}
