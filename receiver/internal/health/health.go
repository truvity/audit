// Package health is the health port of audit-receiver and the readiness it answers with (record 0052, "The service" and "The list of
// actions"). Ready means that calls are better sent to this copy than nowhere: the keys of the tokens are in, the table and the
// catalogue agreed once, the queue was reached and is not away for long, and the program does not stop. It does not ask the seal host,
// as most events name no subject. Every answer is made of the receiver's own settings and of fixed words: no caller, no address, and
// nothing that a request holds.
package health

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"atoom.id/common/harden"

	"github.com/truvity/audit/receiver/internal/catalogue"
)

// The words of what is missing for readiness.
const (
	Stopping         = "stopping"
	NoTokenKeys      = "token_keys"
	CatalogueUnread  = "catalogue_unread"
	CatalogueRefused = "catalogue_refused"
	CatalogueDiffers = "catalogue_differs"
	// QueueUnreached: the queue was never reached.
	QueueUnreached = "queue_unreached"
	// QueueLost: the queue is away for longer than queueGrace.
	QueueLost = "queue_lost"
)

const (
	// queueGrace is how long the queue may be away before the copy is not ready. It is longer than any call waits: in a short cut the
	// calls must wait inside the receiver, and not lose its address.
	queueGrace = 15 * time.Second
	// sampleEvery is how often the queue is looked at, so that the time it is away is known without a probe.
	sampleEvery = 250 * time.Millisecond
)

// Info is what the health port shows of the running copy.
type Info struct {
	Version, Project, Scope string
	// TableDigest is the SHA-256 of the table file, in hex, and Actions its actions.
	TableDigest string
	Actions     []string
}

// Health holds the readiness. The probes are set as the start goes on; one that is not set counts as missing.
type Health struct {
	info Info
	now  func() time.Time

	mu        sync.Mutex
	tokenKeys func() bool
	queue     func() bool
	catalogue func() catalogue.Status
	queueSeen time.Time // when the queue was last seen connected; zero before the first time
	stopping  bool
}

// New is a readiness with everything missing.
func New(info Info) *Health {
	info.Actions = append([]string{}, info.Actions...)
	slices.Sort(info.Actions)
	return &Health{info: info, now: time.Now}
}

// SetTokenKeys sets what says whether the key set of the callers' tokens is in (socket.TLSConfig.Ready).
func (h *Health) SetTokenKeys(ready func() bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tokenKeys = ready
}

// SetQueue sets what says whether the connection to the queue is up now.
func (h *Health) SetQueue(connected func() bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.queue = connected
}

// SetCatalogue sets what says how the catalogue stands (catalogue.Follower.Status).
func (h *Health) SetCatalogue(status func() catalogue.Status) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.catalogue = status
}

// Stopping makes the copy not ready for good: the program got the signal to stop.
func (h *Health) Stopping() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopping = true
}

// sample looks at the queue. The caller holds mu.
func (h *Health) sample() (connected bool) {
	if h.queue != nil && h.queue() {
		h.queueSeen = h.now()
		return true
	}
	return false
}

// Missing lists what keeps the copy from being ready, in a fixed order; empty when it is ready.
func (h *Health) Missing() []string {
	missing, _ := h.look()
	return missing
}

// look is what is missing and the state of the catalogue, of one moment.
func (h *Health) look() ([]string, catalogue.State) {
	h.mu.Lock()
	defer h.mu.Unlock()
	missing := []string{}
	if h.stopping {
		missing = append(missing, Stopping)
	}
	if h.tokenKeys == nil || !h.tokenKeys() {
		missing = append(missing, NoTokenKeys)
	}
	status := catalogue.Status{State: catalogue.Unread}
	if h.catalogue != nil {
		status = h.catalogue()
	}
	if !status.Agreed {
		switch status.State {
		case catalogue.Refused:
			missing = append(missing, CatalogueRefused)
		case catalogue.Differs:
			missing = append(missing, CatalogueDiffers)
		default:
			missing = append(missing, CatalogueUnread)
		}
	}
	connected := h.sample()
	switch {
	case h.queueSeen.IsZero():
		missing = append(missing, QueueUnreached)
	case !connected && h.now().Sub(h.queueSeen) > queueGrace:
		missing = append(missing, QueueLost)
	}
	return missing, status.State
}

// state is the answer of /state.
type state struct {
	Version     string          `json:"version"`
	Project     string          `json:"project"`
	Scope       string          `json:"scope"`
	TableDigest string          `json:"table_sha256"`
	Actions     []string        `json:"actions"`
	Catalogue   catalogue.State `json:"catalogue"`
	Missing     []string        `json:"missing"`
}

// Handler answers GET /livez (200 while the process runs), GET /readyz (200, or 503 with the words of what is missing, one a line) and
// GET /state (JSON). It is no http.ServeMux, which would answer an unclean path with a redirect that repeats it.
func (h *Health) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var answer func()
		switch r.URL.Path {
		case "/livez":
			answer = func() { text(w, http.StatusOK, "ok") }
		case "/readyz":
			answer = func() {
				if missing := h.Missing(); len(missing) > 0 {
					text(w, http.StatusServiceUnavailable, strings.Join(missing, "\n"))
					return
				}
				text(w, http.StatusOK, "ok")
			}
		case "/state":
			answer = func() {
				missing, cat := h.look()
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(state{Version: h.info.Version, Project: h.info.Project, Scope: h.info.Scope,
					TableDigest: h.info.TableDigest, Actions: h.info.Actions, Catalogue: cat, Missing: missing})
			}
		default:
			text(w, http.StatusNotFound, "not found")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			text(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		answer()
	})
}

func text(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body+"\n")
}

// Serve opens the health port in plain HTTP, for the probes, and looks at the queue until ctx ends or stop is called. It returns the
// address it listens on. The port answers until stop, also while the program stops.
func (h *Health) Serve(ctx context.Context, addr string) (net.Addr, func(), error) {
	handler := h.Handler()
	if err := harden.CheckNoDebug(handler); err != nil {
		return nil, nil, err
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	// The server's own error log is dropped: it may repeat what a client sent.
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() { _ = srv.Serve(ln) })
	wg.Go(func() {
		tick := time.NewTicker(sampleEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-tick.C:
				h.mu.Lock()
				h.sample()
				h.mu.Unlock()
			}
		}
	})
	stop := sync.OnceFunc(func() {
		close(done)
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
		wg.Wait()
	})
	return ln.Addr(), stop, nil
}
