package conformance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/emptypb"

	atoomcall "atoom.id/common/call"

	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
	"github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1/emitterv1alpha1connect"
)

// The name of the field that the kit adds to a JSON request: no version of the contract declares it.
const unknownName = "kitUndeclaredField"

// An unknownRequest is one request of one call, with a field that the contract does not declare in one place of it.
type unknownRequest struct {
	what      string
	procedure string
	msg       proto.Message // the request without the field: the block takes it
	// in finds the place in the message, and at in the JSON object of the request; path is what the refusal names.
	in   func(proto.Message) proto.Message
	at   []string
	path string
	// typed sends a message of the request's type through the kit's Client and returns the content type it was sent as.
	typed func(context.Context, *Kit, proto.Message) (contentType string, err error)
}

// send makes one typed call and returns the content type of the request it made.
func send[Req, Res any](ctx context.Context, msg *Req, do func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error)) (string, error) {
	req := connect.NewRequest(msg)
	_, err := do(ctx, req)
	return req.Header().Get("Content-Type"), err
}

// unknownRequests is every call with the field at the top of the request, in the event and deeper in it. SendMessage holds no message,
// so it has the top alone.
func (k *Kit) unknownRequests(ctx context.Context) ([]unknownRequest, error) {
	calls := []struct {
		name, procedure string
		msg             func(*pb.Event) proto.Message
		typed           func(context.Context, *Kit, proto.Message) (string, error)
	}{
		{"Emit", emitterv1alpha1connect.EmitterServiceEmitProcedure,
			func(e *pb.Event) proto.Message { return &pb.EmitRequest{Event: e} },
			func(ctx context.Context, k *Kit, m proto.Message) (string, error) {
				return send(ctx, m.(*pb.EmitRequest), k.Client.Emit)
			}},
		{"EmitRequired", emitterv1alpha1connect.EmitterServiceEmitRequiredProcedure,
			func(e *pb.Event) proto.Message { return &pb.EmitRequiredRequest{Event: e} },
			func(ctx context.Context, k *Kit, m proto.Message) (string, error) {
				return send(ctx, m.(*pb.EmitRequiredRequest), k.Client.EmitRequired)
			}},
		{"EmitBlocking", emitterv1alpha1connect.EmitterServiceEmitBlockingProcedure,
			func(e *pb.Event) proto.Message { return &pb.EmitBlockingRequest{Event: e} },
			func(ctx context.Context, k *Kit, m proto.Message) (string, error) {
				return send(ctx, m.(*pb.EmitBlockingRequest), k.Client.EmitBlocking)
			}},
		{"EmitBlockingBestEffort", emitterv1alpha1connect.EmitterServiceEmitBlockingBestEffortProcedure,
			func(e *pb.Event) proto.Message { return &pb.EmitBlockingBestEffortRequest{Event: e} },
			func(ctx context.Context, k *Kit, m proto.Message) (string, error) {
				return send(ctx, m.(*pb.EmitBlockingBestEffortRequest), k.Client.EmitBlockingBestEffort)
			}},
		{"BuildMessage", emitterv1alpha1connect.EmitterServiceBuildMessageProcedure,
			func(e *pb.Event) proto.Message { return &pb.BuildMessageRequest{Event: e} },
			func(ctx context.Context, k *Kit, m proto.Message) (string, error) {
				return send(ctx, m.(*pb.BuildMessageRequest), k.Client.BuildMessage)
			}},
	}
	event := func(m proto.Message) *pb.Event { return m.(interface{ GetEvent() *pb.Event }).GetEvent() }
	var out []unknownRequest
	for _, c := range calls {
		for _, place := range []struct {
			what string
			in   func(proto.Message) proto.Message
			at   []string
			path string
		}{
			{"the request", func(m proto.Message) proto.Message { return m }, nil, ""},
			{"the event", func(m proto.Message) proto.Message { return event(m) }, []string{"event"}, "event"},
			{"a value of the product object",
				func(m proto.Message) proto.Message {
					return event(m).GetProductObject().GetMembers()["nested"].GetObject().GetMembers()["n"]
				},
				[]string{"event", "productObject", "members", "nested", "object", "members", "n"}, "event.product_object.members.*"},
		} {
			out = append(out, unknownRequest{
				what: c.name + ", " + place.what, procedure: c.procedure, msg: c.msg(plain().msg),
				in: place.in, at: place.at, path: place.path, typed: c.typed,
			})
		}
	}
	payload, id, err := k.want(ctx, plain().ev)
	if err != nil {
		return nil, fmt.Errorf("the library refuses the event the kit built: %w", err)
	}
	return append(out, unknownRequest{
		what: "SendMessage, the request", procedure: emitterv1alpha1connect.EmitterServiceSendMessageProcedure,
		msg: &pb.SendMessageRequest{Id: id, Payload: payload},
		in:  func(m proto.Message) proto.Message { return m },
		typed: func(ctx context.Context, k *Kit, m proto.Message) (string, error) {
			return send(ctx, m.(*pb.SendMessageRequest), k.Client.SendMessage)
		},
	}), nil
}

// withField is the message with a field that it does not declare in the place of r.
func (r unknownRequest) withField() proto.Message {
	m := proto.Clone(r.msg)
	raw := protowire.AppendVarint(protowire.AppendTag(nil, protowire.MaxValidNumber, protowire.VarintType), 1)
	r.in(m).ProtoReflect().SetUnknown(protoreflect.RawFields(raw))
	return m
}

// jsonBody is the request as JSON with the field in the place of r.
func (r unknownRequest) jsonBody() ([]byte, error) {
	b, err := protojson.Marshal(r.msg)
	if err != nil {
		return nil, err
	}
	var top map[string]any
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, err
	}
	object := top
	for _, name := range r.at {
		next, ok := object[name].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("the kit's request has no object %q", name)
		}
		object = next
	}
	object[unknownName] = true
	return json.Marshal(top)
}

// raw is a codec of the kit's own client that sends a body as it is, under the name of an encoding, and reads no answer.
type raw struct {
	name string
	body []byte
}

func (r raw) Name() string                { return r.name }
func (r raw) Marshal(any) ([]byte, error) { return r.body, nil }
func (r raw) Unmarshal([]byte, any) error { return nil }

// unknownCase holds the block to the refusal of a field that its version of the contract does not declare, as a caller of a newer
// version sends it: in each call, at the top of the request, in the event and deeper, in the binary form and in JSON under both names
// of its content type.
//
// A generated message carries such a field in the binary form only, and never a JSON name, so the kit writes the bodies itself and
// sends them to the Target's HTTP client. Without one it checks the binary form through the Client, and says what it did not check.
func unknownCase(ctx context.Context, k *Kit) error {
	requests, err := k.unknownRequests(ctx)
	if err != nil {
		return err
	}
	if k.http == nil {
		return k.unknownThroughTheClient(ctx, requests)
	}
	var failed []error
	for _, r := range requests {
		binary, err := proto.Marshal(r.withField())
		if err != nil {
			return err
		}
		text, err := r.jsonBody()
		if err != nil {
			return fmt.Errorf("%s: %w", r.what, err)
		}
		for _, form := range []raw{{"proto", binary}, {"json", text}, {"json; charset=utf-8", text}} {
			c := connect.NewClient[emptypb.Empty, emptypb.Empty](k.http, k.url+r.procedure,
				append(atoomcall.ClientOptions(), connect.WithCodec(form))...)
			_, err := c.CallUnary(ctx, connect.NewRequest(&emptypb.Empty{}))
			what := r.what + ", as " + form.name
			if e := k.refusedUnknown(what, err, r.path); e != nil {
				failed = append(failed, e)
			}
		}
	}
	return errors.Join(failed...)
}

// refusedUnknown checks one answer to a request with an unknown field, and that nothing of it reached the transport.
func (k *Kit) refusedUnknown(what string, err error, path string) error {
	if e := refused(what, err, connect.CodeInvalidArgument, "unknown_field", path); e != nil {
		k.Sink.Take()
		return e
	}
	if n := len(k.Sink.Take()); n != 0 {
		return fmt.Errorf("%s: %d messages reached the transport, want none", what, n)
	}
	return nil
}

// unknownThroughTheClient is the part of unknownCase that the Client alone can make: the binary form, when the Client speaks it.
func (k *Kit) unknownThroughTheClient(ctx context.Context, requests []unknownRequest) error {
	for _, r := range requests {
		contentType, err := r.typed(ctx, k, r.withField())
		if strings.Contains(contentType, "json") {
			// The Client wrote JSON, which left the field out: the request was the known one.
			k.Sink.Take()
			k.note("not checked: the refusal of an unknown field, in JSON and in the binary form: the Client speaks JSON, which " +
				"cannot carry one, and the Target gives no HTTP client")
			return nil
		}
		if e := k.refusedUnknown(r.what, err, r.path); e != nil {
			return e
		}
	}
	k.note("not checked: the refusal of an unknown field in a JSON request: the Target gives no HTTP client and URL")
	return nil
}
