package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	atoomseal "atoom.id/blocks/seal"

	"github.com/truvity/audit/seal"
)

var (
	sealRuleExpr  = regexp.MustCompile(`(?m)^\s*expr: '(.*)'$`)
	sealRuleField = regexp.MustCompile(`\((\w+):="([^"]+)" or ` + "`([^`]+)`" + `\)`)
)

// The alert rule on the seal host's log selects the line that observe writes for an untrusted wrap, both as the field a
// collector parses out of it and as its raw text, and no line of another event. A renamed field or action fails here, so it
// does not silence an installation's alert.
func TestTheLogAlertSelectsTheLineTheSealHostLogs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "alerts", "seal-logs.vmalert.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	exprs := sealRuleExpr.FindAllStringSubmatch(string(data), -1)
	if len(exprs) != 1 {
		t.Fatalf("the file has %d log alerts and this test makes the line of 1", len(exprs))
	}
	rule := sealRuleField.FindStringSubmatch(exprs[0][1])
	if rule == nil {
		t.Fatalf("the rule does not name a field and a raw text: %s", exprs[0][1])
	}
	field, value, raw := rule[1], rule[2], rule[3]

	// The line is written by the handler that the program sets.
	program, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(program, []byte("slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))")) {
		t.Fatal("main.go no longer logs JSON: the rule and this test read JSON lines")
	}
	logged := func(action string) string {
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
		defer slog.SetDefault(prev)
		observe(context.Background(), atoomseal.Event{Action: action, Purpose: seal.PurposeEvidence}, seal.Callers{})
		return buf.String()
	}
	selects := func(line string) (parsed, text bool) {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("not a JSON line: %q: %v", line, err)
		}
		return fields[field] == value, strings.Contains(line, raw)
	}

	line := logged(atoomseal.EventUntrusted)
	if parsed, text := selects(line); !parsed || !text {
		t.Errorf("the rule does not select the line (field %t, text %t):\nrule: %s\nline: %s", parsed, text, exprs[0][1], line)
	}
	for _, other := range []string{atoomseal.EventMake, atoomseal.EventUnwrap, atoomseal.EventRefuse, atoomseal.EventWarning} {
		if parsed, text := selects(logged(other)); parsed || text {
			t.Errorf("the rule selects the event %s", other)
		}
	}
}
