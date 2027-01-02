package queue

import (
	"crypto/tls"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"

	"atoom.id/common/refusal"
)

// limit and cutFor are the caller's time limit of the cut tests and a cut of half of it (record 0052; the design holds the promise
// for a cut that ends well before the limit). They are long so that a loaded machine keeps them.
const (
	limit  = 6 * time.Second
	cutFor = limit / 2
)

// A cut of half the limit fails no call: neither those sent during it, nor the one whose message the stream already holds and whose
// answer was lost. Each is stored once.
func TestACutOfHalfTheLimitFailsNoCall(t *testing.T) {
	srv := plainServer(t)
	s := makeStream(t, "nats://"+srv.Addr().String())
	p := newProxy(t, srv.Addr().String())
	q, c := connectQueue(t, Options{URL: p.url()})
	if err := result(t, start(c, "first", limit)); err != nil {
		t.Fatal(err)
	}

	p.silence()
	lost := start(c, "answer-lost", limit)
	await(t, "the stream to hold the message whose answer is lost", func() bool { return s.stored(t) == 2 })
	cut := time.Now()
	p.cut()
	await(t, "the cut to be seen", func() bool { return !q.Connected() })
	var during []<-chan error
	for i := range 20 {
		during = append(during, start(c, fmt.Sprintf("during-%d", i), limit))
	}
	time.Sleep(time.Until(cut.Add(cutFor))) // the length of the cut is what is tested
	back := time.Now()
	p.heal()
	await(t, "every message to be stored", func() bool { return s.stored(t) == 22 })
	t.Logf("server back to records stored: %s", time.Since(back).Round(time.Millisecond))
	for _, done := range append(during, lost) {
		if err := result(t, done); err != nil {
			t.Error(err)
		}
	}
	t.Logf("server back to every call answered: %s", time.Since(back).Round(time.Millisecond))
	if n := s.stored(t); n != 22 {
		t.Errorf("%d messages stored, want 22", n)
	}
}

// A connection that goes silent, which no packet ends, is found lost by the pings, and the call that waits on it goes through.
func TestASilentCutIsFoundByThePings(t *testing.T) {
	srv := plainServer(t)
	s := makeStream(t, "nats://"+srv.Addr().String())
	p := newProxy(t, srv.Addr().String())
	q, c := connectQueue(t, Options{URL: p.url()})
	if err := result(t, start(c, "first", limit)); err != nil {
		t.Fatal(err)
	}
	silent := time.Now()
	p.silence()
	done := start(c, "silent", patience)
	await(t, "the silence to be found", func() bool { return !q.Connected() })
	t.Logf("silent connection found lost after %s", time.Since(silent).Round(time.Millisecond))
	p.heal()
	if err := result(t, done); err != nil {
		t.Fatal(err)
	}
	if n := s.stored(t); n != 2 {
		t.Errorf("%d messages stored, want 2", n)
	}
}

// A cut longer than the limit gives no answer, and the later repeat of the same id stores one record.
func TestACutLongerThanTheLimitIsNoAnswer(t *testing.T) {
	srv := plainServer(t)
	s := makeStream(t, "nats://"+srv.Addr().String())
	p := newProxy(t, srv.Addr().String())
	q, c := connectQueue(t, Options{URL: p.url()})
	if err := result(t, start(c, "first", limit)); err != nil {
		t.Fatal(err)
	}
	p.cut()
	await(t, "the cut to be seen", func() bool { return !q.Connected() })
	began := time.Now()
	noAnswer(t, result(t, start(c, "late", time.Second)))
	if d := time.Since(began); d < 900*time.Millisecond {
		t.Errorf("the call gave up after %s, before its limit", d)
	}
	p.heal()
	if err := result(t, start(c, "late", limit)); err != nil {
		t.Fatal(err)
	}
	if err := result(t, start(c, "late", limit)); err != nil {
		t.Fatal(err)
	}
	if n := s.stored(t); n != 2 {
		t.Errorf("%d messages stored, want 2", n)
	}
}

// A call that was answered as failed while the queue was cut is not sent afterwards by the NATS client.
func TestACallThatFailedInACutIsNotSentLater(t *testing.T) {
	srv := plainServer(t)
	s := makeStream(t, "nats://"+srv.Addr().String())
	p := newProxy(t, srv.Addr().String())
	q, c := connectQueue(t, Options{URL: p.url()})
	if err := result(t, start(c, "first", limit)); err != nil {
		t.Fatal(err)
	}
	p.cut()
	await(t, "the cut to be seen", func() bool { return !q.Connected() })
	noAnswer(t, result(t, start(c, "failed", time.Second)))
	p.heal()
	// What the client kept would be written before this call, on the same connection.
	if err := result(t, start(c, "after", limit)); err != nil {
		t.Fatal(err)
	}
	if n := s.stored(t); n != 2 {
		t.Errorf("%d messages stored, want 2: the first and the one after the cut", n)
	}
}

// A queue that is not there at the start does not fail it, and a call that waits goes through when the queue comes.
func TestTheQueueMayComeAfterTheStart(t *testing.T) {
	srv := plainServer(t)
	s := makeStream(t, "nats://"+srv.Addr().String())
	p := newProxy(t, srv.Addr().String())
	p.cut()
	q, c := connectQueue(t, Options{URL: p.url()})
	noAnswer(t, emit(c, "early", 300*time.Millisecond))
	done := start(c, "waiting", patience)
	if q.Connected() {
		t.Fatal("connected through a cut")
	}
	p.heal()
	if err := result(t, done); err != nil {
		t.Fatal(err)
	}
	if n := s.stored(t); n != 1 {
		t.Errorf("%d messages stored, want 1: not the one that failed before the queue came", n)
	}
}

// A login refused several times in a row, then accepted: the receiver comes back without a restart, over TLS.
func TestRefusedLoginsAreTriedAgain(t *testing.T) {
	server, c, s := startCallout(t)
	q, client := connectQueue(t, server.options(t))
	if err := result(t, start(client, "before", patience)); err != nil {
		t.Fatal(err)
	}
	c.refuse.Store(true)
	for _, conn := range receivers(t, server.srv) {
		if err := server.srv.DisconnectClientByID(conn.Cid); err != nil {
			t.Fatal(err)
		}
	}
	await(t, "several refused logins", func() bool { return c.refused.Load() >= 4 })
	noAnswer(t, emit(client, "while", 500*time.Millisecond))
	done := start(client, "while", patience)
	back := time.Now()
	c.refuse.Store(false)
	await(t, "the waiting record to be stored", func() bool { return s.stored(t) == 2 })
	t.Logf("login accepted again to record stored: %s, %d logins refused", time.Since(back).Round(time.Millisecond), c.refused.Load())
	if err := result(t, done); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-q.Closed():
		t.Fatal(err)
	default:
	}
}

// A login that is refused from the start does not end the connection either.
func TestALoginRefusedAtTheStartIsTriedAgain(t *testing.T) {
	server, c, s := startCallout(t)
	c.refuse.Store(true)
	_, client := connectQueue(t, server.options(t))
	await(t, "several refused logins", func() bool { return c.refused.Load() >= 4 })
	done := start(client, "first", patience)
	c.refuse.Store(false)
	if err := result(t, done); err != nil {
		t.Fatal(err)
	}
	if n := s.stored(t); n != 1 {
		t.Errorf("%d messages stored", n)
	}
}

// A login that the server ends, each time renewed, fails no call.
func TestALoginThatEndsIsRenewedWithoutAFailedCall(t *testing.T) {
	server, c, s := startCallout(t)
	c.life.Store(2)
	_, client := connectQueue(t, server.options(t))
	n := uint64(0)
	deadline := time.Now().Add(patience)
	for ; c.granted.Load() < 3; n++ {
		if time.Now().After(deadline) {
			t.Fatalf("%d logins", c.granted.Load())
		}
		if err := emit(client, fmt.Sprintf("m-%d", n), limit); err != nil {
			t.Fatalf("call %d, after %d logins: %v", n, c.granted.Load(), err)
		}
		time.Sleep(20 * time.Millisecond) // the pace of a caller
	}
	if stored := s.stored(t); stored != n {
		t.Errorf("%d messages stored, want %d", stored, n)
	}
}

// On a server that offers TLS and does not require it, the connection to a nats:// address is TLS and checks the server's name.
func TestTLSOnAServerThatOnlyOffersIt(t *testing.T) {
	server := startTLS(t, "authorization { token: \"receiver\" }\n")
	s := makeStream(t, "nats://"+server.srv.Addr().String(), natsgo.Token("receiver"))
	q, client := connectQueue(t, server.options(t))
	if err := result(t, start(client, "first", patience)); err != nil {
		t.Fatal(err)
	}
	state, err := q.nc.TLSConnectionState()
	if err != nil || state.ServerName != testName || state.Version < tls.VersionTLS12 {
		t.Fatalf("the client's connection: %v, name %q", err, state.ServerName)
	}
	conns := receivers(t, server.srv)
	if len(conns) != 1 || conns[0].TLSVersion == "" {
		t.Fatalf("the server's view: %v", conns)
	}
	if n := s.stored(t); n != 1 {
		t.Errorf("%d messages stored", n)
	}

	wrong := server.options(t)
	wrong.ServerName = "other.example.test"
	other, bad := connectQueue(t, wrong)
	noAnswer(t, emit(bad, "wrong-name", time.Second))
	if other.Connected() {
		t.Error("connected to a server of another name")
	}
}

// A server that offers no TLS is sent nothing: with a CA file, and with a login alone.
func TestNoTokenWithoutTLS(t *testing.T) {
	ca := startTLS(t, "").ca
	for name, o := range map[string]Options{
		"a CA and a token": {CA: ca.File(), TokenFile: tokenFile(t, "receiver")},
		"a token alone":    {TokenFile: tokenFile(t, "receiver")},
		"a CA alone":       {CA: ca.File()},
	} {
		t.Run(name, func(t *testing.T) {
			server := newClearServer(t)
			o.URL = "nats://" + server.ln.Addr().String()
			q, client := connectQueue(t, o)
			await(t, "several attempts", func() bool { n, _ := server.seen(); return n >= 3 })
			noAnswer(t, emit(client, "first", time.Second))
			if _, sent := server.seen(); sent != "" {
				t.Fatalf("sent in clear: %q", sent)
			}
			if q.Connected() {
				t.Error("connected")
			}
		})
	}
}

func TestTheInboxPrefixIsTheReceivers(t *testing.T) {
	srv := plainServer(t)
	makeStream(t, "nats://"+srv.Addr().String())
	_, client := connectQueue(t, Options{URL: "nats://" + srv.Addr().String(), InboxPrefix: "_INBOX_receiver"})
	if err := result(t, start(client, "first", patience)); err != nil {
		t.Fatal(err)
	}
	conns, err := srv.Connz(&natsserver.ConnzOptions{Subscriptions: true})
	if err != nil {
		t.Fatal(err)
	}
	var subs []string
	for _, c := range conns.Conns {
		if c.Name == connectionName {
			subs = c.Subs
		}
	}
	if len(subs) != 1 || !strings.HasPrefix(subs[0], "_INBOX_receiver.") {
		t.Errorf("the subscriptions: %v", subs)
	}
}

// A connection closed for ever is told; one the program closes is not.
func TestAClosedConnectionIsTold(t *testing.T) {
	srv := plainServer(t)
	q, _ := connectQueue(t, Options{URL: "nats://" + srv.Addr().String()})
	q.nc.Close()
	select {
	case err := <-q.Closed():
		if !errors.Is(err, ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(patience):
		t.Fatal("not told")
	}

	own, _ := connectQueue(t, Options{URL: "nats://" + srv.Addr().String()})
	await(t, "the connection", own.Connected)
	own.Close()
	select {
	case err := <-own.Closed():
		t.Fatal(err)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestAMessageTooLargeIsBound(t *testing.T) {
	srv := plainServer(t)
	makeStream(t, "nats://"+srv.Addr().String())
	_, client := connectQueue(t, Options{URL: "nats://" + srv.Addr().String()})
	err := emit(client, strings.Repeat("a", 400<<10), patience)
	if reason, _ := refusal.Reason(err); connect.CodeOf(err) != connect.CodeInvalidArgument || reason != "bound" {
		t.Fatalf("%v", err)
	}
}
