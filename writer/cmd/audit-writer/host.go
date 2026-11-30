package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/appconfigdata"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	"github.com/truvity/atoom/blob/s3"
	"github.com/truvity/atoom/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"github.com/truvity/atoom/common/call"
	"github.com/truvity/atoom/socket"
	"github.com/truvity/atoom/source/appconfig"
	"github.com/truvity/atoom/source/file"
	sourcev1alpha1 "github.com/truvity/atoom/source/gen/atoom/source/v1alpha1"
	"github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	"github.com/truvity/atoom/transport/nats"

	"github.com/truvity/audit/writer/internal/writerd"
)

// errUsage marks a failure to build the host that is the flags' fault.
var errUsage = errors.New("usage")

// Source is the source port as the host reads it: Read, as the generated client, the in-process file driver and the in-process
// AppConfig driver all have it.
type Source interface {
	Read(ctx context.Context, req *connect.Request[sourcev1alpha1.ReadRequest]) (*connect.Response[sourcev1alpha1.ReadResponse], error)
}

// DocumentLoader turns the signed documents of a source into the writer's documents, each verified against the publisher pins as signed
// configuration (record 0020, "The configuration before B7"). It is the seam of the adapter over the loader of audit's configuration
// kinds, which comes in a pull request of its own.
type DocumentLoader interface {
	Load(ctx context.Context, src Source, pins []byte) (writerd.Documents, error)
}

// loader is the host's DocumentLoader; a test replaces it.
var loader DocumentLoader = noLoader{}

// noLoader is the loader until the adapter exists: no writer starts without verified documents.
type noLoader struct{}

func (noLoader) Load(context.Context, Source, []byte) (writerd.Documents, error) {
	return nil, errors.New("the loader of the signed documents is not built yet")
}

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

// minAckWait is the least ack wait the writer starts on. Record 0020 asks for an ack wait longer than the writer's longest bounded batch
// (record 0002), which has no figure yet; the batch window is the least that bound can be, so a consumer whose ack wait is not longer than
// it is refused.
const minAckWait = writerd.DefaultBatchWindow

// natsSubject is the subject given to the driver, which requires one for Emit. The writer only receives and acknowledges, so nothing is
// ever published to it.
const natsSubject = "audit-writer.receives-only"

// host is a writer with its side built, and what to close after it.
type host struct {
	server  *writerd.Server
	closers []func()
}

func (h *host) close() {
	for i := len(h.closers) - 1; i >= 0; i-- {
		h.closers[i]()
	}
}

// build makes the four ports of the flags and the writer on them. It reaches no service but the NATS server and the source.
func build(ctx context.Context, f flags) (*host, error) {
	h := &host{}
	ok := false
	defer func() {
		if !ok {
			h.close()
		}
	}()
	pins, err := os.ReadFile(f.publisherPins)
	if err != nil {
		return nil, fmt.Errorf("%w: --publisher-pins: %w", errUsage, err)
	}
	tr, err := h.transport(ctx, f)
	if err != nil {
		return nil, err
	}
	blob, err := h.blob(ctx, f)
	if err != nil {
		return nil, err
	}
	src, err := h.source(ctx, f)
	if err != nil {
		return nil, err
	}
	docs, err := loader.Load(ctx, src, pins)
	if err != nil {
		return nil, fmt.Errorf("the documents: %w", err)
	}
	keys := sealv1alpha1connect.NewSealServiceClient(h.dial(f.sealSocket), "http://seal", call.ClientOptions()...)
	s, err := writerd.New(writerd.Config{
		Scope: f.scope, Project: f.project, Instance: f.instance,
		Documents: docs, Keys: keys, Blob: blob, Transport: tr,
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

// transport is the transport switch: atoom's transport/nats in the process, or the receive socket of a driver beside it.
func (h *host) transport(ctx context.Context, f flags) (writerd.Transport, error) {
	if f.transportSocket != "" {
		c := transportv1alpha1connect.NewTransportServiceClient(h.dial(f.transportSocket), "http://transport", call.ClientOptions()...)
		return writerd.TransportClient(c), nil
	}
	opts := []natsgo.Option{natsgo.Name("audit-writer"), natsgo.MaxReconnects(-1)}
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
	if f.natsCA != "" {
		opts = append(opts, natsgo.RootCAs(f.natsCA))
	}
	js, closeNATS, err := dialNATS(f.transportNATS, opts...)
	if err != nil {
		return nil, fmt.Errorf("the NATS connection: %w", err)
	}
	h.closers = append(h.closers, closeNATS)
	// The deployment made the consumer (Create off); its ack wait must outlast a batch, or JetStream delivers a batch again while the
	// writer still seals it.
	c, err := js.Consumer(ctx, f.natsStream, f.natsConsumer)
	if err != nil {
		return nil, fmt.Errorf("the consumer %s of the stream %s: %w", f.natsConsumer, f.natsStream, err)
	}
	if err := checkAckWait(c.CachedInfo().Config.AckWait); err != nil {
		return nil, err
	}
	svc, err := nats.New(nats.Options{JetStream: js, Stream: f.natsStream, Subject: natsSubject, Consumer: f.natsConsumer, Emitter: "audit-writer"})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	hc, stop := socket.InProcess(svc.Handler())
	h.closers = append(h.closers, stop)
	return writerd.TransportClient(transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...)), nil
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

// noS3 stands in for the S3 client while the flags are checked; it is never called.
type noS3 struct{ s3.API }

// source is the source switch: the file driver over a directory, or the AppConfig driver, both in the process.
func (h *host) source(ctx context.Context, f flags) (Source, error) {
	if f.configDir != "" {
		dir, err := file.Open(f.configDir)
		if err != nil {
			return nil, fmt.Errorf("%w: --config-dir: %w", errUsage, err)
		}
		h.closers = append(h.closers, func() { _ = dir.Close() })
		return file.New(file.Options{Dir: dir})
	}
	api, err := newAppConfigClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("the AWS configuration: %w", err)
	}
	svc, err := appconfig.New(appconfig.Options{AppConfig: api, Application: f.appConfigApp, Environment: f.appConfigEnv})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUsage, err)
	}
	return svc, nil
}
