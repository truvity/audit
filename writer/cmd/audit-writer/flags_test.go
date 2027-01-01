package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

// The usage text of a wrong flag is written without a panic: the flag package calls String on a zero value of every flag's type.
func TestTheUsageTextHoldsNoPanic(t *testing.T) {
	for _, cmd := range []string{"serve", "check", "try"} {
		var stderr bytes.Buffer
		if code := run(context.Background(), []string{cmd, "--no-such-flag"}, io.Discard, &stderr); code != exitUsage {
			t.Fatalf("%s: exit %d:\n%s", cmd, code, stderr.String())
		}
		if out := stderr.String(); !strings.Contains(out, "-workload-emitters") || strings.Contains(out, "panic calling") {
			t.Fatalf("%s:\n%s", cmd, out)
		}
	}
}
