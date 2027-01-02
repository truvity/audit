package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goWriterLog is a log the writer itself made (writer/internal/writerd, fixture_test.go).
const goWriterLog = "../../internal/writerd/testdata/go-writer"

func verifyRun(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), append([]string{"verify"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

// verifies: REQ-AUDIT-408, REQ-AUDIT-409
func TestVerifyGood(t *testing.T) {
	key := filepath.Join(goWriterLog, "vkey")
	code, out, errOut := verifyRun("--key-file", key, filepath.Join(goWriterLog, "audit", "main"))
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if !strings.HasPrefix(out, "ok: ") || !strings.Contains(out, ", 44 entries, root ") || !strings.HasSuffix(out, ", 5 checkpoints\n") ||
		strings.Count(out, "\n") != 1 {
		t.Fatalf("stdout %q", out)
	}
}

// A refusal is one line on stderr with the reason and the file, and nothing of the content of a record.
//
// verifies: REQ-AUDIT-408, REQ-AUDIT-410
func TestVerifyRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(goWriterLog, "audit", "main"))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "tile", "entries", "000.p", "44")
	b, err := os.ReadFile(p) //nolint:gosec // a test file
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-2] ^= 1
	if err := os.WriteFile(p, b, 0o600); err != nil { //nolint:gosec // a test file
		t.Fatal(err)
	}
	code, out, errOut := verifyRun("--key-file", filepath.Join(goWriterLog, "vkey"), dir)
	if code != exitFailure || out != "" || errOut != "audit-writer verify: refused: tile/entries/000.p/44.entry\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// verifies: REQ-AUDIT-408
func TestVerifyUsageAndFailures(t *testing.T) {
	key := filepath.Join(goWriterLog, "vkey")
	dir := filepath.Join(goWriterLog, "audit", "main")
	vkey, err := os.ReadFile(key) //nolint:gosec // a test fixture
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		args []string
		want int
	}{
		"the key as text": {[]string{"--key", strings.TrimSpace(string(vkey)), dir}, exitOK},
		"no key":          {[]string{dir}, exitUsage},
		"two keys":        {[]string{"--key", "a", "--key-file", key, dir}, exitUsage},
		"no directory":    {[]string{"--key-file", key}, exitUsage},
		"flag after":      {[]string{dir, "--key-file", key}, exitUsage},
		"a bad key":       {[]string{"--key", "name+00000000+AAAA", dir}, exitUsage},
		"an unknown flag": {[]string{"--nope", dir}, exitUsage},
		"help":            {[]string{"--help"}, exitUsage},
		"no key file":     {[]string{"--key-file", filepath.Join(t.TempDir(), "none"), dir}, exitFailure},
		"not a directory": {[]string{"--key-file", key, key}, exitFailure},
		"an empty place":  {[]string{"--key-file", key, t.TempDir()}, exitFailure},
		"another origin":  {[]string{"--key-file", key, "--origin", "example.com/other", dir}, exitFailure},
	} {
		t.Run(name, func(t *testing.T) {
			if code, _, errOut := verifyRun(c.args...); code != c.want {
				t.Fatalf("exit %d, want %d; stderr %q", code, c.want, errOut)
			}
		})
	}
	_, _, help := verifyRun("--help")
	if !strings.Contains(help, "`audit verify` has until the program audit exists") {
		t.Fatalf("help %q", help)
	}
}

// A copy whose tiles are older than its checkpoint says that a file is missing and how to copy; one whose tiles are newer
// verifies and says that the later entries were not checked.
//
// verifies: REQ-AUDIT-408, REQ-AUDIT-411
func TestVerifyACopyOfALogThatIsBeingWritten(t *testing.T) {
	key := filepath.Join(goWriterLog, "vkey")
	copied := func() string {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(goWriterLog, "audit", "main"))); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	dir := copied()
	for _, p := range []string{"tile/entries/000.p/44", "tile/0/000.p/44"} {
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
			t.Fatal(err)
		}
	}
	code, _, errOut := verifyRun("--key-file", key, dir)
	if code != exitFailure || !strings.Contains(errOut, ".p/44.missing: ") ||
		!strings.HasSuffix(errOut, "copy the log again: checkpoints first, then the tiles\n") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}

	// The checkpoint and the history of 33 entries, the tiles of 44.
	dir = copied()
	old, err := os.ReadFile(filepath.Join(dir, "checkpoints", "33")) //nolint:gosec // a test file
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "checkpoint"), old, 0o600); err != nil { //nolint:gosec // a test file
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "checkpoints", "44")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := verifyRun("--key-file", key, dir)
	if code != exitOK || !strings.Contains(out, ", 33 entries, ") || !strings.HasSuffix(out, "(the copy holds later entries, which were not checked)\n") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}
