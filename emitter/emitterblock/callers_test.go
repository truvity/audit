package emitterblock_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"atoom.id/common/call"
	"atoom.id/socket"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/conformance"
	"github.com/truvity/audit/emitter/emitterblock"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
	"github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1/emitterv1alpha1connect"
)

// callerHeader stands for what a serving process knows its caller by.
const callerHeader = "Kit-Caller"

type callerKey struct{}

// callerEmitters builds one emitter for each component and returns the function that picks one by the caller in the context.
func callerEmitters(t *testing.T, sink *conformance.Sink) func(context.Context) (*emitter.Emitter, error) {
	t.Helper()
	emitters := map[string]*emitter.Emitter{}
	for _, component := range []string{conformance.Component, conformance.OtherComponent} {
		cfg, err := conformance.CallerConfig(sink, component)
		if err != nil {
			t.Fatal(err)
		}
		if emitters[component], err = emitter.New(cfg); err != nil {
			t.Fatal(err)
		}
	}
	return func(ctx context.Context) (*emitter.Emitter, error) {
		name, _ := ctx.Value(callerKey{}).(string)
		if e, ok := emitters[name]; ok {
			return e, nil
		}
		return nil, errors.New("no caller at /a/path/that/nobody/reads")
	}
}

// kitCallers is a block of two callers, which it knows by a header that the HTTP handler in front of it puts into the context.
func kitCallers(t *testing.T, clientOpts ...connect.ClientOption) *conformance.Callers {
	t.Helper()
	sink := &conformance.Sink{}
	b, err := emitterblock.New(emitterblock.Options{
		EmitterFor: callerEmitters(t, sink), RequireMessageID: true, Rules: conformance.Rules(),
	})
	if err != nil {
		t.Fatal(err)
	}
	path, h := b.Handler()
	hc, stop := socket.InProcess(path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, r.Header.Get(callerHeader))))
	}))
	t.Cleanup(stop)
	as := func(name string) conformance.Client {
		header := connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
				req.Header().Set(callerHeader, name)
				return next(ctx, req)
			}
		}))
		opts := append(append(call.ClientOptions(), clientOpts...), header)
		return emitterv1alpha1connect.NewEmitterServiceClient(hc, "http://audit-emitter", opts...)
	}
	return &conformance.Callers{
		First: as(conformance.Component), Second: as(conformance.OtherComponent), Unlisted: as("kit-unlisted"), Sink: sink,
	}
}

// TestKitFailsAServerThatServesEveryCallerAsOne: the cases of many callers fail a block that has one emitter for all of them.
func TestKitFailsAServerThatServesEveryCallerAsOne(t *testing.T) {
	b, sink := kitBlock(t, conformance.Rules())
	callerSink := &conformance.Sink{}
	cfg, err := conformance.CallerConfig(callerSink, conformance.Component)
	if err != nil {
		t.Fatal(err)
	}
	e, err := emitter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	one, err := emitterblock.New(emitterblock.Options{Emitter: e, Rules: conformance.Rules()})
	if err != nil {
		t.Fatal(err)
	}
	client, stop := one.InProcess()
	defer stop()
	target := inProcess(t, b, sink)
	target.Callers = &conformance.Callers{First: client, Second: client, Unlisted: client, Sink: callerSink}
	var out bytes.Buffer
	if _, err := conformance.Run(context.Background(), target, &out); err == nil {
		t.Fatal("the kit passed it")
	}
	for _, name := range []string{
		"each_caller_writes_as_its_own_component_and_no_other_is_served", "a_use_without_a_message_id_is_refused",
		"an_action_of_another_component_is_refused", "a_stored_message_of_another_is_refused",
		"two_callers_at_once_never_share_a_component",
	} {
		if !strings.Contains(out.String(), "FAIL "+name) {
			t.Errorf("the kit does not fail %s:\n%s", name, out.String())
		}
	}
}

// The error of EmitterFor reaches nobody, and a function that gives no emitter and no error refuses alike.
func TestACallerWithoutAnEmitterIsRefused(t *testing.T) {
	for name, f := range map[string]func(context.Context) (*emitter.Emitter, error){
		"an error": func(context.Context) (*emitter.Emitter, error) {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("at /a/path"))
		},
		"nothing": func(context.Context) (*emitter.Emitter, error) { return nil, nil },
	} {
		t.Run(name, func(t *testing.T) {
			b, err := emitterblock.New(emitterblock.Options{EmitterFor: f, Rules: emitterblock.AllowAll()})
			if err != nil {
				t.Fatal(err)
			}
			client, stop := b.InProcess()
			defer stop()
			_, err = client.SendMessage(context.Background(), connect.NewRequest(&pb.SendMessageRequest{}))
			if connect.CodeOf(err) != connect.CodePermissionDenied || strings.Contains(err.Error(), "path") {
				t.Fatalf("the answer is %v", err)
			}
		})
	}
}

func TestExactlyOneOfTheEmitterAndEmitterFor(t *testing.T) {
	cfg, err := conformance.Config(&conformance.Sink{})
	if err != nil {
		t.Fatal(err)
	}
	e, err := emitter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f := func(context.Context) (*emitter.Emitter, error) { return e, nil }
	if _, err := emitterblock.New(emitterblock.Options{Emitter: e, EmitterFor: f, Rules: emitterblock.AllowAll()}); err == nil {
		t.Error("New takes both")
	}
	if _, err := emitterblock.New(emitterblock.Options{Rules: emitterblock.AllowAll()}); err == nil {
		t.Error("New takes neither")
	}
}
