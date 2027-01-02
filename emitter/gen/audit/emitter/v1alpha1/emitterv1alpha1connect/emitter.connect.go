// The contract of audit's emitter as a block (record 0040; docs/reference/emitter-block.md): the calls of the Go emitter
// (github.com/truvity/audit/emitter) as a Connect service, so that a process that is not in Go reaches the emitter through a Go
// process that serves it on a UNIX socket. Each call is the Go call of the same name, with the same checks, the same refusals and the
// same transport behind it. The messages mirror the Go values field for field and add no meaning.
//
// Who is calling. The caller is the one the socket's guard admitted (atoom's socket guard, by the peer's uid), or the one that the
// serving process otherwise knows. A serving process may serve many callers, each with an emitter of its own component (record 0052):
// it then holds each caller to its component. No request carries an
// identity, a token or the name of a product: the product, the scope and the component of every record are the configuration of the
// process that serves the contract, and the action table is the one that process loaded. The release is that configuration's too,
// unless an event names its own (Event.release) or the process is configured to have none.
//
// How a call refuses. A refusal is a Connect error that carries the atoom.common.v1alpha1.Refusal detail: a reason from the closed list
// below and the path of the request field at fault, never a value. The codes and reasons are the emitter's own and are not changed on
// the way out.
//
//   invalid_argument      schema       a field of the event is missing, malformed or not allowed for the action, or the record does not validate
//                                       against the schema of its action; the path names the member. A release that is not a semantic version,
//                                       or none where the serving process has none of its own, is refused so (path release)
//   invalid_argument      bound        a string, an object, a list or a number is longer, deeper or larger than the bound
//   invalid_argument      meter        a use names a meter that the action's row does not declare, or one that is retired
//   invalid_argument      envelope     the payload of SendMessage is not a record or the versioned envelope of a record and its usage events
//   invalid_argument      unknown_field  the request holds, at any depth, a field, or a word or number of an enum, that the serving process
//                                       does not know; the path names the nearest declared parent (empty at the top), with "*" for what is
//                                       in a map's value, and never the unknown name or number. Nothing is sent or counted
//   failed_precondition   message_id   the message id is not a UUIDv7 in the canonical form, or is too far from the clock, or does not match the payload; or,
//                                       where the serving process requires one, a call with a usage part has none (path message_id)
//   failed_precondition   occurred_at  the time of the action comes without a message id (path message_id), or is more than 13 days behind the
//                                       clock (path occurred_at.past) or more than 2 minutes ahead of it (path occurred_at.future)
//   failed_precondition   too_old      the id of the message that SendMessage is given is more than 13 days behind the clock (path
//                                       message_id.time)
//   failed_precondition   original_id  original_id is not a UUIDv7 in the canonical form (path original_id), or is not older than the
//                                       message id (path original_id.time)
//   failed_precondition   call         a best-effort call carries a usage part (path usage), or BuildMessage carries caller_lost (path
//                                       caller_lost)
//   failed_precondition   keys         the event names a subject by its value, and the process serving the contract has no pseudonym
//                                       key host; audit-receiver (record 0052; planned) also when its key host will not make the
//                                       pseudonym, for a cause that is neither rule nor erased
//   unavailable           importing    the seal host of the pseudonym key has an unfinished import of wrapped keys into its store, and makes
//                                       no pseudonym until it is ended; nothing is wrong with the event
//   internal              schema       the host of the pseudonym key answered with a MAC that is too short
//   permission_denied     rule         the host's rules refused the call; or, with many callers, the action's row names another component
//                                       than the caller's (path action), or the payload of SendMessage is of another component, product or
//                                       scope (the path names the member of the record, or usage.source)
//   permission_denied     erased       audit-receiver only (record 0052; planned): the tenant's pseudonym key is erased (record 0048),
//                                       so the event can never be recorded with that subject (path subject)
//   unauthenticated       token        audit-receiver only (record 0052; planned): the caller's token is not valid
//   permission_denied     caller       a serving process of many callers has no emitter for this one: the caller is not listed
//   canceled              canceled     the caller went away
//   deadline_exceeded     deadline     the caller's deadline passed
//   (the code of the cause) upstream     the transport or the pseudonym key host failed with a Connect error that gave no reason
//   internal              internal     a fault of the emitter's host that is not a Connect error; the message holds nothing else
//
// What a product with stored rows does after a refusal (the row is wrong, this row waits, all rows wait, there was no answer) is
// one line for each reason in emitter/vectors/refusal-kind-vectors.json (record 0052). A new reason is not added without its line.
// After an answer of the kind no_answer the caller does not know whether the record is stored. What it does then is in
// docs/reference/emitters.md, "When a call ends without an answer".
//
// A failure of the transport behind the emitter (the port the emitter hands the message to), or of the host of the pseudonym key, keeps
// the code that it gave, unavailable among them, and keeps its detail when it has one; when it has none the reason is upstream, and
// nothing of its text (a path, an address) reaches the caller. The caller decides what that means for its operation, as it does for the
// Go calls: the emitter keeps no queue and does not retry.

// Code generated by protoc-gen-connect-go. DO NOT EDIT.
//
// Source: audit/emitter/v1alpha1/emitter.proto

package emitterv1alpha1connect

import (
	connect "connectrpc.com/connect"
	context "context"
	errors "errors"
	v1alpha1 "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
	http "net/http"
	strings "strings"
)

// This is a compile-time assertion to ensure that this generated file and the connect package are
// compatible. If you get a compiler error that this constant is not defined, this code was
// generated with a version of connect newer than the one compiled into your binary. You can fix the
// problem by either regenerating this code with an older version of connect or updating the connect
// version compiled into your binary.
const _ = connect.IsAtLeastVersion1_13_0

const (
	// EmitterServiceName is the fully-qualified name of the EmitterService service.
	EmitterServiceName = "audit.emitter.v1alpha1.EmitterService"
)

// These constants are the fully-qualified names of the RPCs defined in this package. They're
// exposed at runtime as Spec.Procedure and as the final two segments of the HTTP route.
//
// Note that these are different from the fully-qualified method names used by
// google.golang.org/protobuf/reflect/protoreflect. To convert from these constants to
// reflection-formatted method names, remove the leading slash and convert the remaining slash to a
// period.
const (
	// EmitterServiceEmitProcedure is the fully-qualified name of the EmitterService's Emit RPC.
	EmitterServiceEmitProcedure = "/audit.emitter.v1alpha1.EmitterService/Emit"
	// EmitterServiceEmitRequiredProcedure is the fully-qualified name of the EmitterService's
	// EmitRequired RPC.
	EmitterServiceEmitRequiredProcedure = "/audit.emitter.v1alpha1.EmitterService/EmitRequired"
	// EmitterServiceEmitBlockingProcedure is the fully-qualified name of the EmitterService's
	// EmitBlocking RPC.
	EmitterServiceEmitBlockingProcedure = "/audit.emitter.v1alpha1.EmitterService/EmitBlocking"
	// EmitterServiceEmitBlockingBestEffortProcedure is the fully-qualified name of the EmitterService's
	// EmitBlockingBestEffort RPC.
	EmitterServiceEmitBlockingBestEffortProcedure = "/audit.emitter.v1alpha1.EmitterService/EmitBlockingBestEffort"
	// EmitterServiceBuildMessageProcedure is the fully-qualified name of the EmitterService's
	// BuildMessage RPC.
	EmitterServiceBuildMessageProcedure = "/audit.emitter.v1alpha1.EmitterService/BuildMessage"
	// EmitterServiceSendMessageProcedure is the fully-qualified name of the EmitterService's
	// SendMessage RPC.
	EmitterServiceSendMessageProcedure = "/audit.emitter.v1alpha1.EmitterService/SendMessage"
)

// EmitterServiceClient is a client for the audit.emitter.v1alpha1.EmitterService service.
type EmitterServiceClient interface {
	// Emit hands the event to the transport and returns once the transport has accepted it. For a fact that is lost when this fails: the
	// emitter counts the loss and carries it on the next record of the tenant. A fact that is counted as lost may still be stored
	// (docs/reference/emitters.md, "The three calls").
	Emit(context.Context, *connect.Request[v1alpha1.EmitRequest]) (*connect.Response[v1alpha1.EmitResponse], error)
	// EmitRequired is Emit for a caller that fails its operation when the call fails: the fact is not lost, so a failure is not counted.
	// It is the call that may carry a usage part.
	EmitRequired(context.Context, *connect.Request[v1alpha1.EmitRequiredRequest]) (*connect.Response[v1alpha1.EmitRequiredResponse], error)
	// EmitBlocking returns only when the transport holds the message durably. A failure is not counted. It may carry a usage part.
	EmitBlocking(context.Context, *connect.Request[v1alpha1.EmitBlockingRequest]) (*connect.Response[v1alpha1.EmitBlockingResponse], error)
	// EmitBlockingBestEffort waits for durability like EmitBlocking, for a caller that carries on when it fails; a failure is counted
	// as for Emit. It refuses a usage part.
	EmitBlockingBestEffort(context.Context, *connect.Request[v1alpha1.EmitBlockingBestEffortRequest]) (*connect.Response[v1alpha1.EmitBlockingBestEffortResponse], error)
	// BuildMessage builds the message of an event without sending it, as EmitRequired would send it: the payload and its message id. A
	// product with an outbox stores both in the transaction of its action and sends them later with SendMessage.
	BuildMessage(context.Context, *connect.Request[v1alpha1.BuildMessageRequest]) (*connect.Response[v1alpha1.BuildMessageResponse], error)
	// SendMessage sends a message that was built earlier, with its id, and waits until the transport holds it durably. It counts nothing
	// as lost, and the bytes go out unchanged.
	SendMessage(context.Context, *connect.Request[v1alpha1.SendMessageRequest]) (*connect.Response[v1alpha1.SendMessageResponse], error)
}

// NewEmitterServiceClient constructs a client for the audit.emitter.v1alpha1.EmitterService
// service. By default, it uses the Connect protocol with the binary Protobuf Codec, asks for
// gzipped responses, and sends uncompressed requests. To use the gRPC or gRPC-Web protocols, supply
// the connect.WithGRPC() or connect.WithGRPCWeb() options.
//
// The URL supplied here should be the base URL for the Connect or gRPC server (for example,
// http://api.acme.com or https://acme.com/grpc).
func NewEmitterServiceClient(httpClient connect.HTTPClient, baseURL string, opts ...connect.ClientOption) EmitterServiceClient {
	baseURL = strings.TrimRight(baseURL, "/")
	emitterServiceMethods := v1alpha1.File_audit_emitter_v1alpha1_emitter_proto.Services().ByName("EmitterService").Methods()
	return &emitterServiceClient{
		emit: connect.NewClient[v1alpha1.EmitRequest, v1alpha1.EmitResponse](
			httpClient,
			baseURL+EmitterServiceEmitProcedure,
			connect.WithSchema(emitterServiceMethods.ByName("Emit")),
			connect.WithClientOptions(opts...),
		),
		emitRequired: connect.NewClient[v1alpha1.EmitRequiredRequest, v1alpha1.EmitRequiredResponse](
			httpClient,
			baseURL+EmitterServiceEmitRequiredProcedure,
			connect.WithSchema(emitterServiceMethods.ByName("EmitRequired")),
			connect.WithClientOptions(opts...),
		),
		emitBlocking: connect.NewClient[v1alpha1.EmitBlockingRequest, v1alpha1.EmitBlockingResponse](
			httpClient,
			baseURL+EmitterServiceEmitBlockingProcedure,
			connect.WithSchema(emitterServiceMethods.ByName("EmitBlocking")),
			connect.WithClientOptions(opts...),
		),
		emitBlockingBestEffort: connect.NewClient[v1alpha1.EmitBlockingBestEffortRequest, v1alpha1.EmitBlockingBestEffortResponse](
			httpClient,
			baseURL+EmitterServiceEmitBlockingBestEffortProcedure,
			connect.WithSchema(emitterServiceMethods.ByName("EmitBlockingBestEffort")),
			connect.WithClientOptions(opts...),
		),
		buildMessage: connect.NewClient[v1alpha1.BuildMessageRequest, v1alpha1.BuildMessageResponse](
			httpClient,
			baseURL+EmitterServiceBuildMessageProcedure,
			connect.WithSchema(emitterServiceMethods.ByName("BuildMessage")),
			connect.WithClientOptions(opts...),
		),
		sendMessage: connect.NewClient[v1alpha1.SendMessageRequest, v1alpha1.SendMessageResponse](
			httpClient,
			baseURL+EmitterServiceSendMessageProcedure,
			connect.WithSchema(emitterServiceMethods.ByName("SendMessage")),
			connect.WithClientOptions(opts...),
		),
	}
}

// emitterServiceClient implements EmitterServiceClient.
type emitterServiceClient struct {
	emit                   *connect.Client[v1alpha1.EmitRequest, v1alpha1.EmitResponse]
	emitRequired           *connect.Client[v1alpha1.EmitRequiredRequest, v1alpha1.EmitRequiredResponse]
	emitBlocking           *connect.Client[v1alpha1.EmitBlockingRequest, v1alpha1.EmitBlockingResponse]
	emitBlockingBestEffort *connect.Client[v1alpha1.EmitBlockingBestEffortRequest, v1alpha1.EmitBlockingBestEffortResponse]
	buildMessage           *connect.Client[v1alpha1.BuildMessageRequest, v1alpha1.BuildMessageResponse]
	sendMessage            *connect.Client[v1alpha1.SendMessageRequest, v1alpha1.SendMessageResponse]
}

// Emit calls audit.emitter.v1alpha1.EmitterService.Emit.
func (c *emitterServiceClient) Emit(ctx context.Context, req *connect.Request[v1alpha1.EmitRequest]) (*connect.Response[v1alpha1.EmitResponse], error) {
	return c.emit.CallUnary(ctx, req)
}

// EmitRequired calls audit.emitter.v1alpha1.EmitterService.EmitRequired.
func (c *emitterServiceClient) EmitRequired(ctx context.Context, req *connect.Request[v1alpha1.EmitRequiredRequest]) (*connect.Response[v1alpha1.EmitRequiredResponse], error) {
	return c.emitRequired.CallUnary(ctx, req)
}

// EmitBlocking calls audit.emitter.v1alpha1.EmitterService.EmitBlocking.
func (c *emitterServiceClient) EmitBlocking(ctx context.Context, req *connect.Request[v1alpha1.EmitBlockingRequest]) (*connect.Response[v1alpha1.EmitBlockingResponse], error) {
	return c.emitBlocking.CallUnary(ctx, req)
}

// EmitBlockingBestEffort calls audit.emitter.v1alpha1.EmitterService.EmitBlockingBestEffort.
func (c *emitterServiceClient) EmitBlockingBestEffort(ctx context.Context, req *connect.Request[v1alpha1.EmitBlockingBestEffortRequest]) (*connect.Response[v1alpha1.EmitBlockingBestEffortResponse], error) {
	return c.emitBlockingBestEffort.CallUnary(ctx, req)
}

// BuildMessage calls audit.emitter.v1alpha1.EmitterService.BuildMessage.
func (c *emitterServiceClient) BuildMessage(ctx context.Context, req *connect.Request[v1alpha1.BuildMessageRequest]) (*connect.Response[v1alpha1.BuildMessageResponse], error) {
	return c.buildMessage.CallUnary(ctx, req)
}

// SendMessage calls audit.emitter.v1alpha1.EmitterService.SendMessage.
func (c *emitterServiceClient) SendMessage(ctx context.Context, req *connect.Request[v1alpha1.SendMessageRequest]) (*connect.Response[v1alpha1.SendMessageResponse], error) {
	return c.sendMessage.CallUnary(ctx, req)
}

// EmitterServiceHandler is an implementation of the audit.emitter.v1alpha1.EmitterService service.
type EmitterServiceHandler interface {
	// Emit hands the event to the transport and returns once the transport has accepted it. For a fact that is lost when this fails: the
	// emitter counts the loss and carries it on the next record of the tenant. A fact that is counted as lost may still be stored
	// (docs/reference/emitters.md, "The three calls").
	Emit(context.Context, *connect.Request[v1alpha1.EmitRequest]) (*connect.Response[v1alpha1.EmitResponse], error)
	// EmitRequired is Emit for a caller that fails its operation when the call fails: the fact is not lost, so a failure is not counted.
	// It is the call that may carry a usage part.
	EmitRequired(context.Context, *connect.Request[v1alpha1.EmitRequiredRequest]) (*connect.Response[v1alpha1.EmitRequiredResponse], error)
	// EmitBlocking returns only when the transport holds the message durably. A failure is not counted. It may carry a usage part.
	EmitBlocking(context.Context, *connect.Request[v1alpha1.EmitBlockingRequest]) (*connect.Response[v1alpha1.EmitBlockingResponse], error)
	// EmitBlockingBestEffort waits for durability like EmitBlocking, for a caller that carries on when it fails; a failure is counted
	// as for Emit. It refuses a usage part.
	EmitBlockingBestEffort(context.Context, *connect.Request[v1alpha1.EmitBlockingBestEffortRequest]) (*connect.Response[v1alpha1.EmitBlockingBestEffortResponse], error)
	// BuildMessage builds the message of an event without sending it, as EmitRequired would send it: the payload and its message id. A
	// product with an outbox stores both in the transaction of its action and sends them later with SendMessage.
	BuildMessage(context.Context, *connect.Request[v1alpha1.BuildMessageRequest]) (*connect.Response[v1alpha1.BuildMessageResponse], error)
	// SendMessage sends a message that was built earlier, with its id, and waits until the transport holds it durably. It counts nothing
	// as lost, and the bytes go out unchanged.
	SendMessage(context.Context, *connect.Request[v1alpha1.SendMessageRequest]) (*connect.Response[v1alpha1.SendMessageResponse], error)
}

// NewEmitterServiceHandler builds an HTTP handler from the service implementation. It returns the
// path on which to mount the handler and the handler itself.
//
// By default, handlers support the Connect, gRPC, and gRPC-Web protocols with the binary Protobuf
// and JSON codecs. They also support gzip compression.
func NewEmitterServiceHandler(svc EmitterServiceHandler, opts ...connect.HandlerOption) (string, http.Handler) {
	emitterServiceMethods := v1alpha1.File_audit_emitter_v1alpha1_emitter_proto.Services().ByName("EmitterService").Methods()
	emitterServiceEmitHandler := connect.NewUnaryHandler(
		EmitterServiceEmitProcedure,
		svc.Emit,
		connect.WithSchema(emitterServiceMethods.ByName("Emit")),
		connect.WithHandlerOptions(opts...),
	)
	emitterServiceEmitRequiredHandler := connect.NewUnaryHandler(
		EmitterServiceEmitRequiredProcedure,
		svc.EmitRequired,
		connect.WithSchema(emitterServiceMethods.ByName("EmitRequired")),
		connect.WithHandlerOptions(opts...),
	)
	emitterServiceEmitBlockingHandler := connect.NewUnaryHandler(
		EmitterServiceEmitBlockingProcedure,
		svc.EmitBlocking,
		connect.WithSchema(emitterServiceMethods.ByName("EmitBlocking")),
		connect.WithHandlerOptions(opts...),
	)
	emitterServiceEmitBlockingBestEffortHandler := connect.NewUnaryHandler(
		EmitterServiceEmitBlockingBestEffortProcedure,
		svc.EmitBlockingBestEffort,
		connect.WithSchema(emitterServiceMethods.ByName("EmitBlockingBestEffort")),
		connect.WithHandlerOptions(opts...),
	)
	emitterServiceBuildMessageHandler := connect.NewUnaryHandler(
		EmitterServiceBuildMessageProcedure,
		svc.BuildMessage,
		connect.WithSchema(emitterServiceMethods.ByName("BuildMessage")),
		connect.WithHandlerOptions(opts...),
	)
	emitterServiceSendMessageHandler := connect.NewUnaryHandler(
		EmitterServiceSendMessageProcedure,
		svc.SendMessage,
		connect.WithSchema(emitterServiceMethods.ByName("SendMessage")),
		connect.WithHandlerOptions(opts...),
	)
	return "/audit.emitter.v1alpha1.EmitterService/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case EmitterServiceEmitProcedure:
			emitterServiceEmitHandler.ServeHTTP(w, r)
		case EmitterServiceEmitRequiredProcedure:
			emitterServiceEmitRequiredHandler.ServeHTTP(w, r)
		case EmitterServiceEmitBlockingProcedure:
			emitterServiceEmitBlockingHandler.ServeHTTP(w, r)
		case EmitterServiceEmitBlockingBestEffortProcedure:
			emitterServiceEmitBlockingBestEffortHandler.ServeHTTP(w, r)
		case EmitterServiceBuildMessageProcedure:
			emitterServiceBuildMessageHandler.ServeHTTP(w, r)
		case EmitterServiceSendMessageProcedure:
			emitterServiceSendMessageHandler.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

// UnimplementedEmitterServiceHandler returns CodeUnimplemented from all methods.
type UnimplementedEmitterServiceHandler struct{}

func (UnimplementedEmitterServiceHandler) Emit(context.Context, *connect.Request[v1alpha1.EmitRequest]) (*connect.Response[v1alpha1.EmitResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("audit.emitter.v1alpha1.EmitterService.Emit is not implemented"))
}

func (UnimplementedEmitterServiceHandler) EmitRequired(context.Context, *connect.Request[v1alpha1.EmitRequiredRequest]) (*connect.Response[v1alpha1.EmitRequiredResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("audit.emitter.v1alpha1.EmitterService.EmitRequired is not implemented"))
}

func (UnimplementedEmitterServiceHandler) EmitBlocking(context.Context, *connect.Request[v1alpha1.EmitBlockingRequest]) (*connect.Response[v1alpha1.EmitBlockingResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("audit.emitter.v1alpha1.EmitterService.EmitBlocking is not implemented"))
}

func (UnimplementedEmitterServiceHandler) EmitBlockingBestEffort(context.Context, *connect.Request[v1alpha1.EmitBlockingBestEffortRequest]) (*connect.Response[v1alpha1.EmitBlockingBestEffortResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("audit.emitter.v1alpha1.EmitterService.EmitBlockingBestEffort is not implemented"))
}

func (UnimplementedEmitterServiceHandler) BuildMessage(context.Context, *connect.Request[v1alpha1.BuildMessageRequest]) (*connect.Response[v1alpha1.BuildMessageResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("audit.emitter.v1alpha1.EmitterService.BuildMessage is not implemented"))
}

func (UnimplementedEmitterServiceHandler) SendMessage(context.Context, *connect.Request[v1alpha1.SendMessageRequest]) (*connect.Response[v1alpha1.SendMessageResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("audit.emitter.v1alpha1.EmitterService.SendMessage is not implemented"))
}
