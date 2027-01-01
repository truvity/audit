package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	configv1alpha1 "github.com/truvity/audit/config/gen/audit/config/v1alpha1"
)

// Kind is a configuration kind: the name that the `kind` member of its documents carries.
type Kind string

// The kinds of audit (records 0015 and 0048).
const (
	KindAuditLog       Kind = "AuditLog"
	KindAuditCatalogue Kind = "AuditCatalogue"
	KindAuditWitnesses Kind = "AuditWitnesses"
	KindMeter          Kind = "Meter"
	KindAuditErasure   Kind = "AuditErasure"
)

// Kinds are the five kinds, in the order a loader reads them.
var Kinds = []Kind{KindAuditLog, KindAuditCatalogue, KindAuditWitnesses, KindMeter, KindAuditErasure}

// Name is the name the document of the kind is read by through the source port: the kebab-case form of the kind. The file driver
// serves it from `<name>.json` (audit-log.json, audit-catalogue.json, audit-witnesses.json, meter.json,
// audit-erasure.json).
func (k Kind) Name() string {
	switch k {
	case KindAuditLog:
		return "audit-log"
	case KindAuditCatalogue:
		return "audit-catalogue"
	case KindAuditWitnesses:
		return "audit-witnesses"
	case KindMeter:
		return "meter"
	case KindAuditErasure:
		return "audit-erasure"
	}
	return ""
}

// DefaultItem is the id of the one item of an AuditLog, of an AuditCatalogue and of an AuditErasure.
const DefaultItem = "default"

// Invalid is a payload that does not fit its kind: the kind, the item, the field and the rule. It never holds a value of the document
// other than the item's id.
type Invalid struct {
	Kind  Kind
	Item  string
	Field string
	Rule  string
}

func (e *Invalid) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "config: %s", e.Kind)
	if e.Item != "" {
		fmt.Fprintf(&b, " item %q", e.Item)
	}
	if e.Field != "" {
		fmt.Fprintf(&b, ": %s", e.Field)
	}
	fmt.Fprintf(&b, ": %s", e.Rule)
	return b.String()
}

// item is one member of a payload: the item's id and its JSON.
type item struct {
	id  string
	raw json.RawMessage
}

// items reads a payload: one JSON object that maps each item's id to the item, with no id twice and nothing after it.
func items(kind Kind, payload []byte) ([]item, error) {
	bad := func(rule string) error { return &Invalid{Kind: kind, Rule: rule} }
	d := json.NewDecoder(bytes.NewReader(payload))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, bad("the payload is not a JSON object of items")
	}
	var out []item
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, bad("the payload is not a JSON object of items")
		}
		id, _ := t.(string)
		if slices.ContainsFunc(out, func(i item) bool { return i.id == id }) {
			return nil, bad("an item id is used twice")
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, bad("the payload is not a JSON object of items")
		}
		out = append(out, item{id: id, raw: raw})
	}
	if _, err := d.Token(); err != nil {
		return nil, bad("the payload is not a JSON object of items")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, bad("the payload has more after its object")
	}
	return out, nil
}

// unmarshal reads one item into m: an object, every member a field of the message under its snake_case name, no field twice. The
// error of protojson is not kept, because it may quote a value.
func unmarshal(kind Kind, it item, m proto.Message) error {
	if t := bytes.TrimLeft(it.raw, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return &Invalid{Kind: kind, Item: it.id, Rule: "the item is not an object"}
	}
	if err := protojson.Unmarshal(it.raw, m); err != nil {
		return &Invalid{Kind: kind, Item: it.id, Rule: "the item does not fit the kind: an unknown member, a wrong type or a member twice"}
	}
	return nil
}

// The forms of the words the kinds hold.
var (
	// segmentRE: a project, a scope or a log id; each is a segment of an origin and of a path in the bucket.
	segmentRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	// tenantRE: a tenant's id, one part of an address (the writer's rule of metadata.tenant_uid), but for "-", "." and "..".
	tenantRE = regexp.MustCompile(`^[a-z0-9._-]{1,128}$`)
	// driverRE: the name of a blob driver.
	driverRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	// nameRE: a bucket's name, a role, a product name: printable ASCII without a space.
	nameRE = regexp.MustCompile(`^[!-~]{1,1000}$`)
	// profileRE: the id of a compliance profile (profiles/<id>.yaml).
	profileRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	// storageClassRE: a storage class in the driver's words.
	storageClassRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	// hostRE: the host of an origin.
	hostRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,252}$`)
	// actionRE: an action name, two or more words joined by dots. A word starts with a lower-case letter and holds lower-case
	// letters, digits, "_" and single hyphens between them, so a product named with a hyphen (url-shortener.link.create) fits.
	actionRE = regexp.MustCompile(`^[a-z][a-z0-9_]*(-[a-z0-9_]+)*(\.[a-z][a-z0-9_]*(-[a-z0-9_]+)*)+$`)
	// releaseRE: a semantic version as semver.org writes it, without a "v" (the emitter's ValidRelease).
	releaseRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)` +
		`(-(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(\.(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*)?` +
		`(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
	// meterNameRE and unitRE: a meter's name and unit, in the forms of the emitters (record 0049, emitter/vectors/usage-names.json).
	meterNameRE = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	unitRE      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	// vkeyNameRE and vkeyIDRE: the name and the key id of a C2SP verifier key.
	vkeyNameRE = regexp.MustCompile(`^[!-*,-~]{1,256}$`) // printable ASCII without a space or "+"
	vkeyIDRE   = regexp.MustCompile(`^[0-9a-f]{8}$`)
)

// checker collects the first rule an item breaks.
type checker struct {
	kind Kind
	item string
	err  error
}

func (c *checker) fail(field, rule string) {
	if c.err == nil {
		c.err = &Invalid{Kind: c.kind, Item: c.item, Field: field, Rule: rule}
	}
}

func (c *checker) match(field, v string, re *regexp.Regexp, rule string) {
	if !re.MatchString(v) {
		c.fail(field, rule)
	}
}

func (c *checker) oneOf(field, v string, words ...string) {
	if !slices.Contains(words, v) {
		c.fail(field, "must be one of "+strings.Join(words, ", "))
	}
}

// list checks every member of a list against re, and that none is there twice.
func (c *checker) list(field string, vs []string, re *regexp.Regexp, rule string) {
	for i, v := range vs {
		c.match(fmt.Sprintf("%s[%d]", field, i), v, re, rule)
		if slices.Contains(vs[:i], v) {
			c.fail(fmt.Sprintf("%s[%d]", field, i), "is listed twice")
		}
	}
}

// decodeAuditLog reads the one item `default` of an AuditLog and checks it on its own. What it must agree with (the writer's project
// and scope, the witnesses) is checked on the set.
func decodeAuditLog(payload []byte) (*configv1alpha1.AuditLog, error) {
	its, err := items(KindAuditLog, payload)
	if err != nil {
		return nil, err
	}
	if len(its) != 1 || its[0].id != DefaultItem {
		return nil, &Invalid{Kind: KindAuditLog, Rule: "the document has exactly one item, default"}
	}
	al := &configv1alpha1.AuditLog{}
	if err := unmarshal(KindAuditLog, its[0], al); err != nil {
		return nil, err
	}
	c := &checker{kind: KindAuditLog, item: DefaultItem}
	c.match("project", al.GetProject(), segmentRE, "must be 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	c.match("scope", al.GetScope(), segmentRE, "must be 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	b := al.GetBucket()
	if b == nil {
		c.fail("bucket", "is required")
	} else {
		c.match("bucket.driver", b.GetDriver(), driverRE, "must be a lower-case word")
		c.match("bucket.name", b.GetName(), nameRE, "must be printable ASCII without a space")
		c.oneOf("bucket.lock_mode", b.GetLockMode(), "none", "removable", "compliance")
		if b.GetBucketGuard() != "" {
			c.oneOf("bucket.bucket_guard", b.GetBucketGuard(), "report", "require")
		}
		c.list("bucket.breakglass_roles", b.GetBreakglassRoles(), nameRE, "must be printable ASCII without a space")
	}
	if len(al.GetLogs()) == 0 {
		c.fail("logs", "needs at least one log")
	}
	for i, l := range al.GetLogs() {
		f := fmt.Sprintf("logs[%d]", i)
		c.oneOf(f+".kind", l.GetKind(), "audit", "usage")
		c.match(f+".id", l.GetId(), segmentRE, "must be 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit")
		if slices.ContainsFunc(al.GetLogs()[:i], func(o *configv1alpha1.Log) bool { return o.GetKind() == l.GetKind() && o.GetId() == l.GetId() }) {
			c.fail(f, "the kind and id are declared twice")
		}
		tail := "/" + al.GetScope() + "/" + al.GetProject() + "/" + l.GetKind() + "/" + l.GetId()
		host, ok := strings.CutSuffix(l.GetOrigin(), tail)
		if !ok || !hostRE.MatchString(host) {
			c.fail(f+".origin", "must be <host>/<scope>/<project>/<kind>/<id> of this document")
		}
		if l.GetFloors() != "" {
			c.oneOf(f+".floors", l.GetFloors(), "enforce", "report")
		}
		for j, t := range l.GetTiers() {
			tf := fmt.Sprintf("%s.tiers[%d]", f, j)
			if t.GetAfterDays() == 0 {
				c.fail(tf+".after_days", "must be at least 1")
			}
			if j > 0 && t.GetAfterDays() <= l.GetTiers()[j-1].GetAfterDays() {
				c.fail(tf+".after_days", "the tiers must be in increasing age")
			}
			c.match(tf+".storage_class", t.GetStorageClass(), storageClassRE, "must be a storage class word")
		}
		c.list(f+".profiles", l.GetProfiles(), profileRE, "must be the id of a profile")
	}
	// The writer does not read the list: it accepts only a metadata.product.name equal to the project, one writer for each project
	// (records 0002 and 0047). Any other list would say that a name is accepted that is refused.
	if ps := al.GetProducts(); len(ps) != 1 || ps[0] != al.GetProject() {
		c.fail("products", "must hold exactly one name, the project's own: the writer accepts no other metadata.product.name")
	}
	return al, c.err
}

// decodeAuditCatalogue reads the one item `default` of an AuditCatalogue. Whether its schemas compile and keep the schema policy is
// the host's check (Options.Check), which holds the compiler.
func decodeAuditCatalogue(payload []byte) (*configv1alpha1.AuditCatalogue, error) {
	its, err := items(KindAuditCatalogue, payload)
	if err != nil {
		return nil, err
	}
	if len(its) != 1 || its[0].id != DefaultItem {
		return nil, &Invalid{Kind: KindAuditCatalogue, Rule: "the document has exactly one item, default"}
	}
	cat := &configv1alpha1.AuditCatalogue{}
	if err := unmarshal(KindAuditCatalogue, its[0], cat); err != nil {
		return nil, err
	}
	c := &checker{kind: KindAuditCatalogue, item: DefaultItem}
	c.match("release", cat.GetRelease(), releaseRE, "must be a semantic version without a v")
	if cat.GetPolicy() == 0 {
		c.fail("policy", "must be at least 1")
	}
	if len(cat.GetActions()) == 0 {
		c.fail("actions", "needs at least one action")
	}
	c.list("actions", cat.GetActions(), actionRE, "must be two or more lower-case words joined by dots, with a hyphen only inside a word")
	const defs = "defs.schema.json"
	var names []string
	for i, s := range cat.GetSchemas() {
		f := fmt.Sprintf("schemas[%d]", i)
		n := s.GetName()
		action, isAction := strings.CutSuffix(n, ".schema.json")
		if n != defs && (!isAction || !slices.Contains(cat.GetActions(), action)) {
			c.fail(f+".name", "names no action of the catalogue and is not "+defs)
		}
		if slices.Contains(names, n) {
			c.fail(f+".name", "is listed twice")
		}
		names = append(names, n)
		if j := bytes.TrimLeft([]byte(s.GetJson()), " \t\r\n"); len(j) == 0 || j[0] != '{' || !json.Valid(j) {
			c.fail(f+".json", "must be a JSON object")
		}
	}
	if !slices.Contains(names, defs) {
		c.fail("schemas", "needs "+defs)
	}
	for i, a := range cat.GetActions() {
		if !slices.Contains(names, a+".schema.json") {
			c.fail(fmt.Sprintf("actions[%d]", i), "has no schema")
		}
	}
	// Record 0028: the meters of each metered action, by name. Whether a Meter document declares each is the writer's check of a
	// message, so a catalogue and the Meter documents may be published in either order.
	for i, am := range cat.GetActionMeters() {
		f := fmt.Sprintf("action_meters[%d]", i)
		if !slices.Contains(cat.GetActions(), am.GetAction()) {
			c.fail(f+".action", "names no action of the catalogue")
		}
		if slices.ContainsFunc(cat.GetActionMeters()[:i], func(o *configv1alpha1.ActionMeters) bool { return o.GetAction() == am.GetAction() }) {
			c.fail(f+".action", "is listed twice")
		}
		if len(am.GetMeters()) == 0 {
			c.fail(f+".meters", "needs at least one meter")
		}
		c.list(f+".meters", am.GetMeters(), meterNameRE, "must be the name of a meter")
	}
	return cat, c.err
}

// decodeAuditWitnesses reads the items of an AuditWitnesses, one for each log, by `<kind>/<log id>`.
func decodeAuditWitnesses(payload []byte) (map[string]*configv1alpha1.AuditWitnesses, error) {
	its, err := items(KindAuditWitnesses, payload)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*configv1alpha1.AuditWitnesses, len(its))
	for _, it := range its {
		c := &checker{kind: KindAuditWitnesses, item: it.id}
		kind, id, _ := strings.Cut(it.id, "/")
		if (kind != "audit" && kind != "usage") || !segmentRE.MatchString(id) {
			c.fail("", "the item id must be <kind>/<log id>")
			return nil, c.err
		}
		w := &configv1alpha1.AuditWitnesses{}
		if err := unmarshal(KindAuditWitnesses, it, w); err != nil {
			return nil, err
		}
		cosigners := uint32(0)
		for i, wt := range w.GetWitnesses() {
			f := fmt.Sprintf("witnesses[%d]", i)
			c.oneOf(f+".driver", wt.GetDriver(), "none", "peer", "external")
			if wt.GetDriver() == "none" {
				if wt.GetVerifierKey() != "" || wt.GetAddress() != "" {
					c.fail(f, "a witness of the driver none has no verifier key and no address")
				}
				continue
			}
			cosigners++
			if !validVerifierKey(wt.GetVerifierKey()) {
				c.fail(f+".verifier_key", "must be a verifier key: <name>+<hex key id>+<base64 key>")
			}
			if slices.ContainsFunc(w.GetWitnesses()[:i], func(o *configv1alpha1.Witness) bool { return o.GetVerifierKey() == wt.GetVerifierKey() }) {
				c.fail(f+".verifier_key", "is listed twice")
			}
			if u, err := url.Parse(wt.GetAddress()); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				c.fail(f+".address", "must be an http or https URL")
			}
		}
		if w.GetRequired() > cosigners {
			c.fail("required", "is more than the witnesses that cosign")
		}
		if c.err != nil {
			return nil, c.err
		}
		out[it.id] = w
	}
	return out, nil
}

// validVerifierKey reports whether s has the form of a C2SP signed-note verifier key: a name, the key id in eight lower-case hex
// digits, and the key in standard base64, joined by "+".
func validVerifierKey(s string) bool {
	parts := strings.Split(s, "+")
	if len(parts) != 3 || !vkeyNameRE.MatchString(parts[0]) || !vkeyIDRE.MatchString(parts[1]) {
		return false
	}
	k, err := base64.StdEncoding.Strict().DecodeString(parts[2])
	return err == nil && len(k) > 1
}

// decodeMeters reads the items of a Meter document, one for each meter, by its name. An item that lists no outcome gets `success`.
func decodeMeters(payload []byte) (map[string]*configv1alpha1.Meter, error) {
	its, err := items(KindMeter, payload)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*configv1alpha1.Meter, len(its))
	for _, it := range its {
		m := &configv1alpha1.Meter{}
		if err := unmarshal(KindMeter, it, m); err != nil {
			return nil, err
		}
		c := &checker{kind: KindMeter, item: it.id}
		c.match("name", m.GetName(), meterNameRE, "must be 1 to 64 lower-case letters, digits, '_', '.' or '-', starting with a letter")
		if m.GetName() != it.id {
			c.fail("name", "must equal the item's id")
		}
		c.match("unit", m.GetUnit(), unitRE, "must be 1 to 32 lower-case letters, digits or '_', starting with a letter")
		c.oneOf("kind", m.GetKind(), "count", "gauge")
		switch {
		case m.GetKind() == "gauge":
			c.oneOf("combine", m.GetCombine(), "avg", "max", "last")
		case m.GetCombine() != "":
			c.fail("combine", "only a gauge has one")
		}
		for i, o := range m.GetOutcomes() {
			c.oneOf(fmt.Sprintf("outcomes[%d]", i), o, "success", "failure")
			if slices.Contains(m.GetOutcomes()[:i], o) {
				c.fail(fmt.Sprintf("outcomes[%d]", i), "is listed twice")
			}
		}
		if c.err != nil {
			return nil, c.err
		}
		if len(m.GetOutcomes()) == 0 {
			m.Outcomes = []string{"success"}
		}
		out[it.id] = m
	}
	return out, nil
}

// decodeAuditErasure reads the one item `default` of an AuditErasure (record 0048). That no line of the document in force is missing is
// checked on the set (CheckErasure).
func decodeAuditErasure(payload []byte) (*configv1alpha1.AuditErasure, error) {
	its, err := items(KindAuditErasure, payload)
	if err != nil {
		return nil, err
	}
	if len(its) != 1 || its[0].id != DefaultItem {
		return nil, &Invalid{Kind: KindAuditErasure, Rule: "the document has exactly one item, default"}
	}
	e := &configv1alpha1.AuditErasure{}
	if err := unmarshal(KindAuditErasure, its[0], e); err != nil {
		return nil, err
	}
	c := &checker{kind: KindAuditErasure, item: DefaultItem}
	c.match("scope", e.GetScope(), segmentRE, "must be 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	day := func(field, v string) {
		if _, err := time.Parse(time.DateOnly, v); v != "" && err != nil {
			c.fail(field, "must be a day, YYYY-MM-DD")
		}
	}
	seen := make(map[string]bool, len(e.GetTenants()))
	for i, t := range e.GetTenants() {
		f := fmt.Sprintf("tenants[%d]", i)
		id := t.GetTenant()
		c.match(f+".tenant", id, tenantRE, "must be a tenant's id: 1 to 128 lower-case letters, digits, '-', '_' and '.'")
		if id == "-" || id == "." || id == ".." {
			c.fail(f+".tenant", "is not a tenant's id")
		}
		if seen[id] {
			c.fail(f+".tenant", "is listed twice")
		}
		seen[id] = true
		if t.GetPseudonym() == "" {
			c.fail(f+".pseudonym", "is required: the pseudonym keys of a tenant go first")
		}
		day(f+".pseudonym", t.GetPseudonym())
		day(f+".evidence", t.GetEvidence())
	}
	return e, c.err
}

// CheckErasure refuses next when a tenant or a purpose that prev lists is missing from it: an erasure is never taken back (record 0048).
// The days may be corrected. A nil prev lists nothing. The error is an *Invalid, and it names no tenant.
func CheckErasure(prev, next *configv1alpha1.AuditErasure) error {
	now := make(map[string]*configv1alpha1.ErasedTenant, len(next.GetTenants()))
	for _, t := range next.GetTenants() {
		now[t.GetTenant()] = t
	}
	for i, t := range prev.GetTenants() {
		n := now[t.GetTenant()]
		if n == nil || t.GetPseudonym() != "" && n.GetPseudonym() == "" || t.GetEvidence() != "" && n.GetEvidence() == "" {
			return &Invalid{Kind: KindAuditErasure, Item: DefaultItem, Field: "tenants",
				Rule: fmt.Sprintf("line %d of the document before is not there any more: an erasure is never taken back", i)}
		}
	}
	return nil
}
