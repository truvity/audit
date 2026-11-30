package main

import (
	"bytes"
	"context"
	"errors"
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
