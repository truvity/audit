package emitterblock_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"atoom.id/common/call"
	"atoom.id/common/codec"
	"atoom.id/common/observe"
	"atoom.id/common/refusal"
	"atoom.id/socket"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/conformance"
	"github.com/truvity/audit/emitter/emitterblock"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
	"github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1/emitterv1alpha1connect"
)

// The name, the number and the value of the fields the block does not know: no error may hold any of them.
const (
	strangeName   = "zzzStrangeName"
	strangeValue  = "zzzStrangeValue"
	strangeNumber = 54321
	baseURL       = "http://audit-emitter"
)

// messageID is an id of the time of the kit's clock.
var messageID = emitter.NewUUIDv7(conformance.Time)

// counted is a block whose rules count how often they are asked.
func counted(t *testing.T) (*emitterblock.Block, *conformance.Sink, *int) {
	t.Helper()
	asked := new(int)
	b, sink := kitBlock(t, emitterblock.RulesFunc(func(context.Context, emitterblock.Request) error {
		*asked++
		return nil
	}))
	return b, sink, asked
}

// known is an event that the block takes, with a product object, a usage part and a time.
func known() *pb.Event {
	word := func() *pb.ProductValue {
		return &pb.ProductValue{Kind: &pb.ProductValue_StringValue{StringValue: "grant"}}
	}
	return &pb.Event{
		Action: &pb.Action{Name: conformance.ActionMetered, ClassUid: 6003, ActivityId: 99, ActivityName: "Meter"},
		Status: pb.Status_STATUS_SUCCESS, Tenant: "acme", Caller: "peer-a", Operation: "meter",
		MessageId: messageID, OccurredAt: timestamppb.New(conformance.Time),
		ProductObject: &pb.ProductObject{Members: map[string]*pb.ProductValue{
			"word":   word(),
			"list":   {Kind: &pb.ProductValue_StringList{StringList: &pb.StringList{Values: []string{"a"}}}},
			"nested": {Kind: &pb.ProductValue_Object{Object: &pb.ProductObject{Members: map[string]*pb.ProductValue{"word": word()}}}},
		}},
		Usage: &pb.Usage{CustomerId: "cust-1", ProductId: "kit", Uses: []*pb.Use{
			{Meter: conformance.MeterRequests, Amount: 1}, {Meter: conformance.MeterDepth, Amount: 2},
		}},
	}
}

// strange adds to m a field that it does not declare, as a newer version of the contract would send one.
func strange(m proto.Message) {
	raw := protowire.AppendString(protowire.AppendTag(nil, strangeNumber, protowire.BytesType), strangeValue)
	m.ProtoReflect().SetUnknown(raw)
}

func wantUnknown(t *testing.T, err error, path string) {
	t.Helper()
	if err == nil {
		t.Fatalf("taken, want unknown_field at %q", path)
	}
	r, _ := refusal.Reason(err)
	p, _ := refusal.FieldPath(err)
	if connect.CodeOf(err) != connect.CodeInvalidArgument || r != "unknown_field" || p != path {
		t.Fatalf("refused with %v %q at %q (%v), want unknown_field at %q", connect.CodeOf(err), r, p, err, path)
	}
	for _, s := range []string{strangeName, strangeValue, "54321"} {
		if strings.Contains(err.Error(), s) || strings.Contains(p, s) {
			t.Fatalf("the refusal holds %q: %v", s, err)
		}
	}
}

func nothingHappened(t *testing.T, sink *conformance.Sink, asked *int) {
	t.Helper()
	if n := len(sink.Take()); n != 0 {
		t.Fatalf("%d messages reached the transport, want none", n)
	}
	if *asked != 0 {
		t.Fatalf("the rules were asked %d times, want none", *asked)
	}
}

// verifies: REQ-AUDIT-354
func TestAnUnknownBinaryFieldIsRefused(t *testing.T) {
	member := func(e *pb.Event, name string) *pb.ProductValue { return e.GetProductObject().GetMembers()[name] }
	for _, c := range []struct {
		name string
		at   func(*pb.EmitRequiredRequest) proto.Message
		path string
	}{
		{"the request", func(r *pb.EmitRequiredRequest) proto.Message { return r }, ""},
		{"the event", func(r *pb.EmitRequiredRequest) proto.Message { return r.Event }, "event"},
		{"the action", func(r *pb.EmitRequiredRequest) proto.Message { return r.Event.Action }, "event.action"},
		{"the subject", func(r *pb.EmitRequiredRequest) proto.Message {
			r.Event.Subject = &pb.Subject{Kind: "person", Value: "user-1"}
			return r.Event.Subject
		}, "event.subject"},
		{"the policy", func(r *pb.EmitRequiredRequest) proto.Message {
			r.Event.Policy = &pb.PolicyRef{DecisionId: "dec-1"}
			return r.Event.Policy
		}, "event.policy"},
		{"the entity", func(r *pb.EmitRequiredRequest) proto.Message {
			r.Event.Entity = &pb.Entity{Type: "key", Name: "ring-1"}
			return r.Event.Entity
		}, "event.entity"},
		{"the time", func(r *pb.EmitRequiredRequest) proto.Message { return r.Event.OccurredAt }, "event.occurred_at"},
		{"the usage", func(r *pb.EmitRequiredRequest) proto.Message { return r.Event.Usage }, "event.usage"},
		{"a list element", func(r *pb.EmitRequiredRequest) proto.Message { return r.Event.Usage.Uses[1] }, "event.usage.uses[1]"},
		{"the product object", func(r *pb.EmitRequiredRequest) proto.Message { return r.Event.ProductObject }, "event.product_object"},
		{"a map value", func(r *pb.EmitRequiredRequest) proto.Message { return member(r.Event, "word") }, "event.product_object.members.*"},
		{"a string list", func(r *pb.EmitRequiredRequest) proto.Message {
			return member(r.Event, "list").GetStringList()
		}, "event.product_object.members.*"},
		{"a nested object", func(r *pb.EmitRequiredRequest) proto.Message {
			return member(r.Event, "nested").GetObject()
		}, "event.product_object.members.*"},
		{"a value of a nested object", func(r *pb.EmitRequiredRequest) proto.Message {
			return member(r.Event, "nested").GetObject().GetMembers()["word"]
		}, "event.product_object.members.*"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, sink, asked := counted(t)
			client, stop := b.InProcess()
			defer stop()
			req := &pb.EmitRequiredRequest{Event: known()}
			strange(c.at(req))
			_, err := client.EmitRequired(context.Background(), connect.NewRequest(req))
			wantUnknown(t, err, c.path)
			nothingHappened(t, sink, asked)
		})
	}
}

// verifies: REQ-AUDIT-354
func TestEveryCallRefusesAnUnknownBinaryField(t *testing.T) {
	b, sink, asked := counted(t)
	client, stop := b.InProcess()
	defer stop()
	ctx := context.Background()
	withStrange := func() *pb.Event {
		e := known()
		strange(e)
		return e
	}
	for name, c := range map[string]struct {
		path string
		do   func() error
	}{
		"Emit": {"event", func() error {
			_, err := client.Emit(ctx, connect.NewRequest(&pb.EmitRequest{Event: withStrange()}))
			return err
		}},
		"EmitRequired": {"event", func() error {
			_, err := client.EmitRequired(ctx, connect.NewRequest(&pb.EmitRequiredRequest{Event: withStrange()}))
			return err
		}},
		"EmitBlocking": {"event", func() error {
			_, err := client.EmitBlocking(ctx, connect.NewRequest(&pb.EmitBlockingRequest{Event: withStrange()}))
			return err
		}},
		"EmitBlockingBestEffort": {"event", func() error {
			_, err := client.EmitBlockingBestEffort(ctx, connect.NewRequest(&pb.EmitBlockingBestEffortRequest{Event: withStrange()}))
			return err
		}},
		"BuildMessage": {"event", func() error {
			_, err := client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: withStrange()}))
			return err
		}},
		"SendMessage": {"", func() error {
			req := &pb.SendMessageRequest{Id: messageID, Payload: []byte("{}")}
			strange(req)
			_, err := client.SendMessage(ctx, connect.NewRequest(req))
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			wantUnknown(t, c.do(), c.path)
			nothingHappened(t, sink, asked)
		})
	}
}

// written is a codec of a client that sends a JSON text as it is written, whatever the message of the call is.
type written struct{ name, body string }

func (w written) Name() string                { return w.name }
func (w written) Marshal(any) ([]byte, error) { return []byte(w.body), nil }
func (w written) Unmarshal(b []byte, m any) error {
	return protojson.Unmarshal(b, m.(proto.Message))
}

// sendJSON makes the call of procedure with body as the request's JSON text.
func sendJSON(hc connect.HTTPClient, url, codecName, procedure, body string) error {
	c := connect.NewClient[pb.EmitRequiredRequest, pb.EmitRequiredResponse](hc, url+procedure, connect.WithCodec(written{codecName, body}))
	_, err := c.CallUnary(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{}))
	return err
}

// verifies: REQ-AUDIT-354
func TestAnUnknownJSONFieldIsRefused(t *testing.T) {
	const field = `"` + strangeName + `":"` + strangeValue + `"`
	for _, codecName := range []string{"json", "json; charset=utf-8"} {
		for _, c := range []struct{ name, body, path string }{
			{"the request", `{` + field + `}`, ""},
			{"the request, an object", `{"event":{},"` + strangeName + `":{"a":["` + strangeValue + `"]}}`, ""},
			{"the event", `{"event":{"tenant":"acme",` + field + `}}`, "event"},
			{"the subject", `{"event":{"subject":{"kind":"person",` + field + `}}}`, "event.subject"},
			{"the usage", `{"event":{"usage":{` + field + `}}}`, "event.usage"},
			{"a list element", `{"event":{"usage":{"uses":[{"meter":"m"},{` + field + `}]}}}`, "event.usage.uses[1]"},
			{"the product object", `{"event":{"productObject":{` + field + `}}}`, "event.product_object"},
			{"a map value", `{"event":{"product_object":{"members":{"k":{"stringValue":"a",` + field + `}}}}}`, "event.product_object.members.*"},
			{"a nested object", `{"event":{"productObject":{"members":{"k":{"object":{` + field + `}}}}}}`, "event.product_object.members.*"},
			{"a value that is null", `{"event":{"` + strangeName + `":null}}`, "event"},
			{"an enum name", `{"event":{"status":"` + strangeValue + `"}}`, "event"},
			{"an enum name below", `{"event":{"policy":{"decisionId":"d","decision":"` + strangeValue + `"}}}`, "event.policy"},
		} {
			t.Run(codecName+"/"+c.name, func(t *testing.T) {
				b, sink, asked := counted(t)
				hc, stop := socket.InProcess(b.Handler())
				defer stop()
				err := sendJSON(hc, baseURL, codecName, emitterv1alpha1connect.EmitterServiceEmitRequiredProcedure, c.body)
				wantUnknown(t, err, c.path)
				nothingHappened(t, sink, asked)
			})
		}
	}
}

// verifies: REQ-AUDIT-354
func TestEveryCallRefusesAnUnknownJSONField(t *testing.T) {
	b, sink, asked := counted(t)
	hc, stop := socket.InProcess(b.Handler())
	defer stop()
	const field = `"` + strangeName + `":"` + strangeValue + `"`
	const inEvent = `{"event":{` + field + `}}`
	for procedure, c := range map[string]struct{ body, path string }{
		emitterv1alpha1connect.EmitterServiceEmitProcedure:                   {inEvent, "event"},
		emitterv1alpha1connect.EmitterServiceEmitRequiredProcedure:           {inEvent, "event"},
		emitterv1alpha1connect.EmitterServiceEmitBlockingProcedure:           {inEvent, "event"},
		emitterv1alpha1connect.EmitterServiceEmitBlockingBestEffortProcedure: {inEvent, "event"},
		emitterv1alpha1connect.EmitterServiceBuildMessageProcedure:           {inEvent, "event"},
		emitterv1alpha1connect.EmitterServiceSendMessageProcedure:            {`{"id":"` + messageID + `",` + field + `}`, ""},
	} {
		t.Run(procedure, func(t *testing.T) {
			wantUnknown(t, sendJSON(hc, baseURL, "json", procedure, c.body), c.path)
			nothingHappened(t, sink, asked)
		})
	}
}

// A request that holds only what the block knows is taken, in both forms and with both spellings of a name in JSON.
//
// verifies: REQ-AUDIT-354
func TestAKnownRequestIsTaken(t *testing.T) {
	b, sink, _ := counted(t)
	hc, stop := socket.InProcess(b.Handler())
	defer stop()
	client := emitterv1alpha1connect.NewEmitterServiceClient(hc, baseURL)
	if _, err := client.EmitRequired(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{Event: known()})); err != nil {
		t.Fatalf("binary: %v", err)
	}
	for _, o := range []protojson.MarshalOptions{{}, {UseProtoNames: true}, {UseEnumNumbers: true}} {
		body, err := o.Marshal(&pb.EmitRequiredRequest{Event: known()})
		if err != nil {
			t.Fatal(err)
		}
		for _, codecName := range []string{"json", "json; charset=utf-8"} {
			if err := sendJSON(hc, baseURL, codecName, emitterv1alpha1connect.EmitterServiceEmitRequiredProcedure, string(body)); err != nil {
				t.Fatalf("%s: %v", codecName, err)
			}
		}
	}
	if n := len(sink.Take()); n != 7 {
		t.Fatalf("%d messages reached the transport, want 7", n)
	}
}

// A JSON request that cannot be read stays the codec's refusal, and its text holds no value of the request.
//
// verifies: REQ-AUDIT-354
func TestAJSONRequestThatCannotBeReadShowsNoValue(t *testing.T) {
	b, sink, asked := counted(t)
	hc, stop := socket.InProcess(b.Handler())
	defer stop()
	for _, body := range []string{
		`{"event":{"facts":"` + strangeValue + `"}}`,
		`{"event":{"` + strangeName + `":"a","facts":"` + strangeValue + `"}}`,
		`{"event":` + strangeValue,
		``,
	} {
		err := sendJSON(hc, baseURL, "json", emitterv1alpha1connect.EmitterServiceEmitRequiredProcedure, body)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%q: %v, want invalid_argument", body, err)
		}
		if strings.Contains(err.Error(), strangeName) || strings.Contains(err.Error(), strangeValue) {
			t.Fatalf("the error holds the request: %v", err)
		}
		nothingHappened(t, sink, asked)
	}
}

// A host that gives a JSON codec of its own, atoom's among them, does not turn the refusal off.
//
// verifies: REQ-AUDIT-354
func TestAHostCannotTurnTheRefusalOff(t *testing.T) {
	b, sink, asked := counted(t)
	hc, stop := socket.InProcess(b.Handler(codec.HandlerOptions()...))
	defer stop()
	err := sendJSON(hc, baseURL, "json", emitterv1alpha1connect.EmitterServiceEmitRequiredProcedure, `{"`+strangeName+`":1}`)
	wantUnknown(t, err, "")
	nothingHappened(t, sink, asked)

	// atoom's switch leaves unknown names aside on other services; not here, and a request that holds none is still served.
	lenient, stopLenient := socket.InProcess(b.Handler(codec.IgnoreUnknown()))
	defer stopLenient()
	c := emitterv1alpha1connect.NewEmitterServiceClient(lenient, baseURL, call.ClientOptions()...)
	strange := &pb.EmitRequiredRequest{Event: known()}
	strange.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, strangeNumber, protowire.VarintType), 1))
	_, err = c.EmitRequired(context.Background(), connect.NewRequest(strange))
	wantUnknown(t, err, "")
	nothingHappened(t, sink, asked)
	if _, err := c.EmitRequired(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{Event: known()})); err != nil {
		t.Fatal(err)
	}
}

// An enum number that the enum does not have is refused as an unknown field is, and not with atoom's reason.
func TestAnUnknownEnumNumberIsRefused(t *testing.T) {
	b, sink, asked := counted(t)
	c, stop := b.InProcess()
	defer stop()
	ev := known()
	ev.Status = pb.Status(99)
	_, err := c.EmitRequired(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{Event: ev}))
	wantUnknown(t, err, "event")
	nothingHappened(t, sink, asked)
}

type observer struct {
	mu    sync.Mutex
	calls []observe.Outcome
}

func (o *observer) Start(ctx context.Context, op observe.Op) (context.Context, func(observe.Outcome)) {
	if op.Side != observe.Server {
		return ctx, nil
	}
	return ctx, func(out observe.Outcome) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.calls = append(o.calls, out)
	}
}

// The reporting interceptor is outside the check: it sees the refusal, and sees it once.
//
// verifies: REQ-AUDIT-354
func TestARefusalIsReportedOnce(t *testing.T) {
	o := &observer{}
	restore := observe.Set(o, func() {})
	defer restore()
	b, _, _ := counted(t)
	mux := http.NewServeMux()
	mux.Handle(b.Handler())
	srv := httptest.NewServer(mux)
	defer srv.Close()
	err := sendJSON(srv.Client(), srv.URL, "json", emitterv1alpha1connect.EmitterServiceEmitRequiredProcedure, `{"`+strangeName+`":1}`)
	wantUnknown(t, err, "")
	srv.Close()
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.calls) != 1 || o.calls[0].Code != "invalid_argument" {
		t.Fatalf("reported %+v, want the one refusal", o.calls)
	}
}
