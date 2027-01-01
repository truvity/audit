package emitter

import (
	"context"
	"strings"
	"testing"

	"atoom.id/common/refusal"
)

// A member name of the product object, or of any value that is made canonical, is the caller's own: no refusal shows it, at any
// depth and in every way a member can fail.
//
// verifies: REQ-AUDIT-343
func TestNoRefusalShowsAMemberNameOfTheCaller(t *testing.T) {
	const name = "someone-private"
	e, err := New(formConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	deep := map[string]any{"x": 1}
	for range maxDepth + 1 {
		deep = map[string]any{name: deep}
	}
	for what, v := range map[string]any{
		"a float":        1.5,
		"a large number": int64(maxSafeInt + 1),
		"a long string":  strings.Repeat("a", StringMax+1),
		"an address":     "a@example.org",
		"in a list":      []string{"a@example.org"},
		"nested":         map[string]any{name: 1.5},
		"too deep":       deep,
	} {
		t.Run(what, func(t *testing.T) {
			ev := signEvent
			ev.ProductObject = map[string]any{name: v}
			_, _, err := e.Record(context.Background(), ev)
			if p, _ := refusal.FieldPath(err); p != "unmapped.example.*" || strings.Contains(err.Error(), name) {
				t.Fatalf("path %q, error %v", p, err)
			}
		})
	}
	for what, tc := range map[string]struct {
		v    any
		path string
	}{
		"a member":            {map[string]any{name: 1.5}, "*"},
		"a member of a list":  {[]any{map[string]any{name: []any{1.5}}}, "[0].*"},
		"a list in a member":  {map[string]any{name: map[string]any{name: []string{"\xff"}}}, "*"},
		"a name not in UTF-8": {map[string]any{name: map[string]any{"\xff": 1}}, "*"},
	} {
		t.Run("canonical "+what, func(t *testing.T) {
			_, err := Canonical(tc.v)
			if p, _ := refusal.FieldPath(err); p != tc.path || strings.Contains(err.Error(), name) {
				t.Fatalf("path %q, want %q, error %v", p, tc.path, err)
			}
		})
	}
}
