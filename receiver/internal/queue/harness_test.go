package queue

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/nats-io/jwt/v2"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"

	"atoom.id/common/refusal"
	"atoom.id/socket/sockettest"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
)

const (
	testStream  = "AUDIT"
	testSubject = "audit.example"
	testSender  = "reader@dev"
	testName    = "nats.example.test"
)

// patience bounds a wait for a condition. It is wide: it is only reached when a test fails.
const patience = 60 * time.Second

// await waits until done says so.
func await(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.After(patience)
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !done() {
		select {
		case <-deadline:
			t.Fatalf("waited too long for %s", what)
		case <-tick.C:
		}
	}
}

// startNATS runs an embedded NATS server until the test ends.
func startNATS(t *testing.T, opts *natsserver.Options) *natsserver.Server {
	t.Helper()
	opts.NoLog, opts.NoSigs = true, true
	srv, err := natsserver.NewServer(opts)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(patience) {
		t.Fatal("the NATS server did not come up")
	}
	t.Cleanup(func() { srv.Shutdown(); srv.WaitForShutdown() })
	return srv
}

func plainServer(t *testing.T) *natsserver.Server {
	t.Helper()
	return startNATS(t, &natsserver.Options{Host: "127.0.0.1", Port: natsserver.RANDOM_PORT, JetStream: true, StoreDir: t.TempDir()})
}

// stream is the test's own view of the project's stream, on a connection that no cut of the test touches.
type stream struct{ s jetstream.Stream }

// makeStream makes the stream as a deployment does.
func makeStream(t *testing.T, url string, opts ...natsgo.Option) stream {
	t.Helper()
	nc, err := natsgo.Connect(url, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	s, err := js.CreateStream(context.Background(), jetstream.StreamConfig{Name: testStream, Subjects: []string{testSubject}, Duplicates: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return stream{s}
}

// stored is the number of messages the stream holds.
func (s stream) stored(t *testing.T) uint64 {
	t.Helper()
	info, err := s.s.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return info.State.Msgs
}

// connect is the queue of the options and the client of one component on it.
func connectQueue(t *testing.T, o Options) (*Queue, transportv1alpha1connect.TransportServiceClient) {
	t.Helper()
	o.Logger = slog.New(slog.DiscardHandler)
	q, err := Connect(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(q.Close)
	c, err := q.Client(testStream, testSubject, testSender)
	if err != nil {
		t.Fatal(err)
	}
	return q, c
}

// emit sends the message of the id once through the client, with the caller's time limit.
func emit(c transportv1alpha1connect.TransportServiceClient, id string, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	_, err := c.Emit(ctx, connect.NewRequest(&transportv1alpha1.EmitRequest{
		Message: &transportv1alpha1.Message{Id: id, Payload: []byte(`{"id":"` + id + `"}`)},
	}))
	return err
}

// start sends in the background and gives the result.
func start(c transportv1alpha1connect.TransportServiceClient, id string, limit time.Duration) <-chan error {
	done := make(chan error, 1)
	go func() { done <- emit(c, id, limit) }()
	return done
}

func result(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(patience):
		t.Fatal("the call did not end")
		return nil
	}
}

// noAnswer fails unless err says that there was no answer.
func noAnswer(t *testing.T, err error) {
	t.Helper()
	reason, _ := refusal.Reason(err)
	switch code := connect.CodeOf(err); {
	case err != nil && code == connect.CodeUnavailable && reason == "upstream":
	case err != nil && code == connect.CodeDeadlineExceeded && reason == "deadline":
	default:
		t.Fatalf("want no answer, got %v (reason %q)", err, reason)
	}
}

// proxy stands between the receiver and the server, and cuts.
type proxy struct {
	ln     net.Listener
	target string

	mu    sync.Mutex
	down  bool
	mute  bool // nothing of the server reaches the client
	conns []net.Conn
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{ln: ln, target: target}
	t.Cleanup(func() { _ = ln.Close(); p.cut() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(c)
		}
	}()
	return p
}

func (p *proxy) url() string { return "nats://" + p.ln.Addr().String() }

func (p *proxy) serve(client net.Conn) {
	var server net.Conn
	p.mu.Lock()
	if !p.down {
		server, _ = (&net.Dialer{}).DialContext(context.Background(), "tcp", p.target)
	}
	if server == nil {
		p.mu.Unlock()
		_ = client.Close()
		return
	}
	p.conns = append(p.conns, client, server)
	p.mu.Unlock()
	go func() { _, _ = io.Copy(server, client); _ = server.Close() }()
	buf := make([]byte, 32<<10)
	for {
		n, err := server.Read(buf)
		p.mu.Lock()
		mute := p.mute
		p.mu.Unlock()
		if n > 0 && !mute {
			if _, werr := client.Write(buf[:n]); werr != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	_ = client.Close()
	_ = server.Close()
}

// cut ends every connection and takes no new one until heal.
func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = true
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

// heal lets connections through again.
func (p *proxy) heal() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down, p.mute = false, false
}

func (p *proxy) silence() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mute = true
}

// callout is the responder of the server's auth callout. It admits the token "test" and the token "receiver", the latter unless it
// is told to refuse it, and counts the receiver's logins.
type callout struct {
	refuse           atomic.Bool
	refused, granted atomic.Int32
	life             atomic.Int64 // the seconds a login of the receiver lasts; 0 is without an end
}

func (c *callout) answer(t *testing.T, issuer nkeys.KeyPair, msg *natsgo.Msg) {
	req, err := jwt.DecodeAuthorizationRequestClaims(string(msg.Data))
	if err != nil {
		t.Errorf("the request of the callout: %v", err)
		return
	}
	res := jwt.NewAuthorizationResponseClaims(req.UserNkey)
	res.Audience = req.Server.ID
	token := req.ConnectOptions.Token
	switch {
	case token == "receiver" && c.refuse.Load():
		c.refused.Add(1)
		res.Error = "refused"
	case token == "receiver" || token == "test":
		user := jwt.NewUserClaims(req.UserNkey)
		user.Audience = "APP"
		if token == "receiver" {
			c.granted.Add(1)
			if life := c.life.Load(); life > 0 {
				user.Expires = time.Now().Unix() + life
			}
		}
		if res.Jwt, err = user.Encode(issuer); err != nil {
			t.Errorf("the user of the callout: %v", err)
			return
		}
	default:
		res.Error = "unknown token"
	}
	out, err := res.Encode(issuer)
	if err == nil {
		err = msg.Respond([]byte(out))
	}
	if err != nil {
		t.Logf("the answer of the callout: %v", err)
	}
}

// tlsServer is a NATS server that offers TLS and does not require it (allow_non_tls), with JetStream.
type tlsServer struct {
	srv *natsserver.Server
	ca  *sockettest.CA
}

// options are the receiver's over this server: a nats:// address, the CA and the token "receiver".
func (s tlsServer) options(t *testing.T) Options {
	t.Helper()
	return Options{URL: "nats://" + s.srv.Addr().String(), CA: s.ca.File(), ServerName: testName, TokenFile: tokenFile(t, "receiver")}
}

func tokenFile(t *testing.T, token string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func startTLS(t *testing.T, rest string) tlsServer {
	t.Helper()
	ca := sockettest.NewCA(t, "audit receiver test CA")
	cert, key := ca.ServerFiles(t, testName)
	conf := filepath.Join(t.TempDir(), "nats.conf")
	body := fmt.Sprintf("host: 127.0.0.1\nport: -1\njetstream { store_dir: %q }\ntls { cert_file: %q, key_file: %q }\nallow_non_tls: true\n%s",
		t.TempDir(), cert, key, rest)
	if err := os.WriteFile(conf, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := natsserver.ProcessConfigFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.AllowNonTLS {
		t.Fatal("the configuration does not allow a connection without TLS")
	}
	return tlsServer{srv: startNATS(t, opts), ca: ca}
}

// startCallout is a TLS server that asks an auth callout for every login.
func startCallout(t *testing.T) (tlsServer, *callout, stream) {
	t.Helper()
	issuer, err := nkeys.CreateAccount()
	if err != nil {
		t.Fatal(err)
	}
	public, err := issuer.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	s := startTLS(t, fmt.Sprintf("accounts {\n  AUTH: { users: [ { user: auth, password: auth } ] }\n  APP: { jetstream: enabled }\n}\n"+
		"authorization {\n  auth_callout { issuer: %s, account: AUTH, auth_users: [ auth ] }\n}\n", public))
	c := &callout{}
	url := "nats://" + s.srv.Addr().String()
	nc, err := natsgo.Connect(url, natsgo.UserInfo("auth", "auth"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	if _, err := nc.Subscribe("$SYS.REQ.USER.AUTH", func(m *natsgo.Msg) { c.answer(t, issuer, m) }); err != nil {
		t.Fatal(err)
	}
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}
	return s, c, makeStream(t, url, natsgo.Token("test"))
}

// receivers are the server's connections of the receiver.
func receivers(t *testing.T, srv *natsserver.Server) []*natsserver.ConnInfo {
	t.Helper()
	conns, err := srv.Connz(&natsserver.ConnzOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var out []*natsserver.ConnInfo
	for _, c := range conns.Conns {
		if c.Name == connectionName {
			out = append(out, c)
		}
	}
	return out
}

// clearServer is a server that offers no TLS and records every byte a client sends it.
type clearServer struct {
	ln    net.Listener
	mu    sync.Mutex
	ended int
	sent  []byte
}

func newClearServer(t *testing.T) *clearServer {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &clearServer{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go c.serve(conn)
		}
	}()
	return c
}

func (c *clearServer) serve(conn net.Conn) {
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
	c.ended++
	c.mu.Unlock()
}

// seen is the number of connections that ended and what came over them.
func (c *clearServer) seen() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ended, string(c.sent)
}
