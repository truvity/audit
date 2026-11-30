package seal_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	atoomseal "github.com/truvity/atoom/blocks/seal"
	"github.com/truvity/atoom/key/purpose"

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
	for _, s := range []string{"10001=writer", "10002=emitter", "10003=emitter"} {
		if err := c.Add(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if got := c.String(); got != "10001=writer,10002=emitter,10003=emitter" {
		t.Fatalf("String %q", got)
	}
	for s, want := range map[string]string{
		"10001=emitter": "named twice",
		"10004":         "UID=ROLE",
		"=writer":       "UID=ROLE",
		"x=writer":      "a number",
		"-1=writer":     "a number",
		"10004=indexer": "planned",
		"10004=reader":  "planned",
		"10004=root":    "unknown role",
		"10004=":        "UID=ROLE",
		"0=writer":      "root",
		"0=emitter":     "root",
		"65534=writer":  "overflow uid",
		"65534=emitter": "overflow uid",
	} {
		if err := c.Add(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", s, err, want)
		}
	}
	if len(c) != 3 {
		t.Fatalf("a refused value changed the map: %v", c)
	}
	if !c.Allow().Admits(10002, 0) || c.Allow().Admits(10004, 0) || c.Allow().Admits(0, 0) {
		t.Fatal("the guard admits another set than the map")
	}
}

// TestRulesNeedAPeer: a call whose context carries no peer of the socket is refused whatever it asks. A peer with no role is tested over a
// real socket, where the peer comes from the kernel: TestRulesRefuseAPeerWithNoRole in cmd/audit-seal.
func TestRulesNeedAPeer(t *testing.T) {
	c := seal.Callers{}
	if err := c.Add("10001=writer"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Rules().Decide(context.Background(), atoomseal.Request{Op: atoomseal.OpSign, Purpose: seal.PurposeLog}); err == nil {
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
