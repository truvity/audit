package emitterblock

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/truvity/atoom/common/refusal"

	"github.com/truvity/audit/emitter"
	pb "github.com/truvity/audit/emitter/gen/audit/emitter/v1alpha1"
)

func TestFail(t *testing.T) {
	for _, c := range []struct {
		name   string
		err    error
		code   connect.Code
		reason string
		field  string
	}{
		{"a refusal of the emitter goes out as it is", refusal.New(connect.CodeInvalidArgument, "schema", "action"), connect.CodeInvalidArgument, "schema", "action"},
		{"a refusal wrapped by the emitter keeps its code and reason", fmt.Errorf("audit: emit: %w", refusal.New(connect.CodeResourceExhausted, "spool_full", "")), connect.CodeResourceExhausted, "spool_full", ""},
		{"a Connect error with no reason becomes upstream", fmt.Errorf("audit: emit: %w", connect.NewError(connect.CodeUnavailable, errors.New("dial unix /run/x.sock: refused"))), connect.CodeUnavailable, ReasonUpstream, ""},
		{"a cancelled context", fmt.Errorf("audit: pseudonym: %w", context.Canceled), connect.CodeCanceled, ReasonCanceled, ""},
		{"an expired context", fmt.Errorf("audit: pseudonym: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded, ReasonDeadline, ""},
		{"anything else is internal", errors.New("the key host said a secret"), connect.CodeInternal, ReasonInternal, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := fail(c.err)
			if connect.CodeOf(err) != c.code {
				t.Fatalf("code = %v, want %v", connect.CodeOf(err), c.code)
			}
			if r, _ := refusal.Reason(err); r != c.reason {
				t.Fatalf("reason = %q, want %q", r, c.reason)
			}
			if p, _ := refusal.FieldPath(err); p != c.field {
				t.Fatalf("field = %q, want %q", p, c.field)
			}
			if s := err.Error(); strings.Contains(s, "/run/") || strings.Contains(s, "secret") {
				t.Fatalf("the error holds text of the cause: %q", s)
			}
		})
	}
}

func TestEventOfAnUnsetEventIsTheZeroEvent(t *testing.T) {
	if got := eventOf(nil); !reflect.DeepEqual(got, emitter.Event{}) {
		t.Fatalf("eventOf(nil) = %+v", got)
	}
	if got := eventOf(&pb.Event{}); !reflect.DeepEqual(got, emitter.Event{}) {
		t.Fatalf("eventOf(empty) = %+v", got)
	}
}

func TestEventOfKeepsWhatIsSetAndWhatIsNot(t *testing.T) {
	empty := ""
	got := eventOf(&pb.Event{
		Usage:         &pb.Usage{OrganizationId: &empty},
		ProductObject: &pb.ProductObject{Members: map[string]*pb.ProductValue{"unset": {}, "none": {Kind: &pb.ProductValue_StringList{}}}},
	})
	if got.Usage == nil || got.Usage.OrganizationID == nil || *got.Usage.OrganizationID != "" {
		t.Fatalf("a set and empty organization is not a pointer to an empty string: %+v", got.Usage)
	}
	if v, ok := got.ProductObject["unset"]; !ok || v != nil {
		t.Fatalf("a value with nothing set = %#v, %v, want nil: the emitter refuses it by name", v, ok)
	}
	if v, ok := got.ProductObject["none"].([]string); !ok || v == nil || len(v) != 0 {
		t.Fatalf("an empty list = %#v, want an empty list of strings", got.ProductObject["none"])
	}
	if got := eventOf(&pb.Event{ProductObject: &pb.ProductObject{}}); got.ProductObject == nil {
		t.Fatal("an empty product object is nil")
	}
	if got := eventOf(&pb.Event{}); got.ProductObject != nil || got.Usage != nil || got.Subject != nil || got.Policy != nil || got.Entity != nil {
		t.Fatalf("an unset message became a set value: %+v", got)
	}
}

func TestDecideWrapsAnOrdinaryError(t *testing.T) {
	b := &Block{rules: RulesFunc(func(context.Context, Request) error { return errors.New("no") })}
	err := b.decide(context.Background(), Request{Op: OpEmit})
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v", connect.CodeOf(err))
	}
	if r, _ := refusal.Reason(err); r != ReasonRule {
		t.Fatalf("reason = %q", r)
	}
}
