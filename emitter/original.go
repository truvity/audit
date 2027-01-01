package emitter

import (
	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// A repair (record 0050) is a new message that names, in original_id, the id of the message whose row was too old to be sent.
// The record holds it in the product object, beside lost, and each usage event in data. The name is reserved: a product's
// table declares no field of it, and a caller's product object carries no member of it.

// originalIDKey is the member of the product object and of a usage event's data that holds the original id.
const originalIDKey = "original_id"

// CheckOriginalID says whether original may be the original_id of the message messageID: a UUIDv7 in the canonical form
// (failed_precondition, reason `original_id`, path `original_id`) whose time is earlier than the message id's, to the
// millisecond (path `original_id.time`). The error never holds either id. The emitters and the writer hold a repair to it.
func CheckOriginalID(original, messageID string) error {
	ms, ok := ParseUUIDv7(messageID)
	if !ok {
		return refusal.New(connect.CodeFailedPrecondition, "message_id", "message_id")
	}
	return checkOriginalAt(original, ms)
}

// checkOriginalAt is CheckOriginalID against the time of the message id, in Unix milliseconds.
func checkOriginalAt(original string, messageMS int64) error {
	ms, ok := ParseUUIDv7(original)
	if !ok {
		return refusal.New(connect.CodeFailedPrecondition, originalIDKey, originalIDKey)
	}
	if ms >= messageMS {
		return refusal.New(connect.CodeFailedPrecondition, originalIDKey, originalIDKey+".time")
	}
	return nil
}

// setAsideOriginalID checks the original_id of the product object of a record, as JSON values, and takes it out before the
// schema of the action sees the record: the member is the emitter's own and a catalogue need not name it, so that a
// catalogue made before record 0050 takes a repair. The product object that held nothing else goes with it, as the emitter
// writes none for an event that is not a repair. A malformed value is a SchemaError at the member.
func setAsideOriginalID(record any) error {
	root, _ := record.(map[string]any)
	md, _ := root["metadata"].(map[string]any)
	product, _ := md["product"].(map[string]any)
	name, _ := product["name"].(string)
	unmapped, _ := root["unmapped"].(map[string]any)
	object, _ := unmapped[name].(map[string]any)
	value, present := object[originalIDKey]
	if !present {
		return nil
	}
	original, _ := value.(string)
	uid, _ := md["uid"].(string)
	if CheckOriginalID(original, uid) != nil {
		path := recordPath
		if plainName(name) {
			path = "unmapped." + name + "." + originalIDKey
		}
		return &SchemaError{originalIDKey, path}
	}
	delete(object, originalIDKey)
	if len(object) == 0 {
		delete(unmapped, name)
		if len(unmapped) == 0 {
			delete(root, "unmapped")
		}
	}
	return nil
}
