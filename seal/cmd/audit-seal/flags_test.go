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
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"serve", "--no-such-flag"}, io.Discard, &stderr); code != 2 {
		t.Fatalf("exit %d:\n%s", code, stderr.String())
	}
	if out := stderr.String(); !strings.Contains(out, "-caller") || strings.Contains(out, "panic calling") {
		t.Fatalf("%s", out)
	}
}
