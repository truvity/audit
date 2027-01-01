// Package conformance is the kit of the emitter block (record 0040, docs/reference/emitter-block.md, "The kit"): the cases that the
// block, and any other implementation of EmitterService, must pass, run through a client of the contract.
//
// The kit holds the service to the library. It declares its own action table (Table), its own emitter configuration (Config: a fixed
// clock, a deterministic key host, no correlation id) and its own rules (Rules), and the block under test is started with them. The
// emitter behind the block hands its messages to the kit's Sink, which records them, and the kit builds the same events as Go values and
// asks a reference emitter of the same configuration for the message each should make: a call through the service must send those
// bytes, with the same blocking flag, and must refuse with the code, the reason and the field path that the library gives.
//
// A server that serves many callers (record 0052) is started a second time for Target.Callers, and held to the cases of that.
//
// The repository's own tests run the kit through the block's Connect handler in-process.
package conformance

import (
	"context"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"connectrpc.com/connect"

	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"

	"github.com/truvity/audit/emitter"
	"github.com/truvity/audit/emitter/emitterblock"
	"github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1/emitterv1alpha1connect"
)

// Client is a client of the block under test.
type Client = emitterv1alpha1connect.EmitterServiceClient

// The names of the kit's configuration: what the block under test is started with.
const (
	Product   = "kit"
	Release   = "1.0.0"
	Scope     = "kit-scope"
	Component = "kit"
	// PseudonymLabel is the domain label of the kit's key host.
	PseudonymLabel = "kit-pseudonym-v1"
)

// The actions of the kit's table.
const (
	ActionCall    = "kit.call"    // API Activity, success and failure
	ActionAuth    = "kit.auth"    // Authentication, success and failure: the action that may name a subject
	ActionEntity  = "kit.entity"  // Entity Management, success
	ActionMetered = "kit.metered" // API Activity with the meters MeterRequests and MeterDepth
	ActionDenied  = "kit.denied"  // an action whose every call the kit's rules refuse
)

// The meters of ActionMetered.
const (
	MeterRequests = "kit.requests" // a count, recording success
	MeterDepth    = "kit.depth"    // a gauge combined by last, recording success and failure
)

// Time is the instant of the kit's clock. Every record the block under test builds is built at this time.
var Time = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// Table is the kit's action table. Its schemas accept any object: the kit probes the mapping and the calls, and what a closed schema
// refuses is the emitter's own tests'.
func Table() (*emitter.Table, error) {
	both := []emitter.Status{emitter.StatusSuccess, emitter.StatusFailure}
	rows := []emitter.Row{
		{Name: ActionCall, Component: "kit", Class: 6003, Activities: []emitter.Activity{{ID: 99, Name: "Call"}}, Outcomes: both},
		{Name: ActionAuth, Component: "kit", Class: 3002, Activities: []emitter.Activity{{ID: 1}}, Outcomes: both},
		{Name: ActionEntity, Component: "kit", Class: 3004, Activities: []emitter.Activity{{ID: 3}}, Outcomes: []emitter.Status{emitter.StatusSuccess}},
		{Name: ActionMetered, Component: "kit", Class: 6003, Activities: []emitter.Activity{{ID: 99, Name: "Meter"}}, Outcomes: both, Meters: []emitter.Meter{
			{Name: MeterRequests, Unit: "requests", Kind: emitter.MeterCount},
			{Name: MeterDepth, Unit: "items", Kind: emitter.MeterGauge, Combine: "last", Outcomes: both},
		}},
		{Name: ActionDenied, Component: "kit", Class: 6003, Activities: []emitter.Activity{{ID: 99, Name: "Denied"}}, Outcomes: both},
		{Name: ActionOther, Component: OtherComponent, Class: 6003, Activities: []emitter.Activity{{ID: 99, Name: "Call"}}, Outcomes: both},
	}
	schemas := map[string]string{emitter.DefsName: `{}`}
	for _, r := range rows {
		schemas[r.Name+".schema.json"] = `{"type":"object"}`
	}
	return emitter.NewTable(rows, schemas)
}

// Mac is the kit's key host: a deterministic keyed hash of the request, so that the same subject makes the same pseudonym in the block
// under test and in the reference emitter.
func Mac() emitter.Mac { return kitMac{} }

type kitMac struct{}

func (kitMac) Mac(_ context.Context, r emitter.MacRequest) ([]byte, error) {
	h := sha512.New384()
	for _, p := range []string{r.Purpose, r.Tenant, r.Label, r.Epoch} {
		_, _ = h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(p)))) //nolint:gosec // a short word
		_, _ = h.Write([]byte(p))
	}
	_, _ = h.Write(r.Input)
	return h.Sum(nil), nil
}

// Config is the configuration of the emitter behind the block under test: the kit's names, table and key host, a clock fixed at Time and
// no correlation id, with the transport the host gives (the kit's Sink for the block under test).
func Config(tr transportv1alpha1connect.TransportServiceClient) (emitter.Config, error) {
	t, err := Table()
	if err != nil {
		return emitter.Config{}, err
	}
	return emitter.Config{
		Product: Product, Release: Release, Scope: Scope, Component: Component, Table: t, Transport: tr,
		Pseudonyms:  &emitter.Pseudonyms{Mac: Mac(), Label: PseudonymLabel},
		Correlation: func(context.Context) string { return "" },
		Now:         func() time.Time { return Time },
	}, nil
}

// Rules are the kit's rules: every call is allowed, except one whose event is of ActionDenied.
func Rules() emitterblock.Rules {
	return emitterblock.RulesFunc(func(_ context.Context, r emitterblock.Request) error {
		if r.Action == ActionDenied {
			return errors.New("conformance: the kit's rules refuse this call")
		}
		return nil
	})
}

// A Sent is one message that reached the transport behind the block.
type Sent struct {
	ID       string
	Payload  []byte
	Blocking bool
}

// A Sink is the transport the block's emitter is configured with: it records what is emitted, and it can fail on demand. It implements
// only Emit of atoom's transport port.
type Sink struct {
	transportv1alpha1connect.TransportServiceClient

	mu   sync.Mutex
	sent []Sent
	err  error
}

// ErrDown is what a Sink that is down answers: the text of a dial error, which no caller of the block may ever read.
var ErrDown = connect.NewError(connect.CodeUnavailable, errors.New("dial unix /run/kit/transport.sock: connect: no such file or directory"))

// Emit implements the port: it records the message, or fails while the Sink is down.
func (s *Sink) Emit(_ context.Context, req *connect.Request[transportv1alpha1.EmitRequest]) (*connect.Response[transportv1alpha1.EmitResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	m := req.Msg.GetMessage()
	s.sent = append(s.sent, Sent{ID: m.GetId(), Payload: append([]byte(nil), m.GetPayload()...), Blocking: req.Msg.GetBlocking()})
	return connect.NewResponse(&transportv1alpha1.EmitResponse{}), nil
}

// SetDown makes the Sink fail every Emit with ErrDown (true), or accept again (false).
func (s *Sink) SetDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = nil
	if down {
		s.err = ErrDown
	}
}

// Take returns the messages recorded since the last Take, and forgets them.
func (s *Sink) Take() []Sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.sent
	s.sent = nil
	return out
}

// Target is the block under test: the client of the contract, and the Sink that its emitter was configured with (Config).
type Target struct {
	Client Client
	Sink   *Sink
	// HTTP and URL reach the same block as Client does: the HTTP client, and the base URL that a procedure's path follows. With
	// them the kit writes request bodies itself, for what a generated client cannot send (an unknown JSON name). They are given
	// together or not at all; without them the kit writes a line "note" for what it did not check.
	HTTP connect.HTTPClient
	URL  string
	// Callers is a server of many callers; nil for a host that serves one, and the cases of many callers then say so.
	Callers *Callers
}

// A Case is one case of the kit.
type Case struct {
	Name string
	Run  func(ctx context.Context, k *Kit) error
}

// Result counts what a run did.
type Result struct{ Cases, OK, Failed int }

// Kit is what a case sees: the client, the sink, and the reference emitter that is the library's answer.
type Kit struct {
	Client Client
	Sink   *Sink
	ref    *emitter.Emitter
	http   connect.HTTPClient
	url    string
	notes  []string

	callers *Callers
}

// note records what a case did not check: Run writes it under the case's line.
func (k *Kit) note(what string) { k.notes = append(k.notes, what) }

// Run runs every case against the target and writes one line for each to out. It returns an error if a case failed.
func Run(ctx context.Context, t Target, out io.Writer) (Result, error) {
	if t.Client == nil || t.Sink == nil {
		return Result{}, errors.New("conformance: the target needs a client and the sink of its emitter")
	}
	if (t.HTTP == nil) != (t.URL == "") {
		return Result{}, errors.New("conformance: the target gives an HTTP client and a URL together, or neither")
	}
	refSink := &Sink{}
	cfg, err := Config(refSink)
	if err != nil {
		return Result{}, err
	}
	ref, err := emitter.New(cfg)
	if err != nil {
		return Result{}, err
	}
	k := &Kit{Client: t.Client, Sink: t.Sink, ref: ref, http: t.HTTP, url: t.URL, callers: t.Callers}
	var res Result
	var failed []error
	for _, c := range Cases() {
		res.Cases++
		t.Sink.Take()
		k.notes = nil
		if err := c.Run(ctx, k); err != nil {
			res.Failed++
			failed = append(failed, fmt.Errorf("%s: %w", c.Name, err))
			_, _ = fmt.Fprintf(out, "FAIL %s: %v\n", c.Name, err)
		} else {
			res.OK++
			_, _ = fmt.Fprintf(out, "ok   %s\n", c.Name)
		}
		for _, n := range k.notes {
			_, _ = fmt.Fprintf(out, "note %s: %s\n", c.Name, n)
		}
	}
	return res, errors.Join(failed...)
}
