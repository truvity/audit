package emitterblock

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"

	"atoom.id/common/call"
	"atoom.id/common/codec"
	"atoom.id/common/refusal"
	"atoom.id/socket"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
	"github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1/emitterv1alpha1connect"
)

// MaxRequestBytes is the largest request the handler reads unless the host gives another limit: above the largest message the emitter
// takes (a record and 64 usage events, each at most emitter.RecordMax), so that a peer cannot make the process read a body without end.
const MaxRequestBytes = 4 << 20

// Options is what a host gives the block. The block looks nothing up: its emitter and its rules are passed in.
type Options struct {
	// Emitter is the emitter the calls go to: its product, release, scope, component, action table, transport and, for a caller that
	// names a subject, its pseudonym key host are the host's. Required.
	Emitter *emitter.Emitter
	// Rules is the host's rules hook. Required: use AllowAll when the socket's guard has decided who may call.
	Rules Rules
}

// Block is the emitter block: a handler of EmitterService over an emitter.Emitter. It is safe for concurrent use as far as the emitter is.
type Block struct {
	emitterv1alpha1connect.UnimplementedEmitterServiceHandler

	e     *emitter.Emitter
	rules Rules
}

// New checks the options and returns the block. Every problem of the options is named, never a value.
func New(opts Options) (*Block, error) {
	var problems []error
	if opts.Emitter == nil {
		problems = append(problems, errors.New("the Emitter is not given"))
	}
	if opts.Rules == nil {
		problems = append(problems, errors.New("the Rules are not given: the host gives them (AllowAll for a test)"))
	}
	if len(problems) > 0 {
		return nil, errors.Join(append([]error{errors.New("emitterblock: the options")}, problems...)...)
	}
	return &Block{e: opts.Emitter, rules: opts.Rules}, nil
}

// Handler returns the path and the handler of EmitterService, to mount on a socket's mux or on an in-memory transport. A host adds its
// interceptors here (who is calling goes into the context that Rules sees). The options come after the block's own, which reads at most
// MaxRequestBytes: connect.WithReadMaxBytes replaces it.
//
// A request that holds a field that the contract does not declare, at any depth, is refused (invalid_argument, reason unknown_field)
// before the host's interceptors and rules, in the binary form and in JSON.
//
// The handler reads JSON with the block's own codec, which is atoom's (codec.HandlerOptions) but for that refusal: the error of a
// request it cannot read holds no value of the request, for an event can hold personal data, and callers log errors. A JSON codec that
// a host gives in opts does not replace it. The block applies codec.HandlerOptions itself: a host does not pass it again in opts, or
// the reporting interceptor it holds runs twice.
func (b *Block) Handler(opts ...connect.HandlerOption) (string, http.Handler) {
	own := []connect.HandlerOption{connect.WithReadMaxBytes(MaxRequestBytes), connect.WithInterceptors(refuseUnknown())}
	own = append(append(own, opts...), jsonCodecs()...)
	return emitterv1alpha1connect.NewEmitterServiceHandler(b, codec.HandlerOptions(own...)...)
}

// InProcess serves the block on an in-memory transport (socket.InProcess, atoom's record 0009) and returns the generated client that
// reaches it, and the function that stops it. The client carries the deadline and the correlation id of its caller (call.ClientOptions),
// as it would over a socket. There is no peer and no guard in-process: who may call is the host's rules.
func (b *Block) InProcess(clientOpts ...connect.ClientOption) (client emitterv1alpha1connect.EmitterServiceClient, stop func()) {
	return b.InProcessWith(nil, clientOpts...)
}

// InProcessWith is InProcess with handler options, for a host whose interceptors put the caller into the context.
func (b *Block) InProcessWith(handlerOpts []connect.HandlerOption, clientOpts ...connect.ClientOption) (client emitterv1alpha1connect.EmitterServiceClient, stop func()) {
	hc, stop := socket.InProcess(b.Handler(handlerOpts...))
	return emitterv1alpha1connect.NewEmitterServiceClient(hc, "http://audit-emitter", append(call.ClientOptions(), clientOpts...)...), stop
}

// decide asks the host's rules. An error of the rules that is a Connect error goes to the caller as it is; any other is rule.
func (b *Block) decide(ctx context.Context, r Request) error {
	err := b.rules.Decide(ctx, r)
	if err == nil {
		return nil
	}
	var cerr *connect.Error
	if errors.As(err, &cerr) {
		return cerr
	}
	return refusal.New(connect.CodePermissionDenied, ReasonRule, "")
}

// emit is the body of the four emit calls: the rules, then the emitter's method of the same name.
func (b *Block) emit(ctx context.Context, op Op, m *pb.Event, send func(context.Context, emitter.Event) error) error {
	if err := b.decide(ctx, Request{Op: op, Action: m.GetAction().GetName(), Tenant: m.GetTenant()}); err != nil {
		return err
	}
	if err := send(ctx, eventOf(m)); err != nil {
		return fail(err)
	}
	return nil
}

// Emit implements the contract's Emit: emitter.Emitter.Emit.
func (b *Block) Emit(ctx context.Context, req *connect.Request[pb.EmitRequest]) (*connect.Response[pb.EmitResponse], error) {
	if err := b.emit(ctx, OpEmit, req.Msg.GetEvent(), b.e.Emit); err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.EmitResponse{}), nil
}

// EmitRequired implements the contract's EmitRequired: emitter.Emitter.EmitRequired.
func (b *Block) EmitRequired(ctx context.Context, req *connect.Request[pb.EmitRequiredRequest]) (*connect.Response[pb.EmitRequiredResponse], error) {
	if err := b.emit(ctx, OpEmitRequired, req.Msg.GetEvent(), b.e.EmitRequired); err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.EmitRequiredResponse{}), nil
}

// EmitBlocking implements the contract's EmitBlocking: emitter.Emitter.EmitBlocking.
func (b *Block) EmitBlocking(ctx context.Context, req *connect.Request[pb.EmitBlockingRequest]) (*connect.Response[pb.EmitBlockingResponse], error) {
	if err := b.emit(ctx, OpEmitBlocking, req.Msg.GetEvent(), b.e.EmitBlocking); err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.EmitBlockingResponse{}), nil
}

// EmitBlockingBestEffort implements the contract's EmitBlockingBestEffort: emitter.Emitter.EmitBlockingBestEffort.
func (b *Block) EmitBlockingBestEffort(ctx context.Context, req *connect.Request[pb.EmitBlockingBestEffortRequest]) (*connect.Response[pb.EmitBlockingBestEffortResponse], error) {
	if err := b.emit(ctx, OpEmitBlockingBestEffort, req.Msg.GetEvent(), b.e.EmitBlockingBestEffort); err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.EmitBlockingBestEffortResponse{}), nil
}

// BuildMessage implements the contract's BuildMessage: emitter.Emitter.Message.
func (b *Block) BuildMessage(ctx context.Context, req *connect.Request[pb.BuildMessageRequest]) (*connect.Response[pb.BuildMessageResponse], error) {
	m := req.Msg.GetEvent()
	if err := b.decide(ctx, Request{Op: OpBuildMessage, Action: m.GetAction().GetName(), Tenant: m.GetTenant()}); err != nil {
		return nil, err
	}
	payload, id, err := b.e.Message(ctx, eventOf(m))
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&pb.BuildMessageResponse{MessageId: id, Payload: payload}), nil
}

// SendMessage implements the contract's SendMessage: emitter.Emitter.SendMessage.
func (b *Block) SendMessage(ctx context.Context, req *connect.Request[pb.SendMessageRequest]) (*connect.Response[pb.SendMessageResponse], error) {
	if err := b.decide(ctx, Request{Op: OpSendMessage}); err != nil {
		return nil, err
	}
	if err := b.e.SendMessage(ctx, req.Msg.GetId(), req.Msg.GetPayload()); err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&pb.SendMessageResponse{}), nil
}
