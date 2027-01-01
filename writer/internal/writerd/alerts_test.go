package writerd

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// bootLogger is the default logger as the program has it: audit-writer sets no handler of its own, and TestMain replaces
// the default only after this variable is read.
var bootLogger = slog.Default()

// productionLog returns the lines that emit makes the writer log, in the form audit-writer writes them.
func productionLog(t *testing.T, emit func()) string {
	t.Helper()
	var buf bytes.Buffer
	prev, out, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(bootLogger)
	log.SetOutput(&buf)
	log.SetFlags(log.LstdFlags)
	defer func() {
		slog.SetDefault(prev)
		log.SetOutput(out)
		log.SetFlags(flags)
	}()
	emit()
	return buf.String()
}

// logRules reads the expressions of the log alerts by name. It reads the file as text: each `expr` is on one line.
func logRules(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "alerts", "writer-logs.vmalert.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]string{}
	var name string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "- alert: "); ok {
			name = v
		}
		if v, ok := strings.CutPrefix(line, "expr: "); ok && len(v) > 2 {
			switch v[0] { // the YAML quoting of the two forms the file uses
			case '\'':
				v = strings.ReplaceAll(v[1:len(v)-1], "''", "'")
			case '"':
				v = strings.ReplaceAll(v[1:len(v)-1], `\"`, `"`)
			}
			rules[name] = v
		}
	}
	return rules
}

var (
	rulePhrase  = regexp.MustCompile(`^_time:\w+ "([^"]+)"`)
	ruleExtract = regexp.MustCompile(`extract "([^"<]+)<(\w+)>`)
	ruleAtLeast = regexp.MustCompile(`filter untrusted_for:>=(\w+)`)
	ruleReason  = regexp.MustCompile(`filter reason:=(\w+)`)
)

// selects reports whether a line is one that the rule counts: it holds the rule's phrase, every value the rule takes from
// it, where the rule asks for a duration, one that is long enough, and where it asks for a reason, that one.
func selects(t *testing.T, expr, line string) bool {
	t.Helper()
	phrase := rulePhrase.FindStringSubmatch(expr)
	if phrase == nil {
		t.Fatalf("no message phrase in the rule: %s", expr)
	}
	if !strings.Contains(line, phrase[1]) {
		return false
	}
	if want := ruleReason.FindStringSubmatch(expr); want != nil && !strings.Contains(line, " reason="+want[1]+" ") {
		return false
	}
	for _, e := range ruleExtract.FindAllStringSubmatch(expr, -1) {
		_, value, ok := strings.Cut(line, " "+e[1])
		if !ok {
			return false
		}
		if want := ruleAtLeast.FindStringSubmatch(expr); want != nil && e[2] == "untrusted_for" {
			got, err := time.ParseDuration(strings.TrimSpace(value))
			least, err2 := time.ParseDuration(want[1])
			if err != nil || err2 != nil || got < least {
				return false
			}
		}
	}
	return true
}

// The alert rules of deploy/alerts select on the writer's log. This holds each to the lines the writer really logs, so that
// a message or a field that is renamed here does not silence an installation's alert.
func TestTheLogAlertsSelectTheLinesTheWriterLogs(t *testing.T) {
	clk := &testClock{t: windowStart}
	e := newEnv(t)
	e.cfg.Now, e.cfg.Mono = clk.now, clk.mono
	s := e.direct(t)
	em := emitterAt(t, clk.now)
	clk.jump(windowStart.Add(-15 * day))
	tooOld := messageAt(t, em, "acme", clk.now())
	clk.jump(windowStart)

	e.key.erase("gone")
	ofErased := messageAt(t, em, "gone", clk.now())

	made := map[string]string{
		"AuditMessageRefused":       productionLog(t, func() { process(t, s, tooOld) }),
		"AuditStreamMessageDropped": droppedLine(t),
		"AuditErasedTenantRefused":  productionLog(t, func() { process(t, s, ofErased) }),
		"AuditWriterLosesLease": productionLog(t, func() {
			(&lease{renew: time.Second}).keep(context.Background(), func(error) {}) // it holds nothing: lost at once
		}),
		"AuditWriterClockNotTrusted": productionLog(t, func() {
			g := &Server{}
			g.noteTrust(clockTrust{false, whyUnsynchronised}, 0)
			g.noteTrust(clockTrust{false, whyUnsynchronised}, 30*time.Minute)
		}),
		"AuditWriterStateLarge": productionLog(t, func() {
			st := newWriterState(newEnv(t).writer().blob) // an empty store of its own: the state is put for the first time
			doc := stateDoc{Format: stateFormat, Logs: map[string]logSize{}}
			for i := range 30_000 { // about 1.7 MB: over half of the limit
				doc.Segs = append(doc.Segs, segRef{B: int64(i), N: 1, H: strings.Repeat("a", 32)})
			}
			if err := st.commit(context.Background(), st.blob, doc); err != nil {
				t.Fatal(err)
			}
		}),
	}

	rules := logRules(t)
	if len(rules) != len(made) {
		t.Fatalf("the file has %d log alerts and this test makes the lines of %d: %v", len(rules), len(made), rules)
	}
	for name, logged := range made {
		expr, ok := rules[name]
		if !ok {
			t.Fatalf("no rule %s", name)
		}
		var found bool
		for line := range strings.Lines(logged) {
			found = found || selects(t, expr, strings.TrimSuffix(line, "\n"))
		}
		if !found {
			t.Errorf("%s selects nothing of what the writer logged:\nrule: %s\nlog:\n%s", name, expr, logged)
		}
	}

	// The values the first rule groups by are on the line.
	for _, want := range []string{" ERROR ", " reason=stale ", " emitter=key@dev "} {
		if !strings.Contains(made["AuditMessageRefused"], want) {
			t.Errorf("missing %q in: %s", want, made["AuditMessageRefused"])
		}
	}

	// The rule of erased tenants counts no other refusal.
	for line := range strings.Lines(made["AuditMessageRefused"]) {
		if selects(t, rules["AuditErasedTenantRefused"], strings.TrimSuffix(line, "\n")) {
			t.Errorf("the alert of erased tenants counts another reason: %s", line)
		}
	}

	// A clock that is not trusted for less than the rule's time does not count.
	short := productionLog(t, func() {
		g := &Server{}
		g.noteTrust(clockTrust{false, whyUnsynchronised}, 0)
		g.noteTrust(clockTrust{false, whyUnsynchronised}, 20*time.Minute)
	})
	for line := range strings.Lines(short) {
		if selects(t, rules["AuditWriterClockNotTrusted"], strings.TrimSuffix(line, "\n")) {
			t.Errorf("the clock alert counts a clock of 20 minutes: %s", line)
		}
	}
}

// The rules read plain text lines: the values are taken from the message line. A handler set by the program would change
// that form, and the rules and the test above would have to change with it.
func TestTheWriterProgramSetsNoLogHandler(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "cmd", "audit-writer", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f) //nolint:gosec // a source file of this module
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("slog.SetDefault")) || bytes.Contains(data, []byte("log.SetFlags")) {
			t.Errorf("%s changes the log's form: the rules of deploy/alerts read the default one", f)
		}
	}
}
