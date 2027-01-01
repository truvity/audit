package emitter

// What a process that serves many callers, each with its own Emitter, holds a caller to (record 0052, "Who calls"). An Emitter
// that a program uses for itself needs neither call.

import (
	"context"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// CheckOwnAction refuses an event whose action's row names another component than this emitter's (permission_denied, reason
// `rule`, path `action`). An action that is not in the table is not refused here: the emit refuses it. counted says that the
// event came for a best-effort call (Emit, EmitBlockingBestEffort): the refused fact is then lost and counted as those calls
// count one, and an event with a usage part is never counted.
func (e *Emitter) CheckOwnAction(ev Event, counted bool) error {
	if r, ok := e.table.Row(ev.Action.Name); !ok || r.Component == e.cfg.Component {
		return nil
	}
	if counted && ev.Usage == nil {
		e.recordLoss(ev.Tenant, e.now().UnixMilli(), factsIn(ev))
	}
	return foreign("action")
}

// SendOwnMessage is SendMessage for a message that somebody else hands to this emitter: after SendMessage's own checks it also
// refuses (permission_denied, reason `rule`) a message that this emitter's Message could not have built for its component,
// product and scope. The path is the member of the record, or `usage.source` for a usage event of another component. The bytes
// that are sent are those that were given.
func (e *Emitter) SendOwnMessage(ctx context.Context, id string, payload []byte) error {
	if err := e.checkMessage(id, payload); err != nil {
		return err
	}
	if err := e.checkOwnMessage(payload); err != nil {
		return err
	}
	return e.SendMessage(ctx, id, payload)
}

// checkOwnMessage reads a payload that checkMessage has taken. It takes only what it can tell is this emitter's: a member that
// is missing or of another type is refused like another name.
func (e *Emitter) checkOwnMessage(payload []byte) error {
	rec, events, err := SplitPayload(payload)
	if err != nil {
		return err
	}
	root := jsonObject(rec)
	md, _ := root["metadata"].(map[string]any)
	if scope, _ := md["log_name"].(string); scope != e.cfg.Scope {
		return foreign("metadata.log_name")
	}
	product, _ := md["product"].(map[string]any)
	if name, _ := product["name"].(string); name != e.cfg.Product {
		return foreign("metadata.product.name")
	}
	// The actor is the emitting component. A verified or unverified caller as the actor (records 0038 and 0039) names no
	// component, and no event of the emitter service can make one.
	actor, _ := root["actor"].(map[string]any)
	user, _ := actor["user"].(map[string]any)
	uid, _ := user["uid"].(string)
	if kind, _ := user["type_id"].(int64); kind != userTypeSystem || uid != SenderName(e.cfg.Component, e.cfg.Scope) {
		return foreign("actor.user.uid")
	}
	// The application or the service of the classes that require one is the emitting component too.
	for _, member := range []string{"application", "service"} {
		v, present := root[member]
		if !present {
			continue
		}
		object, _ := v.(map[string]any)
		if name, _ := object["name"].(string); name != e.cfg.Component {
			return foreign(member + ".name")
		}
	}
	if v, present := root["unmapped"]; present {
		objects, ok := v.(map[string]any)
		if _, own := objects[e.cfg.Product]; !ok || len(objects) > 1 || len(objects) == 1 && !own {
			return foreign("unmapped")
		}
	}
	action, _ := md["event_code"].(string)
	if r, ok := e.table.Row(action); !ok || r.Component != e.cfg.Component {
		return foreign("metadata.event_code")
	}
	for _, event := range events {
		object := jsonObject(event)
		if object == nil {
			return refusal.New(connect.CodeInvalidArgument, "envelope", "event")
		}
		if source, _ := object["source"].(string); source != e.cfg.Component {
			return foreign("usage.source")
		}
	}
	return nil
}

// jsonObject is the JSON object of b under the profile of a record (ParseJSON), nil when b is not one.
func jsonObject(b []byte) map[string]any {
	v, err := ParseJSON(b)
	if err != nil {
		return nil
	}
	object, _ := v.(map[string]any)
	return object
}

// foreign is the refusal of what is not the caller's own. It names the member and never a value.
func foreign(path string) error { return refusal.New(connect.CodePermissionDenied, "rule", path) }
