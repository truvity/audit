package main

import (
	"crypto/tls"
	"errors"
	"os"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// clearPGEnv removes every variable whose name begins with PG from the process's environment and returns their names, sorted. pgx, like
// libpq, fills what a connection string leaves out from PGHOST, PGUSER, PGPASSWORD, PGSSLMODE and the rest; the writer takes its
// settings from its flags and their files alone (record 0020), so a stray variable in the pod must not move the lease to another server,
// user or TLS mode. Only the names are returned, for the log; a value may be a password.
func clearPGEnv() []string {
	var names []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "PG") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		_ = os.Unsetenv(name)
	}
	return names
}

// errLeaseTLS is the refusal of a lease connection string that does not verify the server: the lease decides which replica writes, so a
// server that is not the one named must never be able to answer for it.
var errLeaseTLS = errors.New("the lease's connection string must verify the server: sslmode=verify-full " +
	"(with sslrootcert, or the system's roots), as the writer's NATS connection does")

// requireVerifyFull refuses a lease connection string that pgx would not connect with as sslmode=verify-full: TLS on every host it may
// try, the server's certificate verified, and its name checked. It reads what pgx makes of the string, keyword/value or URL, rather than
// the text of sslmode, so a missing sslmode (pgx's default is prefer, which falls back to plain text), verify-ca (no name check), require
// and any plain-text fallback are all refused. Call it after clearPGEnv, so that no PGSSLMODE takes part. The parse error is not
// repeated: it may quote the string.
func requireVerifyFull(dsn string) error {
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return errors.New("the lease's connection string does not parse as a libpq connection string")
	}
	if !verifiesServer(cfg.TLSConfig) {
		return errLeaseTLS
	}
	for _, fb := range cfg.Fallbacks {
		if !verifiesServer(fb.TLSConfig) {
			return errLeaseTLS
		}
	}
	return nil
}

// verifiesServer is a TLS configuration of pgx's sslmode=verify-full: there is one, Go's own verification of the chain and the name is
// on, and it names the server. pgx sets InsecureSkipVerify for require and verify-ca (verify-ca checks the chain by hand, not the name).
func verifiesServer(c *tls.Config) bool {
	return c != nil && !c.InsecureSkipVerify && c.ServerName != ""
}
