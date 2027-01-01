package seal_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	atoomseal "atoom.id/blocks/seal"

	"github.com/truvity/audit/seal"
)

// shared is an installation of two projects, each with a writer and an emitter (record 0047).
func shared(t *testing.T) seal.Installation {
	t.Helper()
	in := seal.Installation{Scope: "example"}
	for _, l := range []string{"project-a=label-a", "project-b=label-b"} {
		if err := in.AddLabel(l); err != nil {
			t.Fatal(err)
		}
	}
	return in
}

// TestACallerActsForItsOwnProjectAlone: in an installation of two projects, a writer seals and signs for its own project and not for the
// other, and an emitter hashes under its own project's label and not under the other's.
//
// verifies: REQ-AUDIT-289, REQ-AUDIT-290, REQ-AUDIT-291
func TestACallerActsForItsOwnProjectAlone(t *testing.T) {
	in := shared(t)
	writerA, emitterA := seal.Caller{Role: seal.RoleWriter, Project: "project-a"}, seal.Caller{Role: seal.RoleEmitter, Project: "project-a"}
	sealAt := func(tenant string, address ...string) atoomseal.Request {
		return atoomseal.Request{Op: atoomseal.OpSeal, Purpose: seal.PurposeEvidence, Scope: tenant, Address: address}
	}
	sign := func(text string) atoomseal.Request {
		return atoomseal.Request{Op: atoomseal.OpSign, Purpose: seal.PurposeLog, Content: []byte(text)}
	}
	mac := func(label string) atoomseal.Request {
		return atoomseal.Request{Op: atoomseal.OpMac, Purpose: seal.PurposePseudonym, Scope: "tenant-1", Label: label, Generation: 202612}
	}
	for name, tc := range map[string]struct {
		caller seal.Caller
		req    atoomseal.Request
		want   string // "" is allowed
	}{
		"an entry":                     {writerA, sealAt("tenant-1", "example", "tenant-1", "audit-entry", "project-a/audit/main/r1"), ""},
		"a usage entry":                {writerA, sealAt("tenant-1", "example", "tenant-1", "audit-entry", "project-a/usage/main/r1/0"), ""},
		"an entry of no tenant":        {writerA, sealAt("", "example", "-", "audit-entry", "project-a/audit/main/r1"), ""},
		"a refused message":            {writerA, sealAt("tenant-1", "example", "tenant-1", "audit-quarantine", "project-a/quarantine/main/d1/0"), ""},
		"another project's entry":      {writerA, sealAt("tenant-1", "example", "tenant-1", "audit-entry", "project-b/audit/main/r1"), "writer's project"},
		"a project of a longer name":   {writerA, sealAt("tenant-1", "example", "tenant-1", "audit-entry", "project-ab/audit/main/r1"), "writer's project"},
		"the project alone":            {writerA, sealAt("tenant-1", "example", "tenant-1", "audit-entry", "project-a"), "writer's project"},
		"another project's quarantine": {writerA, sealAt("tenant-1", "example", "tenant-1", "audit-quarantine", "project-b/quarantine/main/d1"), "writer's project"},
		"another scope":                {writerA, sealAt("tenant-1", "other", "tenant-1", "audit-entry", "project-a/audit/main/r1"), "another scope"},
		"another tenant than the key":  {writerA, sealAt("tenant-1", "example", "tenant-2", "audit-entry", "project-a/audit/main/r1"), "another tenant"},
		"a tenant under the scope's":   {writerA, sealAt("", "example", "tenant-1", "audit-entry", "project-a/audit/main/r1"), "another tenant"},
		"an address of three parts":    {writerA, sealAt("tenant-1", "example", "tenant-1", "project-a/audit/main/r1"), "is not [scope"},
		"no address":                   {writerA, sealAt("tenant-1"), "is not [scope"},
		"a checkpoint":                 {writerA, sign("audit.example.org/example/project-a/audit/main\n1\nroot\n"), ""},
		"another project's checkpoint": {writerA, sign("audit.example.org/example/project-b/audit/main\n1\nroot\n"), "writer's project"},
		"another scope's checkpoint":   {writerA, sign("audit.example.org/other/project-a/audit/main\n1\nroot\n"), "another scope"},
		"the project in the kind":      {writerA, sign("audit.example.org/example/project-b/project-a/main\n1\nroot\n"), "writer's project"},
		"the project in the next line": {writerA, sign("audit.example.org/example/project-b/audit/main\naudit.example.org/example/project-a/audit/main\n"), "writer's project"},
		"an origin of four parts":      {writerA, sign("example/project-a/audit/main\n1\nroot\n"), "not a checkpoint"},
		"an origin with an empty part": {writerA, sign("/example/project-a/audit/main\n1\nroot\n"), "not a checkpoint"},
		"an origin and no line end":    {writerA, sign("audit.example.org/example/project-a/audit/main"), "not a checkpoint"},
		"no text":                      {writerA, sign(""), "not a checkpoint"},
		"the public key":               {writerA, atoomseal.Request{Op: atoomseal.OpPublicKey, Purpose: seal.PurposeLog}, ""},
		"a pseudonym":                  {emitterA, mac("label-a"), ""},
		"another project's pseudonym":  {emitterA, mac("label-b"), "the label"},
		"a label of no project":        {emitterA, mac("label"), "the label"},
		"a writer's pseudonym":         {writerA, mac("label-a"), "is not the writer's"},
		"an emitter's seal":            {emitterA, sealAt("tenant-1", "example", "tenant-1", "audit-entry", "project-a/audit/main/r1"), "is not the emitter's"},
		"a writer of no project":       {seal.Caller{Role: seal.RoleWriter}, sealAt("tenant-1", "example", "tenant-1", "audit-entry", "/audit/main/r1"), "writer's project"},
		"an emitter of no project":     {seal.Caller{Role: seal.RoleEmitter}, mac(""), "the label"},
		"no role":                      {seal.Caller{Project: "project-a"}, mac("label-a"), "is not the no role's"},
		"a writer's open of its own":   {writerA, atoomseal.Request{Op: atoomseal.OpOpen, Purpose: seal.PurposeEvidence, Scope: "tenant-1", Address: []string{"example", "tenant-1", "audit-entry", "project-a/audit/main/r1"}}, "is not the writer's"},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := in.Decide(tc.caller, tc.req)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
			if err != nil && d.MayCreate {
				t.Fatal("a refusal that may make a key")
			}
		})
	}
}

// A Seal and a Mac are under the key of a tenant, or of the scope's own (""): a name that is no tenant id is refused, so that no key
// is made for it.
//
// verifies: REQ-AUDIT-289, REQ-AUDIT-290
func TestAKeyIsOfATenantIDOrOfTheScopeItself(t *testing.T) {
	in := shared(t)
	writer, emitter := seal.Caller{Role: seal.RoleWriter, Project: "project-a"}, seal.Caller{Role: seal.RoleEmitter, Project: "project-a"}
	calls := func(tenant string) map[string]error {
		address := tenant
		if address == "" {
			address = "-"
		}
		_, sealErr := in.Decide(writer, atoomseal.Request{Op: atoomseal.OpSeal, Purpose: seal.PurposeEvidence, Scope: tenant,
			Address: []string{"example", address, "audit-entry", "project-a/audit/main/r1"}})
		_, macErr := in.Decide(emitter, atoomseal.Request{Op: atoomseal.OpMac, Purpose: seal.PurposePseudonym, Scope: tenant, Label: "label-a", Generation: 202612})
		return map[string]error{"Seal": sealErr, "Mac": macErr}
	}
	for _, tenant := range []string{"", "acme", "a.b_c-d", "0", "...", strings.Repeat("a", 128)} {
		for op, err := range calls(tenant) {
			if err != nil {
				t.Errorf("%s under %q: %v", op, tenant, err)
			}
		}
	}
	for _, tenant := range []string{"-", ".", "..", "Acme", "a b", "a/b", "a@b", "é", "acme\n", strings.Repeat("a", 129)} {
		for op, err := range calls(tenant) {
			if err == nil || !strings.Contains(err.Error(), "tenant id") {
				t.Errorf("%s under %q: %v", op, tenant, err)
			}
		}
	}
}

func TestInstallationLabels(t *testing.T) {
	in := shared(t)
	if got := in.LabelString(); got != "project-a=label-a,project-b=label-b" {
		t.Fatalf("LabelString %q", got)
	}
	for s, want := range map[string]string{
		"project-c":         "PROJECT=LABEL",
		"=label-c":          "PROJECT=LABEL",
		"project-c=":        "PROJECT=LABEL",
		"Project=label-c":   "not a project's name",
		"project-a=label-c": "two labels",
		"project-c=label-a": "the same label",
		"project-c=" + strings.Repeat("x", atoomseal.MaxLabel+1): "longer than",
	} {
		if err := in.AddLabel(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.40q: %v, want %q", s, err, want)
		}
	}
	callers := func(list ...string) (c seal.Callers) {
		for _, s := range list {
			if err := c.Add(s); err != nil {
				t.Fatal(err)
			}
		}
		return c
	}
	both := callers("10001=writer:project-a", "10002=emitter:project-a", "10003=emitter:project-b")
	if err := in.Check(both); err != nil {
		t.Fatal(err)
	}
	if err := in.Check(callers("10001=writer:project-a", "10002=emitter:project-a")); err == nil || !strings.Contains(err.Error(), "no emitter") {
		t.Errorf("a label of a project with no emitter: %v", err)
	}
	if err := (seal.Installation{Scope: "example"}).Check(both); err == nil || !strings.Contains(err.Error(), "no pseudonym label") {
		t.Errorf("an emitter with no label: %v", err)
	}
	for _, scope := range []string{"", "a/b", "-a", "a b", strings.Repeat("a", 65)} {
		in.Scope = scope
		if err := in.Check(both); err == nil || !strings.Contains(err.Error(), "the scope is") {
			t.Errorf("the scope %q: %v", scope, err)
		}
	}
}

// TestLimitsOfNewKeys: a caller that has made its share of new data keys may make no more, and another caller still may.
//
// verifies: REQ-AUDIT-292
func TestLimitsOfNewKeys(t *testing.T) {
	l := seal.NewLimits(1000, 3)
	for i := range 3 {
		if !l.MayMakeKey("a") {
			t.Fatalf("the caller may not make key %d of 3", i+1)
		}
		l.Observe("a", atoomseal.Event{Action: atoomseal.EventRefuse}) // counts nothing
		l.Observe("a", atoomseal.Event{Action: atoomseal.EventMake})
	}
	if l.MayMakeKey("a") {
		t.Error("the caller may make a fourth key of 3")
	}
	if !l.MayMakeKey("b") {
		t.Error("another caller is held to the first one's share")
	}
	var none *seal.Limits
	if none.Observe("a", atoomseal.Event{Action: atoomseal.EventMake}); !none.MayMakeKey("a") {
		t.Error("no limits refuse a key")
	}
}

// TestLimitsOfCalls: a caller over its calls per second is refused with resource_exhausted and calls before the message is read, a call a
// little over it waits for its turn, and another caller is served.
//
// verifies: REQ-AUDIT-292
func TestLimitsOfCalls(t *testing.T) {
	type key struct{}
	served := map[string]*atomic.Int32{"a": {}, "b": {}}
	h := seal.NewLimits(2, 1).Handler(func(ctx context.Context) string { n, _ := ctx.Value(key{}).(string); return n },
		http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { served[r.Context().Value(key{}).(string)].Add(1) }))
	call := func(ctx context.Context, caller string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(context.WithValue(ctx, key{}, caller), http.MethodPost, "/x", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Connect-Protocol-Version", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	begin := time.Now()
	for range 3 {
		call(context.Background(), "a")
	}
	if served["a"].Load() != 3 || time.Since(begin) < 300*time.Millisecond {
		t.Fatalf("%d calls served in %s; want 3, the third after its turn", served["a"].Load(), time.Since(begin))
	}
	// Calls that queue: two wait at most a second, the ones behind them are refused at once.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	refused := 0
	done := make(chan *httptest.ResponseRecorder, 20)
	for range 20 {
		go func() { done <- call(context.Background(), "a") }()
	}
	for range 20 {
		if w := <-done; w.Code == http.StatusTooManyRequests {
			refused++
			if !strings.Contains(w.Body.String(), "resource_exhausted") {
				t.Fatalf("a refused call: %s", w.Body.String())
			}
		}
	}
	if refused < 15 {
		t.Errorf("%d of 20 calls at once refused, want at least 15", refused)
	}
	if call(context.Background(), "b"); served["b"].Load() != 1 {
		t.Error("another caller is held to the first one's rate")
	}
	before := served["a"].Load()
	if call(ended, "a"); served["a"].Load() != before {
		t.Error("a call whose context has ended was served")
	}
}
