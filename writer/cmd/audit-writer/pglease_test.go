package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The lease's connection string must verify the server on every host pgx may try: sslmode=verify-full. A missing sslmode (pgx's default,
// prefer, falls back to plain text), require, verify-ca (no name check), allow, disable and a plain-text fallback host are refused, in
// the keyword/value and the URL form. The refusal does not quote the string, which may hold a password.
// verifies: REQ-AUDIT-287
func TestTheLeaseConnectionStringMustVerifyTheServer(t *testing.T) {
	for dsn, ok := range map[string]bool{
		"host=db.example.test sslmode=verify-full":                                 true,
		"host=db.example.test port=5432 dbname=a user=b sslmode=verify-full":       true,
		"postgres://b@db.example.test:5432/a?sslmode=verify-full":                  true,
		"host=db1.example.test,db2.example.test sslmode=verify-full":               true,
		"host=10.0.0.5 sslmode=verify-full":                                        true,
		"host=db.example.test":                                                     false,
		"host=db.example.test sslmode=prefer":                                      false,
		"host=db.example.test sslmode=allow":                                       false,
		"host=db.example.test sslmode=disable":                                     false,
		"host=db.example.test sslmode=require":                                     false,
		"host=db.example.test sslmode=verify-ca":                                   false,
		"postgres://b@db.example.test:5432/a":                                      false,
		"postgres://b@db.example.test:5432/a?sslmode=require":                      false,
		"host=db.example.test sslmode=verify-full password=hunter2 sslmode=prefer": false,
	} {
		err := requireVerifyFull(dsn)
		if ok != (err == nil) {
			t.Errorf("%q: %v, want accepted %v", dsn, err, ok)
		}
		if err != nil && strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%q: the refusal quotes the password: %v", dsn, err)
		}
	}
	if err := requireVerifyFull("host=db.example.test sslmode=nonsense password=hunter2"); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("a string that does not parse: %v", err)
	}
}

// Every PG* variable is removed before the lease connects, so a PGSSLMODE or PGHOST in the pod cannot change the server, the user or
// the TLS mode of the lease; only their names are returned. Other variables stay.
// verifies: REQ-AUDIT-288
func TestThePGEnvironmentIsClearedBeforeTheLeaseConnects(t *testing.T) {
	t.Setenv("PGSSLMODE", "disable")
	t.Setenv("PGHOST", "elsewhere.example.test")
	t.Setenv("PGPASSWORD", "hunter2")
	t.Setenv("AUDIT_TEST_KEEP", "1")
	names := clearPGEnv()
	for _, n := range []string{"PGHOST", "PGPASSWORD", "PGSSLMODE"} {
		if !slices.Contains(names, n) {
			t.Errorf("%s is not among the cleared names %v", n, names)
		}
		if _, set := os.LookupEnv(n); set {
			t.Errorf("%s is still set", n)
		}
	}
	if !slices.IsSorted(names) {
		t.Errorf("the names are not sorted: %v", names)
	}
	if os.Getenv("AUDIT_TEST_KEEP") != "1" {
		t.Error("a variable that is not PG* was removed")
	}
}

// The writer's own path: a connection string below verify-full is a usage error at the start, and a PGSSLMODE in the environment does
// not rescue it (the environment is cleared before the check), nor make a verify-full string weaker.
// verifies: REQ-AUDIT-287, REQ-AUDIT-288
func TestTheLeaseRefusesAConnectionStringBelowVerifyFull(t *testing.T) {
	dir := t.TempDir()
	write := func(name, dsn string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(dsn+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	plain := write("plain", "host=127.0.0.1 port=1 dbname=example user=example connect_timeout=5")
	t.Setenv("PGSSLMODE", "verify-full")
	f, err := parse("serve", append(base(t), "--lease-store", "postgres", "--lease-postgres-dsn-file", plain), new(strings.Builder))
	if err != nil {
		t.Fatal(err)
	}
	h := &host{}
	defer h.close()
	if _, err := h.lease(context.Background(), f); !errors.Is(err, errUsage) || !errors.Is(err, errLeaseTLS) {
		t.Fatalf("a string without sslmode, with PGSSLMODE=verify-full in the environment: %v, want the usage refusal", err)
	}
	if _, set := os.LookupEnv("PGSSLMODE"); set {
		t.Fatal("PGSSLMODE is still set after the lease was built")
	}
}
