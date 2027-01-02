package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/nats-io/jwt/v2"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
	"google.golang.org/protobuf/encoding/protojson"

	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	atoomnats "atoom.id/transport/nats"
	"github.com/nats-io/nats.go/jetstream"

	"atoom.id/socket/sockettest"
)

// callout is the responder of the server's auth callout. It admits the token "test" and the token "writer", the latter unless it
// is told to refuse it, and counts the writer's refusals.
type callout struct {
	refuse  atomic.Bool
	refused atomic.Int32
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
	case token == "writer" && c.refuse.Load():
		c.refused.Add(1)
		res.Error = "refused"
	case token == "writer" || token == "test":
		user := jwt.NewUserClaims(req.UserNkey)
		user.Audience = "APP"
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
		t.Errorf("the answer of the callout: %v", err)
	}
}

// startCallout runs a NATS server that asks an auth callout for every login, offers TLS without requiring it (allow_non_tls), and
// has JetStream in the account APP. It gives the server, the callout and the CA of the server's certificate.
func startCallout(t *testing.T) (*natsserver.Server, *callout, *sockettest.CA) {
	t.Helper()
	issuer, err := nkeys.CreateAccount()
	if err != nil {
		t.Fatal(err)
	}
	public, err := issuer.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	ca := sockettest.NewCA(t, "audit writer test CA")
	cert, key := ca.ServerFiles(t, testNATSName)
	conf := filepath.Join(t.TempDir(), "nats.conf")
	if err := os.WriteFile(conf, []byte(fmt.Sprintf(`host: 127.0.0.1
port: -1
jetstream { store_dir: %q }
tls { cert_file: %q, key_file: %q, min_version: "1.3" }
allow_non_tls: true
accounts {
  AUTH: { users: [ { user: auth, password: auth } ] }
  APP: { jetstream: enabled }
}
authorization {
  auth_callout { issuer: %s, account: AUTH, auth_users: [ auth ] }
}
`, t.TempDir(), cert, key, public)), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := natsserver.ProcessConfigFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	opts.NoLog, opts.NoSigs = true, true
	srv := startNATS(t, opts)

	c := &callout{}
	nc, err := natsgo.Connect(fmt.Sprintf("nats://%s", srv.Addr()), natsgo.UserInfo("auth", "auth"))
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
	return srv, c, ca
}

// publisher sends a record to the stream every interval, from a client of the writer's account, until it is stopped.
type publisher struct {
	mu  sync.Mutex
	ids []string
}

func (p *publisher) sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.ids...)
}

// publish starts a publisher and gives it with the function that stops it.
func publish(t *testing.T, w *natsWriter, interval time.Duration) (*publisher, func()) {
	t.Helper()
	js, err := jetstream.New(w.own)
	if err != nil {
		t.Fatal(err)
	}
	driver, err := atoomnats.New(atoomnats.Options{JetStream: js, Stream: "AUDIT", Subject: "audit.example", Consumer: "unused", Emitter: "key@dev"})
	if err != nil {
		t.Fatal(err)
	}
	// The records are made here: what makes them may end the test, which only the test's own goroutine may do.
	messages := make([]*transportv1alpha1.Message, 600)
	for i := range messages {
		d := &transportv1alpha1.Delivery{}
		if err := protojson.Unmarshal([]byte(delivery(t, product{}, "key@dev")), d); err != nil {
			t.Fatal(err)
		}
		messages[i] = d.Message
	}
	p := &publisher{}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for _, m := range messages {
			if _, err := driver.Emit(context.Background(), connect.NewRequest(&transportv1alpha1.EmitRequest{Message: m})); err != nil {
				t.Errorf("publish: %v", err)
				return
			}
			p.mu.Lock()
			p.ids = append(p.ids, m.Id)
			p.mu.Unlock()
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
	var once sync.Once
	end := func() { once.Do(func() { close(stop); <-done }) }
	t.Cleanup(end)
	return p, end
}

// A server with an auth callout that refuses the writer for a while, while another client of its account goes on publishing: the
// writer comes back without a restart, over TLS, and stores each record once, those published while it was refused too.
//
// verifies: REQ-AUDIT-412
func TestTheWriterComesBackAfterItsAuthCalloutRefusedIt(t *testing.T) {
	srv, c, ca := startCallout(t)
	w := newNATSWriterOn(t, srv, "test", "--nats-ca", ca.File(), "--nats-tls-server-name", testNATSName,
		"--nats-token-file", tokenFile(t))
	ended := w.start(t)
	running := func() {
		t.Helper()
		select {
		case err := <-ended:
			t.Fatalf("the writer ended: %v", err)
		default:
		}
	}
	p, stop := publish(t, w, 100*time.Millisecond)
	await(t, "the first record to be stored", func() bool { return w.acked() >= 1 })
	requireTLS(t, w)
	if n := w.blob.audited(p.sent()[0]); n != 1 {
		t.Fatalf("the first record is %d times in the log", n)
	}

	c.refuse.Store(true)
	w.drop(t)
	await(t, "three refused logins", func() bool { running(); return c.refused.Load() >= 3 })
	before := len(p.sent())
	await(t, "a record published while the writer is refused", func() bool { return len(p.sent()) > before })
	waiting := p.sent()[before]
	if n := w.blob.audited(waiting); n != 0 {
		t.Fatalf("the record published while the writer was refused is %d times in the log already", n)
	}

	c.refuse.Store(false)
	accepted := time.Now()
	await(t, "the waiting record to be stored", func() bool { running(); return w.blob.audited(waiting) > 0 })
	t.Logf("the waiting record was stored %s after the login was accepted again, %d logins refused",
		time.Since(accepted).Round(100*time.Millisecond), c.refused.Load())
	requireTLS(t, w)
	stop()
	sent := p.sent()
	await(t, "every record to be acknowledged", func() bool { return w.acked() == uint64(len(sent)) })
	for _, id := range sent {
		if n := w.blob.audited(id); n != 1 {
			t.Errorf("the record %s is %d times in the log", id, n)
		}
	}
	running()
}
