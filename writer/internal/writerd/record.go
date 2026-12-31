package writerd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/mod/semver"

	audit "github.com/truvity/audit/emitter"
)

// A rejection is why the writer refused a message: a word from the closed list below and the path of the field at
// fault. It never holds a value of the record (0030: a record may carry what must not be repeated).
type rejection struct{ Reason, Path string }

func (r *rejection) Error() string { return "rejected: " + r.Reason + " " + r.Path }

// The reasons of a rejection.
const (
	reasonCanonical = "canonical" // not RFC 8785 bytes of a record of the sluis form
	reasonSchema    = "schema"    // a required field is missing or has another type
	reasonBound     = "bound"     // larger than the writer takes
	reasonAction    = "action"    // metadata.event_code is not in the catalogue
	reasonRelease   = "release"   // metadata.product.version is newer than the catalogue's release, or not a version
	reasonBoundary  = "boundary"  // metadata.log_name is another scope (the word of sluis's boundary is kept)
	reasonProduct   = "product"   // metadata.product.name is not the project's
	reasonEmitter   = "emitter"   // actor.user.uid is not the emitter the transport saw
	reasonTenant    = "tenant"    // metadata.tenant_uid is not a tenant id
	reasonUsage     = "usage"     // a usage part that fails its checks (usage.go), or that no usage log of the AuditLog can take
	reasonStale     = "stale"     // older than the writer remembers ids for
	reasonErased    = "erased"    // the evidence keys of the record's tenant are erased (record 0048)
	reasonFuture    = "future"    // more than the allowed skew ahead of the writer's clock
	// reasonRetry is not a reason of a refusal and never reaches the quarantine or a seal entry: the validation of the
	// record did not finish in time, so the batch is delivered again (see validate and processBatch).
	reasonRetry = "retry"
	// pathStuck is the path of a reasonRetry that is not about the record: maxStuck validations that timed out are still
	// running, so none was started.
	pathStuck = "stuck"
)

// maxDepth bounds the nesting the parser follows; the canonical form refuses more than this as well.
const maxDepth = 16

// recordInfo is what the clear envelope of an entry is made of: a projection of the record (0029, "Encryption").
type recordInfo struct {
	uid, event, tenant, actorUID, product string
	classUID, activityID, statusID        int64
	timeMS, actorTypeID                   int64
}

// catalogue is the set of action names of the AuditCatalogue.
type catalogue map[string]struct{}

// checker validates the messages of one project's log against its AuditCatalogue: the action table of the newest
// release, with the JSON Schema of each action's records (0030, "The catalogue is the table with its schemas").
type checker struct {
	scope, project string
	release        string // the release of the catalogue, a semantic version with a "v"
	actions        catalogue
	schemas        *audit.Schemas
	// workloadEmitters are the emitters allowed to write a type 4 actor, a verified workload caller (record 0038), and the
	// `unknown` actor of a gate's refusal (record 0039, gateRefusal); none by default.
	workloadEmitters map[string]struct{}
	// actionMeters are the meters each action may carry, by name (the catalogue's action_meters, record 0028), and meters the
	// Meter documents by name. A usage event is checked against both (usage.go).
	actionMeters map[string][]string
	meters       map[string]MeterDecl
	// The backstop of validation (see validate): how long one record may take, zero for the default, how many timed-out
	// validations may still be running, and a replacement for the schemas' own Validate, for tests.
	budget  time.Duration
	running *atomic.Int32
	valid   func(name string, rec []byte) error
}

// validateBudget is how long the schema validation of one record may take before the writer gives up on this attempt. The
// policy of the catalogue (the emitter module's policy.go) bounds the work to a few milliseconds, so this limit protects nothing the
// cost limit does not; it is a backstop for an engine that misbehaves, and so it is generous: wall-clock on a small board
// stalls under a re-sync or a load of the CPU, and a slow moment must not take a legitimate record out of the log.
const validateBudget = 5 * time.Second

// maxStuck is how many validations that timed out may still be running before the writer stops starting new ones.
const maxStuck = 4

// maxSlowAttempts is how many times one record may time out before the writer refuses it.
const maxSlowAttempts = 3

// validate validates a record against the schema of its action within the budget. A validation that does not finish is a
// retry and not a refusal: errValidateSlow (or errValidateStuck, when four earlier ones are still running) makes check answer
// reasonRetry, and processBatch gives the batch back unacknowledged with a loud error, so the transport delivers it again.
// The validation that timed out is left to finish and its answer is dropped.
func (c checker) validate(name string, rec []byte) error {
	fn := c.valid
	if fn == nil {
		fn = c.schemas.Validate
	}
	budget := c.budget
	if budget == 0 {
		budget = validateBudget
	}
	if c.running != nil && c.running.Load() >= maxStuck {
		return errValidateStuck
	}
	done := make(chan error, 1)
	go func() { done <- fn(name, rec) }()
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		if c.running != nil {
			c.running.Add(1)
			go func() {
				<-done //nolint:errcheck // the answer of a validation that timed out is dropped
				c.running.Add(-1)
			}()
		}
		return errValidateSlow
	}
}

var (
	errValidateSlow  = errors.New("validation did not finish in time")
	errValidateStuck = errors.New("validations that timed out are still running")
)

// check validates one message and returns the projection of its record. The rules are those of 0030 "The record
// format": the bytes are canonical (parse, canonicalise again, compare), the envelope fields have their types, the
// boundary and the product are the log's, the action is in the catalogue and the release is not newer than it, the
// actor is the emitter the transport saw, and the record validates against the schema of its action (REQ-AUDIT-113).
// The usage events of the message are checked after it, against what it returns (checkUsage).
func (c checker) check(uid, emitter string, rec []byte) (recordInfo, *rejection) {
	var zero recordInfo
	if len(rec) > audit.RecordMax {
		return zero, &rejection{reasonBound, "record"}
	}
	v, err := parseStrict(rec)
	if err != nil {
		return zero, &rejection{reasonCanonical, "record"}
	}
	canon, err := audit.Canonical(v)
	if err != nil || !bytes.Equal(canon, rec) {
		return zero, &rejection{reasonCanonical, "record"}
	}
	root, ok := v.(map[string]any)
	if !ok {
		return zero, &rejection{reasonSchema, "record"}
	}
	var info recordInfo
	md, ok := root["metadata"].(map[string]any)
	if !ok {
		return zero, &rejection{reasonSchema, "metadata"}
	}
	if info.uid, ok = md["uid"].(string); !ok || info.uid == "" || info.uid != uid {
		return zero, &rejection{reasonSchema, "metadata.uid"}
	}
	if _, _, ok := parseUID(info.uid); !ok { // 0029: a UUIDv7 in the form of RFC 9562
		return zero, &rejection{reasonSchema, "metadata.uid"}
	}
	if info.event, ok = md["event_code"].(string); !ok || info.event == "" {
		return zero, &rejection{reasonSchema, "metadata.event_code"}
	}
	if _, known := c.actions[info.event]; !known {
		return zero, &rejection{reasonAction, "metadata.event_code"}
	}
	if name, _ := md["log_name"].(string); name != c.scope {
		return zero, &rejection{reasonBoundary, "metadata.log_name"}
	}
	prod, ok := md["product"].(map[string]any)
	if !ok {
		return zero, &rejection{reasonSchema, "metadata.product"}
	}
	if info.product, ok = prod["name"].(string); !ok || info.product != c.project {
		return zero, &rejection{reasonProduct, "metadata.product.name"}
	}
	version, ok := prod["version"].(string)
	if !ok || version == "" {
		return zero, &rejection{reasonSchema, "metadata.product.version"}
	}
	// REQ-AUDIT-146: the catalogue is the newest release's table, and within a major version it only grows, so it holds
	// for every older release; a record of a newer one has no catalogue yet and is kept aside.
	if !releaseCovered(c.release, version) {
		return zero, &rejection{reasonRelease, "metadata.product.version"}
	}
	if t, present := md["tenant_uid"]; present {
		s, ok := t.(string)
		if !ok || !tenantID(s) {
			return zero, &rejection{reasonTenant, "metadata.tenant_uid"}
		}
		info.tenant = s
	}
	actor, _ := root["actor"].(map[string]any)
	user, _ := actor["user"].(map[string]any)
	if info.actorUID, ok = user["uid"].(string); !ok || info.actorUID == "" {
		return zero, &rejection{reasonSchema, "actor.user.uid"}
	}
	// 0030: the actor of a record of sluis is <actor>@<boundary>, and the transport knows the emitter from the peer
	// uid, so one actor cannot write as another (T-13).
	// 0038, 0039: the actor of a caller that a gate or a seal host verified is type 4 and its canonical workload name, in clear:
	// the emitter that writes the record is not the actor. So that one actor still cannot write as another, only an emitter that the
	// operator listed may write one (the default list is empty), and the name is held to its form: a pseudonym or a component
	// name in its place is refused.
	// 0039, "A refusal names no verified caller": a gate records every refusal, and a token that did not verify has no name, so
	// the actor of a refusal is `unknown` with type 0. Only a listed emitter may write one, and only as a refusal of a call: class
	// 6003 API Activity with the status Failure (gateRefusal). Any other `unknown` is still held to the emitter, and refused.
	typeID, _ := user["type_id"].(int64)
	switch {
	case typeID == audit.UserTypeWorkload:
		if _, allowed := c.workloadEmitters[emitter]; !allowed {
			return zero, &rejection{reasonEmitter, "actor.user.uid"}
		}
		if !audit.CanonicalWorkloadName(info.actorUID) {
			return zero, &rejection{reasonSchema, "actor.user.uid"}
		}
	case c.gateRefusal(emitter, root, user):
		// The members are read and their types checked below, as for every record.
	case info.actorUID != emitter:
		return zero, &rejection{reasonEmitter, "actor.user.uid"}
	}
	for _, f := range []struct {
		dst  *int64
		v    any
		path string
	}{
		{&info.actorTypeID, user["type_id"], "actor.user.type_id"},
		{&info.classUID, root["class_uid"], "class_uid"},
		{&info.activityID, root["activity_id"], "activity_id"},
		{&info.statusID, root["status_id"], "status_id"},
		{&info.timeMS, root["time"], "time"},
	} {
		n, ok := f.v.(int64)
		if !ok {
			return zero, &rejection{reasonSchema, f.path}
		}
		*f.dst = n
	}
	// REQ-AUDIT-113: the whole record against the schema of its action, the product object unmapped.<product> included. The path names the
	// member and never a value.
	if err := c.validate(info.event+".schema.json", rec); err != nil {
		if errors.Is(err, errValidateStuck) {
			// Earlier validations that timed out are still running: nothing is known of this record, so it is no attempt of its.
			return zero, &rejection{reasonRetry, pathStuck}
		}
		if errors.Is(err, errValidateSlow) {
			return zero, &rejection{reasonRetry, "record"}
		}
		return zero, &rejection{reasonSchema, schemaPath(err)}
	}
	return info, nil
}

// The actor of a gate's refusal (record 0039, "A refusal names no verified caller"): the uid and the type that record 0004 gives a
// record that established no subject, and the class of the gate's records.
const (
	actorUnknown     = "unknown"
	userTypeUnknown  = 0    // OCSF 1.9.0 user type 0, Unknown
	classAPIActivity = 6003 // OCSF API Activity
)

// gateRefusal reports whether the actor of a record is the no verified caller of a gate's refusal (record 0039): the uid exactly
// `unknown` with the type the integer 0, written by an emitter of the workload list, on class 6003 API Activity with the status
// Failure. It reads the members without refusing anything: a member that is missing or of another type makes it false, and the
// checks after the actor give the reason they always gave.
func (c checker) gateRefusal(emitter string, root, user map[string]any) bool {
	if _, listed := c.workloadEmitters[emitter]; !listed {
		return false
	}
	uid, _ := user["uid"].(string)
	typeID, isInt := user["type_id"].(int64)
	class, _ := root["class_uid"].(int64)
	status, _ := root["status_id"].(int64)
	return uid == actorUnknown && isInt && typeID == userTypeUnknown && class == classAPIActivity &&
		status == int64(audit.StatusFailure)
}

// workloadEmitters is the set of the emitters allowed to write a verified workload caller as the actor: each is <component>@<scope>,
// as the transport names an emitter, with the writer's own scope. An entry of another form, or of another scope, is an error at
// start, so that a mistake does not widen or silently empty the list. No entry is the default.
func workloadEmitters(list []string, scope string) (map[string]struct{}, error) {
	set := map[string]struct{}{}
	for _, e := range list {
		component, sc, ok := strings.Cut(e, "@")
		if !ok || !validName(component) || sc != scope {
			return nil, errors.New("writerd: a workload emitter is <component>@" + scope + ": the component, and the scope of this writer")
		}
		set[e] = struct{}{}
	}
	return set, nil
}

// releaseCovered reports whether a record of release version is covered by the catalogue of release newest: it is not
// newer. Both are releases as semver.org writes them (audit.ValidRelease), the catalogue's with a "v" as x/mod orders them.
// An older release of any major version is covered if its record validates: the table only grows within a major version
// (REQ-AUDIT-119), and across one the schema itself is the guard, so the check here is only for the newer.
func releaseCovered(newest, version string) bool {
	return audit.ValidRelease(version) && semver.Compare("v"+version, newest) <= 0
}

// schemaPath is the path of the member that failed its schema, as a dotted path, or "record" when it is not a plain one.
func schemaPath(err error) string {
	var se *audit.SchemaError
	if !errors.As(err, &se) {
		return "record"
	}
	p := strings.ReplaceAll(strings.TrimPrefix(se.Path, "/"), "/", ".")
	if p == "" || len(p) > 128 || strings.Trim(p, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") != "" {
		return "record"
	}
	return p
}

// tenantID reports whether s is a tenant id: one part of an address, and not the "-" of a record with no tenant.
func tenantID(s string) bool {
	return s != NoTenant && validName(s)
}

// validName reports whether s is one part of an address, as a tenant, a project and a log are: 1 to 128 characters of
// lower-case letters, digits, "-", "_" and ".", and never "." or "..". It is the rule of sluis's store addresses, which the
// records and the seal addresses of sluis's logs follow.
func validName(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

var errNotCanonical = errors.New("not a record")

// parseStrict reads one JSON value into nil, bool, string, int64, []any and map[string]any. It refuses what RFC
// 8785 and 0030 leave out of a record: a duplicate key, a number that is not an integer of 64 bits, trailing data.
func parseStrict(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := readValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errNotCanonical
	}
	return v, nil
}

func readValue(dec *json.Decoder, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errNotCanonical
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case nil, bool, string:
		return t, nil
	case json.Number:
		n, err := strconv.ParseInt(t.String(), 10, 64)
		if err != nil {
			return nil, errNotCanonical
		}
		return n, nil
	case json.Delim:
		if t == '{' {
			m := map[string]any{}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := k.(string)
				if !ok {
					return nil, errNotCanonical
				}
				if _, dup := m[key]; dup {
					return nil, errNotCanonical
				}
				if m[key], err = readValue(dec, depth+1); err != nil {
					return nil, err
				}
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return m, nil
		}
		a := []any{}
		for dec.More() {
			e, err := readValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			a = append(a, e)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return a, nil
	}
	return nil, errNotCanonical
}
