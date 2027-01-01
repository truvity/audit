package conformance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

// Cases are the kit's cases, in the order they run.
func Cases() []Case {
	return append([]Case{
		{Name: "each_emit_call_sends_the_librarys_message", Run: callsCase},
		{Name: "every_field_of_the_event_reaches_the_record", Run: fieldsCase},
		{Name: "usage_rides_the_required_calls_only", Run: usageCase},
		{Name: "an_empty_organization_is_refused_and_an_unset_one_is_left_out", Run: organizationCase},
		{Name: "the_product_object_has_the_library_types", Run: productObjectCase},
		{Name: "refusals_have_the_librarys_codes_and_reasons", Run: refusalsCase},
		{Name: "a_built_message_is_sent_as_it_is", Run: buildAndSendCase},
		{Name: "a_lost_fact_is_counted_and_a_required_one_is_not", Run: lostCase},
		{Name: "the_hosts_rules_decide", Run: rulesCase},
		{Name: "a_late_event_is_built_at_the_time_of_its_action", Run: occurredCase},
		{Name: "a_field_the_block_does_not_know_is_refused", Run: unknownCase},
		{Name: "a_message_too_old_is_not_sent", Run: tooOldCase},
		{Name: "a_repair_carries_the_original_id", Run: originalCase},
		{Name: "an_event_may_name_its_release", Run: releaseCase},
		{Name: "a_callers_count_of_lost_facts_is_in_the_record_and_not_stored", Run: callerLostCase},
		{Name: "an_event_may_name_its_correlation_id", Run: correlationCase},
		{Name: "a_ready_pseudonym_is_written_as_it_is", Run: pseudonymCase},
	}, callerCases()...)
}

// A call is one RPC of the contract as a function of an event.
type call struct {
	name     string
	blocking bool // the blocking flag of the message it sends, when the event has no usage part
	counted  bool // a failure is a lost fact
	do       func(context.Context, *Kit, *pb.Event) error
}

func calls() []call {
	return []call{
		{"Emit", false, true, func(ctx context.Context, k *Kit, e *pb.Event) error {
			_, err := k.Client.Emit(ctx, connect.NewRequest(&pb.EmitRequest{Event: e}))
			return err
		}},
		{"EmitRequired", false, false, func(ctx context.Context, k *Kit, e *pb.Event) error {
			_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: e}))
			return err
		}},
		{"EmitBlocking", true, false, func(ctx context.Context, k *Kit, e *pb.Event) error {
			_, err := k.Client.EmitBlocking(ctx, connect.NewRequest(&pb.EmitBlockingRequest{Event: e}))
			return err
		}},
		{"EmitBlockingBestEffort", true, true, func(ctx context.Context, k *Kit, e *pb.Event) error {
			_, err := k.Client.EmitBlockingBestEffort(ctx, connect.NewRequest(&pb.EmitBlockingBestEffortRequest{Event: e}))
			return err
		}},
	}
}

// A pair is one event written twice, by hand and independently: as the message the caller sends, and as the Go value the library takes.
type pair struct {
	msg *pb.Event
	ev  emitter.Event
}

func newID() string { return emitter.NewUUIDv7(Time) }

// plain is an API Activity success that uses every kind of value of the product object.
func plain() pair {
	id := newID()
	return pair{
		msg: &pb.Event{
			Action: &pb.Action{Name: ActionCall, ClassUid: 6003, ActivityId: 99, ActivityName: "Call"}, Status: pb.Status_STATUS_SUCCESS,
			Caller: "peer-a", Operation: "read", MessageId: id,
			ProductObject: &pb.ProductObject{Members: map[string]*pb.ProductValue{
				"word":   {Kind: &pb.ProductValue_StringValue{StringValue: "grant"}},
				"flag":   {Kind: &pb.ProductValue_BoolValue{BoolValue: true}},
				"count":  {Kind: &pb.ProductValue_IntValue{IntValue: -9007199254740991}},
				"list":   {Kind: &pb.ProductValue_StringList{StringList: &pb.StringList{Values: []string{"a", "b"}}}},
				"empty":  {Kind: &pb.ProductValue_StringList{StringList: &pb.StringList{}}},
				"nested": {Kind: &pb.ProductValue_Object{Object: &pb.ProductObject{Members: map[string]*pb.ProductValue{"n": {Kind: &pb.ProductValue_IntValue{IntValue: 7}}}}}},
			}},
		},
		ev: emitter.Event{
			Action: emitter.Action{Name: ActionCall, ClassUID: 6003, ActivityID: 99, ActivityName: "Call"}, Status: emitter.StatusSuccess,
			Caller: "peer-a", Operation: "read", MessageID: id,
			ProductObject: map[string]any{
				"word": "grant", "flag": true, "count": int64(-9007199254740991), "list": []string{"a", "b"}, "empty": []string{},
				"nested": map[string]any{"n": int64(7)},
			},
		},
	}
}

// rich is an Authentication failure that sets every field an Authentication may have, the subject and the policy among them.
func rich() pair {
	id := newID()
	return pair{
		msg: &pb.Event{
			Action: &pb.Action{Name: ActionAuth, ClassUid: 3002, ActivityId: 1}, Status: pb.Status_STATUS_FAILURE, StatusCode: "denied",
			Tenant:  "acme",
			Subject: &pb.Subject{Tenant: "acme", Kind: "person", Value: "user-1"},
			Policy: &pb.PolicyRef{
				DecisionId: "dec-1", Digest: "digest-1", PolicyIds: []string{"p1", "p2"}, Decision: pb.Decision_DECISION_DENIED,
			},
			Facts: 3, SubjectBestEffort: true, MessageId: id,
		},
		ev: emitter.Event{
			Action: emitter.Action{Name: ActionAuth, ClassUID: 3002, ActivityID: 1}, Status: emitter.StatusFailure, StatusCode: "denied",
			Tenant:  "acme",
			Subject: &emitter.Subject{Tenant: "acme", Kind: "person", Value: "user-1"},
			Policy: &emitter.PolicyRef{
				DecisionID: "dec-1", Digest: "digest-1", PolicyIDs: []string{"p1", "p2"}, Decision: emitter.DecisionDenied,
			},
			Facts: 3, SubjectBestEffort: true, MessageID: id,
		},
	}
}

func entity() pair {
	id := newID()
	return pair{
		msg: &pb.Event{
			Action: &pb.Action{Name: ActionEntity, ClassUid: 3004, ActivityId: 3}, Status: pb.Status_STATUS_SUCCESS, MessageId: id,
			Entity: &pb.Entity{Type: "key", Name: "ring-1", Uid: "k-9", Version: "4"},
		},
		ev: emitter.Event{
			Action: emitter.Action{Name: ActionEntity, ClassUID: 3004, ActivityID: 3}, Status: emitter.StatusSuccess, MessageID: id,
			Entity: &emitter.Entity{Type: "key", Name: "ring-1", UID: "k-9", Version: "4"},
		},
	}
}

// metered is an API Activity with usage: a count and a gauge, with an organization.
func metered(org *string) pair {
	id := newID()
	return pair{
		msg: &pb.Event{
			Action: &pb.Action{Name: ActionMetered, ClassUid: 6003, ActivityId: 99, ActivityName: "Meter"}, Status: pb.Status_STATUS_SUCCESS,
			Tenant: "acme", Caller: "peer-a", Operation: "meter", MessageId: id,
			Usage: &pb.Usage{
				CustomerId: "cust-42", ProductId: "kit", OrganizationId: org, RequestId: "req-1", Key: "k1",
				Uses: []*pb.Use{{Meter: MeterRequests, Amount: 1}, {Meter: MeterDepth, Amount: 5}},
			},
		},
		ev: emitter.Event{
			Action: emitter.Action{Name: ActionMetered, ClassUID: 6003, ActivityID: 99, ActivityName: "Meter"}, Status: emitter.StatusSuccess,
			Tenant: "acme", Caller: "peer-a", Operation: "meter", MessageID: id,
			Usage: &emitter.Usage{
				CustomerID: "cust-42", ProductID: "kit", OrganizationID: org, RequestID: "req-1", Key: "k1",
				Uses: []emitter.Use{{Meter: MeterRequests, Amount: 1}, {Meter: MeterDepth, Amount: 5}},
			},
		},
	}
}

func ptr(s string) *string { return &s }

// sentOne takes the one message the block's emitter handed to the sink.
func (k *Kit) sentOne() (Sent, error) {
	got := k.Sink.Take()
	if len(got) != 1 {
		return Sent{}, fmt.Errorf("%d messages reached the transport, want 1", len(got))
	}
	return got[0], nil
}

// want is the library's message for the Go event, from the reference emitter.
func (k *Kit) want(ctx context.Context, ev emitter.Event) (payload []byte, id string, err error) {
	return k.ref.Message(ctx, ev)
}

// sameAsLibrary checks that the one message that reached the sink is the one the library builds for ev, with the blocking flag.
func (k *Kit) sameAsLibrary(ctx context.Context, what string, ev emitter.Event, blocking bool) error {
	got, err := k.sentOne()
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	payload, id, err := k.want(ctx, ev)
	if err != nil {
		return fmt.Errorf("%s: the library refuses the event the kit built: %w", what, err)
	}
	switch {
	case got.ID != id:
		return fmt.Errorf("%s: message id %q, want %q", what, got.ID, id)
	case !bytes.Equal(got.Payload, payload):
		return fmt.Errorf("%s: the payload differs from the library's:\n got  %s\n want %s", what, got.Payload, payload)
	case got.Blocking != blocking:
		return fmt.Errorf("%s: blocking = %v, want %v", what, got.Blocking, blocking)
	}
	return nil
}

// refused checks that err is the refusal with code, reason and field path.
func refused(what string, err error, code connect.Code, reason, field string) error {
	if err == nil {
		return fmt.Errorf("%s: no refusal, want %s/%s", what, code, reason)
	}
	r, ok := refusal.Reason(err)
	path, _ := refusal.FieldPath(err)
	if connect.CodeOf(err) != code || !ok || r != reason || path != field {
		return fmt.Errorf("%s: %v (reason %q, field %q), want %s/%s (field %q)", what, connect.CodeOf(err), r, path, code, reason, field)
	}
	return nil
}

func callsCase(ctx context.Context, k *Kit) error {
	for _, c := range calls() {
		p := plain()
		if err := c.do(ctx, k, p.msg); err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		if err := k.sameAsLibrary(ctx, c.name, p.ev, c.blocking); err != nil {
			return err
		}
	}
	return nil
}

func fieldsCase(ctx context.Context, k *Kit) error {
	for _, p := range []pair{rich(), entity()} {
		if _, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: p.msg})); err != nil {
			return fmt.Errorf("%s: %w", p.msg.GetAction().GetName(), err)
		}
		if err := k.sameAsLibrary(ctx, p.msg.GetAction().GetName(), p.ev, false); err != nil {
			return err
		}
	}
	return nil
}

func usageCase(ctx context.Context, k *Kit) error {
	// The calls that wait for the transport carry usage, and a message with usage waits for it whichever they are.
	for _, c := range calls()[1:3] {
		p := metered(ptr("org-7"))
		if err := c.do(ctx, k, p.msg); err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
		if err := k.sameAsLibrary(ctx, c.name, p.ev, true); err != nil {
			return err
		}
	}
	// The best-effort calls refuse it, are not sent, and the refusal is the library's.
	for _, c := range []call{calls()[0], calls()[3]} {
		err := c.do(ctx, k, metered(nil).msg)
		if e := refused(c.name+" with usage", err, connect.CodeFailedPrecondition, "call", "usage"); e != nil {
			return e
		}
		if n := len(k.Sink.Take()); n != 0 {
			return fmt.Errorf("%s with usage: %d messages reached the transport, want none", c.name, n)
		}
	}
	return nil
}

func organizationCase(ctx context.Context, k *Kit) error {
	// Unset leaves the organization out of the events: the message is the library's with a nil pointer.
	p := metered(nil)
	if _, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: p.msg})); err != nil {
		return fmt.Errorf("unset: %w", err)
	}
	if err := k.sameAsLibrary(ctx, "unset organization", p.ev, true); err != nil {
		return err
	}
	// Set and empty is not unset: it is refused (record 0017), as the library refuses a pointer to "".
	_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: metered(ptr("")).msg}))
	if e := refused("empty organization", err, connect.CodeInvalidArgument, "schema", "usage.organization_id"); e != nil {
		return e
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("empty organization: %d messages reached the transport, want none", n)
	}
	return nil
}

func productObjectCase(ctx context.Context, k *Kit) error {
	object := func(name string, v *pb.ProductValue) *pb.Event {
		e := plain().msg
		e.ProductObject = &pb.ProductObject{Members: map[string]*pb.ProductValue{name: v}}
		return e
	}
	for _, c := range []struct {
		what   string
		e      *pb.Event
		code   connect.Code
		reason string
		field  string
	}{
		{"a value with no member set", object("x", &pb.ProductValue{}), connect.CodeInvalidArgument, "schema", "unmapped.kit.*"},
		{"an integer past 2^53-1", object("x", &pb.ProductValue{Kind: &pb.ProductValue_IntValue{IntValue: 1 << 60}}), connect.CodeInvalidArgument, "bound", "unmapped.kit.*"},
		{"the member lost", object("lost", &pb.ProductValue{Kind: &pb.ProductValue_BoolValue{BoolValue: true}}), connect.CodeInvalidArgument, "schema", "unmapped.kit.lost"},
		{"an e-mail shape in a string", object("x", &pb.ProductValue{Kind: &pb.ProductValue_StringValue{StringValue: "a@b.example"}}), connect.CodeInvalidArgument, "schema", "unmapped.kit.*"},
	} {
		_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: c.e}))
		if e := refused(c.what, err, c.code, c.reason, c.field); e != nil {
			return e
		}
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}

func refusalsCase(ctx context.Context, k *Kit) error {
	mut := func(f func(*pb.Event)) *pb.Event {
		e := plain().msg
		f(e)
		return e
	}
	for _, c := range []struct {
		what   string
		e      *pb.Event
		code   connect.Code
		reason string
		field  string
	}{
		{"no event", nil, connect.CodeInvalidArgument, "schema", "action"},
		{"an action that is not a row", mut(func(e *pb.Event) { e.Action.Name = "kit.unknown" }), connect.CodeInvalidArgument, "schema", "action"},
		{"an unspecified status", mut(func(e *pb.Event) { e.Status = pb.Status_STATUS_UNSPECIFIED }), connect.CodeInvalidArgument, "schema", "status"},
		{"an API Activity with no operation", mut(func(e *pb.Event) { e.Operation = "" }), connect.CodeInvalidArgument, "schema", "api.operation"},
		{"a caller that is an address", mut(func(e *pb.Event) { e.Caller = "10.0.0.1" }), connect.CodeInvalidArgument, "schema", "src_endpoint.name"},
		{"a message id that is not a UUIDv7", mut(func(e *pb.Event) { e.MessageId = "not-an-id" }), connect.CodeFailedPrecondition, "message_id", "message_id"},
		{"a meter the row does not declare", func() *pb.Event {
			e := metered(nil).msg
			e.Usage.Uses[0].Meter = "kit.unknown"
			return e
		}(), connect.CodeInvalidArgument, "meter", "usage.uses[0].meter"},
		{"a string past the bound", mut(func(e *pb.Event) { e.StatusCode = strings.Repeat("x", emitter.StringMax+1) }), connect.CodeInvalidArgument, "bound", "status_code"},
	} {
		_, err := k.Client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: c.e}))
		if e := refused(c.what, err, c.code, c.reason, c.field); e != nil {
			return e
		}
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}

func buildAndSendCase(ctx context.Context, k *Kit) error {
	for _, p := range []pair{plain(), metered(ptr("org-7"))} {
		res, err := k.Client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: p.msg}))
		if err != nil {
			return fmt.Errorf("BuildMessage: %w", err)
		}
		if n := len(k.Sink.Take()); n != 0 {
			return fmt.Errorf("BuildMessage sent %d messages, want none", n)
		}
		payload, id, err := k.want(ctx, p.ev)
		if err != nil {
			return err
		}
		if res.Msg.GetMessageId() != id || !bytes.Equal(res.Msg.GetPayload(), payload) {
			return errors.New("BuildMessage: the message is not the library's")
		}
		// The relay sends the stored bytes later, unchanged, and the call waits for the transport.
		if _, err := k.Client.SendMessage(ctx, connect.NewRequest(&pb.SendMessageRequest{Id: res.Msg.GetMessageId(), Payload: res.Msg.GetPayload()})); err != nil {
			return fmt.Errorf("SendMessage: %w", err)
		}
		got, err := k.sentOne()
		if err != nil {
			return fmt.Errorf("SendMessage: %w", err)
		}
		if got.ID != id || !bytes.Equal(got.Payload, payload) || !got.Blocking {
			return errors.New("SendMessage: the message that reached the transport is not the one built, unchanged and blocking")
		}
	}
	p := plain()
	res, err := k.Client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: p.msg}))
	if err != nil {
		return err
	}
	for _, c := range []struct {
		what    string
		id      string
		payload []byte
		code    connect.Code
		reason  string
		field   string
	}{
		{"an id that is not the record's", newID(), res.Msg.GetPayload(), connect.CodeFailedPrecondition, "message_id", "metadata.uid"},
		{"an id that is not a UUIDv7", "x", res.Msg.GetPayload(), connect.CodeFailedPrecondition, "message_id", "message_id"},
		{"a payload that is not an envelope", res.Msg.GetMessageId(), []byte{0x7f, 0, 0}, connect.CodeInvalidArgument, "envelope", "version"},
		{"an empty payload", res.Msg.GetMessageId(), nil, connect.CodeInvalidArgument, "envelope", "payload"},
	} {
		_, err := k.Client.SendMessage(ctx, connect.NewRequest(&pb.SendMessageRequest{Id: c.id, Payload: c.payload}))
		if e := refused(c.what, err, c.code, c.reason, c.field); e != nil {
			return e
		}
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}

// lostTotal reads unmapped.kit.lost.total of a record, 0 when the record carries none.
func lostTotal(payload []byte) (int64, error) {
	rec, _, err := emitter.SplitPayload(payload)
	if err != nil {
		return 0, err
	}
	v, err := emitter.ParseJSON(rec)
	if err != nil {
		return 0, err
	}
	root, _ := v.(map[string]any)
	un, _ := root["unmapped"].(map[string]any)
	obj, _ := un[Product].(map[string]any)
	lost, _ := obj["lost"].(map[string]any)
	total, _ := lost["total"].(int64)
	return total, nil
}

func lostCase(ctx context.Context, k *Kit) error {
	send := func(c call) error { return c.do(ctx, k, plain().msg) }
	cs := calls()
	emit, required := cs[0], cs[1]
	// A best-effort fact that the transport does not take is lost and counted; the error is the transport's code, and it holds no text of
	// the transport.
	k.Sink.SetDown(true)
	defer k.Sink.SetDown(false)
	err := send(emit)
	if err == nil {
		return errors.New("Emit with the transport down: no error")
	}
	if connect.CodeOf(err) != connect.CodeUnavailable {
		return fmt.Errorf("Emit with the transport down: want unavailable: %w", err)
	}
	if r, _ := refusal.Reason(err); r != "upstream" {
		return fmt.Errorf("Emit with the transport down: reason %q, want upstream", r)
	}
	if strings.Contains(err.Error(), "/run/") || strings.Contains(err.Error(), "dial") {
		return fmt.Errorf("Emit with the transport down: the error holds the transport's text: %w", err)
	}
	k.Sink.SetDown(false)
	if err := send(required); err != nil {
		return fmt.Errorf("EmitRequired: %w", err)
	}
	got, err := k.sentOne()
	if err != nil {
		return err
	}
	total, err := lostTotal(got.Payload)
	if err != nil {
		return err
	}
	if total < 1 {
		return errors.New("the record after a lost fact carries no total of lost facts: Emit did not count its failure")
	}
	// A required fact that fails is not lost: the caller fails its operation. The next record carries no note, because the last one did.
	k.Sink.SetDown(true)
	if err := send(required); err == nil {
		return errors.New("EmitRequired with the transport down: no error")
	}
	k.Sink.SetDown(false)
	if err := send(required); err != nil {
		return fmt.Errorf("EmitRequired: %w", err)
	}
	got, err = k.sentOne()
	if err != nil {
		return err
	}
	total, err = lostTotal(got.Payload)
	if err != nil {
		return err
	}
	if total != 0 {
		return fmt.Errorf("the record after a failed EmitRequired carries a lost total of %d: the failure was counted", total)
	}
	return nil
}

func rulesCase(ctx context.Context, k *Kit) error {
	denied := func() *pb.Event {
		e := plain().msg
		e.Action = &pb.Action{Name: ActionDenied, ClassUid: 6003, ActivityId: 99, ActivityName: "Denied"}
		return e
	}
	for _, c := range calls() {
		if e := refused(c.name, c.do(ctx, k, denied()), connect.CodePermissionDenied, "rule", ""); e != nil {
			return e
		}
	}
	_, err := k.Client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: denied()}))
	if e := refused("BuildMessage", err, connect.CodePermissionDenied, "rule", ""); e != nil {
		return e
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%d messages reached the transport, want none", n)
	}
	return nil
}
