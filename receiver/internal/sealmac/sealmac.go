// Package sealmac is audit-receiver's call of its seal host's Mac, with which the emitter makes a person's pseudonym (record 0052).
// It is the emitter's Mac over the seal block's client, and it turns every failure of the seal host into the refusal that a product
// with stored rows can act on (emitter.RefusalKindOf):
//
//	the seal host                                      the call is refused with             the row
//	does not answer, or failed for a while             unavailable, upstream                the same again, soon
//	says importing (an unfinished import of wraps)     unavailable, keys                    all rows wait
//	too slow (half of what was left of the call)       deadline_exceeded, deadline          the same again, soon
//	refuses the receiver (token, caller) or its rate   unavailable, upstream (logged)       the same again, soon
//	says erased (permission_denied)                    permission_denied, erased            is wrong: it will never succeed
//	says rule (permission_denied)                      permission_denied, rule              waits
//	refuses for any other or an unknown reason         failed_precondition, keys            waits
//
// The caller that went away gives canceled, canceled. Only the seal host's own word erased, with its code, makes a row wrong: a row
// that is marked wrong is lost, so nothing unknown may do it.
//
// The identifier of a person and the input that holds it go nowhere but into the request: no error of this package holds the text of
// the seal host's error, and a log line holds only a word of a fixed list.
package sealmac

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"connectrpc.com/connect"

	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/call"
	"atoom.id/common/refusal"
	"atoom.id/socket"

	"github.com/truvity/audit/emitter"
)

// The reasons this package refuses with. The last two are the seal host's own words, which it also reads, as it reads importing.
const (
	reasonImporting = "importing"

	reasonUpstream = "upstream"
	reasonDeadline = "deadline"
	reasonCanceled = "canceled"
	reasonInternal = "internal"
	reasonKeys     = "keys"
	reasonErased   = "erased"
	reasonRule     = "rule"
)

const (
	// noDeadline is the time of a Mac whose caller set no limit: half of the 5 s that the receiver gives such a call.
	noDeadline = 2500 * time.Millisecond
	// logEvery spaces the log lines of one kind, so that a seal host that refuses everything does not flood the log.
	logEvery = 10 * time.Second

	subjectPath = "subject"
)

// The messages of the log lines, which alerts are made of.
const (
	msgRefused = "the seal host refuses the receiver"
	msgFailed  = "the seal host did not make a pseudonym"
)

// loggable are the words of the seal host that a log line may hold. Any other word is written as the code, so that a seal host can
// not put what it was sent into the log.
var loggable = map[string]bool{
	"token": true, "caller": true, "calls": true, "keys": true, "rule": true, "create": true, "purpose": true, "scope": true,
	"label": true, "generation": true, "size": true, "store": true, "key": true, "wrap": true, "stale": true, "denied": true,
	"rotate": true, "root": true, "recipients": true, "compromised": true, "blob": true, "importing": true,
}

// A Mac is the emitter's Mac over the seal host of the receiver's project. It is safe for concurrent use.
type Mac struct {
	client sealv1alpha1connect.SealServiceClient
	log    *slog.Logger

	mu   sync.Mutex
	said map[string]*said
	now  func() time.Time
}

type said struct {
	at      time.Time
	leftOut int
}

var _ emitter.Mac = (*Mac)(nil)

// New is the Mac over client. A nil log is slog.Default().
func New(client sealv1alpha1connect.SealServiceClient, log *slog.Logger) *Mac {
	if log == nil {
		log = slog.Default()
	}
	return &Mac{client: client, log: log, said: map[string]*said{}, now: time.Now}
}

// Config is how the seal host is reached: the flags --seal-url, --seal-ca, --seal-token-file and --seal-tls-server-name.
type Config struct {
	URL        string // https://HOST:PORT
	CAFile     string
	TokenFile  string // the projected token, read again at every call
	ServerName string // when it is not the host of URL
}

// Dial is the client of the seal host on the network, over TLS 1.3 with the token of the file on every request. It makes no call, so
// that a seal host that is down does not stop a start. The function it returns closes the idle connections.
func Dial(c Config) (sealv1alpha1connect.SealServiceClient, func(), error) {
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, nil, errors.New("sealmac: the URL of the seal host is https://HOST:PORT")
	}
	hc, err := socket.DialTLS(socket.DialConfig{Address: u.Host, ServerName: c.ServerName, CAFile: c.CAFile, TokenFile: c.TokenFile})
	if err != nil {
		return nil, nil, fmt.Errorf("sealmac: %w", err)
	}
	return sealv1alpha1connect.NewSealServiceClient(hc, "https://seal", call.ClientOptions()...), hc.CloseIdleConnections, nil
}

// Mac asks the seal host for the keyed hash of r.Input under the pseudonym key of r.Tenant, with the month r.Epoch as the
// generation. It takes at most half of what is left of ctx, so that a slow seal host gives a clear answer and not a passed deadline,
// and it keeps nothing. Every error is a refusal of the list in the package's documentation.
func (m *Mac) Mac(ctx context.Context, r emitter.MacRequest) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, ended(err)
	}
	generation, err := strconv.ParseUint(r.Epoch, 10, 32)
	if err != nil || generation == 0 {
		return nil, refusal.New(connect.CodeInternal, reasonInternal, subjectPath)
	}
	limit := noDeadline
	if d, ok := ctx.Deadline(); ok {
		limit = time.Until(d) / 2
	}
	mctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	res, err := m.client.Mac(mctx, connect.NewRequest(&sealv1alpha1.MacRequest{
		Purpose: r.Purpose, Scope: r.Tenant, Label: r.Label, Input: r.Input, Generation: uint32(generation),
	}))
	if err == nil {
		return res.Msg.GetMac(), nil
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, ended(cerr)
	}
	return nil, m.refused(ctx, err, errors.Is(mctx.Err(), context.DeadlineExceeded))
}

// ended is the refusal of a call whose own context has ended.
func ended(err error) error {
	if errors.Is(err, context.Canceled) {
		return refusal.New(connect.CodeCanceled, reasonCanceled, "")
	}
	return refusal.New(connect.CodeDeadlineExceeded, reasonDeadline, "")
}

// refused is the refusal for err, the error of the seal host's Mac, whose own limit has passed when late. Nothing of err is kept:
// its text, its detail and its field path may hold anything.
func (m *Mac) refused(ctx context.Context, err error, late bool) error {
	code := connect.CodeOf(err)
	reason, _ := refusal.Reason(err)
	word := reason
	if !loggable[word] {
		word = code.String()
	}
	upstream := refusal.New(connect.CodeUnavailable, reasonUpstream, "")
	deadline := refusal.New(connect.CodeDeadlineExceeded, reasonDeadline, "")

	switch {
	case code == connect.CodePermissionDenied && reason == reasonErased:
		return refusal.New(connect.CodePermissionDenied, reasonErased, subjectPath)
	case code == connect.CodePermissionDenied && reason == reasonRule:
		m.say(ctx, slog.LevelWarn, msgFailed, word)
		return refusal.New(connect.CodePermissionDenied, reasonRule, subjectPath)
	case code == connect.CodeUnavailable && reason == reasonImporting:
		// keys with unavailable, which a client of any version reads as all rows wait.
		m.say(ctx, slog.LevelWarn, msgFailed, word)
		return refusal.New(connect.CodeUnavailable, reasonKeys, subjectPath)
	case reason == "token", reason == "caller", reason == "calls":
		m.say(ctx, slog.LevelError, msgRefused, word)
		return upstream
	case reason == "":
		// Not a refusal of the seal block: the network, TLS, the token's file, or something that is not a seal host.
		switch code {
		case connect.CodeUnauthenticated, connect.CodePermissionDenied, connect.CodeUnimplemented, connect.CodeNotFound:
			m.say(ctx, slog.LevelError, msgRefused, word)
			return upstream
		}
		if late || code == connect.CodeDeadlineExceeded {
			m.say(ctx, slog.LevelWarn, msgFailed, reasonDeadline)
			return deadline
		}
		m.say(ctx, slog.LevelWarn, msgFailed, word)
		return upstream
	}
	m.say(ctx, slog.LevelWarn, msgFailed, word)
	switch code {
	case connect.CodeDeadlineExceeded:
		return deadline
	case connect.CodeUnavailable, connect.CodeCanceled, connect.CodeResourceExhausted, connect.CodeUnauthenticated,
		connect.CodeInternal, connect.CodeUnknown, connect.CodeAborted:
		return upstream
	}
	// A definite no that is not one of the two above: the key host will not make this pseudonym now.
	return refusal.New(connect.CodeFailedPrecondition, reasonKeys, subjectPath)
}

// say writes one log line, at most one in logEvery for each message and word, with the number of those it left out.
func (m *Mac) say(ctx context.Context, level slog.Level, msg, word string) {
	m.mu.Lock()
	now, key := m.now(), msg+" "+word
	s := m.said[key]
	if s == nil {
		s = &said{}
		m.said[key] = s
	}
	if !s.at.IsZero() && now.Sub(s.at) < logEvery {
		s.leftOut++
		m.mu.Unlock()
		return
	}
	leftOut := s.leftOut
	s.at, s.leftOut = now, 0
	m.mu.Unlock()
	m.log.LogAttrs(ctx, level, msg, slog.String("reason", word), slog.Int("left_out", leftOut))
}
