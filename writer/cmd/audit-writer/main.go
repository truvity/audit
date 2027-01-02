// Command audit-writer is the audit writer of one project (record 0020): it takes the project's messages from the transport, seals them
// into the project's logs in the bucket, and has the seal host sign a checkpoint for every batch. The library is
// github.com/truvity/audit/writer/internal/writerd; this main reads the flags, builds the host's side of it and runs it.
//
//	audit-writer serve --project NAME --scope NAME [--instance NAME]
//	                   (--transport-nats URL --nats-stream NAME --nats-consumer NAME [--nats-creds FILE | --nats-token-file FILE] [--nats-ca FILE] [--nats-tls-server-name NAME]
//	                    | --transport-socket PATH)
//	                   (--blob-s3 BUCKET [--blob-s3-prefix PREFIX] [--blob-s3-path-style] | --blob-socket PATH)
//	                   (--config-dir DIR | --source-appconfig APP/ENV)
//	                   (--seal-socket PATH | --seal-url https://HOST:PORT --seal-ca FILE --seal-token-file FILE [--seal-tls-server-name NAME])
//	                   [--lease-store dynamodb --lease-dynamodb-table NAME | --lease-store socket --lease-store-socket PATH
//	                    | --lease-store postgres --lease-postgres-dsn-file FILE [--lease-postgres-password-file FILE] [--lease-postgres-schema NAME]
//	                    [--lease-duration 30s] [--lease-renew 10s] [--lease-skew 5s]]
//	audit-writer check  (the same flags: reads what a start reads, writes nothing)
//	audit-writer try    --project NAME --scope NAME --config-dir DIR [--workload-emitters LIST] [--input FILE|-] [--output text|json]
//	                    (judges deliveries by the writer's rules and stores nothing; try.go)
//	audit-writer verify (--key KEY | --key-file FILE) [--origin ORIGIN] DIRECTORY
//	                    (checks a tiled log from a copy of its files; verify.go. It is the form of `audit verify` until the
//	                    program audit exists)
//	audit-writer version  (also --version)
//
// Each switch is exactly one: neither or both of a pair is a usage error. The lease is optional: with --lease-store the writer is one
// of the replicas of its project, of which the one that holds the lease writes (record 0020); without it the writer writes alone, as
// one writer per node on a board does. The start-up settings are flags and nothing else; the documents
// come through the source port as plain documents, and trust in them is who may write their source (record 0041). The region, the credentials and an endpoint of S3 and of
// AppConfig come from the AWS SDK's own configuration chain. The exit status is 0 on success, 1 on a failure, 2 on a usage error, and 3
// when check finds the writer could not start. try has its own flags and exit statuses (try.go), and so has verify (verify.go).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	storepg "atoom.id/store/postgres"

	"github.com/truvity/audit/writer/internal/writerd"
)

// version is stamped at build time (-ldflags "-X main.version=..."); a build without it reports the module version.
var version = ""

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}

// The exit statuses.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
	exitRefused = 3
)

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: audit-writer serve|check|try|verify|version")
		return exitUsage
	}
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, versionString())
		return exitOK
	case "try":
		return runTry(ctx, args[1:], os.Stdin, stdout, stderr)
	case "verify":
		return runVerify(args[1:], stdout, stderr)
	case "serve", "check":
	default:
		_, _ = fmt.Fprintf(stderr, "audit-writer: unknown command %q (serve, check, try, verify or version)\n", args[0])
		return exitUsage
	}
	cmd := args[0]
	f, err := parse(cmd, args[1:], stderr)
	if err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintf(stderr, "audit-writer %s: %v\n", cmd, err)
		}
		return exitUsage
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	h, err := build(ctx, f)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "audit-writer %s: %v\n", cmd, err)
		if errors.Is(err, errUsage) {
			return exitUsage
		}
		return exitFailure
	}
	defer h.close()
	if cmd == "check" {
		if err := h.server.Check(ctx); err != nil {
			slog.Error("check failed", "err", err)
			return exitRefused
		}
		return exitOK
	}
	if err := h.server.Run(ctx); err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-writer:", err)
		return exitFailure
	}
	return exitOK
}

func versionString() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(devel)"
}

// flags are the start-up settings of a writer.
type flags struct {
	project, scope, instance string

	transportNATS, natsStream, natsConsumer, natsCreds, natsTokenFile, natsCA, natsServerName string
	transportSocket                                                                           string

	// The consumption stream (record 0033), off unless one of the two is named: a JetStream stream and its subject on the connection of
	// --transport-nats, or the emit socket of a transport driver beside the process.
	usageNATSStream, usageNATSSubject, usageSocket string

	// workloadEmitters are the emitters allowed to write a verified workload caller as the actor of a record (record 0038), and
	// the `unknown` actor of a gate's refusal (record 0039), as <component>@<scope>; none by default, which refuses every such record.
	workloadEmitters []string

	blobS3, blobS3Prefix string
	blobS3PathStyle      bool
	blobSocket           string

	configDir, sourceAppConfig string
	appConfigApp, appConfigEnv string // the two halves of --source-appconfig

	sealSocket                                     string
	sealURL, sealCA, sealTokenFile, sealServerName string
	sealAddress                                    string // host:port of --seal-url

	leaseStore, leaseTable, leaseSocket  string
	leaseDuration, leaseRenew, leaseSkew time.Duration

	// The lease's PostgreSQL store (--lease-store postgres): the file of the connection string, so that no password is on the command
	// line, an optional file of the password, read again at each new connection, and the schema of the store's tables.
	leasePostgresDSNFile, leasePostgresPasswordFile, leasePostgresSchema string
}

// The lease stores: store/dynamodb or store/postgres linked in the process, or a store driver on a socket beside it.
const (
	leaseDynamoDB = "dynamodb"
	leaseSocket   = "socket"
	leasePostgres = "postgres"
)

// leaseStoreFlags are the flags of each lease store, in a fixed order; a flag of one store goes with that store only.
var leaseStoreFlags = []struct {
	store string
	flags []string
}{
	{leaseDynamoDB, []string{"lease-dynamodb-table"}},
	{leaseSocket, []string{"lease-store-socket"}},
	{leasePostgres, []string{"lease-postgres-dsn-file", "lease-postgres-password-file", "lease-postgres-schema"}},
}

// parse reads and checks the flags of serve and check. An error is a usage error.
func parse(cmd string, args []string, stderr io.Writer) (flags, error) {
	var f flags
	fs := flag.NewFlagSet("audit-writer "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&f.project, "project", "", "the project this writer serves (required); its AuditLog must name it")
	fs.StringVar(&f.scope, "scope", "", "the scope this writer serves (required); its AuditLog must name it")
	fs.StringVar(&f.instance, "instance", "", "the name of this writer in the entries it stamps: the replica's name; the host name by default")
	fs.StringVar(&f.transportNATS, "transport-nats", "", "the NATS server or servers, comma separated: read the project's JetStream consumer in the process")
	fs.StringVar(&f.natsStream, "nats-stream", "", "the JetStream stream of the project (with --transport-nats)")
	fs.StringVar(&f.natsConsumer, "nats-consumer", "", "the writer's durable consumer, which the deployment made (with --transport-nats)")
	fs.StringVar(&f.natsCreds, "nats-creds", "", "a NATS credentials file (user JWT and seed)")
	fs.StringVar(&f.natsTokenFile, "nats-token-file", "", "a file holding the token to present, read at every connect")
	fs.StringVar(&f.natsCA, "nats-ca", "", "a PEM file of the CAs that sign the server's certificate")
	fs.StringVar(&f.natsServerName, "nats-tls-server-name", "", "the name the server's certificate must hold, when it is not the host of the URL (with TLS only)")
	fs.StringVar(&f.transportSocket, "transport-socket", "", "the receive socket of a transport driver beside the process, such as the spool")
	fs.StringVar(&f.usageNATSStream, "usage-nats-stream", "", "the JetStream stream of the consumption stream, which the deployment made (with --transport-nats and --usage-nats-subject); off when no consumption stream is named")
	fs.StringVar(&f.usageNATSSubject, "usage-nats-subject", "", "the subject the usage events are published to, <ns>.usage.<product> (with --usage-nats-stream)")
	fs.StringVar(&f.usageSocket, "usage-socket", "", "the emit socket of a transport driver beside the process, such as the spool, for the consumption stream (this or --usage-nats-stream)")
	fs.Func("workload-emitters", "the emitters allowed to write a verified workload caller (actor type 4) as the actor of a record, and a gate's refusal (actor unknown, type 0, on class 6003 with the status Failure), comma separated, each <component>@<scope> with this writer's scope: the gate of the scope (record 0039); none by default, which refuses every such record", func(v string) error {
		for e := range strings.SplitSeq(v, ",") {
			f.workloadEmitters = append(f.workloadEmitters, strings.TrimSpace(e))
		}
		return nil
	})
	fs.StringVar(&f.blobS3, "blob-s3", "", "the project's bucket, written through atoom's blob/s3 in the process")
	fs.StringVar(&f.blobS3Prefix, "blob-s3-prefix", "", "the key prefix in the bucket: empty, or path segments ending in /")
	fs.BoolVar(&f.blobS3PathStyle, "blob-s3-path-style", false, "address the bucket in the path (a server of S3's protocol on one host)")
	fs.StringVar(&f.blobSocket, "blob-socket", "", "the socket of a blob driver beside the process, such as blob/fs on a board")
	fs.StringVar(&f.configDir, "config-dir", "", "the directory of the plain configuration documents, <kind>.json (source/file)")
	fs.StringVar(&f.sourceAppConfig, "source-appconfig", "", "the AppConfig application and environment of the configuration documents, as APP/ENV (source/appconfig)")
	fs.StringVar(&f.sealSocket, "seal-socket", "", "the socket of the writer's seal host beside the process (this or --seal-url)")
	fs.StringVar(&f.sealURL, "seal-url", "", "the https URL of the project's seal host on the network, https://HOST:PORT (this or --seal-socket)")
	fs.StringVar(&f.sealCA, "seal-ca", "", "a PEM file of the CAs that sign the seal host's certificate, read again when it changes (with --seal-url)")
	fs.StringVar(&f.sealTokenFile, "seal-token-file", "", "the file of the projected ServiceAccount token sent to the seal host, read at every call (with --seal-url)")
	fs.StringVar(&f.sealServerName, "seal-tls-server-name", "", "the name the seal host's certificate must hold, when it is not the host of --seal-url")
	fs.StringVar(&f.leaseStore, "lease-store", "", "run under a lease in this store: dynamodb or postgres (linked) or socket (a driver beside the process); none writes alone")
	fs.StringVar(&f.leaseTable, "lease-dynamodb-table", "", "the DynamoDB table of the lease (with --lease-store dynamodb)")
	fs.StringVar(&f.leaseSocket, "lease-store-socket", "", "the socket of the lease's store driver (with --lease-store socket)")
	fs.StringVar(&f.leasePostgresDSNFile, "lease-postgres-dsn-file", "", "a file holding the libpq connection string of the lease's PostgreSQL, read at the start; it must say sslmode=verify-full, and PG* environment variables are ignored (with --lease-store postgres)")
	fs.StringVar(&f.leasePostgresPasswordFile, "lease-postgres-password-file", "", "a file holding the password, read at each new connection; it replaces the connection string's (with --lease-store postgres)")
	fs.StringVar(&f.leasePostgresSchema, "lease-postgres-schema", storepg.DefaultSchema, "the PostgreSQL schema of the store's tables, which the deployment made (with --lease-store postgres)")
	fs.DurationVar(&f.leaseDuration, "lease-duration", writerd.DefaultLeaseDuration, "how long the lease lasts after a renewal")
	fs.DurationVar(&f.leaseRenew, "lease-renew", writerd.DefaultLeaseRenew, "how often the holder renews the lease: at most a third of it")
	fs.DurationVar(&f.leaseSkew, "lease-skew", writerd.DefaultLeaseSkew, "the margin a standby waits past the lease on its own clock before it takes the lease over; more than zero")
	if err := fs.Parse(args); err != nil {
		return flags{}, err
	}
	if fs.NArg() != 0 {
		return flags{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	var missing []string
	for name, v := range map[string]string{"--project": f.project, "--scope": f.scope} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return flags{}, fmt.Errorf("required: %s", strings.Join(missing, ", "))
	}
	if err := checkSealFlags(&f); err != nil {
		return flags{}, err
	}
	if err := exactlyOne("--transport-nats", f.transportNATS, "--transport-socket", f.transportSocket); err != nil {
		return flags{}, err
	}
	if f.transportNATS != "" {
		if f.natsStream == "" || f.natsConsumer == "" {
			return flags{}, errors.New("--transport-nats needs --nats-stream and --nats-consumer")
		}
		if f.natsCreds != "" && f.natsTokenFile != "" {
			return flags{}, errors.New("--nats-creds and --nats-token-file are exclusive")
		}
		// Credentials never go in clear: with a credentials file or a token, every server is reached over TLS.
		if (f.natsCreds != "" || f.natsTokenFile != "") && f.natsCA == "" && !allTLS(f.transportNATS) {
			return flags{}, errors.New("--nats-creds and --nats-token-file need TLS: tls:// servers, or --nats-ca")
		}
		// The name is checked against the server's certificate, so it means something only over TLS.
		if f.natsServerName != "" && f.natsCA == "" && !allTLS(f.transportNATS) {
			return flags{}, errors.New("--nats-tls-server-name needs TLS: tls:// servers, or --nats-ca")
		}
	} else if f.natsStream != "" || f.natsConsumer != "" || f.natsCreds != "" || f.natsTokenFile != "" || f.natsCA != "" || f.natsServerName != "" {
		return flags{}, errors.New("the --nats-* flags go with --transport-nats")
	}
	if err := checkUsageFlags(f); err != nil {
		return flags{}, err
	}
	if err := exactlyOne("--blob-s3", f.blobS3, "--blob-socket", f.blobSocket); err != nil {
		return flags{}, err
	}
	if f.blobS3 == "" && (f.blobS3Prefix != "" || f.blobS3PathStyle) {
		return flags{}, errors.New("the --blob-s3-* flags go with --blob-s3")
	}
	if err := exactlyOne("--config-dir", f.configDir, "--source-appconfig", f.sourceAppConfig); err != nil {
		return flags{}, err
	}
	if f.sourceAppConfig != "" {
		app, env, ok := strings.Cut(f.sourceAppConfig, "/")
		if !ok || app == "" || env == "" || strings.Contains(env, "/") {
			return flags{}, errors.New("--source-appconfig is APP/ENV")
		}
		f.appConfigApp, f.appConfigEnv = app, env
	}
	if err := checkLeaseFlags(fs, f); err != nil {
		return flags{}, err
	}
	if f.instance == "" {
		f.instance = hostname()
	}
	return f, nil
}

// checkUsageFlags holds the consumption stream's switch (record 0033): none, which is the default, or a JetStream stream and subject
// beside --transport-nats, or the emit socket of a driver beside the process. The stream is the deployment's, so the writer makes none.
func checkUsageFlags(f flags) error {
	switch {
	case f.usageNATSStream == "" && f.usageNATSSubject == "" && f.usageSocket == "":
		return nil
	case f.usageSocket != "" && (f.usageNATSStream != "" || f.usageNATSSubject != ""):
		return errors.New("--usage-socket and --usage-nats-stream are exclusive")
	case f.usageSocket != "":
		return nil
	case f.usageNATSStream == "" || f.usageNATSSubject == "":
		return errors.New("--usage-nats-stream and --usage-nats-subject go together")
	case f.transportNATS == "":
		return errors.New("--usage-nats-stream goes with --transport-nats: it uses its connection (otherwise use --usage-socket)")
	}
	return nil
}

// checkSealFlags holds the seal switch (record 0031): the socket of a seal host beside the process, or the seal host on the network,
// reached over TLS 1.3 with the CA file and a projected ServiceAccount token. The URL is https with a host and a port and nothing else;
// its host:port is what is dialled.
func checkSealFlags(f *flags) error {
	if err := exactlyOne("--seal-socket", f.sealSocket, "--seal-url", f.sealURL); err != nil {
		return err
	}
	if f.sealURL == "" {
		if f.sealCA != "" || f.sealTokenFile != "" || f.sealServerName != "" {
			return errors.New("--seal-ca, --seal-token-file and --seal-tls-server-name go with --seal-url")
		}
		return nil
	}
	u, err := url.Parse(f.sealURL)
	switch {
	case err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Port() == "" || u.User != nil || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "":
		return errors.New("--seal-url is https://HOST:PORT: the seal host is reached over TLS only, and nothing follows the port")
	case f.sealCA == "":
		return errors.New("--seal-url needs --seal-ca: the writer checks the seal host's certificate")
	case f.sealTokenFile == "":
		return errors.New("--seal-url needs --seal-token-file: the seal host admits a caller by its projected ServiceAccount token")
	}
	f.sealAddress = u.Host
	return nil
}

// allTLS reports whether every server of a comma-separated list is a tls:// URL.
func allTLS(urls string) bool {
	for u := range strings.SplitSeq(urls, ",") {
		if !strings.HasPrefix(strings.TrimSpace(u), "tls://") {
			return false
		}
	}
	return true
}

// checkLeaseFlags refuses a lease store without its table, socket or connection string file, a flag of another store, a lease flag
// without --lease-store, and figures of a lease that cannot hold (writerd.CheckLease).
func checkLeaseFlags(fs *flag.FlagSet, f flags) error {
	set := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	if f.leaseStore == "" {
		names := []string{"lease-duration", "lease-renew", "lease-skew"}
		for _, s := range leaseStoreFlags {
			names = append(names, s.flags...)
		}
		for _, name := range names {
			if set[name] {
				return errors.New("the --lease-* flags go with --lease-store")
			}
		}
		return nil
	}
	known := false
	for _, s := range leaseStoreFlags {
		if s.store == f.leaseStore {
			known = true
			continue
		}
		for _, name := range s.flags {
			if set[name] {
				return fmt.Errorf("--%s goes with --lease-store %s, not %s", name, s.store, f.leaseStore)
			}
		}
	}
	if !known {
		return fmt.Errorf("unknown --lease-store %q: dynamodb, postgres or socket", f.leaseStore)
	}
	switch {
	case f.leaseStore == leaseDynamoDB && f.leaseTable == "":
		return errors.New("--lease-store dynamodb needs --lease-dynamodb-table")
	case f.leaseStore == leaseSocket && f.leaseSocket == "":
		return errors.New("--lease-store socket needs --lease-store-socket")
	case f.leaseStore == leasePostgres && f.leasePostgresDSNFile == "":
		return errors.New("--lease-store postgres needs --lease-postgres-dsn-file: the connection string is read from a file, never from the command line")
	case f.leaseStore == leasePostgres:
		if err := storepg.CheckSchemaName(f.leasePostgresSchema); err != nil {
			return fmt.Errorf("--lease-postgres-schema: %w", err)
		}
	}
	if err := writerd.CheckLease(f.leaseDuration, f.leaseRenew, f.leaseSkew); err != nil {
		return fmt.Errorf("--lease-duration, --lease-renew, --lease-skew: %w", err)
	}
	return nil
}

// exactlyOne refuses a pair of switches of which neither or both are set.
func exactlyOne(a, av, b, bv string) error {
	switch {
	case av == "" && bv == "":
		return fmt.Errorf("one of %s and %s is required", a, b)
	case av != "" && bv != "":
		return fmt.Errorf("%s and %s are exclusive", a, b)
	}
	return nil
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "writer"
	}
	return strings.ToLower(h)
}
