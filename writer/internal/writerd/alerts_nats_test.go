package writerd

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"atoom.id/common/call"
	"atoom.id/socket"
	transportv1alpha1 "atoom.id/transport/gen/atoom/transport/v1alpha1"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	atoomnats "atoom.id/transport/nats"
)

// droppedLine returns what the writer's process logs when the real NATS driver meets a message that no driver wrote: bytes
// published straight to the stream's subject. A message of the driver follows it, so that once that one is delivered the
// driver has dealt with the first and logged it.
func droppedLine(t *testing.T) string {
	t.Helper()
	srv, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: natsserver.RANDOM_PORT, JetStream: true,
		StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	t.Cleanup(srv.Shutdown)
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("the NATS server does not answer")
	}
	nc, err := natsgo.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	const subject = "example.audit.example"
	return productionLog(t, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		d, err := atoomnats.New(atoomnats.Options{JetStream: js, Role: atoomnats.RoleBoth, Stream: "AUDIT", Subject: subject,
			Consumer: "audit-writer", Create: true, AckWait: time.Minute, WaitTime: 100 * time.Millisecond, Emitter: "key@" + testScope})
		if err != nil {
			t.Fatal(err)
		}
		hc, stop := socket.InProcess(d.Handler())
		defer stop()
		port := transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...)
		// The first emit makes the stream; the message without a sender header follows it, and then one more of the driver.
		emit := func(id string) {
			if _, err := port.Emit(ctx, connect.NewRequest(&transportv1alpha1.EmitRequest{
				Message: &transportv1alpha1.Message{Id: id, Payload: []byte("payload")},
			})); err != nil {
				t.Fatal(err)
			}
		}
		emit("first")
		if _, err := js.Publish(ctx, subject, []byte("not a message of a driver")); err != nil {
			t.Fatal(err)
		}
		emit("last")
		stream, err := port.Receive(ctx, connect.NewRequest(&transportv1alpha1.ReceiveRequest{MaxBatch: 10}))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = stream.Close() }()
		for stream.Receive() {
			for _, dl := range stream.Msg().GetDeliveries() {
				if dl.GetMessage().GetId() == "last" {
					return
				}
			}
		}
		t.Fatalf("the last message did not arrive: %v", stream.Err())
	})
}
