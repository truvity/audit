package health

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/truvity/audit/receiver/internal/catalogue"
)

// world is a readiness with probes and a clock that the test moves.
type world struct {
	h           *Health
	keys, queue bool
	status      catalogue.Status
	now         time.Time
}

func newWorld() *world {
	w := &world{
		h: New(Info{Version: "1.2.3", Project: "example", Scope: "dev", TableDigest: "abc",
			Actions: []string{"example.write", "example.read"}}),
		keys: true, queue: true, status: catalogue.Status{State: catalogue.Agrees, Agreed: true},
		now: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	w.h.now = func() time.Time { return w.now }
	w.h.SetTokenKeys(func() bool { return w.keys })
	w.h.SetQueue(func() bool { return w.queue })
	w.h.SetCatalogue(func() catalogue.Status { return w.status })
	return w
}

func (w *world) want(t *testing.T, when string, words ...string) {
	t.Helper()
	if got := w.h.Missing(); !slices.Equal(got, words) {
		t.Errorf("%s: missing %v, want %v", when, got, words)
	}
}

func TestNothingIsReadyBeforeItIsSet(t *testing.T) {
	t.Parallel()
	got := New(Info{}).Missing()
	if want := []string{NoTokenKeys, CatalogueUnread, QueueUnreached}; !slices.Equal(got, want) {
		t.Fatalf("missing %v, want %v", got, want)
	}
}

func TestReadiness(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.want(t, "all good")

	w.keys = false
	w.want(t, "no keys", NoTokenKeys)
	w.keys = true

	for _, tc := range []struct {
		state catalogue.State
		word  string
	}{{catalogue.Unread, CatalogueUnread}, {catalogue.Refused, CatalogueRefused}, {catalogue.Differs, CatalogueDiffers}} {
		w.status = catalogue.Status{State: tc.state}
		w.want(t, "never agreed, "+string(tc.state), tc.word)
		w.status.Agreed = true
		w.want(t, "agreed once, now "+string(tc.state))
	}

	w.h.Stopping()
	w.want(t, "stopping", Stopping)
}

func TestTheQueue(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.queue = false
	w.want(t, "never reached", QueueUnreached)
	w.now = w.now.Add(time.Hour)
	w.want(t, "never reached, an hour on", QueueUnreached)

	w.queue = true
	w.want(t, "reached")
	w.queue = false
	w.want(t, "just lost")
	w.now = w.now.Add(queueGrace)
	w.want(t, "away for 15 seconds")
	w.now = w.now.Add(time.Millisecond)
	w.want(t, "away for longer", QueueLost)
	w.queue = true
	w.want(t, "back")
	w.queue = false
	w.now = w.now.Add(queueGrace)
	w.want(t, "the time counts anew")
}

func get(h http.Handler, method, target string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, strings.NewReader("markedbody")))
	return rec.Code, rec.Body.String() + rec.Header().Get("Location")
}

func TestTheAnswers(t *testing.T) {
	t.Parallel()
	w := newWorld()
	h := w.h.Handler()
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{"/livez", "ok\n", 200},
		{"/readyz", "ok\n", 200},
		{"/state", `{"version":"1.2.3","project":"example","scope":"dev","table_sha256":"abc",` +
			`"actions":["example.read","example.write"],"catalogue":"agrees","missing":[]}` + "\n", 200},
	} {
		if code, body := get(h, http.MethodGet, tc.path); code != tc.code || body != tc.body {
			t.Errorf("GET %s: %d %q, want %d %q", tc.path, code, body, tc.code, tc.body)
		}
	}
	w.keys, w.status = false, catalogue.Status{State: catalogue.Differs}
	if code, body := get(h, http.MethodGet, "/readyz"); code != 503 || body != "token_keys\ncatalogue_differs\n" {
		t.Errorf("GET /readyz when not ready: %d %q", code, body)
	}
	if code, body := get(h, http.MethodGet, "/livez"); code != 200 || body != "ok\n" {
		t.Errorf("GET /livez when not ready: %d %q", code, body)
	}
	if _, body := get(h, http.MethodGet, "/state"); !strings.Contains(body, `"catalogue":"differs","missing":["token_keys","catalogue_differs"]`) {
		t.Errorf("GET /state when not ready: %q", body)
	}

	// Nothing that a request holds comes back, and no other path is served.
	for _, tc := range []struct {
		method, target string
		code           int
	}{
		{http.MethodGet, "/markedpath", 404},
		{http.MethodGet, "//markedpath/../livez", 404},
		{http.MethodGet, "/debug/pprof/", 404},
		{http.MethodGet, "/metrics", 404},
		{http.MethodPost, "/state?q=markedquery", 405},
		{http.MethodDelete, "/readyz", 405},
		{"MARKEDMETHOD", "/livez", 405},
	} {
		code, body := get(h, tc.method, tc.target)
		if code != tc.code || strings.Contains(strings.ToLower(body), "marked") {
			t.Errorf("%s %s: %d %q, want %d", tc.method, tc.target, code, body, tc.code)
		}
	}
}

func TestServe(t *testing.T) {
	t.Parallel()
	var connected, looked atomic.Bool
	h := New(Info{Scope: "dev"})
	h.SetQueue(func() bool { looked.Store(true); return connected.Load() })
	addr, stop, err := h.Serve(context.Background(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	// The queue is looked at without a probe.
	for end := time.Now().Add(3 * time.Second); !looked.Load(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the queue is not looked at")
		}
	}
	res, err := http.Get("http://" + addr.String() + "/state") //nolint:noctx // a test against its own listener
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil || res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"scope":"dev"`) {
		t.Fatalf("GET /state: %d %q %v", res.StatusCode, body, err)
	}
	stop()
	if _, _, err := h.Serve(context.Background(), "no-port"); err == nil {
		t.Fatal("an address without a port is taken")
	}
}
