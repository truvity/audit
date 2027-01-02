// Package queue is audit-receiver's side of the queue (record 0052, "The service"): the connection to NATS, which is tried again for
// ever, and atoom's transport/nats driver on it, behind a wrapper that sends a message again when its answer may be lost. The answer
// means that the stream holds the message. The client keeps nothing to send later: what is published while the connection is down is
// refused, so that a call answered as failed then is not sent afterwards. A message already written to the connection when it was lost
// can still be stored although its call failed. The package knows nothing of the table, the callers or the pseudonyms.
package queue

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"atoom.id/common/call"
	"atoom.id/common/secretfile"
	atoomsocket "atoom.id/socket"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	atoomnats "atoom.id/transport/nats"
)

// The figures of the connection.
const (
	// connectionName is the name the server shows for the receiver.
	connectionName = "audit-receiver"
	// reconnectWait, with a random part of up to reconnectJitter, is the wait between two attempts to connect, over TLS too: the
	// defaults of nats.go are 2 s, and up to 1 s more with TLS, which is longer than a caller waits.
	reconnectWait   = 100 * time.Millisecond
	reconnectJitter = 50 * time.Millisecond
	// After slowAfter without success the wait is slowWait, so that a server that starts is not asked ten times a second by all.
	slowAfter = 10 * time.Second
	slowWait  = time.Second
	// A connection that no packet ends is taken as lost after pingsOutstanding pings without an answer.
	pingInterval     = time.Second
	pingsOutstanding = 2
)

// unusedConsumer is the consumer name that atoom's driver asks for with its role "both", and that an emit never uses.
const unusedConsumer = "unused"

// ErrClosed is a connection that is closed for ever: nothing is sent on it again, so the program ends.
var ErrClosed = errors.New("the connection to the queue is closed for ever")

// Options are the settings of the connection. The files are read again at every connect.
type Options struct {
	// URL is the server or servers, comma separated.
	URL string
	// CA is the PEM file of the CAs that sign the server's certificate, and ServerName the name the certificate must hold when it is
	// not the host of the URL. With either, or with a login, the connection is TLS also to a nats:// address, and a server that offers
	// no TLS is sent nothing.
	CA, ServerName string
	// CredsFile is a NATS credentials file and TokenFile a file holding a token; at most one of them.
	CredsFile, TokenFile string
	// InboxPrefix is the prefix of the subjects of the server's answers; empty is nats.go's.
	InboxPrefix string
	// Logger receives the lines of the connection and of the driver; nil is slog.Default.
	Logger *slog.Logger
}

// Queue is one connection to the queue, shared by the clients of all components.
type Queue struct {
	nc     *natsgo.Conn
	js     jetstream.JetStream
	logger *slog.Logger
	closed chan error

	mu sync.Mutex
	// renewed is closed, and made anew, each time the connection is made: a call sent before then may have lost its answer.
	renewed chan struct{}
	since   time.Time // when the attempts to connect that go on now began
	closing bool
	stops   []func()
}

// Connect makes the connection. A server that is not there, refuses the login or offers no TLS does not fail it: the connection is
// tried again for ever. It fails only for settings that cannot be used, such as a CA file that does not load.
func Connect(o Options) (*Queue, error) {
	q := &Queue{logger: o.Logger, closed: make(chan error, 1), renewed: make(chan struct{})}
	if q.logger == nil {
		q.logger = slog.Default()
	}
	nc, err := natsgo.Connect(o.URL, q.options(o)...)
	if err != nil {
		return nil, fmt.Errorf("the connection to the queue: %w", err)
	}
	q.nc = nc
	if q.js, err = jetstream.New(nc); err != nil {
		q.Close()
		return nil, fmt.Errorf("the connection to the queue: %w", err)
	}
	return q, nil
}

func (q *Queue) options(o Options) []natsgo.Option {
	opts := []natsgo.Option{
		natsgo.Name(connectionName),
		natsgo.MaxReconnects(-1),
		// nats.go by default closes the connection for ever at the same authentication error twice in a row, such as while a login
		// that has ended is renewed.
		natsgo.IgnoreAuthErrorAbort(),
		natsgo.RetryOnFailedConnect(true),
		natsgo.CustomReconnectDelay(q.delay),
		// nats.go by default keeps 8 MB of what is published while the connection is down and sends it at the next connect, also when
		// the caller was told long ago that the call failed. Any negative size refuses such a publish; the repeater sends again.
		natsgo.ReconnectBufSize(-1),
		natsgo.PingInterval(pingInterval),
		natsgo.MaxPingsOutstanding(pingsOutstanding),
		natsgo.ConnectHandler(func(*natsgo.Conn) { q.connected() }),
		natsgo.ReconnectHandler(func(*natsgo.Conn) { q.connected() }),
		natsgo.DisconnectErrHandler(func(_ *natsgo.Conn, err error) {
			if err != nil {
				q.logger.Warn("the connection to the queue was lost", "reason", err.Error())
			}
		}),
		natsgo.ErrorHandler(func(_ *natsgo.Conn, _ *natsgo.Subscription, err error) {
			q.logger.Warn("the queue reported an error", "reason", err.Error())
		}),
		natsgo.ClosedHandler(q.ended),
	}
	if o.InboxPrefix != "" {
		opts = append(opts, natsgo.CustomInboxPrefix(o.InboxPrefix))
	}
	switch {
	case o.CredsFile != "":
		opts = append(opts, natsgo.UserCredentials(o.CredsFile))
	case o.TokenFile != "":
		path := o.TokenFile
		opts = append(opts, natsgo.TokenHandler(func() string {
			// A file that cannot be read gives no token: the login is refused, and the next attempt reads it again.
			token, err := secretfile.Secret(path)
			if err != nil {
				q.logger.Warn("the token file of the queue cannot be read", "reason", err.Error())
			}
			return token
		}))
	}
	// The TLS configuration comes first, so that the CA file adds its pool to it.
	if o.CA != "" || o.ServerName != "" || o.CredsFile != "" || o.TokenFile != "" {
		opts = append(opts, natsgo.Secure(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: o.ServerName}))
	}
	if o.CA != "" {
		opts = append(opts, natsgo.RootCAs(o.CA))
	}
	return opts
}

// delay is the wait before the attempt of the given number, from 1, since the connection was lost.
func (q *Queue) delay(attempts int) time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	if attempts <= 1 {
		q.since = time.Now()
	}
	wait := reconnectWait
	if time.Since(q.since) > slowAfter {
		wait = slowWait
	}
	return wait + rand.N(reconnectJitter) //nolint:gosec // the spread of reconnects, not a secret
}

func (q *Queue) connected() {
	q.mu.Lock()
	defer q.mu.Unlock()
	close(q.renewed)
	q.renewed = make(chan struct{})
}

// renewal is closed when the connection is made again after this call.
func (q *Queue) renewal() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.renewed
}

func (q *Queue) ended(nc *natsgo.Conn) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closing {
		return
	}
	select {
	case q.closed <- fmt.Errorf("%w: the last error: %s", ErrClosed, fmt.Sprint(nc.LastError())):
	default:
	}
}

// Connected says whether the connection is up now.
func (q *Queue) Connected() bool { return q.nc.IsConnected() }

// Closed receives an error that is ErrClosed when the connection is closed for ever other than by Close.
func (q *Queue) Closed() <-chan error { return q.closed }

// Client is the transport of one component: atoom's transport/nats in the process, publishing to subject of the stream under the
// sender name, behind the wrapper. The deployment makes the stream; its duplicate window is what keeps a repeat from being stored
// twice, so it is longer than any call.
func (q *Queue) Client(stream, subject, sender string) (transportv1alpha1connect.TransportServiceClient, error) {
	driver, err := atoomnats.New(atoomnats.Options{
		JetStream: q.js, Stream: stream, Subject: subject, Consumer: unusedConsumer, Emitter: sender, Logger: q.logger,
	})
	if err != nil {
		return nil, err
	}
	hc, stop := atoomsocket.InProcess(driver.Handler())
	q.mu.Lock()
	q.stops = append(q.stops, stop)
	q.mu.Unlock()
	next := transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...)
	return &repeater{TransportServiceClient: next, renewal: q.renewal, up: q.Connected}, nil
}

// Close closes the connection, after what is in its buffer was written.
func (q *Queue) Close() {
	q.mu.Lock()
	q.closing = true
	stops := q.stops
	q.stops = nil
	q.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
	q.nc.Close()
}
