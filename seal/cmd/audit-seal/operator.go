package main

// What the two commands of an operator share (record 0051): their settings, who runs them, and the parts they reach the
// installation by. Each is a program that a person starts and that ends. Neither serves anything, and neither asks the running
// seal host to open or to wrap: the only thing asked of it is the pseudonym of the person, as every emitter asks.

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"atoom.id/blob/gen/atoom/blob/v1alpha1/blobv1alpha1connect"
	blobs3 "atoom.id/blob/s3"
	atoomseal "atoom.id/blocks/seal"
	sealv1alpha1 "atoom.id/blocks/seal/gen/atoom/seal/v1alpha1"
	"atoom.id/blocks/seal/gen/atoom/seal/v1alpha1/sealv1alpha1connect"
	"atoom.id/common/call"
	keyv1alpha1 "atoom.id/key/gen/atoom/key/v1alpha1"
	"atoom.id/key/gen/atoom/key/v1alpha1/keyv1alpha1connect"
	atoomsocket "atoom.id/socket"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"
	"atoom.id/transport/gen/atoom/transport/v1alpha1/transportv1alpha1connect"
	"atoom.id/transport/sqs"

	"github.com/truvity/audit/seal"
)

// operatorSettings is the settings file of the two commands, the reviewed configuration of record 0051: what the installation
// delivers, and not what the person types. No flag names a recipient key or a person.
type operatorSettings struct {
	Installation string `json:"installation"`
	Scope        string `json:"scope"`

	KeyDriver      string `json:"key_driver"`
	KeyDir         string `json:"key_dir,omitempty"`
	KMSAliasPrefix string `json:"kms_alias_prefix,omitempty"`
	KMSWrappingKey string `json:"kms_wrapping_key,omitempty"`

	StoreDriver   string `json:"store_driver"`
	DynamoDBTable string `json:"dynamodb_table,omitempty"`
	StoreSocket   string `json:"store_socket,omitempty"`

	RecoveryKeys  []string `json:"recovery_keys,omitempty"`
	NoRecoveryKey bool     `json:"no_recovery_key,omitempty"`

	ConfigDir       string `json:"config_dir,omitempty"`
	SourceAppConfig string `json:"source_appconfig,omitempty"`

	// SealHost is the installation's running seal host, asked for the person's pseudonym alone, as an emitter of the operator project.
	SealHost struct {
		Socket     string `json:"socket,omitempty"`
		Address    string `json:"address,omitempty"`
		CAFile     string `json:"ca_file,omitempty"`
		TokenFile  string `json:"token_file,omitempty"`
		ServerName string `json:"server_name,omitempty"`
	} `json:"seal_host"`
	PseudonymLabel string `json:"pseudonym_label"`

	// OperatorLog is where the records of the commands go: the queue of the operator project.
	OperatorLog struct {
		Socket      string `json:"socket,omitempty"`
		SQSQueueURL string `json:"sqs_queue_url,omitempty"`
	} `json:"operator_log"`

	// Logs is the bucket of each project whose entries open reads.
	Logs map[string]logPlace `json:"logs,omitempty"`
}

// logPlace is the bucket of one project: S3, or a blob driver on a socket.
type logPlace struct {
	S3Bucket    string `json:"s3_bucket,omitempty"`
	S3Prefix    string `json:"s3_prefix,omitempty"`
	S3PathStyle bool   `json:"s3_path_style,omitempty"`
	BlobSocket  string `json:"blob_socket,omitempty"`
}

const settingsMax = 1 << 20

// readSettings reads the settings file, which the administrator installs. A member that it does not know is refused, so that a
// misspelt one is not left out in silence.
func readSettings(file string) (operatorSettings, error) {
	var s operatorSettings
	if err := checkSurroundings(); err != nil {
		return s, err
	}
	data, err := readTrusted("--config", file, settingsMax)
	if err != nil {
		return s, fmt.Errorf("the settings: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("the settings %s: %w", file, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return s, fmt.Errorf("the settings %s: more after the object", file)
	}
	return s, s.check()
}

func (s operatorSettings) check() error {
	var problems []string
	add := func(p string) { problems = append(problems, p) }
	if s.Installation == "" || s.Scope == "" {
		add("installation and scope are required")
	}
	f := s.serveFlags()
	problems = append(problems, keyDriverProblems(f)...)
	switch {
	case s.StoreDriver == storeDynamo && s.DynamoDBTable != "" && s.StoreSocket == "":
	case s.StoreDriver == storeOnSocket && s.StoreSocket != "" && s.DynamoDBTable == "":
	default:
		add("store_driver is dynamodb with dynamodb_table, or socket with store_socket")
	}
	if (len(s.RecoveryKeys) == 0) != s.NoRecoveryKey {
		add("exactly one of recovery_keys and no_recovery_key: " + recoveryChoice)
	}
	if (s.ConfigDir == "") == (s.SourceAppConfig == "") {
		add("exactly one of config_dir and source_appconfig: the AuditErasure document says whose keys are erased")
	}
	if app, env, ok := strings.Cut(s.SourceAppConfig, "/"); s.SourceAppConfig != "" && (!ok || app == "" || env == "" || strings.Contains(env, "/")) {
		add("source_appconfig is APP/ENV")
	}
	if len(problems) > 0 {
		return errors.New("the settings: " + strings.Join(problems, "; "))
	}
	return nil
}

// recordProblems is what the settings lack to send the records of a command.
func (s operatorSettings) recordProblems() error {
	h := s.SealHost
	switch {
	case (h.Socket == "") == (h.Address == ""):
		return errors.New("the settings: seal_host is socket, or address with ca_file and token_file")
	case h.Address != "" && (h.CAFile == "" || h.TokenFile == ""):
		return errors.New("the settings: seal_host.address goes with ca_file and token_file")
	case s.PseudonymLabel == "":
		return errors.New("the settings: pseudonym_label is required: the label of the operator project's pseudonyms")
	case (s.OperatorLog.Socket == "") == (s.OperatorLog.SQSQueueURL == ""):
		return errors.New("the settings: operator_log is socket or sqs_queue_url")
	}
	return nil
}

// serveFlags are the settings in the form that serve's openers of the drivers take.
func (s operatorSettings) serveFlags() serveFlags {
	f := serveFlags{
		installation: s.Installation, keyDriver: s.KeyDriver, keyDir: s.KeyDir, kmsAliasPrefix: s.KMSAliasPrefix, kmsKeys: map[string]string{},
		storeDriver: s.StoreDriver, table: s.DynamoDBTable, storeSocket: s.StoreSocket, configDir: s.ConfigDir, appConfig: s.SourceAppConfig,
		serves:  seal.Installation{Scope: s.Scope},
		clients: awsClients{kms: operatorKMS, dynamoDB: operatorDynamoDB, appConfig: operatorAppConfig},
	}
	if s.KMSWrappingKey != "" {
		f.kmsKeys[atoomseal.DefaultWrappingPurpose] = s.KMSWrappingKey
	}
	return f
}

// readOnlyKeys is the key port of a command: it makes no key. The block asks Ensure for the wrapping key at its start, and a command
// that made one would hide a wrong setting behind a new key that opens nothing.
type readOnlyKeys struct {
	keyv1alpha1connect.KeyStoreServiceClient
}

func (k readOnlyKeys) Ensure(ctx context.Context, req *connect.Request[keyv1alpha1.EnsureRequest]) (*connect.Response[keyv1alpha1.EnsureResponse], error) {
	res, err := k.PublicKey(ctx, connect.NewRequest(&keyv1alpha1.PublicKeyRequest{Purpose: req.Msg.GetPurpose()}))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&keyv1alpha1.EnsureResponse{SpkiDer: res.Msg.GetSpkiDer()}), nil
}

// operation is what a command holds of the installation once it may start: nothing in it has opened a key.
type operation struct {
	settings operatorSettings
	keys     keyv1alpha1connect.KeyStoreServiceClient
	// items is the store; it refuses every write unless the command writes wraps.
	items    storev1alpha1connect.ItemServiceClient
	erased   seal.Erased
	own      *ecdh.PublicKey
	recovery []seal.RecoveryKey
	stops    []func()
}

// noWrites is the store of a command that writes no wrap: its role may not, and the command does not try.
type noWrites struct {
	storev1alpha1connect.ItemServiceClient
}

func (noWrites) Transact(context.Context, *connect.Request[storev1alpha1.TransactRequest]) (*connect.Response[storev1alpha1.TransactResponse], error) {
	return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this command writes nothing to the store of wraps"))
}

// softwareKeysAllowed is a seam of the tests, which have no key service.
var softwareKeysAllowed = false

// errSoftwareDriver is why a command does not run with the software key driver.
var errSoftwareDriver = errors.New("key_driver software is refused: the keys are files of the seal host's own account, so a command " +
	"that reads them would run as that account, and could not name the person who runs it")

// wrapKeys is a seam of the tests, which count the operations of the private key; blockStore is one that sees the store that the
// block of a command is given.
var (
	wrapKeys   = func(k keyv1alpha1connect.KeyStoreServiceClient) keyv1alpha1connect.KeyStoreServiceClient { return k }
	blockStore = func(s storev1alpha1connect.ItemServiceClient) storev1alpha1connect.ItemServiceClient { return s }
)

// printable is content as it may be shown on a terminal: a character that a terminal would obey is written as its number.
func printable(content []byte) []byte {
	var b bytes.Buffer
	for len(content) > 0 {
		r, n := utf8.DecodeRune(content)
		switch {
		case r == utf8.RuneError && n == 1:
			_, _ = fmt.Fprintf(&b, `\x%02x`, content[0])
		case unicode.IsPrint(r):
			b.Write(content[:n])
		default:
			_, _ = fmt.Fprintf(&b, `\u%04x`, r)
		}
		content = content[n:]
	}
	b.WriteByte('\n')
	return b.Bytes()
}

// sayError writes the error of a command. Its text may hold what a store, a bucket or a service said, so nothing in it reaches the
// terminal as it is; only the errors that errors.Join put together are lines of their own.
func sayError(w io.Writer, prefix string, err error) {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var lines []string
		for _, e := range j.Unwrap() {
			lines = append(lines, e.Error())
		}
		if strings.Join(lines, "\n") == err.Error() {
			for _, e := range j.Unwrap() {
				sayError(w, prefix, e)
			}
			return
		}
	}
	_, _ = fmt.Fprintf(w, "%s %s", prefix, printable([]byte(err.Error())))
}

// interruptible ends ctx at the signals that end a person's command, the hang-up of its terminal included, so that the command
// still sends the record of what it did. A write to a pipe that broke is an error and does not kill the process.
func interruptible(ctx context.Context) (context.Context, context.CancelFunc) {
	signal.Ignore(syscall.SIGPIPE)
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

// startOperation reads the erasure list and the public keys, and reaches the store. Without the list it does not start (record
// 0048). writes says that the command writes wraps; without it the store refuses every write.
func startOperation(ctx context.Context, s operatorSettings, writes bool) (*operation, error) {
	if s.KeyDriver != keyAWSKMS && !softwareKeysAllowed {
		return nil, errSoftwareDriver
	}
	o := &operation{settings: s}
	f := s.serveFlags()
	if s.ConfigDir != "" {
		if err := checkConfigDir(s.ConfigDir); err != nil {
			return nil, err
		}
	}
	erased, stop, err := openErasure(ctx, f)
	if err != nil {
		return nil, err
	}
	o.erased, o.stops = erased, append(o.stops, stop)
	fail := func(err error) (*operation, error) {
		o.close()
		return nil, err
	}
	if o.recovery, err = seal.ReadRecoveryKeysWith(s.RecoveryKeys, func(path string) (*os.File, error) {
		return openTrusted("recovery_keys", path)
	}); err != nil {
		return fail(err)
	}
	keys, stop, err := openKeys(ctx, f)
	if err != nil {
		return fail(err)
	}
	o.keys, o.stops = readOnlyKeys{wrapKeys(keys)}, append(o.stops, stop)
	res, err := o.keys.PublicKey(ctx, connect.NewRequest(&keyv1alpha1.PublicKeyRequest{Purpose: atoomseal.DefaultWrappingPurpose}))
	if err != nil {
		return fail(fmt.Errorf("the key driver gives no wrapping key: %w", err))
	}
	if o.own, err = seal.ParsePublicKey(res.Msg.GetSpkiDer()); err != nil {
		return fail(fmt.Errorf("the wrapping key of the key driver %w", err))
	}
	if err := seal.CheckRecoveryKeys(o.own, o.recovery); err != nil {
		return fail(err)
	}
	items, stop, err := openStore(ctx, f)
	if err != nil {
		return fail(err)
	}
	if !writes {
		items = noWrites{items}
	}
	o.items, o.stops = items, append(o.stops, stop)
	return o, nil
}

func (o *operation) close() {
	for _, s := range slices.Backward(o.stops) {
		s()
	}
}

// recipients are who every data key is wrapped for by the reviewed configuration: the installation's wrapping key and the recovery keys.
func (o *operation) recipients(context.Context) ([]*ecdh.PublicKey, error) {
	list := []*ecdh.PublicKey{o.own}
	for _, k := range o.recovery {
		list = append(list, k.Public)
	}
	return list, nil
}

// newBlock is the seal block in this process, over the views of the store and with the rules of one command.
func (o *operation) newBlock(ctx context.Context, items storev1alpha1connect.ItemServiceClient, rules atoomseal.Rules) (*atoomseal.Block, error) {
	return atoomseal.New(ctx, atoomseal.Options{
		Keys: o.keys, Items: blockStore(items), Purposes: []atoomseal.Purpose{{Name: seal.PurposeEvidence, Use: atoomseal.UseSeal, Code: seal.EvidenceCode}},
		Rules: rules, Installation: o.settings.Installation, Wraps: atoomseal.WrapsProven, Recipients: o.recipients,
		Observe: func(ctx context.Context, e atoomseal.Event) { observe(ctx, e, seal.Callers{}) },
	})
}

// newSTS, newS3 and newSQS make the AWS clients of the commands; a test replaces them.
var (
	newSTS = operatorSTS
	newS3  = func(ctx context.Context, pathStyle bool) (blobs3.API, error) { return operatorS3(ctx, pathStyle) }
	newSQS = func(ctx context.Context) (sqs.API, error) { return operatorSQS(ctx) }
)

type stsAPI interface {
	GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error)
}

// assumedRole is the ARN of a session of a role; the last part is the session's name.
var assumedRole = regexp.MustCompile(`^arn:aws[a-z-]*:sts::[0-9]{12}:assumed-role/[^/]+/([^/]{2,64})$`)

// whoRuns names the person who runs the command: the name of the session of the assumed role, which STS gives for the credentials in
// use. No flag, setting or environment variable of audit's says it, and the account of the process does not.
func whoRuns(ctx context.Context) (string, error) {
	api, err := newSTS(ctx)
	if err != nil {
		return "", fmt.Errorf("aws sts: %w", err)
	}
	out, err := api.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", fmt.Errorf("the platform's sign-in: %w", err)
	}
	var arn string
	if out.Arn != nil {
		arn = *out.Arn
	}
	m := assumedRole.FindStringSubmatch(arn)
	if m == nil {
		return "", errors.New("the credentials are not a session of an assumed role: take the role of this command and run it again")
	}
	return m[1], nil
}

// sealMac asks the installation's seal host for a pseudonym's Mac, as an emitter does.
type sealMac struct {
	c sealv1alpha1connect.SealServiceClient
}

// hostClient reaches the seal host of the settings.
func hostClient(s operatorSettings) (sealv1alpha1connect.SealServiceClient, func(), error) {
	h := s.SealHost
	if h.Socket != "" {
		c := atoomsocket.Client(h.Socket)
		return sealv1alpha1connect.NewSealServiceClient(c, "http://seal", call.ClientOptions()...), c.CloseIdleConnections, nil
	}
	c, err := atoomsocket.DialTLS(atoomsocket.DialConfig{Address: h.Address, ServerName: h.ServerName, CAFile: h.CAFile, TokenFile: h.TokenFile})
	if err != nil {
		return nil, nil, fmt.Errorf("the seal host: %w", err)
	}
	return sealv1alpha1connect.NewSealServiceClient(c, "https://seal", call.ClientOptions()...), c.CloseIdleConnections, nil
}

// operatorQueue reaches the transport of the operator project.
func operatorQueue(ctx context.Context, s operatorSettings, sender string) (transportv1alpha1connect.TransportServiceClient, func(), error) {
	if path := s.OperatorLog.Socket; path != "" {
		c := atoomsocket.Client(path)
		return transportv1alpha1connect.NewTransportServiceClient(c, "http://transport", call.ClientOptions()...), c.CloseIdleConnections, nil
	}
	api, err := newSQS(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("aws sqs: %w", err)
	}
	svc, err := sqs.New(sqs.Options{SQS: api, QueueURL: s.OperatorLog.SQSQueueURL, Emitter: sender})
	if err != nil {
		return nil, nil, fmt.Errorf("the queue of the operator log: %w", err)
	}
	path, h := transportv1alpha1connect.NewTransportServiceHandler(svc)
	hc, stop := atoomsocket.InProcess(path, h)
	return transportv1alpha1connect.NewTransportServiceClient(hc, "http://transport", call.ClientOptions()...), stop, nil
}

// blobOf reaches the bucket of one project, to read it alone: no pointer is declared, so the S3 driver refuses every replace.
func blobOf(ctx context.Context, p logPlace) (blobv1alpha1connect.BlobServiceClient, func(), error) {
	switch {
	case p.BlobSocket != "" && p.S3Bucket == "":
		c := atoomsocket.Client(p.BlobSocket)
		return blobv1alpha1connect.NewBlobServiceClient(c, "http://blob", call.ClientOptions()...), c.CloseIdleConnections, nil
	case p.S3Bucket != "" && p.BlobSocket == "":
	default:
		return nil, nil, errors.New("the settings: a log's place is s3_bucket or blob_socket")
	}
	api, err := newS3(ctx, p.S3PathStyle)
	if err != nil {
		return nil, nil, fmt.Errorf("aws s3: %w", err)
	}
	svc, err := blobs3.New(blobs3.Options{S3: api, Bucket: p.S3Bucket, Prefix: p.S3Prefix})
	if err != nil {
		return nil, nil, fmt.Errorf("the bucket: %w", err)
	}
	path, h := blobv1alpha1connect.NewBlobServiceHandler(svc)
	hc, stop := atoomsocket.InProcess(path, h)
	return blobv1alpha1connect.NewBlobServiceClient(hc, "http://blob", call.ClientOptions()...), stop, nil
}

// The reasons a command is run for (record 0051): a closed list, because free text would hold names.
var reasons = []string{"fault", "audit_question", "data_subject_request", "drill"}

// ticketForm is the id of a ticket: a number, or a short word, a hyphen and a number.
var ticketForm = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9]{0,15}-)?[0-9]{1,12}$`)

func whyProblems(reason, ticket string) []string {
	var problems []string
	if !slices.Contains(reasons, reason) {
		// The value is not repeated: it may be what should not be in a terminal's history twice.
		problems = append(problems, "--reason is one of "+strings.Join(reasons, ", "))
	}
	if !ticketForm.MatchString(ticket) {
		problems = append(problems, "--ticket is the id of a ticket: a number, or a word, a hyphen and a number; no free text")
	}
	return problems
}

// once is a flag that is given at most once: a command opens one entry for each start, and a second value would replace the first
// in silence.
type once struct {
	v   *string
	set bool
}

func (o *once) String() string {
	if o.v == nil {
		return ""
	}
	return *o.v
}

func (o *once) Set(s string) error {
	if o.set {
		return errors.New("given twice")
	}
	o.set, *o.v = true, s
	return nil
}

func onceVar(fs *flag.FlagSet, v *string, name, usage string) { fs.Var(&once{v: v}, name, usage) }

// sealMacRequest is the request of the seal host for a pseudonym: the epoch of the record is the generation of the key.
func sealMacRequest(purpose, tenant, label string, input []byte, epoch uint32) *connect.Request[sealv1alpha1.MacRequest] {
	return connect.NewRequest(&sealv1alpha1.MacRequest{Purpose: purpose, Scope: tenant, Label: label, Input: input, Generation: epoch})
}
