package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// The pages of docs/examples run as they are written. A "sh" block that a "text" block and the words "Exit status: N." follow
// is a run: its output and its exit status are exactly those. A "sh" block without them prepares, and runs before every later
// run of its page. Each run starts in a fresh folder.
var (
	pageBlock = regexp.MustCompile("(?ms)^```sh\n(.*?)^```\n")
	pageRun   = regexp.MustCompile("(?s)^\n```text\n(.*?\n)```\n\nExit status: ([0-9]+)\\.")
)

func TestTheExamplePagesSayWhatTheProgramSays(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the examples use GNU date and base64")
	}
	for _, tool := range []string{"bash", "jq", "base64", "od", "dd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not there")
		}
	}
	bin := buildWriter(t)
	path := "PATH=" + filepath.Dir(bin) + string(os.PathListSeparator) + os.Getenv("PATH")
	for _, page := range []struct {
		file string
		// from is the folder whose copy the commands run in; empty for an empty folder.
		from string
		runs int
	}{
		{"a-record.md", "", 2},
		{"a-log.md", "log", 3},
	} {
		t.Run(page.file, func(t *testing.T) {
			const examples = "../../../docs/examples"
			b, err := os.ReadFile(filepath.Join(examples, page.file)) //nolint:gosec // the repository's own page
			if err != nil {
				t.Fatal(err)
			}
			text := string(b)
			prepare, runs := "", 0
			for _, at := range pageBlock.FindAllStringSubmatchIndex(text, -1) {
				script := text[at[2]:at[3]]
				m := pageRun.FindStringSubmatch(text[at[1]:])
				if m == nil {
					prepare += script
					continue
				}
				runs++
				dir := t.TempDir()
				if page.from != "" {
					if err := os.CopyFS(dir, os.DirFS(filepath.Join(examples, page.from))); err != nil {
						t.Fatal(err)
					}
				}
				cmd := exec.Command("bash", "-euo", "pipefail", "-c", prepare+script) //nolint:gosec // the repository's own page
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), path)
				out, err := cmd.CombinedOutput()
				code := 0
				var exit *exec.ExitError
				if errors.As(err, &exit) {
					code = exit.ExitCode()
				} else if err != nil {
					t.Fatal(err)
				}
				if want, _ := strconv.Atoi(m[2]); code != want || string(out) != m[1] {
					t.Errorf("%s: exit %d and output:\n%s\nthe page says exit %d and:\n%s", strings.TrimSpace(script), code, out, want, m[1])
				}
			}
			if runs != page.runs {
				t.Fatalf("the page has %d runs with an answer, want %d", runs, page.runs)
			}
		})
	}
}
