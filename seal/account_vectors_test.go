package seal_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/truvity/audit/seal"
)

// The cases that the receiver's copy of ParseAccount runs too (receiver/internal/receiverd).
func TestParseAccountVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/account-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Accept []string          `json:"accept"`
		Reject map[string]string `json:"reject"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Accept) == 0 || len(v.Reject) == 0 {
		t.Fatal("no cases")
	}
	for _, s := range v.Accept {
		if got, err := seal.ParseAccount(s); err != nil || got != s {
			t.Errorf("%s: %q, %v", s, got, err)
		}
	}
	for s, want := range v.Reject {
		if _, err := seal.ParseAccount(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", s, err, want)
		}
	}
}
