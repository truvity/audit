package writerd

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	blobv1alpha1 "github.com/truvity/atoom/blob/gen/atoom/blob/v1alpha1"
	sealv1alpha1 "github.com/truvity/atoom/blocks/seal/gen/atoom/seal/v1alpha1"
	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
	transportv1alpha1 "github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1"
	"github.com/truvity/atoom/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
)

// The writer's side facing its host (record 0020, "What changes in it"): four small interfaces that the host fills, and a fifth,
// the store of the lease, for a writer that runs under one. The writer knows no socket and no policy service. A host gives it the
// documents of its project, the seal port of its own seal host, its blob driver, its transport and, under a lease, the store.

// Documents is where the writer reads the documents of its project: AuditLog, AuditCatalogue and the Meter documents (record
// 0020, "The configuration before B7"; record 0007). The host loads and checks them as configuration documents before it gives them; the
// writer checks what it needs of them and starts on nothing less. An error is no start.
type Documents interface {
	AuditLog(ctx context.Context) (AuditLog, error)
	AuditCatalogue(ctx context.Context) (AuditCatalogue, error)
	// Meters are the meters the Meter documents declare, by name. A project with no Meter document has none, and that is no
	// error: the writer then refuses every usage event.
	Meters(ctx context.Context) (map[string]MeterDecl, error)
}

// MeterDecl is what the writer reads of a Meter item (docs/reference/config-kinds.md, record 0007).
type MeterDecl struct {
	Unit     string   // a lower-case word
	Kind     string   // count or gauge
	Outcomes []string // the outcomes it records, success and failure; empty is success alone
	Retired  bool     // no release emits a retired meter
}

// AuditLog is what the writer reads of the project's AuditLog (docs/reference/config-kinds.md).
type AuditLog struct {
	// Scope is the scope's name. The writer checks it against its own (Config.Scope), and a record names it in
	// metadata.log_name.
	Scope string
	// Project is the project: the writer checks it against its own (Config.Project), and a record names it in
	// metadata.product.name.
	Project string
	// LockMode is the lock mode of the log's store: none, removable or compliance.
	LockMode string
	// Logs are the logs of the project. The writer writes the one of kind audit and, when one is declared, the one of kind usage.
	Logs []LogDecl
}

// LogDecl is one log of a project.
type LogDecl struct {
	Kind   string // audit or usage
	ID     string // the log's name below its kind: <kind>/<id>/
	Origin string // the origin line of its checkpoints: <host>/<scope>/<project>/<kind>/<log>
}

// AuditCatalogue is what the writer reads of the project's AuditCatalogue: the action table of the newest release, with the
// schema of each action (docs/reference/action-table-and-catalogue.md).
type AuditCatalogue struct {
	Release string   // the newest release it covers: a semantic version, without "v"
	Policy  uint32   // the version of the schema policy the documents were made to
	Actions []string // metadata.event_code of every record the project may emit
	// Schemas are the documents by file name: defs.schema.json and <action>.schema.json for each action.
	Schemas map[string]string
	// ActionMeters are the names of the meters each metered action may carry (record 0028). An action that is not in it carries
	// no usage.
	ActionMeters map[string][]string
}

// Keys is the part of atoom's seal port that the writer calls (record 0020, "The seal host"): PublicKey and Sign under the
// purpose log for the checkpoints, and Seal under the purpose evidence for each record and each quarantined message. It has no
// Open: the writer never opens what it sealed. Whether a Seal may make a missing key (MayCreate) is the rule of the seal host,
// not a field of the call. The generated client of the seal port (sealv1alpha1connect.SealServiceClient, over a socket or
// atoom's in-process transport) is one, and so is the in-process block (*seal.Block).
type Keys interface {
	PublicKey(ctx context.Context, req *connect.Request[sealv1alpha1.PublicKeyRequest]) (*connect.Response[sealv1alpha1.PublicKeyResponse], error)
	Sign(ctx context.Context, req *connect.Request[sealv1alpha1.SignRequest]) (*connect.Response[sealv1alpha1.SignResponse], error)
	Seal(ctx context.Context, req *connect.Request[sealv1alpha1.SealRequest]) (*connect.Response[sealv1alpha1.SealResponse], error)
}

// Blob is atoom's blob port as the writer calls it: Create is the write-once fence, and Put replaces only the two pointers
// (Pointers). The generated client of a driver's socket (blobv1alpha1connect.BlobServiceClient) is one, and so is atoom's
// in-process blob/s3 driver (*s3.Service).
type Blob interface {
	Create(ctx context.Context, req *connect.Request[blobv1alpha1.CreateRequest]) (*connect.Response[blobv1alpha1.CreateResponse], error)
	Put(ctx context.Context, req *connect.Request[blobv1alpha1.PutRequest]) (*connect.Response[blobv1alpha1.PutResponse], error)
	Get(ctx context.Context, req *connect.Request[blobv1alpha1.BlobGetRequest]) (*connect.Response[blobv1alpha1.BlobGetResponse], error)
	List(ctx context.Context, req *connect.Request[blobv1alpha1.BlobListRequest]) (*connect.Response[blobv1alpha1.BlobListResponse], error)
}

// Pointers are the last path segments of the two objects the writer replaces, which the host declares to its blob driver as its
// pointers (atoom 0.9.0, B12): the checkpoint pointer of each log and the writer's state. Every other object is written once.
var Pointers = []string{"checkpoint", "writer-state"}

// Store is the part of atoom's store port that the lease calls (record 0020, "One active replica by lease"): Capabilities at the
// start, to refuse a lossy store, Get to read the lease item, and Transact for the conditional write under the version guard. The
// generated client of the port (storev1alpha1connect.ItemServiceClient), over a socket or atoom's in-process transport to
// store/dynamodb linked in the process, is one.
type Store interface {
	Capabilities(ctx context.Context, req *connect.Request[storev1alpha1.CapabilitiesRequest]) (*connect.Response[storev1alpha1.CapabilitiesResponse], error)
	Get(ctx context.Context, req *connect.Request[storev1alpha1.ItemGetRequest]) (*connect.Response[storev1alpha1.ItemGetResponse], error)
	Transact(ctx context.Context, req *connect.Request[storev1alpha1.TransactRequest]) (*connect.Response[storev1alpha1.TransactResponse], error)
}

// Transport is atoom's transport port as the writer consumes it: one stream of deliveries at a time, and the acknowledgement of
// what is durable. The message is atoom's generic one, Message{id, payload} (atoom 0.9.0, B12). TransportClient makes one of the
// generated client of the port.
type Transport interface {
	// Receive opens the stream of deliveries, at most maxBatch in one response. A new stream starts again from the oldest message
	// that is not acknowledged.
	Receive(ctx context.Context, maxBatch int) (Deliveries, error)
	// Ack tells the transport that the deliveries are done.
	Ack(ctx context.Context, deliveryIDs []uint64) error
}

// Deliveries is an open stream of deliveries, read as a generated client reads a server stream.
type Deliveries interface {
	// Receive waits for the next response and says whether there is one; false when the stream ended (Err says why).
	Receive() bool
	// Msg is the response that Receive read.
	Msg() *transportv1alpha1.ReceiveResponse
	// Err is the error that ended the stream, or nil when it ended cleanly.
	Err() error
	// Close ends the stream.
	Close() error
}

// TransportClient is the Transport of a generated client of atoom's transport port: over the receive socket of a driver beside
// the writer, or over atoom's in-process transport to a driver linked in the process.
func TransportClient(c transportv1alpha1connect.TransportServiceClient) Transport {
	return transportClient{c}
}

type transportClient struct {
	c transportv1alpha1connect.TransportServiceClient
}

func (t transportClient) Receive(ctx context.Context, maxBatch int) (Deliveries, error) {
	if maxBatch <= 0 || maxBatch > 1<<16 {
		return nil, errors.New("writerd: the batch bound is out of range")
	}
	return t.c.Receive(ctx, connect.NewRequest(&transportv1alpha1.ReceiveRequest{MaxBatch: uint32(maxBatch)}))
}

func (t transportClient) Ack(ctx context.Context, deliveryIDs []uint64) error {
	_, err := t.c.Ack(ctx, connect.NewRequest(&transportv1alpha1.AckRequest{DeliveryIds: deliveryIDs}))
	return err
}
