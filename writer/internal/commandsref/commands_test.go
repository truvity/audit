package commandsref

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// After a change of a command or a flag, make the page again, from the writer module:
//
//	go test -count=1 ./internal/commandsref -write-commands
//
// testdata/released.txt lists what the released programs have. The page marks everything else with "comes with the next
// release", so add to that list what a release brings.
var write = flag.Bool("write-commands", false, "write docs/reference/commands.md again")

const (
	page         = "../../../docs/reference/commands.md"
	releasedList = "testdata/released.txt"
	nextRelease  = "Comes with the next release."
	// buildVersion is the version the programs are built with, so that a default that is the program's version is found.
	buildVersion = "0.0.0"
)

type program struct {
	name, module, about string
	// commands say what each command does. The names come from the program's own usage line; a command without a line here
	// fails the test.
	commands map[string]string
}

var programs = []program{
	{"audit-writer", "../..", "The writer adds the records of one project to its log. The [writer's page](../../writer/README.md) says how it works.",
		map[string]string{
			"serve":   "Runs the writer: it takes the messages of one project from the queue, adds the records to the log and has each checkpoint of the log signed.",
			"check":   "Reads what a start of `serve` reads, and writes nothing.",
			"try":     "Checks messages by the rules of the writer, and stores nothing ([example](../examples/a-record.md)).",
			"verify":  "Checks a log from a copy of its files ([example](../examples/a-log.md)).",
			"version": "Prints the version. `--version` does the same.",
		}},
	{"audit-seal", "../../../seal", "audit-seal holds the keys. It encrypts records and signs checkpoints. Its [page](../../seal/README.md) says how it works.",
		map[string]string{
			"serve":              "Runs the program that holds the keys, for the callers that you name.",
			"open":               "Opens one entry of a log, after it stored a record of who opens it and why ([the operator's commands](../../seal/README.md#the-operators-commands)).",
			"rewrap":             "Wraps the data keys again for the recipients of the reviewed settings. Without `--yes` it only shows what would change ([the operator's commands](../../seal/README.md#the-operators-commands)).",
			"key-purposes":       "Prints, as JSON, the keys that a deployment makes for audit-seal: the wrapping key and the log key.",
			"wrapping-key":       "Prints the public half of the wrapping key (PEM) to standard output, and its label to standard error. It makes no key.",
			"operator-catalogue": "Prints the catalogue of the project that takes the records of `open` and `rewrap`.",
			"version":            "Prints the version. `--version` does the same.",
		}},
	{"audit-config", "../..", "audit-config checks the configuration documents. The [writer's page](../../writer/README.md#audit-config) says how.",
		map[string]string{
			"render":  "Checks a configuration document, and writes it when you ask for that.",
			"version": "Prints the version. `--version` does the same.",
		}},
}

// noFlags are the commands that take no flag and have no usage text of their own.
var noFlags = map[string]bool{"version": true, "key-purposes": true}

var (
	usageLine = regexp.MustCompile(`^usage: \S+ (\S+)\n$`)
	flagLine  = regexp.MustCompile(`^  -([a-z0-9-]+)(?: (\S+))?$`)
	// A usage text may name the record of a decision; a page for users names none.
	record = regexp.MustCompile(`; record \d{4}| \(record \d{4}\)`)
)

type flagHelp struct{ name, value, text string }

// usageOf runs the program and returns what it says on a wrong or a help call, which it ends with the usage status.
func usageOf(t *testing.T, bin string, args ...string) string {
	t.Helper()
	out, err := exec.Command(bin, args...).CombinedOutput() //nolint:gosec // a program the test built
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("%s %v: %v, want exit status 2:\n%s", bin, args, err, out)
	}
	return string(out)
}

// parseHelp splits a help text into what stands before the flags and the flags.
func parseHelp(t *testing.T, help string) (before string, flags []flagHelp) {
	t.Helper()
	for line := range strings.Lines(help) {
		line = strings.TrimSuffix(line, "\n")
		if m := flagLine.FindStringSubmatch(line); m != nil {
			flags = append(flags, flagHelp{name: m[1], value: m[2]})
			continue
		}
		if len(flags) == 0 {
			if !strings.HasPrefix(line, "Usage of ") {
				before += line + "\n"
			}
			continue
		}
		text, ok := strings.CutPrefix(line, "    \t")
		if !ok {
			t.Fatalf("a line of a help text that this test does not read: %q", line)
		}
		f := &flags[len(flags)-1]
		f.text = strings.TrimSpace(f.text + " " + text)
	}
	return strings.TrimSpace(before), flags
}

// cell makes a usage text safe in a cell of a Markdown table.
func cell(s string) string {
	s = record.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, `(default "`+buildVersion+`")`, "(default: the version of the program)")
	s = strings.NewReplacer(`<`, `\<`, `|`, `\|`, `*`, `\*`).Replace(s)
	// A form of an address is no address: without code marks a reader of Markdown makes a link of it.
	return strings.ReplaceAll(s, "https://HOST:PORT", "`https://HOST:PORT`")
}

func TestTheCommandsPageSaysWhatTheProgramsSay(t *testing.T) {
	list, err := os.ReadFile(releasedList)
	if err != nil {
		t.Fatal(err)
	}
	released := map[string]bool{}
	for line := range strings.Lines(string(list)) {
		released[strings.TrimSpace(line)] = true
	}

	var b strings.Builder
	b.WriteString("# Commands and flags\n\n" +
		"This page lists every command and flag of the three programs of audit: `audit-writer`, `audit-seal` and `audit-config`. " +
		"It is made from the help texts of the programs, and a test keeps it equal to them.\n\n" +
		"What a released version does not have yet is marked \"comes with the next release\". " +
		"`PROGRAM COMMAND -h` prints the help text of a command. The settings of the programs are these flags.\n" +
		"<!-- Made by writer/internal/commandsref. Do not edit: run go test ./internal/commandsref -write-commands in writer/. -->\n")

	dir := t.TempDir()
	for _, p := range programs {
		bin := filepath.Join(dir, p.name)
		build := exec.Command("go", "build", "-buildvcs=false", "-ldflags", "-X main.version="+buildVersion, "-o", bin, "./cmd/"+p.name) //nolint:gosec // the programs of this repository
		build.Dir = p.module
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("go build %s: %v\n%s", p.name, err, out)
		}
		m := usageLine.FindStringSubmatch(usageOf(t, bin))
		if m == nil {
			t.Fatalf("%s: no usage line", p.name)
		}
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", p.name, p.about)
		tables := map[string]string{} // a table of flags to the first command that has it
		for _, c := range strings.Split(m[1], "|") {
			about, ok := p.commands[c]
			if !ok {
				t.Fatalf("%s %s: say in this test what the command does", p.name, c)
			}
			fmt.Fprintf(&b, "\n### %s %s\n\n", p.name, c)
			isReleased := released[p.name+" "+c]
			if !isReleased {
				fmt.Fprintf(&b, "**%s**\n\n", nextRelease)
			}
			fmt.Fprintf(&b, "%s\n", about)
			if noFlags[c] {
				b.WriteString("\nNo flags.\n")
				continue
			}
			before, flags := parseHelp(t, usageOf(t, bin, c, "-h"))
			if before != "" {
				fmt.Fprintf(&b, "\n```text\n%s\n```\n", before)
			}
			if len(flags) == 0 {
				t.Fatalf("%s %s: no flags in its help", p.name, c)
			}
			table := "\n| Flag | What it does |\n|---|---|\n"
			for _, f := range flags {
				name := strings.TrimSpace("--" + f.name + " " + f.value)
				text := cell(f.text)
				// A command that is new as a whole is marked once, above.
				if isReleased && !released[p.name+" "+c+" --"+f.name] {
					text += " **" + nextRelease + "**"
				}
				table += fmt.Sprintf("| `%s` | %s |\n", name, text)
			}
			if first, ok := tables[table]; ok {
				fmt.Fprintf(&b, "\nThe flags are those of [`%s`](#%s-%s).\n", first, p.name, first)
				continue
			}
			tables[table] = c
			b.WriteString(table)
		}
	}

	got := b.String()
	if left := regexp.MustCompile(`\brecord \d{4}`).FindString(got); left != "" {
		t.Fatalf("the page names %q: extend the expression that takes the records out", left)
	}
	if *write {
		if err := os.WriteFile(page, []byte(got), 0o644); err != nil { //nolint:gosec // a page of the repository
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		old, now := strings.Split(string(want), "\n"), strings.Split(got, "\n")
		i := 0
		for i < len(old) && i < len(now) && old[i] == now[i] {
			i++
		}
		line := func(l []string) string {
			if i < len(l) {
				return l[i]
			}
			return "(the end)"
		}
		t.Fatalf("docs/reference/commands.md differs from the programs, first at line %d:\npage:     %s\nprograms: %s\n"+
			"make it again: go test -count=1 ./internal/commandsref -write-commands", i+1, line(old), line(now))
	}
}
