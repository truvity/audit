// Package writerd is the audit writer (ADR 0028, 0029, 0030): it takes the messages of its project from the audit
// transport, validates them, drops the ones it has already sealed, seals each record under its tenant's evidence key
// at the seal port, appends the entries to a C2SP tiled log in the audit blob, and has the seal port sign a checkpoint
// for every batch. It acknowledges the transport only once the checkpoint that covers a message is durable.
//
// The package moved from sluis's actors/writer (audit's record 0020). The ADR numbers in its comments (0028, 0029, 0030)
// are sluis's records, kept so that a fix carries between the two copies while sluis has not switched; audit's records of
// the same rules are 0008 (the log), 0011 (the seal) and 0004 (the record). Only the side that faces the host changed:
// ports.go. A comment that says "record NNNN" names one of audit's records.
//
// The usage path is audit's alone (records 0006, 0022, 0028 and 0029; usage.go and logs.go): a message with usage events writes
// them to the usage log before its record goes to the audit log, and one conditional put of the state registers both logs.
//
// The write order of a batch is fixed (0029, "The write-once fence"): entry bundles, hash tiles, the checkpoint at
// checkpoints/<size>, the writer's state (one conditional put: the new size and the ids sealed), the checkpoint
// pointer (a conditional put), and then the acknowledgement. Every object but the pointer and the state is created
// once. A failure after the first object of a batch is written stops the writer, and the next start finishes or
// adopts what the crash left (recover).
package writerd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"

	audit "github.com/truvity/audit/emitter"
)

const (
	// DefaultBatchMax closes a batch (0029, "Sealing"): 256 messages ...
	DefaultBatchMax = 256
	// DefaultBatchWindow ... or 5 seconds after the first, whichever comes first.
	DefaultBatchWindow = 5 * time.Second
	// BatchBound is the longest a batch is budgeted to take, from its first message to its acknowledgement (audit's record
	// 0026): the window and 25 seconds to validate, seal, sign and write. A transport's ack wait must be longer.
	BatchBound = 30 * time.Second

	// logKeyPurpose is the purpose of the seal port that signs the checkpoints of the audit and usage logs (record 0020, "The
	// seal host": sluis's writer signed under audit-log, and sluis's host maps one to the other).
	logKeyPurpose = "log"
	// logKeyAlgorithm is the algorithm of the log key: P-256 with SHA-256, the one exception to P-384 (ADR 0006,
	// "Named exceptions"; D-25), so that a checkpoint is a standard C2SP signed note of type 0x02.
	logKeyAlgorithm = "ES256"
	// evidencePurpose seals the entries (0029, "Encryption and crypto-shredding").
	evidencePurpose = "evidence"
	// SealKind is the kind of the address an entry is sealed at. The id is SealID. The envelope is bound to the scope, the
	// tenant, the kind and the id (SealAddress), so a record copied to another log or tenant does not open (0029). The
	// indexer and the reader open with the same address.
	SealKind = "audit-entry"
	// auditKind and usageKind are the kinds of the two logs a writer writes (record 0008): the security records go to the audit log, and
	// the usage events of the same messages to the usage log.
	auditKind = "audit"
	usageKind = "usage"

	// firstRetry and longestRetry bound the wait before the stream is opened again after a failure: it starts at firstRetry,
	// doubles at each failure in a row and stops at longestRetry. A stream that did a batch, or stayed open for longestRetry,
	// starts it again from firstRetry. A writer that cannot seal (its seal host is down or locked) must not try every
	// second for an hour.
	firstRetry   = time.Second
	longestRetry = 30 * time.Second
)

// SealID is the id of the address a record is sealed at: <project>/<kind>/<log>/<record id>.
func SealID(project, kind, log, uid string) string {
	return project + "/" + kind + "/" + log + "/" + uid
}

// NoTenant is the tenant part of the address of a record that names no tenant.
const NoTenant = "-"

// SealAddress is the address of the seal port an entry or a quarantined message is bound to: the scope, the tenant or NoTenant,
// the kind and the id, the parts of the address of sluis's key@, so that a log that sluis's writer began goes on with the same
// addresses (record 0020, "sluis's switch"). The seal scope is the tenant, and the scope's own ("") for a record that names
// none.
func SealAddress(scope, tenant, kind, id string) []string {
	if tenant == "" {
		tenant = NoTenant
	}
	return []string{scope, tenant, kind, id}
}

// Config configures a writer.
type Config struct {
	// Scope is the scope the writer serves: metadata.log_name of its records. The AuditLog must name it.
	Scope string
	// Project is the project the writer serves. The AuditLog must name it.
	Project string
	// Instance names this writer in the entries it stamps: the replica, or the node on a board.
	Instance string

	// The host's side (ports.go): the documents, the seal port, the blob driver and the transport. The writer serves nothing.
	Documents Documents
	Keys      Keys
	Blob      Blob
	Transport Transport
	// WorkloadEmitters are the emitters allowed to write a record whose actor is a verified workload caller, type 4 (record 0038,
	// "How a record names a verified caller"; record 0039: one gate project for each scope, whose gates share one emitter name),
	// each as the transport names an emitter, <component>@<scope>, with this writer's scope. A listed emitter may also write the
	// refusal of a gate, whose actor is `unknown` with type 0, on class 6003 API Activity with the status Failure (record 0039, "A
	// refusal names no verified caller"). Empty, which is the default, refuses every type 4 record and every such refusal with the
	// reason emitter: no emitter may name a workload as its actor unless the operator says so.
	WorkloadEmitters []string
	// UsagePublisher, when set, is the consumption stream: the writer republishes each accepted usage event on it before it
	// acknowledges the message (record 0033). Nil is off, and the writer is what it was. The AuditLog must declare a usage log.
	UsagePublisher UsagePublisher

	// BatchMax and BatchWindow close a batch; zero means the defaults.
	BatchMax    int
	BatchWindow time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Clock observes the kernel clock for the seal entry; nil asks the kernel.
	Clock func() clockObservation
	// Mono is a clock that does not step, as time since some start; nil means the time since the process began.
	// The writer compares it with Now to see that the wall clock has jumped.
	Mono func() time.Duration
	// Sleep waits d, or until ctx ends, before the stream is opened again; nil waits on the real clock. A test makes
	// it a simulated wait.
	Sleep func(ctx context.Context, d time.Duration)

	// Lease, when set, makes the writer one of the replicas of its project, of which the one that holds the lease writes (record
	// 0020, "One active replica by lease"; lease.go). Nil is a writer without a lease, such as one per node on a board.
	Lease *Lease
}

// Server is the writer.
type Server struct {
	cfg   Config
	now   func() time.Time
	clock func() clockObservation

	docs Documents
	keys Keys
	blob blobIO
	tr   Transport
	// workloadEmitters is Config.WorkloadEmitters as a set; empty refuses every type 4 actor and every gate's refusal.
	workloadEmitters map[string]struct{}
	// pub is the consumption stream, or nil (Config.UsagePublisher).
	pub UsagePublisher
	// published are the ids of the messages whose usage events this process has put on the consumption stream since the last put of the
	// state. That put drops them from the state's list of ids that owe a publication, and then the set is emptied. Only the consuming
	// goroutine uses it.
	published map[string]bool

	// erased are the tenants of which the seal host has said, since the start, that their evidence keys are erased (record 0048). Only the
	// consuming goroutine uses it.
	erased map[string]bool

	// senders are the senders whose first accepted record is logged (noteSender), at most maxSenders. Only the consuming goroutine uses
	// it.
	senders map[string]struct{}

	// Set by Init, read-only afterwards but for the position of each log, which recover and each batch move.
	project string
	chk     checker
	audit   *tlogW // the audit log
	usage   *tlogW // the usage log, or nil when the AuditLog declares none: a message with usage is then refused

	// How many times the validation of a record timed out, by record id, in this process (see slowAttempt). Not durable: a
	// restart starts the count again, which only gives a slow record more attempts.
	slowMu sync.Mutex
	slow   map[string]int

	// Set by recover; after that only the consuming goroutine uses it.
	state *writerState

	mono func() time.Duration
	gate clockGate

	// The lease, nil for a writer without one, and the epoch this writer writes under: the lease's while it holds it, else 0.
	lease *lease
	epoch uint64
}

// fatalError marks a failure after which the writer must stop: a write of a batch was begun, or the fence refused.
type fatalError struct{ err error }

func (e *fatalError) Error() string { return e.err.Error() }
func (e *fatalError) Unwrap() error { return e.err }

// New returns a writer on the host's side that has not started.
func New(cfg Config) (*Server, error) {
	for name, v := range map[string]string{"scope": cfg.Scope, "project": cfg.Project, "instance": cfg.Instance} {
		if v == "" {
			return nil, fmt.Errorf("writerd: %s is required", name)
		}
	}
	if cfg.Documents == nil || cfg.Keys == nil || cfg.Blob == nil || cfg.Transport == nil {
		return nil, errors.New("writerd: the documents, the keys, the blob and the transport are required")
	}
	workload, err := workloadEmitters(cfg.WorkloadEmitters, cfg.Scope)
	if err != nil {
		return nil, err
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	clk := cfg.Clock
	if clk == nil {
		clk = kernelClock
	}
	if cfg.BatchMax <= 0 {
		cfg.BatchMax = DefaultBatchMax
	}
	if cfg.BatchWindow <= 0 {
		cfg.BatchWindow = DefaultBatchWindow
	}
	mono := cfg.Mono
	if mono == nil {
		began := time.Now()
		mono = func() time.Duration { return time.Since(began) }
	}
	s := &Server{cfg: cfg, now: now, clock: clk, mono: mono, docs: cfg.Documents, keys: cfg.Keys, blob: blobIO{c: cfg.Blob}, tr: cfg.Transport,
		pub: cfg.UsagePublisher, published: map[string]bool{}, erased: map[string]bool{}, senders: map[string]struct{}{}, workloadEmitters: workload}
	if cfg.Lease != nil {
		l, err := newLease(cfg.Lease, cfg.Scope, cfg.Project, cfg.Instance, now, mono, s.sleep)
		if err != nil {
			return nil, err
		}
		s.lease = l
		s.blob.stop = l.stop
	}
	return s, nil
}

// Init reads the documents the writer needs (AuditLog, AuditCatalogue) and the public half of the log key. A missing
// document or key is no start.
func (s *Server) Init(ctx context.Context) error {
	if err := s.readDocuments(ctx); err != nil {
		return err
	}

	pk, err := s.keys.PublicKey(ctx, connect.NewRequest(&sealv1alpha1.PublicKeyRequest{Purpose: logKeyPurpose}))
	if err != nil {
		return fmt.Errorf("the public key of the log key: %w", err)
	}
	if pk.Msg.GetAlgorithm() != logKeyAlgorithm {
		return errors.New("the log key is not an ES256 key")
	}
	// One log key signs both logs (REQ-AUDIT-167). Each log's verifier key is named by its origin, so a checkpoint of one log does
	// not verify as one of the other (REQ-AUDIT-126).
	for _, l := range s.logs() {
		if l.key, err = newLogKey(l.origin, pk.Msg.GetSpkiDer()); err != nil {
			return err
		}
		// The verifier key is public; an auditor needs it to verify the log.
		slog.Info("the log key", "log", l.name, "origin", l.origin, "verifier_key", l.key.verifierKey())
	}
	return nil
}

// readDocuments reads and checks the documents, and builds from them what the checks of a message need (verdict.go). It asks
// nothing of the seal port, the blob, the lease or the transport, so that a trial (trial.go) runs it too.
func (s *Server) readDocuments(ctx context.Context) error {
	al, err := s.docs.AuditLog(ctx)
	if err != nil {
		return fmt.Errorf("auditlog: %w", err)
	}
	cat, err := s.docs.AuditCatalogue(ctx)
	if err != nil {
		return fmt.Errorf("auditcatalogue: %w", err)
	}
	if al.Scope != s.cfg.Scope {
		return errors.New("auditlog: the scope is not the scope this writer serves")
	}
	if al.Project != s.cfg.Project {
		return errors.New("auditlog: the project is not the project this writer serves")
	}

	s.project = al.Project
	if !validName(s.project) {
		return errors.New("auditlog: project is not a name")
	}
	switch al.LockMode { // REQ-AUDIT-008: the lock mode is explicit
	case "none", "removable", "compliance":
	default:
		return errors.New("auditlog: lock_mode is not none, removable or compliance")
	}
	s.audit, s.usage = nil, nil
	for _, l := range al.Logs {
		var at **tlogW
		switch l.Kind {
		case auditKind:
			at = &s.audit
		case usageKind:
			at = &s.usage
		default:
			slog.Warn("a log of another kind is declared and is not written by this writer", "kind", bounded(l.Kind), "log", bounded(l.ID))
			continue
		}
		if *at != nil {
			return fmt.Errorf("auditlog: more than one %s log; this writer writes one of each kind", l.Kind)
		}
		if !validName(l.ID) || l.Origin == "" {
			return fmt.Errorf("auditlog: the %s log needs an id and an origin", l.Kind)
		}
		*at = newTlogW(l.Kind, l.ID, l.Origin)
	}
	if s.audit == nil {
		return errors.New("auditlog: no log of kind audit")
	}
	if s.pub != nil && s.usage == nil {
		return errors.New("auditlog: a consumption stream is configured and the AuditLog declares no usage log") // record 0033
	}
	if s.usage != nil && s.usage.origin == s.audit.origin {
		return errors.New("auditlog: the usage log needs an origin of its own") // REQ-AUDIT-126: a checkpoint names its log
	}

	actions, schemas, err := compileCatalogue(cat)
	if err != nil {
		return err
	}
	meters, err := s.docs.Meters(ctx)
	if err != nil {
		return fmt.Errorf("meter: %w", err)
	}
	s.chk = checker{scope: s.cfg.Scope, project: s.project, actions: actions, schemas: schemas, running: new(atomic.Int32),
		actionMeters: cat.ActionMeters, meters: meters, workloadEmitters: s.workloadEmitters}
	return nil
}

// CheckCatalogue checks an AuditCatalogue as a start does: its actions, its release, its policy, a schema for each action, and
// the schemas compiled. A host checks a set of documents with it before it applies the set, so that a catalogue the writer
// would refuse at a start never replaces the one in force.
func CheckCatalogue(cat AuditCatalogue) error {
	_, _, err := compileCatalogue(cat)
	return err
}

// compileCatalogue checks an AuditCatalogue and returns its actions and its compiled schemas. Its release must be a
// semantic version and is not used further (record 0043).
func compileCatalogue(cat AuditCatalogue) (catalogue, *audit.Schemas, error) {
	actions := catalogue{}
	for _, a := range cat.Actions {
		actions[a] = struct{}{}
	}
	if len(actions) == 0 {
		return nil, nil, errors.New("auditcatalogue: no action")
	}
	if !audit.ValidRelease(cat.Release) {
		return nil, nil, errors.New("auditcatalogue: release is not a semantic version")
	}
	if cat.Policy == 0 || cat.Policy > audit.PolicyVersion {
		return nil, nil, errors.New("auditcatalogue: policy is not one this writer reads (it needs a newer writer, or the catalogue names none)")
	}
	files := map[string]string{}
	for name, doc := range cat.Schemas {
		files[name] = doc
	}
	for a := range actions {
		if _, ok := files[a+".schema.json"]; !ok {
			return nil, nil, errors.New("auditcatalogue: an action has no schema")
		}
	}
	schemas, err := audit.ParseSchemas(files)
	if err != nil {
		return nil, nil, errors.New("auditcatalogue: the schemas do not compile")
	}
	return actions, schemas, nil
}

// Check reads what a start reads, without writing anything: the documents, the log key, the lease store's durability and the
// writer's state.
func (s *Server) Check(ctx context.Context) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	if s.lease != nil {
		if err := s.lease.strict(ctx); err != nil {
			return err
		}
	}
	_, err := loadState(ctx, s.blob)
	return err
}

// VerifierKey returns the verifier key of the audit log, which Init made.
func (s *Server) VerifierKey() string { return s.audit.key.verifierKey() }

// UsageVerifierKey returns the verifier key of the usage log, which Init made, or "" when the AuditLog declares none.
func (s *Server) UsageVerifierKey() string {
	if s.usage == nil {
		return ""
	}
	return s.usage.key.verifierKey()
}

// Run starts the writer and consumes the transport until ctx ends or a failure the writer cannot go on after. Under a lease it
// writes only while it holds the lease (runLeased).
func (s *Server) Run(ctx context.Context) error {
	if err := s.Init(ctx); err != nil {
		return err
	}
	if s.lease != nil {
		return s.runLeased(ctx)
	}
	return s.serve(ctx)
}

// serve recovers the log and consumes the transport until ctx ends or a failure the writer cannot go on after.
func (s *Server) serve(ctx context.Context) error {
	if err := s.recover(ctx); err != nil {
		return err
	}
	wait := firstRetry
	for ctx.Err() == nil {
		began := s.mono()
		worked, err := s.consume(ctx)
		var fatal *fatalError
		if errors.As(err, &fatal) {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if worked || s.mono()-began >= longestRetry {
			wait = firstRetry // it did a batch, or stayed up: the next failure is a new one
		}
		slog.Warn("the transport stream ended; reconnecting", "err", err, "after", wait.String())
		s.sleep(ctx, wait)
		wait = min(wait*2, longestRetry)
	}
	return nil
}

func (s *Server) sleep(ctx context.Context, d time.Duration) {
	if s.cfg.Sleep != nil {
		s.cfg.Sleep(ctx, d)
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// consume holds one Receive stream open and processes the batches it delivers. It returns when the stream ends or a
// batch fails; Run opens a new stream, which replays what is not acknowledged. worked says that it sealed a batch.
func (s *Server) consume(ctx context.Context) (worked bool, _ error) {
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := s.tr.Receive(sctx, s.cfg.BatchMax)
	if err != nil {
		return false, fmt.Errorf("receive: %w", err)
	}
	defer func() { _ = stream.Close() }()

	in := make(chan *transportv1alpha1.Delivery, s.cfg.BatchMax)
	ended := make(chan error, 1)
	go func() {
		for stream.Receive() {
			for _, d := range stream.Msg().GetDeliveries() {
				select {
				case in <- d:
				case <-sctx.Done():
					return
				}
			}
		}
		err := stream.Err()
		if err == nil {
			err = errors.New("the stream ended")
		}
		ended <- err
	}()

	for {
		batch, streamErr := s.collect(sctx, in, ended)
		if len(batch) > 0 {
			if err := s.processBatch(ctx, batch); err != nil {
				return worked, err
			}
			worked = true
		}
		if streamErr != nil {
			return worked, streamErr
		}
		if ctx.Err() != nil {
			return worked, ctx.Err()
		}
	}
}

// collect waits for the first message, then gathers until BatchMax or BatchWindow after the first, whichever is
// first. It returns what it has, with the error that ended the stream if that is what stopped it.
func (s *Server) collect(ctx context.Context, in <-chan *transportv1alpha1.Delivery, ended <-chan error) ([]*transportv1alpha1.Delivery, error) {
	var batch []*transportv1alpha1.Delivery
	select {
	case d := <-in:
		batch = append(batch, d)
	case err := <-ended:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	timer := time.NewTimer(s.cfg.BatchWindow)
	defer timer.Stop()
	for len(batch) < s.cfg.BatchMax {
		select {
		case d := <-in:
			batch = append(batch, d)
		case err := <-ended:
			return batch, err
		case <-timer.C:
			return batch, nil
		case <-ctx.Done():
			return batch, ctx.Err()
		}
	}
	return batch, nil
}

// bounded returns s when it is short valid text, so that a report never holds an unbounded value.
func bounded(s string) string {
	if len(s) > 64 || !utf8.ValidString(s) {
		return ""
	}
	return s
}

// slowAttempts is how many times the validation of the record has timed out.
func (s *Server) slowAttempts(uid string) int {
	s.slowMu.Lock()
	defer s.slowMu.Unlock()
	return s.slow[uid]
}

// slowAttempt counts one more timed-out validation of the record and returns the count. The table is bounded: past a
// thousand records it starts again, which only gives them more attempts.
func (s *Server) slowAttempt(uid string) int {
	s.slowMu.Lock()
	defer s.slowMu.Unlock()
	if s.slow == nil || len(s.slow) >= 1000 {
		s.slow = map[string]int{}
	}
	s.slow[uid]++
	return s.slow[uid]
}
