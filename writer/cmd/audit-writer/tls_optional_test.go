package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"

	"atoom.id/socket/sockettest"
)

const testNATSName = "nats.example.test"

// optionalTLS is a NATS server that offers TLS and does not require it (allow_non_tls), with a token login: its INFO says
// tls_available, not tls_required. It counts the logins it refused.
type optionalTLS struct {
	natsserver.Logger
	ca      *sockettest.CA
	config  string
	store   string
	refused atomic.Int32
}

func (o *optionalTLS) Noticef(string, ...any) {}
func (o *optionalTLS) Warnf(string, ...any)   {}
func (o *optionalTLS) Fatalf(string, ...any)  {}
func (o *optionalTLS) Debugf(string, ...any)  {}
func (o *optionalTLS) Tracef(string, ...any)  {}
func (o *optionalTLS) Errorf(format string, v ...any) {
	if strings.Contains(fmt.Sprintf(format, v...), "authentication error") {
		o.refused.Add(1)
	}
}

func newOptionalTLS(t *testing.T) *optionalTLS {
	t.Helper()
	o := &optionalTLS{ca: sockettest.NewCA(t, "audit writer test CA"), store: t.TempDir()}
	cert, key := o.ca.ServerFiles(t, testNATSName)
	o.config = filepath.Join(t.TempDir(), "nats.conf")
	conf := fmt.Sprintf("host: 127.0.0.1\nport: -1\njetstream { store_dir: %q }\nauthorization { token: \"writer\" }\n"+
		"tls { cert_file: %q, key_file: %q, min_version: \"1.3\" }\nallow_non_tls: true\n", o.store, cert, key)
	if err := os.WriteFile(o.config, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	return o
}

// start runs the server of the configuration file, on the port when it is not zero.
func (o *optionalTLS) start(t *testing.T, port int) *natsserver.Server {
	t.Helper()
	opts, err := natsserver.ProcessConfigFile(o.config)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.AllowNonTLS {
		t.Fatal("the configuration does not allow a connection without TLS")
	}
	if port != 0 {
		opts.Port = port
	}
	opts.NoSigs = true
	srv, err := natsserver.NewServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetLogger(o, false, false)
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("the NATS server did not come up")
	}
	t.Cleanup(func() { srv.Shutdown(); srv.WaitForShutdown() })
	return srv
}

func (o *optionalTLS) flags(t *testing.T, serverName string) []string {
	t.Helper()
	return []string{"--nats-ca", o.ca.File(), "--nats-tls-server-name", serverName, "--nats-token-file", tokenFile(t)}
}

// requireTLS fails unless the writer's connection is TLS, as the writer and as the server see it.
func requireTLS(t *testing.T, w *natsWriter) {
	t.Helper()
	nc := w.host.js.Conn()
	state, err := nc.TLSConnectionState()
	if err != nil || !state.HandshakeComplete || state.ServerName != testNATSName || state.Version != tls.VersionTLS13 {
		t.Fatalf("the client's connection: %v, handshake %v, name %q, version %x", err, state.HandshakeComplete, state.ServerName, state.Version)
	}
	conns, err := w.srv.Connz(&natsserver.ConnzOptions{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[bool]int{}
	for _, c := range conns.Conns {
		writer := c.Name == "audit-writer"
		if (writer && c.TLSVersion != "1.3") || (!writer && c.TLSVersion != "") {
			t.Fatalf("the server's view of %q: TLS version %q", c.Name, c.TLSVersion)
		}
		seen[writer]++
	}
	// The writer's, over TLS, and the test's own without TLS: the same server takes both.
	if seen[true] != 1 || seen[false] == 0 {
		t.Fatalf("the server's connections: %d of the writer, %d others", seen[true], seen[false])
	}
}

// On a server that offers TLS and does not require it, the writer given a CA file connects with TLS to a nats:// address, checks the
// certificate for --nats-tls-server-name, and does so again after refused logins and after a restart of the server. A client without
// TLS connects to the same server.
//
// verifies: REQ-AUDIT-250
func TestTheWriterUsesTLSOnAServerThatOnlyOffersIt(t *testing.T) {
	o := newOptionalTLS(t)
	srv := o.start(t, 0)
	flags := o.flags(t, testNATSName)
	w := newNATSWriterOn(t, srv, "writer", flags...)
	ended := w.start(t)
	w.emit(t)
	await(t, "the first record to be acknowledged", func() bool { return w.acked() == 1 })
	requireTLS(t, w)

	wrong := flags[:len(flags):len(flags)]
	wrong = append(wrong, "--nats-tls-server-name", "other.example.test")
	f, err := parse("serve", append(append(without(newDocs(t).flags(t), "--transport-socket"), "--transport-nats", "nats://"+srv.Addr().String(),
		"--nats-stream", "AUDIT", "--nats-consumer", "audit-writer"), wrong...), os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	_, err = (&host{}).transport(context.Background(), f)
	if err == nil || !strings.Contains(err.Error(), "certificate is valid for "+testNATSName+", not other.example.test") {
		t.Fatalf("a wrong server name: %v", err)
	}
	t.Logf("a wrong server name: %v", err)

	// The token file holds an ended token for a while.
	file := flags[len(flags)-1]
	if err := os.WriteFile(file, []byte("ended\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.drop(t)
	await(t, "several refused logins", func() bool { return o.refused.Load() >= 3 })
	if err := os.WriteFile(file, []byte("writer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.emit(t)
	await(t, "the record after the refused logins", func() bool { return w.acked() == 2 })
	requireTLS(t, w)

	port := srv.Addr().(*net.TCPAddr).Port
	srv.Shutdown()
	srv.WaitForShutdown()
	await(t, "the writer to see the server gone", func() bool { return !w.host.js.Conn().IsConnected() })
	w.srv = o.start(t, port)
	await(t, "both connections again", func() bool {
		conns, err := w.srv.Connz(&natsserver.ConnzOptions{})
		return err == nil && len(conns.Conns) == 2 && w.host.js.Conn().IsConnected()
	})
	requireTLS(t, w)
	w.emit(t)
	await(t, "the record after the restart", func() bool { return w.acked() == 3 })
	select {
	case err := <-ended:
		t.Fatalf("the writer ended: %v", err)
	default:
	}
}

// clearServer is a server that offers no TLS and records every byte a client sends it.
type clearServer struct {
	mu       sync.Mutex
	accepted int
	sent     []byte
}

func (c *clearServer) serve(t *testing.T, ln net.Listener) {
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				_, _ = conn.Write([]byte(`INFO {"server_id":"clear","version":"2.15.0","proto":1,"headers":true,"auth_required":true,"max_payload":1048576}` + "\r\n"))
				r := bufio.NewReader(conn)
				for {
					line, err := r.ReadBytes('\n')
					c.mu.Lock()
					c.sent = append(c.sent, line...)
					c.mu.Unlock()
					// A client that went on would have its CONNECT and PING answered.
					if strings.HasPrefix(string(line), "PING") {
						_, _ = conn.Write([]byte("PONG\r\n"))
					}
					if err != nil {
						break
					}
				}
				c.mu.Lock()
				c.accepted++
				c.mu.Unlock()
			}()
		}
	}()
}

// seen is the number of connections that ended and what came over them.
func (c *clearServer) seen() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.accepted, string(c.sent)
}

// A writer given a CA file never sends its token to a server that offers no TLS: its start fails.
//
// verifies: REQ-AUDIT-227
func TestTheWriterDoesNotStartOnAServerWithoutTLS(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &clearServer{}
	c.serve(t, ln)
	o := newOptionalTLS(t)
	args := append(without(tryDocuments(t).flags(t), "--transport-socket"), "--transport-nats", "nats://"+ln.Addr().String(),
		"--nats-stream", "AUDIT", "--nats-consumer", "audit-writer")
	code, out := runArgs(t, append([]string{"serve"}, append(args, o.flags(t, testNATSName)...)...)...)
	t.Logf("exit %d: %s", code, out)
	if code != exitFailure || !strings.Contains(out, natsgo.ErrSecureConnWanted.Error()) {
		t.Fatalf("exit %d: %s", code, out)
	}
	await(t, "the connection to end", func() bool { n, _ := c.seen(); return n > 0 })
	if _, sent := c.seen(); sent != "" {
		t.Fatalf("the writer sent %q in clear", sent)
	}
}

// A writer that is connected, and then reaches a server that offers no TLS, goes on trying and sends nothing in clear.
//
// verifies: REQ-AUDIT-227
func TestTheWriterSendsNothingWhenItsServerStopsOfferingTLS(t *testing.T) {
	o := newOptionalTLS(t)
	srv := o.start(t, 0)
	w := newNATSWriterOn(t, srv, "writer", o.flags(t, testNATSName)...)
	ended := w.start(t)
	w.emit(t)
	await(t, "the first record to be acknowledged", func() bool { return w.acked() == 1 })

	addr := srv.Addr().String()
	w.own.Close() // it has no TLS and would send its own login to the server that follows
	srv.Shutdown()
	srv.WaitForShutdown()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c := &clearServer{}
	c.serve(t, ln)
	await(t, "several attempts", func() bool { n, _ := c.seen(); return n >= 3 })
	select {
	case err := <-ended:
		t.Fatalf("the writer ended: %v", err)
	default:
	}
	nc := w.host.js.Conn()
	t.Logf("status %s, last error: %v", nc.Status(), nc.LastError())
	if _, sent := c.seen(); sent != "" {
		t.Fatalf("the writer sent %q in clear", sent)
	}
}
