package emitterblock_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"atoom.id/common/call"
	"atoom.id/common/codec"
	"atoom.id/common/refusal"
	"atoom.id/socket"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/conformance"
	"github.com/truvity/audit/emitter/emitterblock"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
	"github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1/emitterv1alpha1connect"
)

// kitBlock is a block over an emitter of the kit's configuration, with the sink the kit reads.
func kitBlock(t *testing.T, rules emitterblock.Rules) (*emitterblock.Block, *conformance.Sink) {
	t.Helper()
	sink := &conformance.Sink{}
	cfg, err := conformance.Config(sink)
	if err != nil {
		t.Fatal(err)
	}
	e, err := emitter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := emitterblock.New(emitterblock.Options{Emitter: e, Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	return b, sink
}

// runKit runs the kit against a target, which must pass every case, and returns what the kit wrote.
func runKit(t *testing.T, target conformance.Target) string {
	t.Helper()
	var out bytes.Buffer
	res, err := conformance.Run(context.Background(), target, &out)
	t.Log("\n" + out.String())
	if err != nil {
		t.Fatal(err)
	}
	if res.Cases == 0 || res.OK != res.Cases {
		t.Fatalf("the kit ran %d cases, %d ok", res.Cases, res.OK)
	}
	return out.String()
}

// inProcess is the kit's target over atoom's in-memory transport, with the HTTP client that reaches the block.
func inProcess(t *testing.T, b *emitterblock.Block, sink *conformance.Sink, opts ...connect.ClientOption) conformance.Target {
	t.Helper()
	hc, stop := socket.InProcess(b.Handler())
	t.Cleanup(stop)
	client := emitterv1alpha1connect.NewEmitterServiceClient(hc, "http://audit-emitter", append(call.ClientOptions(), opts...)...)
	return conformance.Target{Client: client, Sink: sink, HTTP: hc, URL: "http://audit-emitter", Callers: kitCallers(t)}
}

// TestKitInProcess runs the kit through the block's Connect handler over atoom's in-memory transport.
//
// verifies: REQ-AUDIT-354
func TestKitInProcess(t *testing.T) {
	b, sink := kitBlock(t, conformance.Rules())
	if out := runKit(t, inProcess(t, b, sink)); strings.Contains(out, "not checked") {
		t.Fatalf("the kit left something unchecked:\n%s", out)
	}
}

// A block over an emitter with no pseudonym key host serves a caller that brings its own pseudonym (record 0054).
//
// verifies: REQ-AUDIT-404
func TestABlockWithoutAKeyHostTakesAReadyPseudonym(t *testing.T) {
	sink := &conformance.Sink{}
	cfg, err := conformance.Config(sink)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Pseudonyms = nil
	e, err := emitter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := emitterblock.New(emitterblock.Options{Emitter: e, Rules: emitterblock.AllowAll()})
	if err != nil {
		t.Fatal(err)
	}
	target := inProcess(t, b, sink)
	const ready = "p1.202612.AAECAwQFBgcICQoLDA0ODw"
	ev := &pb.Event{
		Action: &pb.Action{Name: conformance.ActionAuth, ClassUid: 3002, ActivityId: 1}, Status: pb.Status_STATUS_SUCCESS,
		Subject: &pb.Subject{Kind: "person", Pseudonym: ready},
	}
	if _, err := target.Client.EmitRequired(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{Event: ev})); err != nil {
		t.Fatal(err)
	}
	if sent := sink.Take(); len(sent) != 1 || !bytes.Contains(sent[0].Payload, []byte(ready)) {
		t.Fatalf("sent %d messages", len(sent))
	}
	ev.Subject = &pb.Subject{Kind: "person", Value: "user-1"}
	_, err = target.Client.EmitRequired(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{Event: ev}))
	if r, _ := refusal.Reason(err); connect.CodeOf(err) != connect.CodeFailedPrecondition || r != "keys" {
		t.Fatalf("a value without a key host: %v", err)
	}
}

// A service that reads JSON with atoom's codec drops the names it does not know before any check of the message: the kit fails it in
// JSON and passes nothing of it by, although the binary form is refused as it should be.
//
// verifies: REQ-AUDIT-354
func TestKitFailsAServiceThatDropsJSONNames(t *testing.T) {
	b, sink := kitBlock(t, conformance.Rules())
	opts := codec.HandlerOptions(codec.IgnoreUnknown(), connect.WithInterceptors(emitterblock.RefuseUnknown()...))
	hc, stop := socket.InProcess(emitterv1alpha1connect.NewEmitterServiceHandler(b, opts...))
	defer stop()
	client := emitterv1alpha1connect.NewEmitterServiceClient(hc, "http://audit-emitter", call.ClientOptions()...)
	var out bytes.Buffer
	res, err := conformance.Run(context.Background(),
		conformance.Target{Client: client, Sink: sink, HTTP: hc, URL: "http://audit-emitter"}, &out)
	if err == nil || res.Failed != 1 {
		t.Fatalf("the kit failed %d cases, want the one:\n%s", res.Failed, out.String())
	}
	for _, want := range []string{"SendMessage, the request, as json:", "BuildMessage, the event, as json; charset=utf-8:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the kit does not name %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "as proto") {
		t.Errorf("the binary form failed too: %v", err)
	}
}

// TestKitThroughAClientAlone runs the kit for a host that gives the client only: it passes, and says what it did not check.
//
// verifies: REQ-AUDIT-354
func TestKitThroughAClientAlone(t *testing.T) {
	for name, opts := range map[string][]connect.ClientOption{"binary": nil, "JSON": {connect.WithProtoJSON()}} {
		t.Run(name, func(t *testing.T) {
			b, sink := kitBlock(t, conformance.Rules())
			client, stop := b.InProcess(opts...)
			defer stop()
			out := runKit(t, conformance.Target{Client: client, Sink: sink, Callers: kitCallers(t, opts...)})
			if !strings.Contains(out, "note a_field_the_block_does_not_know_is_refused: not checked") {
				t.Fatalf("the kit does not say what it did not check:\n%s", out)
			}
		})
	}
}

// TestKitRunsAgain: a second run against the same block passes: the cases hold no state between runs but the emitter's own total of lost
// facts, which only grows.
func TestKitRunsAgain(t *testing.T) {
	b, sink := kitBlock(t, conformance.Rules())
	target := inProcess(t, b, sink)
	runKit(t, target)
	runKit(t, target)
}

// TestKitOverUnixSocket runs the kit through a UNIX socket, the way a process that is not in Go reaches the block: HTTP/2 without TLS
// on a socket file, and atoom's client for it.
func TestKitOverUnixSocket(t *testing.T) {
	b, sink := kitBlock(t, conformance.Rules())
	path := filepath.Join(t.TempDir(), "emit.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Skipf("no UNIX socket here: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle(b.Handler())
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{Handler: call.Inherit(mux), Protocols: &protocols, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	defer func() { _ = srv.Close() }()
	hc := socket.Client(path)
	client := emitterv1alpha1connect.NewEmitterServiceClient(hc, "http://audit-emitter", call.ClientOptions()...)
	runKit(t, conformance.Target{Client: client, Sink: sink, HTTP: hc, URL: "http://audit-emitter"})
}

func TestNewRefusesIncompleteOptions(t *testing.T) {
	if _, err := emitterblock.New(emitterblock.Options{}); err == nil {
		t.Fatal("options with nothing in them were accepted")
	}
	b, _ := kitBlock(t, emitterblock.AllowAll())
	_ = b
	cfg, err := conformance.Config(&conformance.Sink{})
	if err != nil {
		t.Fatal(err)
	}
	e, err := emitter.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := emitterblock.New(emitterblock.Options{Emitter: e}); err == nil {
		t.Fatal("options with no rules were accepted: there is no default")
	}
	if _, err := emitterblock.New(emitterblock.Options{Rules: emitterblock.AllowAll()}); err == nil {
		t.Fatal("options with no emitter were accepted")
	}
}

func TestDenyAllRefusesEveryCall(t *testing.T) {
	b, sink := kitBlock(t, emitterblock.DenyAll())
	client, stop := b.InProcess()
	defer stop()
	_, err := client.EmitRequired(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{Event: &pb.Event{}}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v (%v), want permission_denied", connect.CodeOf(err), err)
	}
	if r, _ := refusal.Reason(err); r != emitterblock.ReasonRule {
		t.Fatalf("reason = %q, want %q", r, emitterblock.ReasonRule)
	}
	if n := len(sink.Take()); n != 0 {
		t.Fatalf("%d messages were sent", n)
	}
}

// TestRulesSeeTheCall: the rules get the operation, the action and the tenant of the request as it was sent, before the emitter checks
// anything; a refusal of the rules that is a Connect error reaches the caller as it is.
func TestRulesSeeTheCall(t *testing.T) {
	var seen []emitterblock.Request
	rules := emitterblock.RulesFunc(func(_ context.Context, r emitterblock.Request) error {
		seen = append(seen, r)
		return connect.NewError(connect.CodeResourceExhausted, nil)
	})
	b, _ := kitBlock(t, rules)
	client, stop := b.InProcess()
	defer stop()
	ctx := context.Background()
	ev := &pb.Event{Action: &pb.Action{Name: "no.such.action"}, Tenant: "acme"}
	_, err := client.Emit(ctx, connect.NewRequest(&pb.EmitRequest{Event: ev}))
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("a Connect error of the rules did not reach the caller as it is: %v", err)
	}
	_, _ = client.BuildMessage(ctx, connect.NewRequest(&pb.BuildMessageRequest{Event: ev}))
	_, _ = client.SendMessage(ctx, connect.NewRequest(&pb.SendMessageRequest{Id: "x", Payload: []byte("{}")}))
	want := []emitterblock.Request{
		{Op: emitterblock.OpEmit, Action: "no.such.action", Tenant: "acme"},
		{Op: emitterblock.OpBuildMessage, Action: "no.such.action", Tenant: "acme"},
		{Op: emitterblock.OpSendMessage},
	}
	if len(seen) != len(want) {
		t.Fatalf("the rules were asked %d times, want %d", len(seen), len(want))
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("request %d = %+v, want %+v", i, seen[i], want[i])
		}
	}
}

// TestAHostLoadedTableServesTheBlock is the sidecar's path: the table from a file, an emitter over it, the block, a call.
func TestAHostLoadedTableServesTheBlock(t *testing.T) {
	table, err := emitterblock.LoadTable(filepath.Join("testdata", "table.json"))
	if err != nil {
		t.Fatal(err)
	}
	sink := &conformance.Sink{}
	e, err := emitter.New(emitter.Config{
		Product: "kit", Release: "1.0.0", Scope: "s", Component: "kit", Table: table, Transport: sink,
		Now: func() time.Time { return conformance.Time },
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := emitterblock.New(emitterblock.Options{Emitter: e, Rules: emitterblock.AllowAll()})
	if err != nil {
		t.Fatal(err)
	}
	client, stop := b.InProcess()
	defer stop()
	org := "org-1"
	ev := &pb.Event{
		Action: &pb.Action{Name: "kit.metered", ClassUid: 6003, ActivityId: 99, ActivityName: "Meter"}, Status: pb.Status_STATUS_SUCCESS,
		Tenant: "acme", Caller: "peer-a", Operation: "meter",
		Usage: &pb.Usage{CustomerId: "cust-1", ProductId: "kit", OrganizationId: &org, Uses: []*pb.Use{{Meter: "kit.requests", Amount: 1}}},
	}
	if _, err := client.EmitRequired(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{Event: ev})); err != nil {
		t.Fatal(err)
	}
	got := sink.Take()
	if len(got) != 1 || !got[0].Blocking {
		t.Fatalf("sent = %+v, want one blocking message", got)
	}
	if _, events, err := emitter.SplitPayload(got[0].Payload); err != nil || len(events) != 1 {
		t.Fatalf("the payload holds %d usage events (%v), want 1", len(events), err)
	}
	// The retired meter of the file is in the table and no release emits it.
	ev.Usage.Uses[0].Meter = "kit.old"
	_, err = client.EmitRequired(context.Background(), connect.NewRequest(&pb.EmitRequiredRequest{Event: ev}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a retired meter: %v, want invalid_argument", err)
	}
}

// TestAMalformedRequestIsNotEchoed: a JSON request the handler cannot read is refused without its values, with the block's own options
// and with a host's options after them.
func TestAMalformedRequestIsNotEchoed(t *testing.T) {
	b, sink := kitBlock(t, emitterblock.AllowAll())
	for name, opts := range map[string][]connect.HandlerOption{
		"the block's options": nil,
		"a host's options":    {connect.WithReadMaxBytes(1 << 20)},
	} {
		t.Run(name, func(t *testing.T) {
			hc, stop := socket.InProcess(b.Handler(opts...))
			defer stop()
			if err := codec.CheckNoEcho(context.Background(), hc, "http://audit-emitter", emitterv1alpha1connect.EmitterServiceSendMessageProcedure); err != nil {
				t.Fatal(err)
			}
		})
	}
	if n := len(sink.Take()); n != 0 {
		t.Fatalf("%d messages were sent", n)
	}
}

// TestARequestPastTheLimitIsNotRead: the handler reads at most MaxRequestBytes, and the refusal is Connect's own.
func TestARequestPastTheLimitIsNotRead(t *testing.T) {
	b, sink := kitBlock(t, emitterblock.AllowAll())
	client, stop := b.InProcess()
	defer stop()
	ev := &pb.Event{StatusCode: strings.Repeat("x", emitterblock.MaxRequestBytes+1)}
	_, err := client.Emit(context.Background(), connect.NewRequest(&pb.EmitRequest{Event: ev}))
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("code = %v (%v), want resource_exhausted", connect.CodeOf(err), err)
	}
	if n := len(sink.Take()); n != 0 {
		t.Fatalf("%d messages were sent", n)
	}
}
