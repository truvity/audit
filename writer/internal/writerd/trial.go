package writerd

// A trial judges messages by the checks of a running writer and keeps nothing: it is what audit-writer try runs on. It is built
// from the documents alone. It holds no bucket, no seal port, no lease store and no transport, and it has no way to be given one.

import (
	"context"
	"errors"
	"time"
)

// TrialConfig is what a trial needs: the fields of Config that the checks read.
type TrialConfig struct {
	// Scope, Project and WorkloadEmitters are as in Config.
	Scope, Project   string
	WorkloadEmitters []string
	// Documents are the host's documents (ports.go).
	Documents Documents
	// ErasedTenants are the tenants whose evidence keys are erased, from the installation's AuditErasure document (record 0048); nil
	// when the host has no such document. The running writer learns them from the seal host, which reads that document.
	ErasedTenants map[string]bool
	// Now is the clock of the time rules; nil means time.Now. The clock is believed: a trial does not ask whether it is
	// synchronised, so that a message too old is refused on every machine.
	Now func() time.Time
}

// Trial judges deliveries. It is not safe for use by more than one goroutine.
type Trial struct {
	s   *Server
	now func() time.Time
}

// Verdict is what a running writer would do with a delivery: take it (the zero value), or refuse it with the reason and the
// path that its quarantine report would name. It holds no value of the record.
type Verdict struct{ Reason, Path string }

// Refused says whether the writer would refuse the delivery.
func (v Verdict) Refused() bool { return v.Reason != "" }

// ErrNotJudged says that validations that timed out are still running, so this delivery was not judged.
var ErrNotJudged = errors.New("validations that did not finish in time are still running: the delivery was not checked")

// NewTrial reads the documents as a start of the writer does and refuses what a start refuses of them.
func NewTrial(ctx context.Context, cfg TrialConfig) (*Trial, error) {
	if cfg.Scope == "" || cfg.Project == "" || cfg.Documents == nil {
		return nil, errors.New("writerd: the scope, the project and the documents are required")
	}
	workload, err := workloadEmitters(cfg.WorkloadEmitters, cfg.Scope)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: Config{Scope: cfg.Scope, Project: cfg.Project, Documents: cfg.Documents}, docs: cfg.Documents, workloadEmitters: workload, erased: cfg.ErasedTenants}
	if err := s.readDocuments(ctx); err != nil {
		return nil, err
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Trial{s: s, now: now}, nil
}

// Judge judges one delivery: the id of the message, the emitter the transport named and the payload. It answers as the writer
// does, a validation that does not finish in time included: the writer refuses such a record at its maxSlowAttempts attempt.
func (t *Trial) Judge(id, emitter string, payload []byte) (Verdict, error) {
	for attempt := 1; ; attempt++ {
		_, _, _, rej := t.s.chk.message(id, emitter, payload, t.s.usage != nil, t.s.erased, t.now().UnixMilli(), true)
		switch {
		case rej == nil:
			return Verdict{}, nil
		case rej.Reason != reasonRetry:
			return Verdict{rej.Reason, rej.Path}, nil
		case rej.Path == pathStuck:
			return Verdict{}, ErrNotJudged
		case attempt >= maxSlowAttempts:
			return Verdict{reasonSchema, "record"}, nil
		}
	}
}
