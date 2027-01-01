package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"

	audit "github.com/truvity/audit/emitter"
)

const (
	tryAction = "example.thing.create"
	tryMeter  = "example.things"
	// tryCustomer and tryTenant are values of the records: no output may hold them.
	tryCustomer = "customer-7f3a"
	tryTenant   = "tenant-9b2c"
)

// tryDocuments are the documents of a metered project whose schema closes the product object.
func tryDocuments(t *testing.T) *docs {
	t.Helper()
	d := newDocs(t)
	al := auditLogItem()
	al["logs"] = append(al["logs"].([]any),
		map[string]any{"kind": "usage", "id": "main", "origin": "audit.example.com/dev/example/usage/main", "retention_days": 400})
	d.put(t, "AuditLog", al, 1)
	cat := catalogueItem()
	cat["action_meters"] = []any{map[string]any{"action": tryAction, "meters": []string{tryMeter}}}
	cat["schemas"] = []any{
		map[string]any{"name": "defs.schema.json", "json": `{"$defs":{}}`},
		map[string]any{"name": tryAction + ".schema.json", "json": `{"type":"object","properties":{"unmapped":{"type":"object",` +
			`"properties":{"example":{"type":"object","additionalProperties":false,"properties":{"region":{"type":"string"}}}}}}}`},
	}
	d.put(t, "AuditCatalogue", cat, 1)
	d.putMeters(t, map[string]any{tryMeter: map[string]any{"name": tryMeter, "unit": "things", "kind": "count"}}, 1)
	return d
}

// noTransport is the transport the emitter library requires; Message, which the tests use, never calls it.
type noTransport struct {
	transportv1alpha1connect.TransportServiceClient
}

type product struct {
	name, release string
	age           time.Duration
	region        string         // a member the schema takes
	extra         map[string]any // members it does not
	meter         string         // a use of this meter; none when empty
	original      string         // the original_id of a repair; none when empty
}

// delivery is a message of the real Go emitter as one line of the input, with the sender name given.
func delivery(t *testing.T, p product, sender string) string {
	t.Helper()
	if p.name == "" {
		p.name = "example"
	}
	if p.release == "" {
		p.release = "1.4.0"
	}
	table, err := audit.NewTable(
		[]audit.Row{{Name: tryAction, Component: "key", Class: 6003, Activities: []audit.Activity{{ID: 99, Name: "Create"}},
			Outcomes: []audit.Status{audit.StatusSuccess}, Meters: []audit.Meter{
				{Name: tryMeter, Unit: "things", Kind: audit.MeterCount}, {Name: "example.other", Unit: "things", Kind: audit.MeterCount}}}},
		map[string]string{audit.DefsName: `{}`, tryAction + ".schema.json": `{"type":"object"}`})
	if err != nil {
		t.Fatal(err)
	}
	em, err := audit.New(audit.Config{Product: p.name, Component: "key", Scope: "dev", Release: p.release, Transport: noTransport{},
		Table: table, Now: func() time.Time { return time.Now().Add(-p.age) }})
	if err != nil {
		t.Fatal(err)
	}
	ev := audit.Event{Action: audit.Action{Name: tryAction, ClassUID: 6003, ActivityID: 99, ActivityName: "Create"},
		Status: audit.StatusSuccess, Tenant: tryTenant, Caller: "signer", Operation: "Create", ProductObject: map[string]any{},
		OriginalID: p.original}
	if p.region != "" {
		ev.ProductObject["region"] = p.region
	}
	for k, v := range p.extra {
		ev.ProductObject[k] = v
	}
	if p.meter != "" {
		ev.Usage = &audit.Usage{CustomerID: tryCustomer, ProductID: "prod-1", Uses: []audit.Use{{Meter: p.meter, Amount: 1}}}
	}
	payload, id, err := em.Message(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	return line(t, sender, id, payload)
}

// line is a delivery as a product writes it: the contract's Delivery in the JSON mapping of protobuf.
func line(t *testing.T, sender, id string, payload []byte) string {
	t.Helper()
	b, err := protojson.Marshal(&transportv1alpha1.Delivery{DeliveryId: 1, Emitter: sender,
		Message: &transportv1alpha1.Message{Id: id, Payload: payload}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func tryArgs(d *docs, more ...string) []string {
	return append([]string{"--project", "example", "--scope", "dev", "--config-dir", filepath.Join(d.dir, "c")}, more...)
}

func try(t *testing.T, input string, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := runTry(context.Background(), args, strings.NewReader(input), &out, &errb)
	return code, out.String() + errb.String()
}

// objects are the JSON lines of an output.
func objects(t *testing.T, out string) []map[string]any {
	t.Helper()
	var all []map[string]any
	for l := range strings.Lines(out) {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		all = append(all, m)
	}
	return all
}

// A message of the real Go emitter would be accepted, bare and with a usage part, and each fault is refused with the reason
// and path of the writer's quarantine report.
//
// verifies: REQ-AUDIT-310
func TestTryJudgesTheMessagesOfTheGoEmitter(t *testing.T) {
	d := tryDocuments(t)
	input := delivery(t, product{region: "north"}, "key@dev") + "\n" + delivery(t, product{meter: tryMeter}, "key@dev") + "\n"
	code, out := try(t, input, tryArgs(d)...)
	if code != exitOK || strings.Count(out, "would be accepted (checked, nothing was stored)") != 2 || !strings.Contains(out, "result: passed") {
		t.Fatalf("exit %d:\n%s", code, out)
	}

	for name, c := range map[string]struct {
		p                    product
		sender, reason, path string
	}{
		"only the component":  {product{}, "key", "emitter", "actor.user.uid"},
		"another product":     {product{name: "billing"}, "key@dev", "product", "metadata.product.name"},
		"a field outside":     {product{extra: map[string]any{"colour": "x"}}, "key@dev", "schema", "unmapped.example"},
		"an undeclared meter": {product{meter: "example.other"}, "key@dev", "usage", "usage[0].type"},
		"too old":             {product{age: 15 * 24 * time.Hour}, "key@dev", "stale", "time"},
	} {
		t.Run(name, func(t *testing.T) {
			code, out := try(t, delivery(t, c.p, c.sender)+"\n", tryArgs(d, "--output", "json")...)
			all := objects(t, out)
			if code != exitFailure || len(all) != 2 {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			if a := all[0]; a["answer"] != "would be refused" || a["reason"] != c.reason || a["path"] != c.path {
				t.Fatalf("%s", out)
			}
		})
	}

	// An action the catalogue does not list.
	l := delivery(t, product{}, "key@dev")
	var dl transportv1alpha1.Delivery
	if err := protojson.Unmarshal([]byte(l), &dl); err != nil {
		t.Fatal(err)
	}
	unknown := bytes.Replace(dl.GetMessage().GetPayload(), []byte(tryAction), []byte("example.thing.delete"), 1)
	code, out = try(t, line(t, "key@dev", dl.GetMessage().GetId(), unknown), tryArgs(d)...)
	if code != exitFailure || !strings.Contains(out, "would be refused: reason action, path metadata.event_code") {
		t.Fatalf("exit %d:\n%s", code, out)
	}

	// A release of no form, which another emitter may send: the Go emitter refuses it at its start.
	l = delivery(t, product{release: "9.9.9"}, "key@dev")
	if err := protojson.Unmarshal([]byte(l), &dl); err != nil {
		t.Fatal(err)
	}
	formless := bytes.Replace(dl.GetMessage().GetPayload(), []byte(`"version":"9.9.9"`), []byte(`"version":"next"`), 1)
	code, out = try(t, line(t, "key@dev", dl.GetMessage().GetId(), formless), tryArgs(d)...)
	if code != exitFailure || !strings.Contains(out, "would be refused: reason release, path metadata.product.version") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

// Every answer and the summary say that nothing was stored, in both forms, and neither holds a value of a record.
//
// verifies: REQ-AUDIT-312, REQ-AUDIT-313, REQ-AUDIT-316
// verifies: REQ-AUDIT-350
//
// try takes a repair against a catalogue that closes the product object and does not name original_id, and refuses a
// malformed one at the member, of the record and of a usage event.
func TestTryJudgesARepair(t *testing.T) {
	d := tryDocuments(t)
	original := audit.NewUUIDv7(time.Now().Add(-20 * 24 * time.Hour))
	good := delivery(t, product{meter: tryMeter, original: original}, "key@dev")
	if code, out := try(t, good+"\n", tryArgs(d)...); code != exitOK {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	var dl transportv1alpha1.Delivery
	if err := protojson.Unmarshal([]byte(good), &dl); err != nil {
		t.Fatal(err)
	}
	// The version digit of the id: 7 becomes 4. The record comes before the usage events in the payload.
	bad := []byte(original[:14] + "4" + original[15:])
	for name, c := range map[string]struct {
		payload      []byte
		reason, path string
	}{
		"in the record": {bytes.Replace(dl.GetMessage().GetPayload(), []byte(original), bad, 1), "schema", "unmapped.example.original_id"},
		"in the usage event": {func() []byte {
			p := bytes.Clone(dl.GetMessage().GetPayload())
			copy(p[bytes.LastIndex(p, []byte(original)):], bad)
			return p
		}(), "usage", "usage[0].data.original_id"},
	} {
		code, out := try(t, line(t, "key@dev", dl.GetMessage().GetId(), c.payload)+"\n", tryArgs(d)...)
		if code != exitFailure || !strings.Contains(out, "would be refused: reason "+c.reason+", path "+c.path+" ") {
			t.Errorf("%s: exit %d:\n%s", name, code, out)
		}
		if strings.Contains(out, string(bad)) {
			t.Errorf("%s: the output holds the value", name)
		}
	}
}

func TestTryAlwaysSaysNothingWasStoredAndPrintsNoValue(t *testing.T) {
	d := tryDocuments(t)
	input := delivery(t, product{meter: tryMeter, region: "region-4e1d"}, "key@dev") + "\n" +
		delivery(t, product{extra: map[string]any{"colour": "colour-5a90"}}, "key@dev") + "\n" +
		delivery(t, product{}, "sender-c01d") + "\n" + `{"emiter":"key-77aa"}` + "\n"
	values := []string{tryCustomer, tryTenant, "region-4e1d", "colour-5a90", "sender-c01d", "key-77aa", "signer"}
	alone := regexp.MustCompile(`\b(accepted|stored)\b`)
	for _, form := range []string{"text", "json"} {
		code, out := try(t, input, tryArgs(d, "--output", form)...)
		if code != exitFailure {
			t.Fatalf("%s: exit %d:\n%s", form, code, out)
		}
		for _, v := range values {
			if strings.Contains(out, v) {
				t.Errorf("%s: the output holds %q:\n%s", form, v, out)
			}
		}
		rest := strings.NewReplacer("would be accepted", "", "would_be_accepted", "", "nothing was stored", "", `"stored":false`, "").Replace(out)
		if alone.MatchString(rest) {
			t.Errorf("%s: a word stands alone:\n%s", form, out)
		}
		for _, what := range notChecked {
			if !strings.Contains(out, what) {
				t.Errorf("%s: the summary does not name %q", form, what)
			}
		}
		if form == "text" {
			for l := range strings.Lines(out) {
				if !strings.HasPrefix(l, "not checked:") && !strings.Contains(l, nothingStored) {
					t.Errorf("no %q in %q", nothingStored, l)
				}
			}
			continue
		}
		all := objects(t, out)
		if len(all) != 5 {
			t.Fatalf("%s", out)
		}
		for _, o := range all {
			if stored, ok := o["stored"].(bool); !ok || stored || o["note"] != nothingStored {
				t.Errorf("%v", o)
			}
		}
	}
}

// A tenant whose evidence keys the AuditErasure document lists is refused as the running writer refuses it; one with only its
// pseudonym keys erased is not; and without the document the summary says that erased tenants are not checked.
//
// verifies: REQ-AUDIT-316
func TestTryJudgesErasedTenantsWhenTheDocumentIsGiven(t *testing.T) {
	d := tryDocuments(t)
	input := delivery(t, product{}, "key@dev") + "\n"
	code, out := try(t, input, tryArgs(d)...)
	if code != exitOK || !strings.Contains(out, erasedNotChecked) {
		t.Fatalf("no document: exit %d:\n%s", code, out)
	}
	erase := func(line map[string]any, seq uint64) (int, string) {
		d.put(t, "AuditErasure", map[string]any{"scope": "dev", "tenants": []any{line}}, seq)
		return try(t, input, tryArgs(d)...)
	}
	code, out = erase(map[string]any{"tenant": tryTenant, "pseudonym": "2027-01-01"}, 1)
	if code != exitOK || strings.Contains(out, erasedNotChecked) {
		t.Fatalf("pseudonym keys only: exit %d:\n%s", code, out)
	}
	code, out = erase(map[string]any{"tenant": tryTenant, "pseudonym": "2027-01-01", "evidence": "2027-01-01"}, 2)
	if code != exitFailure || !strings.Contains(out, "reason erased, path metadata.tenant_uid") {
		t.Fatalf("evidence keys: exit %d:\n%s", code, out)
	}
	if strings.Contains(out, tryTenant) {
		t.Fatalf("the output holds the tenant:\n%s", out)
	}
}

// A run passes only when a delivery was read and all would pass; each other end fails and says which it is.
//
// verifies: REQ-AUDIT-314, REQ-AUDIT-315
func TestTryFailsUnlessEveryDeliveryWouldPass(t *testing.T) {
	d := tryDocuments(t)
	good := delivery(t, product{}, "key@dev")
	long := `{"emitter":"` + strings.Repeat("a", maxLine) + `"}`
	for name, c := range map[string]struct {
		input, says string
		code        int
	}{
		"empty":                {"", "the input is empty", exitFailure},
		"blank lines only":     {"\n  \n", "the input is empty", exitFailure},
		"not JSON":             {"hello\n" + good, "line 1: unreadable line: not a Delivery", exitFailure},
		"no message":           {`{"emitter":"key@dev"}`, "holds no message", exitFailure},
		"a line over the size": {long + "\n" + good + "\n", "line 1: unreadable line: longer than", exitFailure},
		"a refusal":            {good + "\n" + delivery(t, product{}, "key"), "result: failed: refusals: 1", exitFailure},
		"no final newline":     {good, "result: passed", exitOK},
	} {
		t.Run(name, func(t *testing.T) {
			code, out := try(t, c.input, tryArgs(d)...)
			if code != c.code || !strings.Contains(out, c.says) {
				t.Fatalf("exit %d:\n%.2000s", code, out)
			}
			if name == "a line over the size" && !strings.Contains(out, "line 2: would be accepted") {
				t.Fatalf("the line after the long one is not judged:\n%.2000s", out)
			}
		})
	}

	// The input from a file, and one that is not there.
	file := filepath.Join(d.dir, "in.jsonl")
	if err := os.WriteFile(file, []byte(good+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := try(t, "", tryArgs(d, "--input", file)...); code != exitOK {
		t.Fatalf("a file: exit %d:\n%s", code, out)
	}
	if code, out := try(t, "", tryArgs(d, "--input", file+".none")...); code != exitFailure || !strings.Contains(out, "could not be opened") {
		t.Fatalf("no file: exit %d:\n%s", code, out)
	}

	// Documents that do not load: another project, and a directory without them.
	for name, args := range map[string][]string{
		"another project": {"--project", "other", "--scope", "dev", "--config-dir", filepath.Join(d.dir, "c")},
		"no documents":    {"--project", "example", "--scope", "dev", "--config-dir", d.dir},
	} {
		if code, out := try(t, good, args...); code != exitUnloaded || !strings.Contains(out, "the configuration documents did not load") ||
			!strings.Contains(out, nothingStored) {
			t.Fatalf("%s: exit %d:\n%s", name, code, out)
		}
	}
}

// helpFlags are the names of the flags of a command, from its own help.
func helpFlags(help string) []string {
	var names []string
	for _, m := range regexp.MustCompile(`(?m)^  -([a-z0-9-]+)`).FindAllStringSubmatch(help, -1) {
		names = append(names, m[1])
	}
	return names
}

// try has its own flags and takes no other: no flag of serve that names a bucket, a key service, a lease store or a queue.
//
// verifies: REQ-AUDIT-311
func TestTryTakesNoSettingOfABucketAKeyServiceALeaseOrAQueue(t *testing.T) {
	var serveHelp, tryHelp bytes.Buffer
	_, _ = parse("serve", []string{"-h"}, &serveHelp)
	_, _ = parseTry([]string{"-h"}, &tryHelp)
	own := []string{"config-dir", "input", "output", "project", "scope", "workload-emitters"}
	if got := helpFlags(tryHelp.String()); !slices.Equal(got, own) {
		t.Fatalf("the flags of try are %v, want %v", got, own)
	}
	serve := helpFlags(serveHelp.String())
	for _, must := range []string{"blob-s3", "blob-socket", "seal-socket", "seal-url", "lease-store", "transport-nats", "transport-socket", "source-appconfig"} {
		if !slices.Contains(serve, must) {
			t.Fatalf("serve has no --%s: this test reads its help wrongly", must)
		}
	}
	base := tryArgs(tryDocuments(t))
	for _, name := range serve {
		if slices.Contains(own, name) {
			continue
		}
		if code, out := try(t, "", append(slices.Clone(base), "--"+name, "x")...); code != exitUsage ||
			!strings.Contains(out, "flag provided but not defined") {
			t.Errorf("--%s: exit %d: %s", name, code, out)
		}
	}
}

// buildWriter builds the program.
func buildWriter(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "audit-writer")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil { //nolint:gosec // the test's own path
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// The built program, as a CI job runs it.
//
// verifies: REQ-AUDIT-314
func TestTheBuiltProgramTries(t *testing.T) {
	d := tryDocuments(t)
	bin := buildWriter(t)
	for _, c := range []struct {
		sender string
		code   int
		says   string
	}{{"key@dev", exitOK, "would be accepted"}, {"key", exitFailure, "reason emitter, path actor.user.uid"}} {
		cmd := exec.Command(bin, append([]string{"try"}, tryArgs(d)...)...) //nolint:gosec // the program built above
		cmd.Stdin = strings.NewReader(delivery(t, product{}, c.sender) + "\n")
		out, err := cmd.Output()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if code != c.code || !strings.Contains(string(out), c.says) || !strings.Contains(string(out), nothingStored) {
			t.Fatalf("%s: exit %d:\n%s", c.sender, code, out)
		}
	}
}

// The example of the writer's README runs as it is written.
func TestTheExampleOfTheReadmeRuns(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the example uses GNU date and base64")
	}
	for _, tool := range []string{"bash", "jq", "base64"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not there")
		}
	}
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(readme), "<!-- try-example -->\n```sh\n")
	script, _, ok2 := strings.Cut(rest, "\n```\n")
	if !ok || !ok2 {
		t.Fatal("the README has no example")
	}
	bin := buildWriter(t)
	cmd := exec.Command("bash", "-euo", "pipefail", "-c", script) //nolint:gosec // the repository's own README
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "line 1: would be accepted") || !strings.Contains(string(out), "result: passed") {
		t.Fatalf("%v:\n%s", err, out)
	}
}
