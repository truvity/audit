package main

import (
	"strings"
	"testing"
)

// The usage text of a wrong flag is written without a panic: the flag package calls String on a zero value of every flag's type.
func TestTheUsageTextHoldsNoPanic(t *testing.T) {
	code, out := runArgs(t, "render", "--no-such-flag")
	if code != exitUsage || !strings.Contains(out, "-seq") || strings.Contains(out, "panic calling") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}
