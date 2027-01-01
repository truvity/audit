package emitter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"testing"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"

	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
	"github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1/emitterv1alpha1connect"
)

type kindLine struct {
	Code    string      `json:"code"`
	Reason  string      `json:"reason"`
	Path    string      `json:"path"`
	Kind    RefusalKind `json:"kind"`
	Unknown bool        `json:"unknown"`
}

func readKinds(t *testing.T) []kindLine {
	t.Helper()
	var f struct {
		Lines []kindLine `json:"lines"`
	}
	readVectors(t, "refusal-kind-vectors.json", &f)
	if len(f.Lines) == 0 {
		t.Fatal("no lines")
	}
	return f.Lines
}

// The helper gives the kind of every line of the shared file.
func TestTheRefusalKindVectors(t *testing.T) {
	for _, l := range readKinds(t) {
		var code connect.Code
		if err := code.UnmarshalText([]byte(l.Code)); err != nil {
			t.Fatal(err)
		}
		var err error = connect.NewError(code, errors.New("x"))
		if l.Reason != "" {
			err = refusal.New(code, l.Reason, l.Path)
		}
		// Wrapped, as the library returns the error of its transport.
		if got := RefusalKindOf(fmt.Errorf("audit: emit: %w", err)); got != l.Kind {
			t.Errorf("%s %q %q: %s, want %s", l.Code, l.Reason, l.Path, got, l.Kind)
		}
	}
	if got := RefusalKindOf(nil); got != "" {
		t.Errorf("nil: %s", got)
	}
	if got := RefusalKindOf(errors.New("connection reset")); got != KindNoAnswer {
		t.Errorf("a plain error: %s", got)
	}
}

// A server that resets the connection in the middle of a call gives no answer, whatever code the client makes of it.
func TestAResetConnectionIsNoAnswer(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		if tcp, ok := c.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0) // a reset, not a close
		}
		_ = c.Close()
	}))
	defer s.Close()
	cl := emitterv1alpha1connect.NewEmitterServiceClient(s.Client(), s.URL)
	_, err := cl.Emit(context.Background(), connect.NewRequest(&pb.EmitRequest{}))
	if got := RefusalKindOf(err); got != KindNoAnswer {
		t.Fatalf("%v: %s", err, got)
	}
}

// Over HTTP/2 a stream that the server resets arrives as internal, without a reason: no answer, too.
func TestAResetStreamIsNoAnswer(t *testing.T) {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		panic(http.ErrAbortHandler) // resets the stream, and logs nothing
	}))
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	cl := emitterv1alpha1connect.NewEmitterServiceClient(s.Client(), s.URL)
	_, err := cl.Emit(context.Background(), connect.NewRequest(&pb.EmitRequest{}))
	if code := connect.CodeOf(err); code != connect.CodeInternal {
		t.Fatalf("%v: code %s, not internal", err, code)
	}
	if got := RefusalKindOf(err); got != KindNoAnswer {
		t.Fatalf("%v: %s", err, got)
	}
}

// verifies: REQ-AUDIT-372
//
// The reasons of the table in the header of the contract are the reasons of the file: a new one without a kind fails here.
func TestEveryReasonOfTheContractHasAKind(t *testing.T) {
	proto, err := os.ReadFile("proto/audit/emitter/v1alpha1/emitter.proto")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile(`(?m)^//   (?:[a-z_]+|\(the code of the cause\)) +([a-z_]+)(?: |$)`)
	contract := map[string]bool{}
	for _, m := range row.FindAllStringSubmatch(string(proto), -1) {
		contract[m[1]] = true
	}
	file := map[string]bool{}
	for _, l := range readKinds(t) {
		if l.Reason != "" && !l.Unknown {
			file[l.Reason] = true
		}
	}
	got, want := slices.Sorted(maps.Keys(file)), slices.Sorted(maps.Keys(contract))
	if len(want) < 10 || !slices.Equal(got, want) {
		t.Fatalf("the reasons of the file %v\nthe reasons of the contract %v", got, want)
	}
}
