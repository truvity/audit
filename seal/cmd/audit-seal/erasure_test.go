package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	sealv1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"

	"github.com/truvity/audit/config"
	"github.com/truvity/audit/seal"
)

// erased is one line of an AuditErasure document of a test; its evidence keys are erased too when evidence is set.
type erased struct {
	tenant   string
	evidence bool
}

// erasedDir is a config directory with the AuditErasure document of the test scope that lists the tenants, at the seq.
func erasedDir(t *testing.T, seq uint64, tenants ...erased) string {
	t.Helper()
	dir := t.TempDir()
	putErased(t, dir, seq, tenants...)
	return dir
}

func putErased(t *testing.T, dir string, seq uint64, tenants ...erased) {
	t.Helper()
	list := []any{}
	for _, e := range tenants {
		line := map[string]any{"tenant": e.tenant, "pseudonym": "2027-02-01"}
		if e.evidence {
			line["evidence"] = "2034-02-01"
		}
		list = append(list, line)
	}
	payload, err := json.Marshal(map[string]any{config.DefaultItem: map[string]any{"scope": testScope, "tenants": list}})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := config.EncodeDocument(config.KindAuditErasure, seq, payload)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, config.KindAuditErasure.Name()+".json")
	if err := os.WriteFile(name+".new", doc, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name+".new", name); err != nil {
		t.Fatal(err)
	}
}

// TestAnErasedTenantStaysErased: a tenant on the list gets no pseudonym and no seal, though its wraps are still in the store, as after a
// restore of an old backup; and none is made for a tenant that has none. The purpose that is not erased goes on, as do other tenants. The
// list is followed while the host serves.
//
// verifies: REQ-AUDIT-294
func TestAnErasedTenantStaysErased(t *testing.T) {
	e := newNetEnv(t)
	start := func() (seals, hashes func(tenant string) string, s *server) {
		s = e.start(t, writerSA+"=writer:project-a", emitterSA+"=emitter:project-c")
		e.waitReady(t)
		w, m := e.client(t, sealHost, e.token(t, audienceA, writerSA, nil)), e.client(t, sealHost, e.token(t, audienceA, emitterSA, nil))
		return func(tenant string) string {
				_, err := w.Seal(context.Background(), connect.NewRequest(&sealv1.SealRequest{Purpose: seal.PurposeEvidence, Scope: tenant,
					Address: []string{testScope, tenant, "audit-entry", "project-a/audit/main/r1"}, Plaintext: []byte("r")}))
				return refusedFor(err)
			}, func(tenant string) string {
				_, err := m.Mac(context.Background(), connect.NewRequest(&sealv1.MacRequest{Purpose: seal.PurposePseudonym, Scope: tenant,
					Label: "example-pseudonym-v1", Input: []byte("person"), Generation: 202612}))
				return refusedFor(err)
			}, s
	}
	check := func(when string, seals, hashes func(string) string, want map[string][2]string) {
		t.Helper()
		for tenant, w := range want {
			if got := [2]string{seals(tenant), hashes(tenant)}; got != w {
				t.Errorf("%s, %s: seal and pseudonym %v, want %v", when, tenant, got, w)
			}
		}
	}
	const no = "permission_denied/erased"
	seals, hashes, s := start()
	check("before", seals, hashes, map[string][2]string{"tenant-1": {"ok", "ok"}, "tenant-2": {"ok", "ok"}, "tenant-3": {"ok", "ok"}})
	if code := s.stop(); code != 0 {
		t.Fatalf("exit %d: %s", code, s.stderr.String())
	}
	kept := e.store.count("")

	// The same store, with every wrap still in it, and a list.
	putErased(t, e.configDir, 2, erased{"tenant-1", true}, erased{"tenant-2", false}, erased{"tenant-9", true})
	seals, hashes, _ = start()
	check("erased", seals, hashes, map[string][2]string{"tenant-1": {no, no}, "tenant-2": {"ok", no}, "tenant-3": {"ok", "ok"}, "tenant-9": {no, no}})
	if n := e.store.count(""); n != kept {
		t.Errorf("%d items in the store after the refusals, want the %d of before: a key was made for an erased tenant", n, kept)
	}

	// A longer list is taken while the host serves, and a shorter one is not.
	putErased(t, e.configDir, 3, erased{"tenant-1", true}, erased{"tenant-2", true}, erased{"tenant-9", true})
	for deadline := time.Now().Add(20 * time.Second); seals("tenant-2") != no; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the longer list was never taken")
		}
	}
	putErased(t, e.configDir, 4)
	time.Sleep(1500 * time.Millisecond) // more than the least time between two reads
	check("after a shorter list", seals, hashes, map[string][2]string{"tenant-1": {no, no}, "tenant-2": {no, no}, "tenant-3": {"ok", "ok"}})
}

// TestNoStartWithoutTheList: a host that cannot read the list, or reads the one of another scope, cannot tell an erased key from another,
// and does not start.
//
// verifies: REQ-AUDIT-294
func TestNoStartWithoutTheList(t *testing.T) {
	e := newNetEnv(t)
	for name, change := range map[string]func(args []string) []string{
		"no document":   func(a []string) []string { return append(a, "--config-dir", t.TempDir()) },
		"another scope": func(a []string) []string { return append(a, "--scope", "other") },
	} {
		var stderr bytes.Buffer
		code := run(context.Background(), append([]string{"serve"}, change(e.args(writerSA+"=writer:project-a"))...), io.Discard, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "the list of erased tenants") {
			t.Errorf("%s: exit %d, %q", name, code, stderr.String())
		}
	}
}
