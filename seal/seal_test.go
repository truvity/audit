package seal_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	atoomseal "atoom.id/blocks/seal"
	"atoom.id/key/purpose"

	"github.com/truvity/audit/seal"
)

// allowed is every call that audit's rules admit, with whether it may make a missing key. Everything else is refused.
var allowed = map[string]bool{
	"writer/sign/log":       false,
	"writer/public_key/log": false,
	"writer/seal/evidence":  true,
	"emitter/mac/pseudonym": true,
}

// TestEveryRoleCallAndPurpose decides every role, every operation of the block and every purpose (and none, and one audit does not
// declare), in the installation's own scope and in a tenant's, against the table above.
func TestEveryRoleCallAndPurpose(t *testing.T) {
	roles := []seal.Role{seal.RoleWriter, seal.RoleEmitter, seal.RoleIndexer, seal.RoleReader, "", "auditor"}
	ops := []atoomseal.Op{atoomseal.OpSeal, atoomseal.OpOpen, atoomseal.OpMac, atoomseal.OpSign, atoomseal.OpPublicKey,
		atoomseal.OpRotate, atoomseal.OpErase, atoomseal.OpRewrap, atoomseal.OpMark}
	purposes := []string{seal.PurposeLog, seal.PurposeEvidence, seal.PurposePseudonym, "witness", ""}
	seen := 0
	for _, role := range roles {
		for _, op := range ops {
			for _, p := range purposes {
				for _, scope := range []string{"", "example-a"} {
					key := fmt.Sprintf("%s/%s/%s", role, op, p)
					t.Run(key+"/"+scope, func(t *testing.T) {
						d, err := seal.Decide(role, atoomseal.Request{Op: op, Purpose: p, Scope: scope, Address: []string{"a"}, Generation: 202611})
						mayCreate, ok := allowed[key]
						switch {
						case ok && err != nil:
							t.Fatalf("refused: %v", err)
						case ok && d.MayCreate != mayCreate:
							t.Fatalf("MayCreate %v, want %v", d.MayCreate, mayCreate)
						case !ok && err == nil:
							t.Fatalf("allowed (MayCreate %v); audit's rules refuse it", d.MayCreate)
						case !ok && d.MayCreate:
							t.Fatal("a refusal that may make a key")
						}
					})
					if _, ok := allowed[key]; ok {
						seen++
					}
				}
			}
		}
	}
	if seen != 2*len(allowed) {
		t.Fatalf("the table names %d allowed calls; the cross product met %d of them in two scopes", len(allowed), seen)
	}
}

// TestTheWriterNeverOpens is REQ-AUDIT-151 on the rules alone: Open under evidence is refused to the writer in every scope, and to every
// other role, the planned indexer and reader included.
func TestTheWriterNeverOpens(t *testing.T) {
	for _, role := range []seal.Role{seal.RoleWriter, seal.RoleEmitter, seal.RoleIndexer, seal.RoleReader} {
		for _, scope := range []string{"", "example-a", "example-b"} {
			if _, err := seal.Decide(role, atoomseal.Request{Op: atoomseal.OpOpen, Purpose: seal.PurposeEvidence, Scope: scope}); err == nil {
				t.Errorf("%s may Open under evidence in %q", role, scope)
			}
		}
	}
}

func TestCallersAdd(t *testing.T) {
	c := seal.Callers{}
	for _, s := range []string{"10001=writer:project-a", "10002=emitter:project-c", "10003=emitter:project-c"} {
		if err := c.Add(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if got := c.String(); got != "10001=writer:project-a,10002=emitter:project-c,10003=emitter:project-c" {
		t.Fatalf("String %q", got)
	}
	for s, want := range map[string]string{
		"10001=emitter:project-c": "named twice",
		"10004":                   "UID=ROLE",
		"=writer:project-a":       "UID=ROLE",
		"x=writer:project-a":      "a number",
		"-1=writer:project-a":     "a number",
		"10004=" + "writer":       "names no project",
		"10004=writer:":           "not a project's name",
		"10004=writer:Project":    "not a project's name",
		"10004=writer:a/b":        "not a project's name",
		"10004=writer:project-a":  "two writers",
		"10004=indexer":           "planned",
		"10004=reader":            "planned",
		"10004=root":              "unknown role",
		"10004=":                  "UID=ROLE",
		"sa:a/b=writer:project-a": "beside a uid",
		"0=writer:project-a":      "root",
		"0=emitter:project-c":     "root",
		"65534=writer:project-a":  "overflow uid",
		"65534=emitter:project-c": "overflow uid",
	} {
		if err := c.Add(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", s, err, want)
		}
	}
	if c.Len() != 3 || c.Network() {
		t.Fatalf("a refused value changed the map: %v", c)
	}
	if !c.Allow().Admits(10002, 0) || c.Allow().Admits(10004, 0) || c.Allow().Admits(0, 0) {
		t.Fatal("the guard admits another set than the map")
	}
}

// TestCallersAddAccounts is record 0031's C3 at the flag: a ServiceAccount is sa:<namespace>/<name>; a default ServiceAccount, a
// wildcard, a name Kubernetes would not take and a uid beside an account are refused.
func TestCallersAddAccounts(t *testing.T) {
	var c seal.Callers
	for _, s := range []string{"sa:example-a/audit-writer=writer:project-a", "sa:example-b/emitter.v1=emitter:project-c"} {
		if err := c.Add(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if got := c.String(); got != "sa:example-a/audit-writer=writer:project-a,sa:example-b/emitter.v1=emitter:project-c" {
		t.Fatalf("String %q", got)
	}
	if !c.Network() || c.RoleOfAccount("sa:example-a/audit-writer") != seal.RoleWriter || c.RoleOfAccount("sa:example-a/other") != "" {
		t.Fatal("the map does not hold the accounts")
	}
	for s, want := range map[string]string{
		"sa:example-a/audit-writer=emitter:project-c": "named twice",
		"sa:example-a/default=writer:project-a":       "default ServiceAccount",
		"sa:example-c/default=emitter:project-c":      "default ServiceAccount",
		"sa:*/audit-writer=writer:project-a":          "wildcard",
		"sa:example-a/*=writer:project-a":             "wildcard",
		"sa:example-?/w=writer:project-a":             "wildcard",
		"sa:example-a/w[12]=writer:project-a":         "wildcard",
		"sa:example-a=writer:project-a":               "sa:<namespace>/<name>",
		"sa:example-a/w/x=writer:project-a":           "sa:<namespace>/<name>",
		"sa:/w=writer:project-a":                      "namespace",
		"sa:Example/w=writer:project-a":               "namespace",
		"sa:example-a/=writer:project-a":              "ServiceAccount is not",
		"sa:example-a/W=writer:project-a":             "ServiceAccount is not",
		"sa:example-a/w-=writer:project-a":            "ServiceAccount is not",
		"sa:example-a/w=indexer":                      "planned",
		"sa:example-a/w=admin":                        "unknown role",
		"10001=writer:project-a":                      "beside a ServiceAccount",
	} {
		if err := c.Add(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", s, err, want)
		}
	}
	if c.Len() != 2 {
		t.Fatalf("a refused value changed the map: %v", c)
	}
}

// TestCheckNetwork: on the network a seal host takes the writer of at least one project, and no role for its own ServiceAccount (record 0031,
// C3, as record 0047 amends it).
func TestCheckNetwork(t *testing.T) {
	const self = "sa:example-a/audit-seal"
	for name, tc := range map[string]struct {
		callers []string
		want    string
	}{
		"one writer":              {[]string{"sa:example-a/audit-writer=writer:project-a"}, ""},
		"one writer, emitters":    {[]string{"sa:example-a/audit-writer=writer:project-a", "sa:example-b/app=emitter:project-c", "sa:example-c/app=emitter:project-c"}, ""},
		"no writer":               {[]string{"sa:example-b/app=emitter:project-c"}, "no ServiceAccount is a writer"},
		"writers of two projects": {[]string{"sa:example-a/audit-writer=writer:project-a", "sa:example-b/audit-writer=writer:project-b"}, ""},
		"self as an emitter":      {[]string{"sa:example-a/audit-writer=writer:project-a", self + "=emitter:project-c"}, "own ServiceAccount"},
		"self as the writer":      {[]string{self + "=writer:project-a"}, "own ServiceAccount"},
	} {
		t.Run(name, func(t *testing.T) {
			var c seal.Callers
			for _, s := range tc.callers {
				if err := c.Add(s); err != nil {
					t.Fatal(err)
				}
			}
			err := c.CheckNetwork(self)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}

// TestRulesNeedAPeer: a call whose context carries no peer of the socket is refused whatever it asks. A peer with no role is tested over a
// real socket, where the peer comes from the kernel: TestRulesRefuseAPeerWithNoRole in cmd/audit-seal.
func TestRulesNeedAPeer(t *testing.T) {
	c := seal.Callers{}
	if err := c.Add("10001=writer:project-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Rules(seal.Installation{Scope: "example"}, nil, nil).Decide(context.Background(), atoomseal.Request{Op: atoomseal.OpSign, Purpose: seal.PurposeLog}); err == nil {
		t.Fatal("a call with no peer was allowed")
	}
}

func TestPurposes(t *testing.T) {
	ps := seal.Purposes()
	byName := map[string]atoomseal.Purpose{}
	for _, p := range ps {
		byName[p.Name] = p
	}
	if p := byName[seal.PurposeLog]; p.Use != atoomseal.UseSign || p.Algorithm != purpose.ES256 {
		t.Errorf("log: %+v", p)
	}
	if p := byName[seal.PurposeEvidence]; p.Use != atoomseal.UseSeal || p.Code != 2 {
		t.Errorf("evidence: %+v", p)
	}
	if p := byName[seal.PurposePseudonym]; p.Use != atoomseal.UseMac || !p.CallerGeneration {
		t.Errorf("pseudonym: %+v", p)
	}
	// No untrusted item is ever written over: what is written over does not come back.
	for _, p := range ps {
		if p.ReplaceUntrusted {
			t.Errorf("%s replaces an untrusted item", p.Name)
		}
	}
	if len(ps) != 3 {
		t.Errorf("%d purposes, want 3", len(ps))
	}
	var names []string
	for _, d := range seal.KeyPurposes() {
		names = append(names, d.Name+":"+d.Algorithm)
	}
	if got := strings.Join(names, ","); got != "wrapping:ECDH-P384,log:ES256" {
		t.Errorf("key purposes %s", got)
	}
}

func TestAudience(t *testing.T) {
	if got := seal.Audience("example-a"); got != "audit-seal.example-a" {
		t.Fatalf("Audience %q", got)
	}
	if p, ok := seal.InstallationOfAudience("audit-seal.example-a"); !ok || p != "example-a" {
		t.Fatalf("InstallationOfAudience: %q %v", p, ok)
	}
	for _, aud := range []string{"audit-seal", "audit-seal.", "audit-seal..", "sts.amazonaws.com", "pods.eks.amazonaws.com",
		"audit-seal.Example", "audit-seal.a/b", "x.audit-seal.example-a"} {
		if _, ok := seal.InstallationOfAudience(aud); ok {
			t.Errorf("%q is taken as a seal host's audience", aud)
		}
	}
}
