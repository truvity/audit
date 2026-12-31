package config

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	sourcev1alpha1 "atoom.id/source/gen/atoom/source/v1alpha1"
	"atoom.id/source/gen/atoom/source/v1alpha1/sourcev1alpha1connect"

	configv1alpha1 "github.com/truvity/audit/config/gen/audit/config/v1alpha1"
)

// The defaults of Options.
const (
	// DefaultMinInterval is the least time between two passes of Run.
	DefaultMinInterval = time.Second
	// DefaultPollEvery is how often Run reads a POLL source that gives no poll_after, and how often it reads a NOTIFY source while a
	// watch cannot be opened.
	DefaultPollEvery = 30 * time.Second
	// readTimeout bounds one pass over the source.
	readTimeout = 10 * time.Second
)

// Options are what a host gives the loader.
type Options struct {
	// Source is the client of the source port that serves the documents (OpenSource). Required.
	Source sourcev1alpha1connect.SourceServiceClient
	// Kinds are the documents the host needs; each must be served and valid. Empty means AuditLog and AuditCatalogue, the documents of
	// the writer (record 0020).
	Kinds []Kind
	// Optional are the kinds of Kinds that the source may not serve. An optional document that is not there, and has never been in
	// force, is absent from the set (Set.Document says so). Once one is in force, a pass that does not find it is Unavailable and keeps
	// the set in force, as for any other kind: a document is replaced, never withdrawn by its absence.
	Optional []Kind
	// Project and Scope are the host's own: an AuditLog that names another project or scope, and an AuditErasure that names another
	// scope, are refused. Both are required when Kinds holds AuditLog, and Scope when it holds AuditErasure.
	Project string
	Scope   string
	// Check, when set, is the host's own check of a set before it is applied, such as compiling the catalogue's schemas. An error
	// refuses the set, and the set in force stays.
	Check func(*Set) error
	// MinInterval is the least time between two passes of Run; DefaultMinInterval when zero.
	MinInterval time.Duration
	// PollEvery: see DefaultPollEvery; used when zero.
	PollEvery time.Duration
	// OnReload, when set, is told the outcome of the start and of every pass that is not Unchanged: the host's record of a reload or
	// a refused document, and its signal to take the new set.
	OnReload func(Outcome)
}

// Result is what one pass of the loader did.
type Result int

// The results of a pass.
const (
	// Applied: a new set is in force.
	Applied Result = iota
	// Unchanged: every document is the one in force.
	Unchanged
	// Rejected: a document or the set was refused; the set in force stays.
	Rejected
	// Unavailable: the source could not be read; the set in force stays.
	Unavailable
)

func (r Result) String() string {
	switch r {
	case Applied:
		return "applied"
	case Unchanged:
		return "unchanged"
	case Rejected:
		return "rejected"
	case Unavailable:
		return "unavailable"
	}
	return "unknown"
}

// Outcome is the result of one pass: the kinds whose document it changed (Applied), and the error of a Rejected or Unavailable pass. The
// error is an *Invalid, ErrOlder or ErrConflict (wrapped with the kind), the host's Check error, or the source's error. None of them
// quotes a document.
type Outcome struct {
	Result  Result
	Changed []Kind
	Err     error
}

// The reasons a document is refused for its seq (REQ-AUDIT-210).
var (
	// ErrOlder: the document's seq is lower than the one in force.
	ErrOlder = errors.New("the seq is lower than the one in force")
	// ErrConflict: the document has the seq in force and another payload.
	ErrConflict = errors.New("the seq is the one in force, with another payload")
)

// Document is what the loader knows of the document of a kind in force.
type Document struct {
	Kind   Kind
	Seq    uint64
	Digest [48]byte // the SHA-384 of the payload in compact form
}

// DigestHex is the digest in lower-case hex.
func (d Document) DigestHex() string { return hex.EncodeToString(d.Digest[:]) }

// Set is the documents in force, one of each kind the host asked for. A Set never changes: a reload makes a new one. Its messages are
// shared and must not be modified.
type Set struct {
	docs      map[Kind]Document
	auditLog  *configv1alpha1.AuditLog
	catalogue *configv1alpha1.AuditCatalogue
	witnesses map[string]*configv1alpha1.AuditWitnesses
	meters    map[string]*configv1alpha1.Meter
	erasure   *configv1alpha1.AuditErasure
}

// AuditLog is the project's AuditLog, or nil when the host did not ask for it.
func (s *Set) AuditLog() *configv1alpha1.AuditLog { return s.auditLog }

// AuditCatalogue is the project's AuditCatalogue, or nil when the host did not ask for it.
func (s *Set) AuditCatalogue() *configv1alpha1.AuditCatalogue { return s.catalogue }

// AuditWitnesses are the witnesses of each log by `<kind>/<log id>`, or nil when the host did not ask for them.
func (s *Set) AuditWitnesses() map[string]*configv1alpha1.AuditWitnesses { return s.witnesses }

// Meters are the meters by name, retired ones included, or nil when the host did not ask for them.
func (s *Set) Meters() map[string]*configv1alpha1.Meter { return s.meters }

// AuditErasure is the installation's list of erased tenants, or nil when the host did not ask for it.
func (s *Set) AuditErasure() *configv1alpha1.AuditErasure { return s.erasure }

// Document is the seq and digest of the document of kind k in force.
func (s *Set) Document(k Kind) (Document, bool) {
	d, ok := s.docs[k]
	return d, ok
}

func (s *Set) clone() *Set {
	if s == nil {
		return &Set{docs: map[Kind]Document{}}
	}
	n := *s
	n.docs = maps.Clone(s.docs)
	return &n
}

// put sets the decoded value of kind k.
func (s *Set) put(k Kind, v any) {
	switch k {
	case KindAuditLog:
		s.auditLog = v.(*configv1alpha1.AuditLog)
	case KindAuditCatalogue:
		s.catalogue = v.(*configv1alpha1.AuditCatalogue)
	case KindAuditWitnesses:
		s.witnesses = v.(map[string]*configv1alpha1.AuditWitnesses)
	case KindMeter:
		s.meters = v.(map[string]*configv1alpha1.Meter)
	case KindAuditErasure:
		s.erasure = v.(*configv1alpha1.AuditErasure)
	}
}

func decode(k Kind, payload []byte) (any, error) {
	switch k {
	case KindAuditLog:
		return decodeAuditLog(payload)
	case KindAuditCatalogue:
		return decodeAuditCatalogue(payload)
	case KindAuditWitnesses:
		return decodeAuditWitnesses(payload)
	case KindMeter:
		return decodeMeters(payload)
	case KindAuditErasure:
		return decodeAuditErasure(payload)
	}
	return nil, fmt.Errorf("config: unknown kind %q", k)
}

// Decode checks a payload by the rules of its kind, as a pass of the loader does before it applies a document, and returns a Set that
// holds that document alone. It makes none of the checks across documents or against the host's project and scope. A program that
// checks a payload before it is published calls it (audit-config). The error is an *Invalid, or an unknown kind.
func Decode(k Kind, payload []byte) (*Set, error) {
	if k.Name() == "" {
		return nil, fmt.Errorf("config: unknown kind %q", k)
	}
	v, err := decode(k, payload)
	if err != nil {
		return nil, err
	}
	s := (*Set)(nil).clone()
	s.put(k, v)
	return s, nil
}

// Loader keeps the set of documents in force.
type Loader struct {
	opts     Options
	current  atomic.Pointer[Set]
	mu       sync.Mutex      // one pass at a time
	versions map[Kind]string // the version label of the source for each document in force
	last     time.Time       // the time of the last pass of Run
	// pollAfter is the shortest poll_after of the last answers of a POLL source.
	pollAfter time.Duration
}

// New reads and checks every document once: the cold start. It returns an error, and no loader, when there is no valid set (a valid
// set is one whose documents are all there and fit their form and their kind's rules): a host does not start without one.
func New(ctx context.Context, opts Options) (*Loader, error) {
	if opts.Source == nil {
		return nil, errors.New("config: Options.Source is required")
	}
	if len(opts.Kinds) == 0 {
		opts.Kinds = []Kind{KindAuditLog, KindAuditCatalogue}
	}
	for i, k := range opts.Kinds {
		if k.Name() == "" {
			return nil, fmt.Errorf("config: unknown kind %q", k)
		}
		if slices.Contains(opts.Kinds[:i], k) {
			return nil, fmt.Errorf("config: the kind %s is asked for twice", k)
		}
	}
	for _, k := range opts.Optional {
		if !slices.Contains(opts.Kinds, k) {
			return nil, fmt.Errorf("config: the optional kind %s is not one of the kinds asked for", k)
		}
	}
	if slices.Contains(opts.Kinds, KindAuditLog) && (opts.Project == "" || opts.Scope == "") {
		return nil, errors.New("config: Options.Project and Options.Scope are required with AuditLog")
	}
	if slices.Contains(opts.Kinds, KindAuditErasure) && opts.Scope == "" {
		return nil, errors.New("config: Options.Scope is required with AuditErasure")
	}
	if opts.MinInterval <= 0 {
		opts.MinInterval = DefaultMinInterval
	}
	if opts.PollEvery <= 0 {
		opts.PollEvery = DefaultPollEvery
	}
	l := &Loader{opts: opts, versions: map[Kind]string{}}
	out := l.Reload(ctx)
	if out.Result != Applied {
		return nil, fmt.Errorf("config: no valid set at start: %w", out.Err)
	}
	return l, nil
}

// Current is the set in force. It is never nil after New.
func (l *Loader) Current() *Set { return l.current.Load() }

// Reload is one pass: read every document with the version label in force, parse each, compare its seq, decode and check it, check
// the set, and swap it in; or keep the set in force. A pass that refuses one document changes none. It is safe to call at any time;
// Run calls it.
func (l *Loader) Reload(ctx context.Context) Outcome {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.pass(ctx)
	if out.Result != Unchanged && l.opts.OnReload != nil {
		l.opts.OnReload(out)
	}
	return out
}

func (l *Loader) pass(ctx context.Context) Outcome {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	cur := l.current.Load()
	next := cur.clone()
	versions := maps.Clone(l.versions)
	var changed []Kind
	var pollAfter time.Duration
	for _, k := range l.opts.Kinds {
		resp, err := l.opts.Source.Read(ctx, connect.NewRequest(&sourcev1alpha1.ReadRequest{Name: k.Name(), IfNoneMatch: l.versions[k]}))
		inForce, held := next.docs[k]
		if err != nil && !held && connect.CodeOf(err) == connect.CodeNotFound && slices.Contains(l.opts.Optional, k) {
			continue // an optional document that has never been served is absent
		}
		if err != nil {
			return Outcome{Result: Unavailable, Err: fmt.Errorf("config: read %s: %w", k.Name(), err)}
		}
		m := resp.Msg
		if pa := m.GetPollAfter(); pa != nil && (pollAfter == 0 || pa.AsDuration() < pollAfter) {
			pollAfter = pa.AsDuration()
		}
		if m.GetUnchanged() {
			if !held {
				return Outcome{Result: Unavailable, Err: fmt.Errorf("config: %s: the source answered unchanged with nothing in force", k)}
			}
			continue
		}
		v, err := ParseDocument(k, m.GetData())
		if err != nil {
			return Outcome{Result: Rejected, Err: err}
		}
		digest := v.Digest()
		if held {
			switch {
			case v.Seq < inForce.Seq:
				return Outcome{Result: Rejected, Err: fmt.Errorf("config: %s: %w", k, ErrOlder)}
			case v.Seq == inForce.Seq && digest != inForce.Digest:
				return Outcome{Result: Rejected, Err: fmt.Errorf("config: %s: %w", k, ErrConflict)}
			case v.Seq == inForce.Seq:
				versions[k] = m.GetVersion() // the same document, laid out again or read again
				continue
			}
		}
		val, err := decode(k, v.Payload)
		if err != nil {
			return Outcome{Result: Rejected, Err: err}
		}
		next.put(k, val)
		next.docs[k] = Document{Kind: k, Seq: v.Seq, Digest: digest}
		versions[k] = m.GetVersion()
		changed = append(changed, k)
	}
	if pollAfter > 0 {
		l.pollAfter = pollAfter
	}
	if len(changed) == 0 {
		l.versions = versions
		return Outcome{Result: Unchanged}
	}
	if err := l.checkSet(next); err != nil {
		return Outcome{Result: Rejected, Changed: changed, Err: err}
	}
	if l.opts.Check != nil {
		if err := l.opts.Check(next); err != nil {
			return Outcome{Result: Rejected, Changed: changed, Err: fmt.Errorf("config: the host's check: %w", err)}
		}
	}
	l.current.Store(next)
	l.versions = versions
	return Outcome{Result: Applied, Changed: changed}
}

// checkSet checks what the documents must agree on with the host, with one another and with those in force.
func (l *Loader) checkSet(s *Set) error {
	if al := s.auditLog; al != nil {
		if al.GetProject() != l.opts.Project {
			return &Invalid{Kind: KindAuditLog, Item: DefaultItem, Field: "project", Rule: "is not the host's project"}
		}
		if al.GetScope() != l.opts.Scope {
			return &Invalid{Kind: KindAuditLog, Item: DefaultItem, Field: "scope", Rule: "is not the host's scope"}
		}
		for id := range s.witnesses {
			if !slices.ContainsFunc(al.GetLogs(), func(g *configv1alpha1.Log) bool { return g.GetKind()+"/"+g.GetId() == id }) {
				return &Invalid{Kind: KindAuditWitnesses, Item: id, Rule: "names no log of the AuditLog"}
			}
		}
	}
	if e := s.erasure; e != nil {
		if e.GetScope() != l.opts.Scope {
			return &Invalid{Kind: KindAuditErasure, Item: DefaultItem, Field: "scope", Rule: "is not the host's scope"}
		}
		if cur := l.current.Load(); cur != nil {
			return CheckErasure(cur.erasure, e)
		}
	}
	return nil
}

// Run keeps the set current until ctx ends, as the source says it can: NOTIFY, a watch of each document's name and a pass after each
// message; POLL, a pass after poll_after; NONE, nothing, and Run returns at once. Two passes are at least MinInterval apart. A failed
// read or a refused document keeps the set in force.
func (l *Loader) Run(ctx context.Context) error {
	caps, err := l.opts.Source.Capabilities(ctx, connect.NewRequest(&sourcev1alpha1.CapabilitiesRequest{}))
	if err != nil {
		return fmt.Errorf("config: the capabilities of the source: %w", err)
	}
	switch caps.Msg.GetWatch() {
	case sourcev1alpha1.Watch_NONE:
		return nil
	case sourcev1alpha1.Watch_NOTIFY:
		return l.runWatch(ctx)
	default:
		return l.runPoll(ctx)
	}
}

// throttled waits until MinInterval has passed since the last pass, then passes. It returns false when ctx ended.
func (l *Loader) throttled(ctx context.Context) bool {
	if wait := time.Until(l.last.Add(l.opts.MinInterval)); wait > 0 {
		if !sleep(ctx, wait) {
			return false
		}
	}
	l.last = time.Now()
	l.Reload(ctx)
	return ctx.Err() == nil
}

func (l *Loader) runPoll(ctx context.Context) error {
	for {
		wait := l.opts.PollEvery
		if d := l.pollAfterHeld(); d > 0 {
			wait = d
		}
		if !sleep(ctx, max(wait, l.opts.MinInterval)) || !l.throttled(ctx) {
			return nil
		}
	}
}

func (l *Loader) runWatch(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	changed := make(chan struct{}, 1)
	signal := func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
	var wg sync.WaitGroup
	for _, k := range l.opts.Kinds {
		wg.Go(func() { l.watch(ctx, k.Name(), signal) })
	}
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-changed:
			if !l.throttled(ctx) {
				return nil
			}
		}
	}
}

// watch follows one name and signals each change, until ctx ends. A watch that cannot be opened is replaced by a signal every
// PollEvery until it can.
func (l *Loader) watch(ctx context.Context, name string, signal func()) {
	for ctx.Err() == nil {
		stream, err := l.opts.Source.Watch(ctx, connect.NewRequest(&sourcev1alpha1.SourceWatchRequest{Name: name}))
		if err != nil {
			if !sleep(ctx, l.opts.PollEvery) {
				return
			}
			signal()
			continue
		}
		// A change may have come between the last pass and the opening of the watch.
		signal()
		for stream.Receive() {
			signal()
		}
		_ = stream.Close()
		if !sleep(ctx, l.opts.MinInterval) {
			return
		}
	}
}

func (l *Loader) pollAfterHeld() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pollAfter
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
