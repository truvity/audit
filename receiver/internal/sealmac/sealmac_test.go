package sealmac

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/call"
	"atoom.id/common/refusal"
	"atoom.id/socket"

	"github.com/truvity/audit/emitter"
)

// mark is the identifier of a person in these tests: it must be found nowhere but in the request.
const mark = "marked-person@example.invalid"

// fakeSeal is a seal host whose Mac is answer.
type fakeSeal struct {
	sealv1alpha1connect.UnimplementedSealServiceHandler
	answer func(context.Context, *sealv1alpha1.MacRequest) ([]byte, error)
}

func (f fakeSeal) Mac(ctx context.Context, r *connect.Request[sealv1alpha1.MacRequest]) (*connect.Response[sealv1alpha1.MacResponse], error) {
	mac, err := f.answer(ctx, r.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&sealv1alpha1.MacResponse{Mac: mac}), nil
}

// logBuffer is a log that many goroutines may write.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func serve(t *testing.T, answer func(context.Context, *sealv1alpha1.MacRequest) ([]byte, error)) (*Mac, *logBuffer) {
	t.Helper()
	path, h := sealv1alpha1connect.NewSealServiceHandler(fakeSeal{answer: answer})
	hc, stop := socket.InProcess(path, h)
	t.Cleanup(stop)
	log := &logBuffer{}
	return New(sealv1alpha1connect.NewSealServiceClient(hc, "http://seal", call.ClientOptions()...),
		slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))), log
}

func request() emitter.MacRequest {
	return emitter.MacRequest{
		Purpose: emitter.PseudonymPurpose, Tenant: "tenant-a", Label: "example/pseudonym",
		Input: emitter.PseudonymInput("prod", "tenant-a", "email", mark), Epoch: "202701",
	}
}

// leaks fails the test when s holds the identifier or the input that holds it, plain, in base64 or in hex.
func leaks(t *testing.T, what, s string) {
	t.Helper()
	in := request().Input
	for _, secret := range [][]byte{[]byte(mark), in} {
		for _, form := range []string{
			string(secret), hex.EncodeToString(secret), base64.StdEncoding.EncodeToString(secret),
			base64.RawURLEncoding.EncodeToString(secret), base64.RawStdEncoding.EncodeToString(secret),
		} {
			if strings.Contains(s, form) {
				t.Errorf("%s holds the identifier or the input: %q", what, s)
				return
			}
		}
	}
}

// everything is all that a product can read of err.
func everything(err error) string {
	s := err.Error()
	path, _ := refusal.FieldPath(err)
	reason, _ := refusal.Reason(err)
	var cerr *connect.Error
	if errors.As(err, &cerr) {
		for k, v := range cerr.Meta() {
			s += k + strings.Join(v, ",")
		}
		for _, d := range cerr.Details() {
			s += string(d.Bytes())
		}
	}
	return s + path + reason
}

// The rows of the table of the package's documentation, each against a fake seal host that puts what it was sent into every part of
// its error. The last lines are refusals that no version names: none of them makes a row wrong.
func TestEachAnswerOfTheSealHost(t *testing.T) {
	type answer struct {
		code   connect.Code
		reason string // "": no Refusal detail
	}
	type want struct {
		code   connect.Code
		reason string
		kind   emitter.RefusalKind
		level  string // of the log line, "" for none
	}
	upstream := func(level string) want { return want{connect.CodeUnavailable, "upstream", emitter.KindNoAnswer, level} }
	deadline := want{connect.CodeDeadlineExceeded, "deadline", emitter.KindNoAnswer, "WARN"}
	waits := want{connect.CodeFailedPrecondition, "keys", emitter.KindRowWaits, "WARN"}
	for name, c := range map[string]struct {
		in   answer
		want want
	}{
		"down":                     {answer{connect.CodeUnavailable, ""}, upstream("WARN")},
		"a broken stream":          {answer{connect.CodeInternal, ""}, upstream("WARN")},
		"a reset":                  {answer{connect.CodeCanceled, ""}, upstream("WARN")},
		"no reason, invalid":       {answer{connect.CodeInvalidArgument, ""}, upstream("WARN")},
		"its own deadline":         {answer{connect.CodeDeadlineExceeded, ""}, deadline},
		"not a seal host":          {answer{connect.CodeUnimplemented, ""}, upstream("ERROR")},
		"a proxy refuses":          {answer{connect.CodePermissionDenied, ""}, upstream("ERROR")},
		"token":                    {answer{connect.CodeUnauthenticated, "token"}, upstream("ERROR")},
		"caller":                   {answer{connect.CodePermissionDenied, "caller"}, upstream("ERROR")},
		"calls":                    {answer{connect.CodeResourceExhausted, "calls"}, upstream("ERROR")},
		"erased":                   {answer{connect.CodePermissionDenied, "erased"}, want{connect.CodePermissionDenied, "erased", emitter.KindRowWrong, ""}},
		"rule":                     {answer{connect.CodePermissionDenied, "rule"}, want{connect.CodePermissionDenied, "rule", emitter.KindRowWaits, "WARN"}},
		"importing":                {answer{connect.CodeUnavailable, "importing"}, want{connect.CodeUnavailable, "keys", emitter.KindAllRowsWait, "WARN"}},
		"the store":                {answer{connect.CodeUnavailable, "store"}, upstream("WARN")},
		"the keys of the host":     {answer{connect.CodeUnavailable, "keys"}, upstream("WARN")},
		"a fault of the host":      {answer{connect.CodeInternal, "wrap"}, upstream("WARN")},
		"no new key":               {answer{connect.CodePermissionDenied, "create"}, waits},
		"compromised":              {answer{connect.CodeFailedPrecondition, "compromised"}, waits},
		"a scope":                  {answer{connect.CodeInvalidArgument, "scope"}, waits},
		"erased with another code": {answer{connect.CodeInvalidArgument, "erased"}, waits},
		"unknown, definite":        {answer{connect.CodeInvalidArgument, mark}, waits},
		"unknown, not found":       {answer{connect.CodeNotFound, "a_newer_reason"}, waits},
		"unknown, for a while":     {answer{connect.CodeUnavailable, "a_newer_reason"}, upstream("WARN")},
		"unknown, too slow":        {answer{connect.CodeDeadlineExceeded, "a_newer_reason"}, deadline},
		"unknown, unknown code":    {answer{connect.CodeUnknown, mark}, upstream("WARN")},
	} {
		t.Run(name, func(t *testing.T) {
			m, log := serve(t, func(_ context.Context, r *sealv1alpha1.MacRequest) ([]byte, error) {
				echo := string(r.GetInput()) + " " + mark + " " + base64.StdEncoding.EncodeToString(r.GetInput())
				var err *connect.Error
				if c.in.reason == "" {
					err = connect.NewError(c.in.code, errors.New(echo))
				} else {
					err = refusal.New(c.in.code, c.in.reason, echo)
				}
				err.Meta().Set("x-echo", base64.StdEncoding.EncodeToString(r.GetInput()))
				return nil, err
			})
			mac, err := m.Mac(context.Background(), request())
			if mac != nil || err == nil {
				t.Fatalf("%x, %v", mac, err)
			}
			reason, _ := refusal.Reason(err)
			if got := connect.CodeOf(err); got != c.want.code || reason != c.want.reason {
				t.Errorf("%s %q, want %s %q", got, reason, c.want.code, c.want.reason)
			}
			if got := emitter.RefusalKindOf(err); got != c.want.kind {
				t.Errorf("kind %s, want %s", got, c.want.kind)
			}
			leaks(t, "the error", everything(err))
			leaks(t, "the log", log.String())
			switch out := log.String(); {
			case c.want.level == "" && out != "":
				t.Errorf("a log line for it: %s", out)
			case c.want.level != "" && !strings.Contains(out, `"level":"`+c.want.level+`"`):
				t.Errorf("no line of level %s: %s", c.want.level, out)
			}
		})
	}
}

// The Mac takes at most half of what is left of the caller's limit, and says so with deadline; a caller that went away gets canceled.
func TestTheTimeLimitOfTheCaller(t *testing.T) {
	left := make(chan time.Duration, 1)
	m, _ := serve(t, func(ctx context.Context, _ *sealv1alpha1.MacRequest) ([]byte, error) {
		d, ok := ctx.Deadline()
		if !ok {
			left <- 0
		} else {
			left <- time.Until(d)
		}
		<-ctx.Done()
		return nil, ctx.Err()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := m.Mac(ctx, request())
	if got := <-left; got <= 0 || got > time.Second {
		t.Errorf("the seal host had %s of a call of 2s, want at most half", got)
	}
	if ctx.Err() != nil {
		t.Fatalf("the Mac took the whole limit of the call: %v", ctx.Err())
	}
	if reason, _ := refusal.Reason(err); reason != "deadline" || connect.CodeOf(err) != connect.CodeDeadlineExceeded {
		t.Errorf("%v", err)
	}

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := m.Mac(ctx, request())
		done <- err
	}()
	if got := <-left; got <= 0 || got > noDeadline {
		t.Errorf("a call without a limit gave the seal host %s", got)
	}
	stop()
	err = <-done
	if reason, _ := refusal.Reason(err); reason != "canceled" || connect.CodeOf(err) != connect.CodeCanceled {
		t.Errorf("%v", err)
	}
	if _, err := m.Mac(ctx, request()); connect.CodeOf(err) != connect.CodeCanceled {
		t.Errorf("a context that has ended: %v", err)
	}
}

// One line in ten seconds for each message and word, with the number of those left out.
func TestTheLogLinesAreSpaced(t *testing.T) {
	m, log := serve(t, func(context.Context, *sealv1alpha1.MacRequest) ([]byte, error) {
		return nil, refusal.New(connect.CodePermissionDenied, "caller", "")
	})
	now := time.Unix(1_800_000_000, 0)
	m.now = func() time.Time { return now }
	for range 3 {
		_, _ = m.Mac(context.Background(), request())
	}
	now = now.Add(logEvery)
	_, _ = m.Mac(context.Background(), request())
	lines := strings.Split(strings.TrimSpace(log.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], `"left_out":2`) {
		t.Fatalf("%q", lines)
	}
}

// A request that answers goes to the seal host as the emitter built it, and the month is the generation.
func TestTheRequest(t *testing.T) {
	var got *sealv1alpha1.MacRequest
	m, log := serve(t, func(_ context.Context, r *sealv1alpha1.MacRequest) ([]byte, error) {
		got = r
		h := hmac.New(sha512.New384, []byte("k"))
		h.Write(r.GetInput())
		return h.Sum(nil), nil
	})
	want := request()
	if _, err := m.Mac(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	if got.GetPurpose() != "pseudonym" || got.GetScope() != "tenant-a" || got.GetLabel() != want.Label || got.GetGeneration() != 202701 ||
		!bytes.Equal(got.GetInput(), want.Input) || got.GetExisting() {
		t.Errorf("%+v", got)
	}
	if log.String() != "" {
		t.Errorf("a log line for a Mac that was made: %s", log.String())
	}
	bad := want
	bad.Epoch = mark
	_, err := m.Mac(context.Background(), bad)
	if reason, _ := refusal.Reason(err); reason != "internal" {
		t.Errorf("%v", err)
	}
	leaks(t, "the error", everything(err))
}
