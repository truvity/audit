package main

// The records of an operator's command (record 0051): one before anything is opened, stored durably or nothing is opened, and one
// with the outcome. They go to the log of the operator project, sent by this process as the component audit-seal of the product
// audit. The person is a pseudonym and the subject of the record; the actor is the command.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	audit "github.com/truvity/audit/emitter"
)

const (
	operatorProduct   = "audit"
	operatorComponent = "audit-seal"

	actionOpen         = "operator.open"
	actionOpenResult   = "operator.open.result"
	actionRewrap       = "operator.rewrap"
	actionRewrapResult = "operator.rewrap.result"

	// The outcomes of a command.
	outcomeOpened    = "opened"
	outcomeRewrapped = "rewrapped"
	outcomeRefused   = "refused"
	outcomeFailed    = "failed"

	// recordTimeout bounds the sending of one record.
	recordTimeout = 30 * time.Second
)

// operatorActions are the actions of the operator log, with the activity of each.
var operatorActions = []struct{ name, activity string }{
	{actionOpen, "Open"}, {actionOpenResult, "Open"}, {actionRewrap, "Rewrap"}, {actionRewrapResult, "Rewrap"},
}

// operatorSchemas are the schemas of the product object of each action: closed, so that nothing but these members is ever stored.
func operatorSchemas() map[string]string {
	const (
		word   = `{"type":"string","maxLength":64,"pattern":"^[a-z][a-z0-9_.-]{0,63}$"}`
		name   = `{"type":"string","maxLength":128,"pattern":"^[a-z0-9._-]{1,128}$"}`
		ticket = `{"type":"string","maxLength":32,"pattern":"^([A-Za-z][A-Za-z0-9]{0,15}-|)[0-9]{1,12}$"}`
		id     = `{"type":"string","maxLength":36,"pattern":"^[0-9a-f-]{36}$"}`
		count  = `{"type":"integer","minimum":0,"maximum":9007199254740991}`
		labels = `{"type":"array","maxItems":64,"items":{"type":"string","maxLength":52,"pattern":"^[a-z2-7]{52}$"}}`
		flagv  = `{"type":"boolean"}`
	)
	object := func(required string, members ...string) string {
		return `{"type":"object","required":["unmapped"],"properties":{"unmapped":{"type":"object","required":["audit"],` +
			`"additionalProperties":false,"properties":{"audit":{"type":"object","additionalProperties":false,"required":[` + required +
			`],"properties":{` + strings.Join(members, ",") + `}}}}}}`
	}
	m := func(n, s string) string { return `"` + n + `":` + s }
	why := []string{m("reason", `{"enum":["fault","audit_question","data_subject_request","drill"]}`), m("ticket", ticket)}
	return map[string]string{
		audit.DefsName: `{}`,
		actionOpen + ".schema.json": object(`"reason","ticket","project","kind","log","number"`,
			append(why, m("project", name), m("kind", word), m("log", name), m("number", count))...),
		actionOpenResult + ".schema.json": object(`"request_id","outcome"`,
			m("request_id", id), m("outcome", `{"enum":["opened","refused","failed"]}`), m("agrees", flagv), m("uid", id)),
		actionRewrap + ".schema.json": object(`"reason","ticket","recipients","removed","keys"`,
			append(why, m("recipients", labels), m("removed", labels), m("keys", count))...),
		actionRewrapResult + ".schema.json": object(`"request_id","outcome"`,
			m("request_id", id), m("outcome", `{"enum":["rewrapped","refused","failed"]}`), m("written", count), m("deleted", count), m("left", count)),
	}
}

func operatorTable() (*audit.Table, error) {
	rows := make([]audit.Row, 0, len(operatorActions))
	for _, a := range operatorActions {
		rows = append(rows, audit.Row{Name: a.name, Component: operatorComponent, Class: 6003,
			Activities: []audit.Activity{{ID: 99, Name: a.activity}}, Outcomes: []audit.Status{audit.StatusSuccess, audit.StatusFailure}})
	}
	return audit.NewTable(rows, operatorSchemas())
}

// Mac is the emitter's pseudonym key host: the installation's seal host.
func (m sealMac) Mac(ctx context.Context, r audit.MacRequest) ([]byte, error) {
	epoch, err := strconv.ParseUint(r.Epoch, 10, 32)
	if err != nil {
		return nil, errors.New("the epoch is not a month")
	}
	res, err := m.c.Mac(ctx, sealMacRequest(r.Purpose, r.Tenant, r.Label, r.Input, uint32(epoch)))
	if err != nil {
		return nil, fmt.Errorf("the seal host gives no pseudonym: %w", err)
	}
	return res.Msg.GetMac(), nil
}

// releaseForm is a semantic version, which a record names its product's release by.
var releaseForm = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// recordRelease is the release of this build as a record names it; a build without one is 0.0.0-devel.
func recordRelease() string {
	v := strings.TrimPrefix(versionString(), "v")
	if releaseForm.MatchString(v) {
		return v
	}
	return "0.0.0-devel"
}

// operatorLog sends the two records of one start of a command.
type operatorLog struct {
	e     *audit.Emitter
	who   string
	first string // the message id of the first record, which the second names
	stops []func()
}

// openOperatorLog names the person from the platform's sign-in and reaches the queue of the operator project and the seal host.
func openOperatorLog(ctx context.Context, s operatorSettings) (*operatorLog, error) {
	if err := s.recordProblems(); err != nil {
		return nil, err
	}
	who, err := whoRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("who runs the command: %w", err)
	}
	host, stopHost, err := hostClient(s)
	if err != nil {
		return nil, err
	}
	queue, stopQueue, err := operatorQueue(ctx, s, audit.SenderName(operatorComponent, s.Scope))
	if err != nil {
		stopHost()
		return nil, err
	}
	l := &operatorLog{who: who, stops: []func(){stopHost, stopQueue}}
	table, err := operatorTable()
	if err == nil {
		l.e, err = audit.New(audit.Config{
			Product: operatorProduct, Release: recordRelease(), Scope: s.Scope, Component: operatorComponent, Table: table,
			Transport: queue, Pseudonyms: &audit.Pseudonyms{Mac: sealMac{host}, Label: s.PseudonymLabel},
		})
	}
	if err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

func (l *operatorLog) close() {
	for _, s := range l.stops {
		s()
	}
}

// send sends one record and returns when the queue holds it durably.
func (l *operatorLog) send(ctx context.Context, action, activity, id string, status audit.Status, code string, object map[string]any) error {
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	return l.e.EmitBlocking(ctx, audit.Event{
		Action: audit.Action{Name: action, ClassUID: 6003, ActivityID: 99, ActivityName: activity}, Status: status, StatusCode: code,
		Subject: &audit.Subject{Kind: "person", Value: l.who}, Caller: operatorComponent, Operation: strings.ToLower(activity),
		ProductObject: object, MessageID: id,
	})
}

// request sends the first record. Nothing may be opened unless it returns nil.
func (l *operatorLog) request(ctx context.Context, action, activity string, object map[string]any) error {
	id := audit.NewUUIDv7(time.Now())
	if err := l.send(ctx, action, activity, id, audit.StatusSuccess, "", object); err != nil {
		return fmt.Errorf("the record of this command could not be stored, so nothing is opened: %w", err)
	}
	l.first = id
	return nil
}

// result sends the second record, also when the command was interrupted. code is the closed word of a refusal or a failure, which an
// outcome that was reached in part carries too.
func (l *operatorLog) result(ctx context.Context, action, activity, outcome, code string, more map[string]any) error {
	object := map[string]any{"request_id": l.first, "outcome": outcome}
	for k, v := range more {
		object[k] = v
	}
	status := audit.StatusSuccess
	if outcome == outcomeRefused || outcome == outcomeFailed || code != "" {
		status = audit.StatusFailure
	}
	if err := l.send(context.WithoutCancel(ctx), action, activity, audit.NewUUIDv7(time.Now()), status, code, object); err != nil {
		return fmt.Errorf("the record of the outcome could not be stored (the first record %s is): %w", l.first, err)
	}
	return nil
}

// operatorCatalogue prints the payload of the operator project's AuditCatalogue, which its writer needs to take these records.
func operatorCatalogue(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit-seal operator-catalogue", flag.ContinueOnError)
	fs.SetOutput(stderr)
	release := fs.String("release", recordRelease(), "the release the catalogue says it came from")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || !releaseForm.MatchString(*release) {
		_, _ = fmt.Fprintln(stderr, "audit-seal operator-catalogue: --release is X.Y.Z, and there are no arguments")
		return 2
	}
	type schema struct {
		Name string `json:"name"`
		JSON string `json:"json"`
	}
	files := operatorSchemas()
	schemas := []schema{{audit.DefsName, files[audit.DefsName]}}
	var actions []string
	for _, a := range operatorActions {
		actions = append(actions, a.name)
		schemas = append(schemas, schema{a.name + ".schema.json", files[a.name+".schema.json"]})
	}
	out, err := json.MarshalIndent(map[string]any{"default": map[string]any{
		"release": *release, "policy": audit.PolicyVersion, "actions": actions, "schemas": schemas,
	}}, "", "  ")
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-seal operator-catalogue:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, string(out))
	return 0
}
