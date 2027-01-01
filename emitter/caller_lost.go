package emitter

import (
	"encoding/json"
	"strconv"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// A caller of a serving process counts the best-effort facts that it lost before a call or without an answer, and reports the
// total in caller_lost (record 0052). The record holds it in the product object, beside the emitter's own lost, and has its bounds and forms. The name is
// reserved: a product's table declares no field of it, and a caller's product object carries no member of it.

// callerLostKey is the member of the product object that holds the caller's count: {"process": id, "total": n, "since": ms}.
const callerLostKey = "caller_lost"

// checkCallerLost holds the three values to the bounds and forms of lost. The path names the member and never the value.
func checkCallerLost(process string, total, since int64) error {
	switch {
	case !processID(process):
		return refusal.New(connect.CodeInvalidArgument, "schema", callerLostKey+".process")
	case total > maxSafeInt:
		return refusal.New(connect.CodeInvalidArgument, "bound", callerLostKey+".total")
	case total < 1:
		return refusal.New(connect.CodeInvalidArgument, "schema", callerLostKey+".total")
	case since > maxSafeInt:
		return refusal.New(connect.CodeInvalidArgument, "bound", callerLostKey+".since")
	case since < 0:
		return refusal.New(connect.CodeInvalidArgument, "schema", callerLostKey+".since")
	}
	return nil
}

// processID says whether s is 16 lower-case hex digits, the form of the process of lost.
func processID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// setAsideCallerLost checks the caller_lost of the product object of a record, as JSON values, and takes it out before the
// schema of the action sees the record, as setAsideOriginalID does and for the same reason: a catalogue made before record
// 0052 takes it. The value is the object of the three members and no other. A malformed one is a SchemaError at the member.
func setAsideCallerLost(record any) error {
	return setAside(record, callerLostKey, func(value any, _ string) bool {
		o, ok := value.(map[string]any)
		if !ok || len(o) != 3 {
			return false
		}
		process, _ := o["process"].(string)
		total, okTotal := integer(o["total"])
		since, okSince := integer(o["since"])
		return okTotal && okSince && checkCallerLost(process, total, since) == nil
	})
}

// integer is v as an integer of 64 bits: what either reader of JSON gives, ParseJSON or the schema library's.
func integer(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case json.Number:
		i, err := strconv.ParseInt(n.String(), 10, 64)
		return i, err == nil
	}
	return 0, false
}
