package catalogue

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/appconfigdata"

	"github.com/truvity/audit/config"
)

// A State is what is known of the catalogue against the table now: a word of this fixed list.
type State string

// The states.
const (
	// Unread: the catalogue was not read yet, or the source could not be read at the last try.
	Unread State = "unread"
	// Refused: the source serves a document that the loader does not take.
	Refused State = "refused"
	// Differs: the catalogue in force disagrees with the table.
	Differs State = "differs"
	// Agrees: the catalogue in force holds the table.
	Agrees State = "agrees"
)

// Status is the state now, and whether the table and the catalogue agreed at any time. Agreed never goes back: a document that
// disagrees later is an alert and not "not ready", so that one wrong document does not take every copy away at once.
type Status struct {
	State  State
	Agreed bool
}

// The waits between two tries.
const (
	// firstRetry, doubled up to lastRetry, is the wait while no document was ever taken.
	firstRetry = time.Second
	lastRetry  = 30 * time.Second
	// readEvery is the wait between two passes of the loader after that. The AppConfig driver asks its service no more often than
	// the service says, however often it is read.
	readEvery = 5 * time.Second
	// maxSaid is how many differences are written to the log, one line each; every line says how many there are.
	maxSaid = 20
)

// Follower reads the catalogue, again and again, and holds it to the table.
type Follower struct {
	source config.SourceOptions
	table  Table
	logger *slog.Logger

	firstRetry, lastRetry, every time.Duration

	mu     sync.Mutex
	status Status
	diffs  []Difference
	said   State // the state of the last line in the log; empty before the first one
}

// NewFollower follows the catalogue of the source, --config-dir or --source-appconfig (config.SourceOptions; without an AppConfigAPI
// the client is made from the AWS configuration of the process). Nothing is read before Run. A nil logger is slog.Default.
func NewFollower(source config.SourceOptions, table Table, logger *slog.Logger) *Follower {
	if logger == nil {
		logger = slog.Default()
	}
	return &Follower{source: source, table: table, logger: logger, firstRetry: firstRetry, lastRetry: lastRetry, every: readEvery,
		status: Status{State: Unread}}
}

// Status is the state now.
func (f *Follower) Status() Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

// Run reads until ctx ends. A catalogue that cannot be read or is refused is tried again; once one was taken, it stays in force until
// another one is.
func (f *Follower) Run(ctx context.Context) {
	loader, stop := f.start(ctx)
	if loader == nil {
		return
	}
	defer stop()
	for sleep(ctx, f.every) {
		// Every pass says the state, an unchanged one too: after a refused document the source may serve the one in force again.
		out := loader.Reload(ctx)
		if ctx.Err() != nil {
			return
		}
		switch out.Result {
		case config.Rejected:
			f.failed(Refused)
		case config.Unavailable:
			f.failed(Unread)
		default:
			f.compared(f.table.Compare(loader.Current().AuditCatalogue()))
		}
	}
}

// start tries until a first document is taken, and returns nil when ctx ended before.
func (f *Follower) start(ctx context.Context) (*config.Loader, func()) {
	for wait := f.firstRetry; ; wait = min(2*wait, f.lastRetry) {
		loader, stop, state := f.open(ctx)
		if ctx.Err() != nil {
			if stop != nil {
				stop()
			}
			return nil, nil
		}
		if loader != nil {
			f.compared(f.table.Compare(loader.Current().AuditCatalogue()))
			return loader, stop
		}
		f.failed(state)
		if !sleep(ctx, wait) {
			return nil, nil
		}
	}
}

// open is one try of a first read. Without success it says which state it is; the error itself is dropped, as it may hold text of the
// source.
func (f *Follower) open(ctx context.Context) (*config.Loader, func(), State) {
	source := f.source
	if source.AppConfig != "" && source.AppConfigAPI == nil {
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, nil, Unread
		}
		source.AppConfigAPI = appconfigdata.NewFromConfig(cfg)
	}
	client, stop, err := config.OpenSource(source)
	if err != nil {
		return nil, nil, Unread
	}
	state := Unread
	loader, err := config.New(ctx, config.Options{Source: client, Kinds: []config.Kind{config.KindAuditCatalogue},
		OnReload: func(o config.Outcome) {
			if o.Result == config.Rejected {
				state = Refused
			}
		}})
	if err != nil {
		stop()
		return nil, nil, state
	}
	return loader, stop, ""
}

// failed notes a pass that took no document, and says so when the state changes.
func (f *Follower) failed(state State) {
	f.mu.Lock()
	changed := f.said != state
	f.status.State, f.said = state, state
	f.mu.Unlock()
	if !changed {
		return
	}
	f.logger.Error("the catalogue is not taken", "reason", string(state))
}

// compared notes the comparison of the catalogue in force, and says so when it changes.
func (f *Follower) compared(diffs []Difference) {
	state := Agrees
	if len(diffs) > 0 {
		state = Differs
	}
	f.mu.Lock()
	changed := f.said != state || !slices.Equal(f.diffs, diffs)
	f.status.State, f.said, f.diffs = state, state, diffs
	f.status.Agreed = f.status.Agreed || state == Agrees
	f.mu.Unlock()
	if !changed {
		return
	}
	if state == Agrees {
		f.logger.Info("the table and the catalogue agree")
		return
	}
	for _, d := range diffs[:min(len(diffs), maxSaid)] {
		f.logger.Error("the table and the catalogue disagree", "action", d.Action, "reason", d.Reason, "count", len(diffs))
	}
}

// sleep waits for d, and returns false when ctx ended.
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
