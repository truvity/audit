package seal

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/time/rate"

	atoomseal "atoom.id/blocks/seal"
	"atoom.id/common/refusal"
)

// The defaults of the limits (record 0047). They are far above what a caller needs and stop only one that is broken; the first
// deployment measures them.
const (
	// DefaultCallsPerSecond is how many calls each caller may make in a second.
	DefaultCallsPerSecond = 1000
	// DefaultNewKeysPerHour is how many data keys each caller may make in an hour: one for each new tenant, and one for each tenant and
	// month.
	DefaultNewKeysPerHour = 1000
)

// ReasonCalls is the reason of a call refused because its caller is over its calls per second.
const ReasonCalls = "calls"

// maxWait is the longest that a call over the rate is held back before it is refused, so that a caller a little over its rate is slowed
// and only one far over it is refused.
const maxWait = time.Second

// Limits bound what one caller takes of a seal host that several projects share: calls in a second, and new data keys in an hour. Each
// is a bucket of that size, which fills again at that rate. They are counted in each process, so two replicas allow twice as much, and a
// restart begins with full buckets.
type Limits struct {
	calls, newKeys int
	mu             sync.Mutex
	of             map[string]*callerLimits
}

type callerLimits struct {
	calls, newKeys *rate.Limiter
	// said spaces the log lines of refused calls, so that a caller that floods the host does not flood its log.
	said rate.Sometimes
}

// NewLimits makes the limits; both numbers are at least 1.
func NewLimits(callsPerSecond, newKeysPerHour int) *Limits {
	return &Limits{calls: callsPerSecond, newKeys: newKeysPerHour, of: map[string]*callerLimits{}}
}

// caller is the buckets of a caller. The transport has admitted the caller, so the names are those of the map of callers.
func (l *Limits) caller(name string) *callerLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.of[name]
	if c == nil {
		c = &callerLimits{
			calls:   rate.NewLimiter(rate.Limit(l.calls), l.calls),
			newKeys: rate.NewLimiter(rate.Limit(float64(l.newKeys)/time.Hour.Seconds()), l.newKeys),
			said:    rate.Sometimes{Interval: 10 * time.Second},
		}
		l.of[name] = c
	}
	return c
}

// MayMakeKey says whether the caller may make one more data key. Nil limits allow every one.
func (l *Limits) MayMakeKey(name string) bool {
	return l == nil || l.caller(name).newKeys.Tokens() >= 1
}

// Observe counts a data key that a caller made. It takes the block's events: a key is counted once it exists, because the rules are asked
// before the block knows whether a call needs one. Calls under way at the limit may pass it by their number; the bucket then goes below
// zero, and fills from there.
func (l *Limits) Observe(name string, e atoomseal.Event) {
	if l != nil && e.Action == atoomseal.EventMake {
		l.caller(name).newKeys.ReserveN(time.Now(), 1)
	}
}

// Handler holds each caller to its calls per second, before the message of a call is read. A call over the rate waits for its turn, at
// most maxWait; one that would wait longer is refused, resource_exhausted with the reason calls. name names the caller of a context.
func (l *Limits) Handler(name func(context.Context) string, next http.Handler) http.Handler {
	refuse := connect.NewErrorWriter()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller := name(r.Context())
		c := l.caller(caller)
		turn := c.calls.Reserve()
		wait := turn.Delay()
		if wait > maxWait {
			turn.Cancel()
			c.said.Do(func() {
				slog.WarnContext(r.Context(), "a caller is over its calls per second", "caller", caller, "limit", l.calls)
			})
			_ = refuse.Write(w, r, refusal.New(connect.CodeResourceExhausted, ReasonCalls, ""))
			return
		}
		if wait > 0 {
			t := time.NewTimer(wait)
			defer t.Stop()
			select {
			case <-r.Context().Done():
				turn.Cancel()
				return
			case <-t.C:
			}
		}
		next.ServeHTTP(w, r)
	})
}
