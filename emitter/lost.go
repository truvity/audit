package emitter

import "errors"

// lost is the emitter's own note of the best-effort facts of a record's tenant that it failed to deliver (record 0005):
// {"process": id, "total": n, "since": ms}. The emitter writes it into the product object; no product's schema needs to
// name it.

// setAsideLost checks the lost of the product object of a record, as JSON values, and takes it out. present says whether
// there was one. The value is the object of the three members and no other, with the bounds and forms of caller_lost. A
// malformed one is a SchemaError at the member that is wrong, or at lost when the object itself is.
func setAsideLost(record any) (present bool, err error) {
	path := ""
	err = setAside(record, lostKey, func(value any, _ string) bool {
		present = true
		o, ok := value.(map[string]any)
		if !ok || len(o) != 3 || o["process"] == nil || o["total"] == nil || o["since"] == nil {
			return false
		}
		process, isProcess := o["process"].(string)
		total, isTotal := integer(o["total"])
		since, isSince := integer(o["since"])
		switch {
		case !isProcess || !processID(process):
			path = ".process"
		case !isTotal || total < 1 || total > maxSafeInt:
			path = ".total"
		case !isSince || since < 0 || since > maxSafeInt:
			path = ".since"
		default:
			return true
		}
		return false
	})
	var se *SchemaError
	if errors.As(err, &se) && se.Path != recordPath {
		se.Path += path
	}
	return present, err
}
