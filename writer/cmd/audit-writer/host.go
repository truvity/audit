package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/appconfigdata"
	awsdynamodb "github.com/aws/aws-sdk-go-v2/service/dynamodb"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"atoom.id/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	"atoom.id/blob/s3"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/call"
	"atoom.id/socket"
	"atoom.id/source/appconfig"
	storedyn "atoom.id/store/dynamodb"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"
	storepg "atoom.id/store/postgres"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	"atoom.id/transport/nats"

	"github.com/truvity/audit/writer/internal/writerd"
)

// errUsage marks a failure to build the host that is the flags' fault.
var errUsage = errors.New("usage")

// errNATSClosed is the end of a writer whose NATS connection was closed for ever: it would read nothing again.
var errNATSClosed = errors.New("the NATS connection is closed for ever")

// The constructors of the clients of the cloud, which a test replaces.
var (
	newS3Client = func(ctx context.Context, pathStyle bool) (s3.API, error) {
		cfg, err := config.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, err
		}
		return awss3.NewFromConfig(cfg, func(o *awss3.Options) {
			o.UsePathStyle = pathStyle
			o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
			o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		}), nil
	}
	newAppConfigClient = func(ctx context.Context) (appconfig.API, error) {
		cfg, err := config.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, err
		}
		return appconfigdata.NewFromConfig(cfg), nil
	}
	newDynamoDB = func(ctx context.Context) (storedyn.API, error) {
		cfg, err := config.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, err
		}
		return awsdynamodb.NewFromConfig(cfg), nil
	}
	dialNATS = func(url string, opts ...natsgo.Option) (jetstream.JetStream, func(), error) {
		nc, err := natsgo.Connect(url, opts...)
		if err != nil {
			return nil, nil, err
		}
		js, err := jetstream.New(nc)
		if err != nil {
			nc.Close()
			return nil, nil, err
		}
		return js, nc.Close, nil
	}
)

// batchWindow and pullWait are the writer's batch window and how long one pull of the NATS driver waits; zero is the default of each.
// A test shortens them.
var batchWindow, pullWait time.Duration

// minAckWait is the bound an ack wait must be longer than: the writer's batch bound of 30 seconds (record 0026). Deployments use 60.
const minAckWait = writerd.BatchBound

// host is a writer with its side built, and what to close after it.
type host struct {
	server  *writerd.Server
	closers []func()
	js      jetstream.JetStream // the connection of --transport-nats, which the consumption stream shares
	lost    chan error          // told when that connection is closed for ever; nil without one
}

func (h *host) close() {
	for i := len(h.closers) - 1; i >= 0; i-- {
		h.closers[i]()
	}
}

// run runs the writer until ctx ends, a failure the writer cannot go on after, or the end of its NATS connection. A closed connection
// does not come back, while the writer would go on opening the transport's stream on it and, under a lease, hold the lease: so the
// writer ends with an error, and what runs the process starts it again.
func (h *host) run(ctx context.Context) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		select {
		case err := <-h.lost:
			cancel(err)
		case <-ctx.Done():
		}
	}()
	err := h.server.Run(ctx)
	if cause := context.Cause(ctx); errors.Is(cause, errNATSClosed) {
		return cause
	}
	return err
}

// build makes the four ports of the flags, the lease's store when the flags name one, and the writer on them. It reaches no service
// but the source of the documents and the NATS server.
func build(ctx context.Context, f flags) (*host, error) {
	h := &host{}
	ok := false
	defer func() {
		if !ok {
			h.close()
		}
	}()
	docs, err := h.openDocuments(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("the documents: %w", err)
	}
	tr, err := h.transport(ctx, f)
	if err != nil {
		return nil, err
	}
	blob, err := h.blob(ctx, f)
	if err != nil {
		return nil, err
	}
	keys, err := h.seal(f)
	if err != nil {
		return nil, err
	}
	lease, err := h.lease(ctx, f)
	if err != nil {
		return nil, err
	}
	pub, err := h.usage(ctx, f)
	if err != nil {
		return nil, err
	}
	s, err := writerd.New(writerd.Config{
		Scope: f.scope, Project: f.project, Instance: f.instance,
		Documents: docs, Keys: keys, Blob: blob, Transport: tr, Lease: lease, UsagePublisher: pub, WorkloadEmitters: f.workloadEmitters,
		BatchWindow: batchWindow,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	h.server = s
	ok = true
	return h, nil
}

// dial is the HTTP client of a socket beside the process.
func (h *host) dial(path string) connect.HTTPClient {
	c := socket.Client(path)
	h.closers = append(h.closers, c.CloseIdleConnections)
	return c
}

// seal is the client of the seal switch: the socket of a seal host beside the process, or the project's seal host on the network
// (record 0031), over TLS 1.3 with the server's certificate checked against the CA file and the server name, and the projected
// ServiceAccount token of the token file, read at every call, on every request.
func (h *host) seal(f flags) (sealv1alpha1connect.SealServiceClient, error) {
	if f.sealURL == "" {
		return sealv1alpha1connect.NewSealServiceClient(h.dial(f.sealSocket), "http://seal", call.ClientOptions()...), nil
	}
	c, err := socket.DialTLS(socket.DialConfig{Address: f.sealAddress, ServerName: f.sealServerName, CAFile: f.sealCA, TokenFile: f.sealTokenFile})
	if err != nil {
		return nil, fmt.Errorf("the seal host: %w", err)
	}
	h.closers = append(h.closers, c.CloseIdleConnections)
	return sealv1alpha1connect.NewSealServiceClient(c, "https://seal", call.ClientOptions()...), nil
}

// transport is the transport switch: atoom's transport/nats in the process, or the receive socket of a driver beside it.
func (h *host) transport(ctx context.Context, f flags) (writerd.Transport, error) {
	if f.transportSocket != "" {
		c := transportv1alpha1connect.NewTransportServiceClient(h.dial(f.transportSocket), "http://transport", call.ClientOptions()...)
		return writerd.TransportClient(c), nil
	}
	lost := make(chan error, 1)
	closed := natsgo.ClosedHandler(func(nc *natsgo.Conn) {
		select {
		case lost <- fmt.Errorf("%w: the last error: %s", errNATSClosed, fmt.Sprint(nc.LastError())):
		default:
		}
	})
	js, closeNATS, err := dialNATS(f.transportNATS, append(natsOptions(f), closed)...)
	if err != nil {
		return nil, fmt.Errorf("the NATS connection: %w", err)
	}
	h.closers = append(h.closers, closeNATS)
	h.js = js
	h.lost = lost
	// The deployment made the consumer (Create off); it must be the one record 0020 asks for, or the writer does not start.
	c, err := js.Consumer(ctx, f.natsStream, f.natsConsumer)
	if err != nil {
		return nil, fmt.Errorf("the consumer %s of the stream %s: %w", f.natsConsumer, f.natsStream, err)
	}
	if err := checkConsumer(c.CachedInfo()); err != nil {
		return nil, err
	}
	svc, err := nats.New(nats.Options{JetStream: js, Role: nats.RoleReceive, Stream: f.natsStream, Consumer: f.natsConsumer, WaitTime: pullWait})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	hc, stop := socket.InProcess(svc.Handler())
	h.closers = append(h.closers, stop)
	return writerd.TransportClient(transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...)), nil
}

// usagePublisherConsumer and usageEmitter name the driver of the consumption stream. The driver asks for a consumer name and never pulls
// from it, as the writer only emits through it.
const (
	usagePublisherConsumer = "audit-writer-usage"
	usageEmitter           = "audit-writer"
)

// usage is the consumption stream of the flags (record 0033), or nil when none is named: atoom's transport/nats on the connection of
// the transport, publishing to the subject of a stream that the deployment made, or the emit socket of a driver beside the process.
// The stream must exist; the writer makes none.
func (h *host) usage(ctx context.Context, f flags) (writerd.UsagePublisher, error) {
	switch {
	case f.usageSocket != "":
		return transportv1alpha1connect.NewTransportServiceClient(h.dial(f.usageSocket), "http://usage", call.ClientOptions()...), nil
	case f.usageNATSStream != "":
		if _, err := h.js.Stream(ctx, f.usageNATSStream); err != nil {
			return nil, fmt.Errorf("the consumption stream %s: %w", f.usageNATSStream, err)
		}
		svc, err := nats.New(nats.Options{JetStream: h.js, Role: nats.RoleBoth, Stream: f.usageNATSStream, Subject: f.usageNATSSubject,
			Consumer: usagePublisherConsumer, Emitter: usageEmitter})
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errUsage, err)
		}
		hc, stop := socket.InProcess(svc.Handler())
		h.closers = append(h.closers, stop)
		return transportv1alpha1connect.NewTransportServiceClient(hc, "http://usage", call.ClientOptions()...), nil
	}
	return nil, nil
}

// natsOptions are the options of the NATS connection of the flags: the credentials, and TLS with the CA file and the name the server's
// certificate must hold. The connection is tried again for ever, after a refused login too: nats.go by default closes it at the same
// authentication error twice in a row, such as while a login that has ended is renewed. Nothing published while the connection is away is
// kept by nats.go and sent at the next connect: a publish to the consumption stream whose call failed is not stored later by itself.
func natsOptions(f flags) []natsgo.Option {
	opts := []natsgo.Option{natsgo.Name("audit-writer"), natsgo.MaxReconnects(-1), natsgo.IgnoreAuthErrorAbort(), natsgo.ReconnectBufSize(-1)}
	switch {
	case f.natsCreds != "":
		opts = append(opts, natsgo.UserCredentials(f.natsCreds))
	case f.natsTokenFile != "":
		// Read at every connect, so that a token the deployment renews is the current one.
		path := f.natsTokenFile
		opts = append(opts, natsgo.TokenHandler(func() string {
			b, err := os.ReadFile(path) //nolint:gosec // the path is the operator's flag
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(b))
		}))
	}
	// The TLS configuration comes first, so that the CA file adds its pool to it.
	if f.natsServerName != "" {
		opts = append(opts, natsgo.Secure(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: f.natsServerName}))
	}
	if f.natsCA != "" {
		opts = append(opts, natsgo.RootCAs(f.natsCA))
	}
	return opts
}

// checkConsumer refuses a consumer that is not the one record 0020 asks for: durable, pulled (no deliver subject), with an explicit
// acknowledgement of each message, and an ack wait longer than the writer's batch bound (record 0026). With another ack policy JetStream
// would take a message as done before the writer sealed it (none) or with a later one (all).
func checkConsumer(info *jetstream.ConsumerInfo) error {
	switch {
	case info == nil:
		return errors.New("the consumer: no information")
	case info.Config.Durable == "":
		return errors.New("the consumer is not durable")
	case info.Config.DeliverSubject != "":
		return errors.New("the consumer is a push consumer; the writer pulls")
	case info.Config.AckPolicy != jetstream.AckExplicitPolicy:
		return fmt.Errorf("the consumer's ack policy is %s; the writer needs explicit", info.Config.AckPolicy)
	}
	return checkAckWait(info.Config.AckWait)
}

// checkAckWait refuses an ack wait that a batch can outlast.
func checkAckWait(d time.Duration) error {
	if d <= minAckWait {
		return fmt.Errorf("the consumer's ack wait is %s; the writer needs more than %s", d, minAckWait)
	}
	return nil
}

// blob is the blob switch: atoom's blob/s3 in the process, or the socket of a driver beside it. The host declares the writer's two
// pointers to the in-process driver; a driver beside it is declared them by its own flags.
func (h *host) blob(ctx context.Context, f flags) (writerd.Blob, error) {
	if f.blobSocket != "" {
		return blobv1alpha1connect.NewBlobServiceClient(h.dial(f.blobSocket), "http://blob", call.ClientOptions()...), nil
	}
	opts := s3.Options{Bucket: f.blobS3, Prefix: f.blobS3Prefix, Pointers: writerd.Pointers, S3: noS3{}}
	// The options are checked before the AWS configuration is read: a bad flag is a usage error.
	if _, err := s3.New(opts); err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	api, err := newS3Client(ctx, f.blobS3PathStyle)
	if err != nil {
		return nil, fmt.Errorf("the AWS configuration: %w", err)
	}
	opts.S3 = api
	return s3.New(opts)
}

// lease is the lease of the flags, or nil for a writer without one: the store/dynamodb or store/postgres driver linked in the process,
// or the socket of a store driver beside it. The writer refuses a store that does not declare strict durability when it starts.
func (h *host) lease(ctx context.Context, f flags) (*writerd.Lease, error) {
	var items writerd.Store
	switch f.leaseStore {
	case "":
		return nil, nil
	case leaseSocket:
		items = storev1alpha1connect.NewItemServiceClient(h.dial(f.leaseSocket), "http://store", call.ClientOptions()...)
	case leasePostgres:
		pg, err := h.postgresLease(ctx, f)
		if err != nil {
			return nil, err
		}
		items = pg
	default:
		api, err := newDynamoDB(ctx)
		if err != nil {
			return nil, fmt.Errorf("the AWS configuration: %w", err)
		}
		svc, err := storedyn.New(storedyn.Options{DynamoDB: api, Table: f.leaseTable})
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errUsage, err)
		}
		hc, stop := socket.InProcess(svc.Handler())
		h.closers = append(h.closers, stop)
		items = storev1alpha1connect.NewItemServiceClient(hc, "http://store", call.ClientOptions()...)
	}
	return &writerd.Lease{Store: items, Duration: f.leaseDuration, Renew: f.leaseRenew, Skew: f.leaseSkew}, nil
}

// postgresLease links store/postgres in the process on the tables that the deployment made in the schema of the flags. The connection
// string is read from its file here, once, and never printed; the password file, when named, is read again at each new connection.
// Every PG* environment variable is removed first, so only the flags and their files configure the lease (record 0020), and a
// connection string that does not verify the server (sslmode=verify-full on every host it may try) is refused as a usage error. The
// pool connects lazily, so building reaches nothing. The writer makes no table, as it makes no stream or consumer: the deployment makes
// them (atoom's `postgres create-schema`, or the SQL of `postgres schema`). The lease item has no expiry and writes no change log, so
// the driver's sweeper is not run.
func (h *host) postgresLease(ctx context.Context, f flags) (writerd.Store, error) {
	b, err := os.ReadFile(f.leasePostgresDSNFile)
	if err != nil {
		return nil, fmt.Errorf("the lease's connection string: %w", err)
	}
	dsn := strings.TrimSpace(string(b))
	if dsn == "" {
		return nil, fmt.Errorf("the lease's connection string: the file %s is empty", f.leasePostgresDSNFile)
	}
	if names := clearPGEnv(); len(names) > 0 {
		slog.Warn("the PG* environment variables are ignored: the lease takes its settings from its flags and their files", "names", names)
	}
	if err := requireVerifyFull(dsn); err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	pool, err := storepg.Open(ctx, storepg.Settings{DSN: dsn, PasswordFile: f.leasePostgresPasswordFile})
	if err != nil {
		return nil, fmt.Errorf("the lease's PostgreSQL: %w", err)
	}
	h.closers = append(h.closers, pool.Close)
	schema := f.leasePostgresSchema
	svc, err := storepg.New(storepg.Options{Pool: pool, Schema: schema})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	hc, stop := socket.InProcess(svc.Handler())
	h.closers = append(h.closers, stop)
	return checkedStore{
		ItemServiceClient: storev1alpha1connect.NewItemServiceClient(hc, "http://store", call.ClientOptions()...),
		check:             func(ctx context.Context) error { return storepg.CheckSchema(ctx, pool, schema) },
	}, nil
}

// checkedStore is a linked store whose Capabilities first asks the server whether it can keep what the driver declares. store/postgres
// declares strict durability whatever the server it reaches; storepg.CheckSchema refuses a server with fsync off, a standby, and tables
// that are absent or of another version. The writer reads the capabilities when it starts and when it checks (writerd's strict), so a
// server that cannot hold the lease stops both, and the lease never runs on it.
type checkedStore struct {
	storev1alpha1connect.ItemServiceClient
	check func(context.Context) error
}

func (c checkedStore) Capabilities(ctx context.Context, req *connect.Request[storev1alpha1.CapabilitiesRequest]) (*connect.Response[storev1alpha1.CapabilitiesResponse], error) {
	if err := c.check(ctx); err != nil {
		return nil, err
	}
	return c.ItemServiceClient.Capabilities(ctx, req)
}

// noS3 stands in for the S3 client while the flags are checked; it is never called.
type noS3 struct{ s3.API }
