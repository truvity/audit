package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// fakeJS is a JetStream context whose one consumer has the configuration of the test; nothing else of it is called.
type fakeJS struct {
	jetstream.JetStream
	info  *jetstream.ConsumerInfo
	asked []string
}

func (f *fakeJS) Consumer(_ context.Context, stream, consumer string) (jetstream.Consumer, error) {
	f.asked = append(f.asked, stream+"/"+consumer)
	if f.info == nil {
		return nil, jetstream.ErrConsumerNotFound
	}
	return fakeConsumer{info: f.info}, nil
}

type fakeConsumer struct {
	jetstream.Consumer
	info *jetstream.ConsumerInfo
}

func (c fakeConsumer) CachedInfo() *jetstream.ConsumerInfo { return c.info }

// withJS makes dialNATS hand out the fake, and counts the connections closed.
func withJS(t *testing.T, js *fakeJS) *int {
	t.Helper()
	closed := new(int)
	old := dialNATS
	dialNATS = func(string, ...natsgo.Option) (jetstream.JetStream, func(), error) {
		return js, func() { *closed++ }, nil
	}
	t.Cleanup(func() { dialNATS = old })
	return closed
}

// consumer is the consumer record 0020 asks for: durable, pulled, explicit acknowledgement, an ack wait of 60 seconds.
func consumer() *jetstream.ConsumerInfo {
	return &jetstream.ConsumerInfo{Config: jetstream.ConsumerConfig{
		Durable: "audit-writer", AckPolicy: jetstream.AckExplicitPolicy, AckWait: 60 * time.Second,
	}}
}

// The NATS switch reads the consumer the deployment made and starts on none but the one record 0020 asks for: durable, pulled, with an
// explicit acknowledgement and an ack wait over the batch bound. A consumer that is missing stops the start too.
//
// verifies: REQ-AUDIT-224, REQ-AUDIT-228
func TestTheNATSSwitchStartsOnlyOnTheConsumerOfRecord0020(t *testing.T) {
	f := flags{transportNATS: "tls://nats.example.test", natsStream: "audit-example", natsConsumer: "audit-writer"}
	js := &fakeJS{info: consumer()}
	withJS(t, js)
	h := &host{}
	if _, err := h.transport(context.Background(), f); err != nil {
		t.Fatalf("the consumer of record 0020: %v", err)
	}
	h.close()
	if strings.Join(js.asked, ",") != "audit-example/audit-writer" {
		t.Fatalf("the consumer asked for: %v", js.asked)
	}
	for name, tc := range map[string]struct {
		edit func(c *jetstream.ConsumerConfig)
		want string
	}{
		"not durable":         {func(c *jetstream.ConsumerConfig) { c.Durable = "" }, "not durable"},
		"a push consumer":     {func(c *jetstream.ConsumerConfig) { c.DeliverSubject = "deliver.audit" }, "push consumer"},
		"ack none":            {func(c *jetstream.ConsumerConfig) { c.AckPolicy = jetstream.AckNonePolicy }, "ack policy"},
		"ack all":             {func(c *jetstream.ConsumerConfig) { c.AckPolicy = jetstream.AckAllPolicy }, "ack policy"},
		"an ack wait of 30 s": {func(c *jetstream.ConsumerConfig) { c.AckWait = 30 * time.Second }, "ack wait"},
	} {
		t.Run(name, func(t *testing.T) {
			info := consumer()
			tc.edit(&info.Config)
			closed := withJS(t, &fakeJS{info: info})
			h := &host{}
			_, err := h.transport(context.Background(), f)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("transport = %v, want %q", err, tc.want)
			}
			h.close()
			if *closed != 1 {
				t.Fatalf("the connection was closed %d times", *closed)
			}
		})
	}
	withJS(t, &fakeJS{})
	if _, err := (&host{}).transport(context.Background(), f); !errors.Is(err, jetstream.ErrConsumerNotFound) {
		t.Fatalf("a missing consumer: %v", err)
	}
}

// Credentials never go in clear: a credentials file or a token goes only to tls:// servers, or with a CA file for TLS.
//
// verifies: REQ-AUDIT-227
func TestNATSCredentialsNeedTLS(t *testing.T) {
	b := without(base(t), "--transport-socket")
	nats := func(url string, more ...string) []string {
		return append(append([]string{}, b...), append([]string{"--transport-nats", url, "--nats-stream", "s", "--nats-consumer", "c"}, more...)...)
	}
	for name, tc := range map[string]struct {
		args []string
		ok   bool
	}{
		"creds over nats://":            {nats("nats://n.example.test", "--nats-creds", "u.creds"), false},
		"a token over nats://":          {nats("nats://n.example.test", "--nats-token-file", "t"), false},
		"creds over tls and nats":       {nats("tls://a.example.test,nats://b.example.test", "--nats-creds", "u.creds"), false},
		"creds over tls://":             {nats("tls://n.example.test", "--nats-creds", "u.creds"), true},
		"a token with a CA file":        {nats("nats://n.example.test", "--nats-token-file", "t", "--nats-ca", "ca.pem"), true},
		"no credentials over nats://":   {nats("nats://n.example.test"), true},
		"creds over two tls:// servers": {nats("tls://a.example.test, tls://b.example.test", "--nats-creds", "u.creds"), true},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parse("serve", tc.args, &bytes.Buffer{})
			if (err == nil) != tc.ok {
				t.Fatalf("parse = %v, want ok=%v", err, tc.ok)
			}
			if err != nil && !strings.Contains(err.Error(), "need TLS") {
				t.Fatalf("parse = %v", err)
			}
		})
	}
}

// caFile writes a self-signed CA certificate, as --nats-ca names one.
func caFile(t *testing.T) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "example CA"}, IsCA: true,
		BasicConstraintsValid: true, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// applied is the connection options as nats.go reads them.
func applied(t *testing.T, opts []natsgo.Option) natsgo.Options {
	t.Helper()
	o := natsgo.GetDefaultOptions()
	for _, opt := range opts {
		if err := opt(&o); err != nil {
			t.Fatal(err)
		}
	}
	return o
}

// The connection is tried again for ever, and nats.go keeps nothing that was published while it was away.
func TestTheNATSConnectionComesBackAndKeepsNoPublish(t *testing.T) {
	o := applied(t, natsOptions(flags{}))
	if o.MaxReconnect != -1 || !o.IgnoreAuthErrorAbort || o.ReconnectBufSize >= 0 {
		t.Fatalf("reconnects %d, a refused login ignored %v, the buffer %d", o.MaxReconnect, o.IgnoreAuthErrorAbort, o.ReconnectBufSize)
	}
}

// The name the server's certificate must hold can be given when it is not the host of the URL (a broker reached by a cluster's service
// name whose certificate names another): it goes into the TLS configuration, beside the CA file, and only over TLS.
//
// verifies: REQ-AUDIT-250
func TestTheNATSServerNameGoesIntoTheTLSConfiguration(t *testing.T) {
	ca := caFile(t)
	o := applied(t, natsOptions(flags{natsCA: ca, natsServerName: "nats.example.internal"}))
	if !o.Secure || o.TLSConfig == nil || o.TLSConfig.ServerName != "nats.example.internal" || o.TLSConfig.MinVersion != tls.VersionTLS12 || o.RootCAsCB == nil {
		t.Fatalf("the TLS options: secure %v, config %+v", o.Secure, o.TLSConfig)
	}
	if o := applied(t, natsOptions(flags{natsCA: ca})); o.TLSConfig == nil || o.TLSConfig.ServerName != "" {
		t.Fatalf("without the flag the server name is the URL's: %+v", o.TLSConfig)
	}
	if o := applied(t, natsOptions(flags{})); o.Secure {
		t.Fatal("no TLS was asked for and the connection is secure")
	}

	b := without(base(t), "--transport-socket")
	nats := func(url string, more ...string) []string {
		return append(append([]string{}, b...), append([]string{"--transport-nats", url, "--nats-stream", "s", "--nats-consumer", "c"}, more...)...)
	}
	for name, tc := range map[string]struct {
		args []string
		ok   bool
	}{
		"with a CA file over nats://":    {nats("nats://nats.example.svc:4222", "--nats-ca", ca, "--nats-tls-server-name", "nats.example.internal"), true},
		"over tls://":                    {nats("tls://nats.example.svc:4222", "--nats-tls-server-name", "nats.example.internal"), true},
		"with credentials and a CA file": {nats("nats://nats.example.svc:4222", "--nats-creds", "u.creds", "--nats-ca", ca, "--nats-tls-server-name", "nats.example.internal"), true},
		"without TLS":                    {nats("nats://nats.example.svc:4222", "--nats-tls-server-name", "nats.example.internal"), false},
		"with the socket transport":      {append(base(t), "--nats-tls-server-name", "nats.example.internal"), false},
		"credentials without TLS still":  {nats("nats://nats.example.svc:4222", "--nats-creds", "u.creds", "--nats-tls-server-name", "nats.example.internal"), false},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parse("serve", tc.args, &bytes.Buffer{}); (err == nil) != tc.ok {
				t.Fatalf("parse = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

// fakeUsageJS is a JetStream context that knows the streams the test names.
type fakeUsageJS struct {
	fakeJS
	streams map[string]bool
}

func (f *fakeUsageJS) Stream(_ context.Context, name string) (jetstream.Stream, error) {
	if !f.streams[name] {
		return nil, jetstream.ErrStreamNotFound
	}
	return nil, nil
}

// The consumption stream is off unless the flags name one (record 0033). A JetStream stream goes with a subject and with --transport-nats,
// and excludes a socket; a socket stands alone.
//
// verifies: REQ-AUDIT-273
func TestTheConsumptionStreamIsOffUnlessTheFlagsNameOne(t *testing.T) {
	b := base(t)
	if f, err := parse("serve", b, &bytes.Buffer{}); err != nil || f.usageNATSStream != "" || f.usageSocket != "" {
		t.Fatalf("the base flags name a consumption stream: %+v, %v", f, err)
	}
	nats := without(b, "--transport-socket")
	nats = append(nats, "--transport-nats", "tls://nats.example.test", "--nats-stream", "audit", "--nats-consumer", "c")
	for name, tc := range map[string]struct {
		args []string
		ok   bool
	}{
		"a socket":                      {append(slicesClone(b), "--usage-socket", "usage.sock"), true},
		"a socket beside nats":          {append(slicesClone(nats), "--usage-socket", "usage.sock"), true},
		"a stream and a subject":        {append(slicesClone(nats), "--usage-nats-stream", "usage", "--usage-nats-subject", "example.usage.example"), true},
		"a stream without a subject":    {append(slicesClone(nats), "--usage-nats-stream", "usage"), false},
		"a subject without a stream":    {append(slicesClone(nats), "--usage-nats-subject", "example.usage.example"), false},
		"a stream without nats":         {append(slicesClone(b), "--usage-nats-stream", "usage", "--usage-nats-subject", "example.usage.example"), false},
		"a stream and a socket":         {append(slicesClone(nats), "--usage-nats-stream", "usage", "--usage-nats-subject", "u", "--usage-socket", "usage.sock"), false},
		"a subject and a socket":        {append(slicesClone(nats), "--usage-nats-subject", "u", "--usage-socket", "usage.sock"), false},
		"neither (nats, no usage flag)": {nats, true},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parse("serve", tc.args, &bytes.Buffer{}); (err == nil) != tc.ok {
				t.Fatalf("parse = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

// The host makes the publisher of a JetStream stream on the connection of the transport, and only for a stream that exists; none when
// no flag names one.
//
// verifies: REQ-AUDIT-273
func TestTheHostMakesTheConsumptionStreamOnlyForAStreamThatExists(t *testing.T) {
	f := flags{transportNATS: "tls://nats.example.test", natsStream: "audit", natsConsumer: "audit-writer"}
	js := &fakeUsageJS{fakeJS: fakeJS{info: consumer()}, streams: map[string]bool{"usage": true}}
	withJS(t, &js.fakeJS)
	h := &host{}
	if pub, err := h.usage(context.Background(), f); pub != nil || err != nil {
		t.Fatalf("no flag, and the host made %v, %v", pub, err)
	}
	h.js = js
	f.usageNATSStream, f.usageNATSSubject = "usage", "example.usage.example"
	pub, err := h.usage(context.Background(), f)
	if err != nil || pub == nil {
		t.Fatalf("a stream that exists: %v, %v", pub, err)
	}
	h.close()
	f.usageNATSStream = "missing"
	if _, err := (&host{js: js}).usage(context.Background(), f); !errors.Is(err, jetstream.ErrStreamNotFound) {
		t.Fatalf("a stream that does not exist: %v", err)
	}
	f = flags{usageSocket: filepath.Join(t.TempDir(), "usage.sock")}
	h = &host{}
	if pub, err := h.usage(context.Background(), f); err != nil || pub == nil {
		t.Fatalf("a socket: %v, %v", pub, err)
	}
	h.close()
}

func slicesClone(s []string) []string { return append([]string(nil), s...) }

// A verified workload caller may be written as the actor only by an emitter that the flag lists (record 0038, record 0039). With no
// flag the list is empty and every such record is refused.
func TestTheWorkloadEmittersAreEmptyUnlessTheFlagListsThem(t *testing.T) {
	b := base(t)
	if f, err := parse("serve", b, &bytes.Buffer{}); err != nil || len(f.workloadEmitters) != 0 {
		t.Fatalf("the base flags list workload emitters: %+v, %v", f.workloadEmitters, err)
	}
	f, err := parse("serve", append(slicesClone(b), "--workload-emitters", "gate@dev, gate-2@dev"), &bytes.Buffer{})
	if err != nil || len(f.workloadEmitters) != 2 || f.workloadEmitters[0] != "gate@dev" || f.workloadEmitters[1] != "gate-2@dev" {
		t.Fatalf("workload emitters = %v, err = %v", f.workloadEmitters, err)
	}
}
