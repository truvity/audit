// Command audit-seal is audit's host of atoom's seal block (record 0020, "The seal host"): it links the block with a key driver and a
// store driver in its process and serves the seal port on a UNIX socket, beside each writer replica on a board, or on atoom's network
// listener, as a Deployment of its own on Kubernetes (record 0031). It holds keys and writes no log.
//
//	audit-seal serve (--socket PATH [--socket-gid GID] [--socket-mode MODE] --caller UID=ROLE:PROJECT...
//	                  | --listen ADDR --tls-cert FILE --tls-key FILE --token-audience audit-seal.<installation> [--health-listen ADDR]
//	                    ( --token-issuer URL [--token-jwks-url URL] [--token-jwks-ca FILE] [--token-jwks-bearer-file FILE]
//	                      [--token-max-lifetime D] --self sa:<namespace>/<name> --caller sa:<namespace>/<name>=ROLE:PROJECT...
//	                    | --issuer name=LABEL,iss=ISSUER,alg=ALG[,key=value]... [--issuer ...]...
//	                      --issuer-subject LABEL:SUBJECT=CANONICAL... --self CANONICAL --caller CANONICAL=ROLE:PROJECT... ))
//	                 --installation NAME --scope SCOPE [--pseudonym-label PROJECT=LABEL]...
//	                 [--caller-calls-per-second N] [--caller-new-keys-per-hour N]
//	                 --config-dir DIR | --source-appconfig APP/ENV
//	                 --key-driver software --key-dir DIR | --key-driver awskms [--kms-alias-prefix PREFIX] [--kms-key PURPOSE=KEY]...
//	                 --store-driver dynamodb --dynamodb-table NAME | --store-driver socket --store-socket PATH
//	                 --recovery-key FILE [--recovery-key FILE]... | --no-recovery-key
//	audit-seal key-purposes   the declaration the key driver holds (the wrapping key and the log key), as JSON
//	audit-seal wrapping-key   the host's own wrapping public key (SPKI PEM) to stdout and its recipient label to stderr, with the key
//	                          driver's flags of serve; it makes no key
//	audit-seal version        (also --version)
//
// The start-up settings are these flags and nothing else; no environment variable carries one (records 0016 and 0020). The AWS
// drivers take their region and credentials from the AWS SDK's own chain: the workload identity of the host.
//
// The rules are audit's (package github.com/truvity/audit/seal): each --caller gives an identity a role and a project, the transport
// admits those identities and no other, and the role and the project decide each call (record 0047): a writer seals and signs only for its
// project, and an emitter hashes only under its project's label. On the socket the identity is the peer's uid; no
// role may be given to root, the overflow uid or audit-seal's own uid. On the network listener it is the ServiceAccount that a projected
// token of the audience audit-seal.<installation> proves, over TLS 1.3; no role may be given to audit-seal's own ServiceAccount (--self), to a
// default ServiceAccount or to a wildcard, and each project has at most one writer (record 0031, C1 to C3, as record 0047 amends them). With a list of issuers
// (--issuer, record 0038) it is the canonical workload name that the token's issuer and subject map to (--issuer-subject), under the
// same refusals, with each issuer's algorithms and lifetime cap, and the same one audience for every issuer.
// The AuditErasure document of the installation, from --config-dir or --source-appconfig, lists the tenants whose keys are erased (record
// 0048). It is read at the start and followed, and no key of a tenant on it is opened or made. Without it audit-seal does not start.
// The store must declare strict durability: a lossy store (store/memory) is refused at the start, because a lost wrap is a record that
// never opens again.
//
// serve protects the memory of the process before it opens a key (atoom's common/harden): no core file, no reading by another process
// of the same user, no debug page, and no swap. It does not start when a step fails, and no flag skips one. wrapping-key does the same.
//
// Every data key the host makes is wrapped for its own wrapping key and for each recovery key of --recovery-key, a file with the public
// half of a P-384 key (record 0045). A start takes at least one of them or, for a test installation, --no-recovery-key, and then warns.
//
// Every wrap is a proven wrap: it says which seal host made it, and one that no listed host made does not open. The exit status is 0 on success, 1 on a failure, 2 on a usage error.
package main

import (
	"context"
	"crypto/ecdh"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"connectrpc.com/connect"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/appconfigdata"
	awsdynamodb "github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/kms"

	atoomseal "atoom.id/blocks/seal"
	"atoom.id/common/call"
	"atoom.id/common/harden"
	"atoom.id/key/awskms"
	keyv1alpha1 "atoom.id/key/gen/atoom/key/v1alpha1"
	"atoom.id/key/gen/atoom/key/v1alpha1/keyv1alpha1connect"
	"atoom.id/key/purpose"
	"atoom.id/key/software"
	atoomsocket "atoom.id/socket"
	"atoom.id/source/appconfig"
	storedyn "atoom.id/store/dynamodb"
	storev1alpha1 "atoom.id/store/gen/atoom/store/v1alpha1"
	"atoom.id/store/gen/atoom/store/v1alpha1/storev1alpha1connect"

	"github.com/truvity/audit/config"
	"github.com/truvity/audit/seal"
)

// The lines of the recovery keys (record 0045), in fixed words: an operator alarms on the first.
const (
	noRecoveryKey    = "audit-seal has no recovery key: if the wrapping key is lost, no record can be opened"
	recoveryKeyGiven = "a recovery key is given: new data keys are wrapped for it; data keys made before do not get it"
)

// recoveryChoice says what the two flags of the recovery keys mean, in the refusal of a start with neither or both.
const recoveryChoice = "--recovery-key FILE names the public half of a key that opens the records when the wrapping key is lost, and " +
	"--no-recovery-key says that this is a test installation whose records may be thrown away (record 0045)"

// version is stamped at build time (-ldflags "-X main.version=..."); a build without it reports the module version.
var version = ""

// The key and store drivers audit-seal links.
const (
	keySoftware   = "software"
	keyAWSKMS     = "awskms"
	storeDynamo   = "dynamodb"
	storeOnSocket = "socket"
)

// newKMS, newDynamoDB and newAppConfig make the AWS clients from the SDK's default chain; a test replaces them, so that no test reaches AWS.
var (
	newKMS = func(ctx context.Context) (awskms.API, error) {
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, err
		}
		return kms.NewFromConfig(cfg), nil
	}
	newDynamoDB = func(ctx context.Context) (storedyn.API, error) {
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, err
		}
		return awsdynamodb.NewFromConfig(cfg), nil
	}
	newAppConfig = func(ctx context.Context) (appconfig.API, error) {
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, err
		}
		return appconfigdata.NewFromConfig(cfg), nil
	}
)

// selfUID is the uid this process runs as. Only a test replaces it (from _test.go), so that the end-to-end test can give a role to its
// own uid, which audit-seal refuses otherwise.
var selfUID = func() uint32 { return uint32(os.Geteuid()) }

// hardenProcess and onSwapLoss are those of atoom's common/harden. Only a test replaces them, so that it does not harden itself.
var (
	hardenProcess = harden.Process
	onSwapLoss    = harden.OnSwapLoss
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: audit-seal serve|open|rewrap|key-purposes|wrapping-key|operator-catalogue|version")
		return 2
	}
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, versionString())
		return 0
	case "key-purposes":
		return keyPurposes(args[1:], stdout, stderr)
	case "wrapping-key":
		return wrappingKey(ctx, args[1:], stdout, stderr)
	case "open":
		return openCommand(ctx, args[1:], stdout, stderr)
	case "rewrap":
		return rewrapCommand(ctx, args[1:], stdout, stderr)
	case "operator-catalogue":
		return operatorCatalogue(args[1:], stdout, stderr)
	case "serve":
		f, err := parseServe(args[1:], stderr)
		if err != nil {
			if !errors.Is(err, flag.ErrHelp) {
				_, _ = fmt.Fprintln(stderr, "audit-seal serve:", err)
			}
			return 2
		}
		ctx, stop := context.WithCancel(ctx)
		defer stop()
		if err := protect(stop); err != nil {
			_, _ = fmt.Fprintln(stderr, "audit-seal:", err)
			return 1
		}
		if err := serve(ctx, f); err != nil {
			_, _ = fmt.Fprintln(stderr, "audit-seal:", err)
			return 1
		}
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "audit-seal: unknown command %q (serve, open, rewrap, key-purposes, wrapping-key, operator-catalogue or version)\n", args[0])
		return 2
	}
}

// protect closes the process to dumps, debuggers and swap before any key is opened. A host that cannot be protected does not start. Where
// the memory cannot be locked, atoom keeps looking for swap while the process runs: when some appears, stop ends the serving, and atoom
// ends the process.
func protect(stop context.CancelFunc) error {
	onSwapLoss(func(reason error) {
		slog.Error("audit-seal stops: its memory may be swapped out", "reason", reason)
		stop()
	})
	report, err := hardenProcess()
	if err != nil {
		return fmt.Errorf("the protection of the memory: %w", err)
	}
	slog.Info("audit-seal is protected", "steps", report.Steps, "memory_path", report.MemoryPath)
	return nil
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

// keyPurposes prints the declaration of the key driver: what a deployment makes keys for (the wrapping key and the log key).
func keyPurposes(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		_, _ = fmt.Fprintln(stderr, "audit-seal key-purposes: no arguments")
		return 2
	}
	set, err := purpose.New(seal.KeyPurposes())
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-seal key-purposes:", err)
		return 1
	}
	raw, err := purpose.Marshal(set)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-seal key-purposes:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, string(raw))
	return 0
}

// wrappingKey prints the host's own wrapping public key as SPKI PEM to stdout and its recipient label to stderr. A backup of the wraps
// opens nothing under a recovery key without this key (record 0045). It reads the key from the key driver and makes none.
func wrappingKey(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	f := serveFlags{kmsKeys: map[string]string{}}
	fs := flag.NewFlagSet("audit-seal wrapping-key", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyDriverFlags(fs, &f)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	problems := keyDriverProblems(f)
	if fs.NArg() != 0 {
		problems = append(problems, "no arguments after the flags")
	}
	if len(problems) > 0 {
		_, _ = fmt.Fprintln(stderr, "audit-seal wrapping-key:", strings.Join(problems, "; "))
		return 2
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	// The software driver reads the private key to give the public one, so the process is protected first, as serve is.
	if err := protect(stop); err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-seal:", err)
		return 1
	}
	pub, err := ownWrappingKey(ctx, f)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-seal wrapping-key:", err)
		return 1
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err == nil {
		err = pem.Encode(stdout, &pem.Block{Type: "PUBLIC KEY", Bytes: der})
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "audit-seal wrapping-key:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stderr, "recipient:", seal.Fingerprint(pub))
	return 0
}

// ownWrappingKey reads the public half of the wrapping key from the key driver, which makes no key for it.
func ownWrappingKey(ctx context.Context, f serveFlags) (*ecdh.PublicKey, error) {
	keys, stop, err := openKeys(ctx, f)
	if err != nil {
		return nil, err
	}
	defer stop()
	res, err := keys.PublicKey(ctx, connect.NewRequest(&keyv1alpha1.PublicKeyRequest{Purpose: atoomseal.DefaultWrappingPurpose}))
	if err != nil {
		return nil, fmt.Errorf("the key driver gives no wrapping key (with --key-driver software, serve makes it at its first start): %w", err)
	}
	pub, err := seal.ParsePublicKey(res.Msg.GetSpkiDer())
	if err != nil {
		return nil, fmt.Errorf("the wrapping key of the key driver %w", err)
	}
	return pub, nil
}

// keyDriverFlags are the flags of the key driver, which serve and wrapping-key share.
func keyDriverFlags(fs *flag.FlagSet, f *serveFlags) {
	fs.StringVar(&f.keyDriver, "key-driver", "", "the key driver of the wrapping key and the log key: software or awskms (required)")
	fs.StringVar(&f.keyDir, "key-dir", "", "the state directory of the software key driver, mode 0700 (required with --key-driver software)")
	fs.StringVar(&f.kmsAliasPrefix, "kms-alias-prefix", "", "the prefix of the KMS aliases, alias/<prefix>/<purpose>; empty is the driver's default")
	fs.Var(kmsKeyFlag{f.kmsKeys}, "kms-key", "the KMS key of a purpose, PURPOSE=KEY (a key ID, key ARN or alias name), over its alias (repeatable)")
}

// keyDriverProblems checks the flags of the key driver.
func keyDriverProblems(f serveFlags) []string {
	var problems []string
	add := func(s string) { problems = append(problems, s) }
	switch f.keyDriver {
	case keySoftware:
		if f.keyDir == "" {
			add("--key-dir is required with --key-driver software")
		}
		if f.kmsAliasPrefix != "" || len(f.kmsKeys) > 0 {
			add("--kms-alias-prefix and --kms-key go with --key-driver awskms")
		}
	case keyAWSKMS:
		if f.keyDir != "" {
			add("--key-dir goes with --key-driver software")
		}
	case "":
		add("--key-driver is required: software or awskms")
	default:
		add(fmt.Sprintf("unknown --key-driver %q: software or awskms", f.keyDriver))
	}
	return problems
}

// serveFlags are the start-up settings of serve: the socket, or the network listener.
type serveFlags struct {
	socket       atoomsocket.Config
	network      *atoomsocket.TLSFlags // read only when listen is set and no --issuer is given
	listen       string
	self         string
	healthListen string
	installation string
	callers      seal.Callers
	// serves is the scope and the projects' pseudonym labels (record 0047), and the two numbers the limits of each caller.
	serves                         seal.Installation
	callsPerSecond, newKeysPerHour int
	// issuers is the list of issuers of record 0038 (--issuer, --issuer-subject), in place of the one issuer of the --token-* flags;
	// tlsCert, tlsKey and audience are then read from atoom's flags by name.
	issuers                   seal.Issuers
	tlsCert, tlsKey, audience string

	// configDir or appConfig is where the AuditErasure document is read (record 0048).
	configDir, appConfig string
	// clients makes the AWS clients of an operator's command, which takes nothing of where a service is from its environment; the
	// zero value makes those of serve.
	clients awsClients

	keyDriver      string
	keyDir         string
	kmsAliasPrefix string
	kmsKeys        map[string]string

	storeDriver string
	table       string
	storeSocket string

	// recoveryFiles are the files of the recovery keys (record 0045); noRecovery says that there is none on purpose. A start takes
	// exactly one of the two.
	recoveryFiles []string
	noRecovery    bool
}

// issuerFlag is the repeatable --issuer, and subjectFlag the repeatable --issuer-subject.
type (
	issuerFlag  struct{ is *seal.Issuers }
	subjectFlag struct{ is *seal.Issuers }
)

func (f issuerFlag) String() string {
	if f.is == nil {
		return ""
	}
	return f.is.String()
}

func (f issuerFlag) Set(s string) error  { return f.is.Add(s) }
func (subjectFlag) String() string       { return "" }
func (f subjectFlag) Set(s string) error { return f.is.AddSubject(s) }

// labelFlag is the repeatable --pseudonym-label PROJECT=LABEL.
type labelFlag struct{ in *seal.Installation }

func (f labelFlag) String() string {
	if f.in == nil {
		return ""
	}
	return f.in.LabelString()
}
func (f labelFlag) Set(s string) error { return f.in.AddLabel(s) }

// callerFlag is the repeatable --caller UID=ROLE:PROJECT, sa:<namespace>/<name>=ROLE:PROJECT or CANONICAL=ROLE:PROJECT.
type callerFlag struct{ c *seal.Callers }

// String is "" on a zero value, which the flag package makes to tell a default apart.
func (f callerFlag) String() string {
	if f.c == nil {
		return ""
	}
	return f.c.String()
}

func (f callerFlag) Set(s string) error { return f.c.Add(s) }

// kmsKeyFlag is the repeatable --kms-key PURPOSE=KEY, over the purposes of the key driver.
type kmsKeyFlag struct{ m map[string]string }

func (f kmsKeyFlag) String() string {
	parts := make([]string, 0, len(f.m))
	for _, k := range slices.Sorted(maps.Keys(f.m)) {
		parts = append(parts, k+"="+f.m[k])
	}
	return strings.Join(parts, ",")
}

func (f kmsKeyFlag) Set(s string) error {
	name, key, ok := strings.Cut(s, "=")
	if !ok || name == "" || key == "" {
		return errors.New("want PURPOSE=KEY (a KMS key ID, key ARN or alias name)")
	}
	if !slices.ContainsFunc(seal.KeyPurposes(), func(d purpose.Declaration) bool { return d.Name == name }) {
		return fmt.Errorf("the key driver holds no purpose %q (it holds %s)", name, keyPurposeNames())
	}
	if _, dup := f.m[name]; dup {
		return fmt.Errorf("the purpose %q is named twice", name)
	}
	f.m[name] = key
	return nil
}

func keyPurposeNames() string {
	var out []string
	for _, d := range seal.KeyPurposes() {
		out = append(out, d.Name)
	}
	return strings.Join(out, ", ")
}

func parseServe(args []string, stderr io.Writer) (serveFlags, error) {
	f := serveFlags{network: &atoomsocket.TLSFlags{}, kmsKeys: map[string]string{}}
	fs := flag.NewFlagSet("audit-seal serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&f.socket.Socket, "socket", "", "the UNIX socket to serve the seal port on (this or --listen)")
	f.network.Register(fs)
	fs.Var(issuerFlag{&f.issuers}, "issuer", "an issuer of the list, in place of --token-issuer: "+
		"name=LABEL,iss=ISSUER,alg=ALG[,alg=ALG]...[,typ=none|JWT|at+jwt]...[,max-lifetime=300s][,skew=60s]"+
		"[,jwks-url=URL][,jwks-ca=FILE][,jwks-bearer-file=FILE][,allow-private=true] (repeatable, with --listen)")
	fs.Var(subjectFlag{&f.issuers}, "issuer-subject", "a caller an issuer vouches for, LABEL:SUBJECT=CANONICAL: the token's sub mapped to "+
		"its canonical workload name (repeatable, with --issuer)")
	fs.StringVar(&f.self, "self", "", "audit-seal's own ServiceAccount, sa:<namespace>/<name>, or with --issuer its canonical name, "+
		"which no caller may be (required with --listen)")
	fs.StringVar(&f.healthListen, "health-listen", "", "the TCP address of the health port, host:port: GET /readyz and /livez (with --listen)")
	var gid uint64
	fs.Func("socket-gid", "the group of the socket, so that the callers' containers can open it; the default mode is then 0660", func(s string) error {
		g, err := strconv.ParseUint(s, 10, 32)
		if err != nil || g == 0 {
			return errors.New("a group number other than 0")
		}
		gid = g
		return nil
	})
	mode := fs.String("socket-mode", "", "the mode of the socket, octal (default 0600, or 0660 with --socket-gid)")
	fs.StringVar(&f.installation, "installation", "", "the installation's name in every wrap's key derivation, and in the audience of its tokens; every seal host of an installation names the same (required)")
	fs.StringVar(&f.serves.Scope, "scope", "", "the scope of the installation, which every address and every log's origin names (required)")
	fs.Var(labelFlag{&f.serves}, "pseudonym-label", "the domain label of a project's pseudonyms, PROJECT=LABEL (repeatable, one for each project with an emitter)")
	fs.Var(callerFlag{&f.callers}, "caller", "a caller and the project it acts for: UID=ROLE:PROJECT on the socket, "+
		"sa:<namespace>/<name>=ROLE:PROJECT on the network, CANONICAL=ROLE:PROJECT with --issuer; the role writer or emitter (repeatable, at least one)")
	fs.IntVar(&f.callsPerSecond, "caller-calls-per-second", seal.DefaultCallsPerSecond, "the calls each caller may make in a second, in this process")
	fs.IntVar(&f.newKeysPerHour, "caller-new-keys-per-hour", seal.DefaultNewKeysPerHour, "the data keys each caller may make in an hour, in this process")
	fs.StringVar(&f.configDir, "config-dir", "", "the directory of the configuration documents: audit-erasure.json, the tenants whose keys are erased (this or --source-appconfig)")
	fs.StringVar(&f.appConfig, "source-appconfig", "", "the AppConfig application and environment of the configuration documents, as APP/ENV")
	keyDriverFlags(fs, &f)
	fs.Func("recovery-key", "a file with the public half of a P-384 recovery key (SPKI PEM): every new data key is wrapped for it too "+
		"(repeatable; record 0045)", func(s string) error {
		if s == "" {
			return errors.New("the name of a file")
		}
		f.recoveryFiles = append(f.recoveryFiles, s)
		return nil
	})
	fs.BoolVar(&f.noRecovery, "no-recovery-key", false, "start without a recovery key, for a test installation whose records may be "+
		"thrown away (this or --recovery-key; record 0045)")
	fs.StringVar(&f.storeDriver, "store-driver", "", "the store of the wraps: dynamodb (linked) or socket (a driver beside this process) (required)")
	fs.StringVar(&f.table, "dynamodb-table", "", "the DynamoDB table of the wraps (required with --store-driver dynamodb)")
	fs.StringVar(&f.storeSocket, "store-socket", "", "the UNIX socket of the store driver (required with --store-driver socket)")
	if err := fs.Parse(args); err != nil {
		return f, err
	}
	var problems []string
	add := func(s string) { problems = append(problems, s) }
	if fs.NArg() != 0 {
		add("no arguments after the flags")
	}
	set := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })
	f.listen = flagValue(fs, "listen")
	switch {
	case f.socket.Socket == "" && f.listen == "":
		add("one of --socket and --listen is required")
	case f.socket.Socket != "" && f.listen != "":
		add("--socket and --listen are exclusive: a seal host serves one of them")
	}
	if f.installation == "" {
		add("--installation is required")
	}
	if f.callers.Len() == 0 {
		add("at least one --caller is required: no one could call")
	} else if f.serves.Scope != "" {
		if err := f.serves.Check(f.callers); err != nil {
			add(err.Error())
		}
	}
	if f.serves.Scope == "" {
		add("--scope is required")
	}
	if f.callsPerSecond < 1 || f.newKeysPerHour < 1 {
		add("--caller-calls-per-second and --caller-new-keys-per-hour are at least 1: a seal host of several projects has no caller without a limit")
	}
	if app, env, ok := strings.Cut(f.appConfig, "/"); f.appConfig != "" && (!ok || app == "" || env == "" || strings.Contains(env, "/")) {
		add("--source-appconfig is APP/ENV")
	}
	if (f.configDir == "") == (f.appConfig == "") {
		add("exactly one of --config-dir and --source-appconfig is required: the AuditErasure document says whose keys are erased")
	}
	problems = append(problems, keyDriverProblems(f)...)
	if n := len(f.recoveryFiles); n > seal.MaxRecoveryKeys {
		add(seal.TooManyRecoveryKeys(n).Error())
	}
	switch {
	case len(f.recoveryFiles) == 0 && !f.noRecovery:
		add("one of --recovery-key and --no-recovery-key is required: " + recoveryChoice)
	case len(f.recoveryFiles) > 0 && f.noRecovery:
		add("--recovery-key and --no-recovery-key are exclusive: " + recoveryChoice)
	}
	switch f.storeDriver {
	case storeDynamo:
		if f.table == "" {
			add("--dynamodb-table is required with --store-driver dynamodb")
		}
		if f.storeSocket != "" {
			add("--store-socket goes with --store-driver socket")
		}
	case storeOnSocket:
		if f.storeSocket == "" {
			add("--store-socket is required with --store-driver socket")
		}
		if f.table != "" {
			add("--dynamodb-table goes with --store-driver dynamodb")
		}
	case "":
		add("--store-driver is required: dynamodb or socket")
	default:
		add(fmt.Sprintf("unknown --store-driver %q: dynamodb or socket", f.storeDriver))
	}
	if f.listen != "" {
		problems = append(problems, networkProblems(&f, set, func(name string) string { return flagValue(fs, name) })...)
	} else {
		for _, name := range networkOnly {
			if set[name] {
				add(fmt.Sprintf("--%s goes with --listen", name))
			}
		}
		if f.callers.Network() {
			add("--socket takes callers by uid, UID=ROLE:PROJECT: a ServiceAccount or a canonical name is a caller of the network listener (--listen)")
		}
	}
	if gid != 0 {
		f.socket.GID = uint32(gid)
		f.socket.Mode = 0o660
	}
	if *mode != "" {
		m, err := strconv.ParseUint(*mode, 8, 32)
		switch {
		case err != nil || m > 0o777 || m == 0:
			add("--socket-mode is not an octal mode")
		case m&0o007 != 0:
			add("--socket-mode gives every user a permission: the socket is for the callers' uids and group only")
		default:
			f.socket.Mode = os.FileMode(m)
		}
	}
	if own := selfUID(); f.callers.RoleOfUID(own) != "" {
		add(fmt.Sprintf("--caller %d=%s: no caller may run as audit-seal's own uid, or it could read the keys this process holds "+
			"or trace it (records 0011 and 0020)", own, f.callers.RoleOfUID(own)))
	}
	if len(problems) > 0 {
		return f, errors.New(strings.Join(problems, "; "))
	}
	f.socket.Allow = f.callers.Allow()
	return f, nil
}

// networkOnly are the flags of the network listener, which the socket refuses.
var networkOnly = []string{"tls-cert", "tls-key", "token-issuer", "token-audience", "token-jwks-url", "token-jwks-ca",
	"token-jwks-bearer-file", "token-max-lifetime", "spiffe-trust-domain", "spiffe-cluster", "spiffe-bundle", "self", "health-listen",
	"issuer", "issuer-subject"}

// oneIssuerOnly are atoom's flags of the one issuer, which a list of issuers (--issuer) sets in each entry instead.
var oneIssuerOnly = []string{"token-issuer", "token-jwks-url", "token-jwks-ca", "token-jwks-bearer-file", "token-max-lifetime"}

// audienceProblem checks the audience of the callers' tokens: audit-seal.<installation>, of this installation and no other (record 0031, C1,
// as record 0047 amends it). It is "" when the audience is right.
func audienceProblem(f *serveFlags) string {
	name, ok := seal.InstallationOfAudience(f.audience)
	switch {
	case !ok:
		return fmt.Sprintf("--token-audience %q is not %s<installation>: a seal host accepts only the tokens of its own installation's audience "+
			"(records 0031 and 0047)", f.audience, seal.AudiencePrefix)
	case f.installation != "" && name != f.installation:
		return fmt.Sprintf("--token-audience %q names another installation than --installation %q", f.audience, f.installation)
	}
	return ""
}

// networkProblems checks the flags of the network listener (record 0031): the TLS pair and the token's issuer, an audience of
// audit-seal.<installation>, no SPIFFE certificates (callers present a token, C2), audit-seal's own ServiceAccount, and callers that are
// ServiceAccounts with at least one writer (C3, as record 0047 amends it). With a list of issuers (record 0038) it checks the list, binds it to the callers, which
// are canonical names, and refuses the flags of the one issuer. atoom checks the rest when it makes the listener.
func networkProblems(f *serveFlags, set map[string]bool, value func(name string) string) []string {
	f.tlsCert, f.tlsKey, f.audience = value("tls-cert"), value("tls-key"), value("token-audience")
	if f.issuers.Given() {
		return issuerListProblems(f, set)
	}
	var problems []string
	add := func(s string) { problems = append(problems, s) }
	for _, name := range []string{"tls-cert", "tls-key", "token-issuer", "token-audience"} {
		if value(name) == "" {
			add(fmt.Sprintf("--%s is required with --listen", name))
		}
	}
	if f.audience != "" {
		if p := audienceProblem(f); p != "" {
			add(p)
		}
	}
	if set["spiffe-trust-domain"] || set["spiffe-cluster"] || set["spiffe-bundle"] {
		add("the --spiffe-* flags: a caller of audit-seal proves itself with a projected ServiceAccount token, not a certificate (record 0031, C2)")
	}
	if set["socket-gid"] || set["socket-mode"] {
		add("--socket-gid and --socket-mode go with --socket")
	}
	if f.self == "" {
		add("--self is required with --listen: audit-seal's own ServiceAccount, which no caller may be")
	} else if _, err := seal.ParseAccount(f.self); err != nil {
		add("--self: " + err.Error())
	}
	switch {
	case f.callers.Len() == 0:
	case f.callers.Canonical():
		add("a canonical name is a caller of a list of issuers (--issuer): with --token-issuer the callers are sa:<namespace>/<name>=ROLE:PROJECT")
	case !f.callers.Network():
		add("--listen takes callers by ServiceAccount, sa:<namespace>/<name>=ROLE:PROJECT: a uid is a caller of the socket")
	case f.self != "":
		if err := f.callers.CheckNetwork(f.self); err != nil {
			add(err.Error())
		}
	}
	return problems
}

// issuerListProblems checks the network listener with a list of issuers (record 0038): the TLS pair and the audience
// audit-seal.<installation>, the same one for every issuer; no flag of the one issuer and no SPIFFE certificates; the list itself; audit-seal's
// own canonical name; callers that are canonical names with at least one writer, each the name of a subject of the list and each subject
// a caller's. It binds the list to the callers.
func issuerListProblems(f *serveFlags, set map[string]bool) []string {
	var problems []string
	add := func(s string) { problems = append(problems, s) }
	for _, r := range [][2]string{{"tls-cert", f.tlsCert}, {"tls-key", f.tlsKey}, {"token-audience", f.audience}} {
		if r[1] == "" {
			add(fmt.Sprintf("--%s is required with --listen", r[0]))
		}
	}
	if f.audience != "" {
		if p := audienceProblem(f); p != "" {
			add(p)
		}
	}
	for _, name := range oneIssuerOnly {
		if set[name] {
			add(fmt.Sprintf("--%s is a flag of the one issuer: with --issuer each entry names its own key set and lifetime", name))
		}
	}
	if set["spiffe-trust-domain"] || set["spiffe-cluster"] || set["spiffe-bundle"] {
		add("the --spiffe-* flags: a caller of audit-seal proves itself with a workload token, not a certificate (record 0031, C2)")
	}
	if set["socket-gid"] || set["socket-mode"] {
		add("--socket-gid and --socket-mode go with --socket")
	}
	if err := f.issuers.Check(); err != nil {
		add(err.Error())
	}
	selfOK := false
	if f.self == "" {
		add("--self is required with --listen: audit-seal's own canonical name, which no caller may be")
	} else if _, err := seal.ParseCanonical(f.self); err != nil {
		add("--self: " + err.Error() + " (with --issuer, --self is audit-seal's own canonical name)")
	} else {
		selfOK = true
	}
	switch {
	case f.callers.Len() == 0:
	case !f.callers.Canonical():
		add("with --issuer the callers are canonical names, " + seal.CanonicalPrefix +
			"<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>=ROLE:PROJECT: a uid is a caller of the socket, a ServiceAccount of --token-issuer")
	default:
		if selfOK {
			if err := f.callers.CheckNetwork(f.self); err != nil {
				add(err.Error())
			}
			if err := f.issuers.CheckSelf(f.self); err != nil {
				add(err.Error())
			}
		}
		if len(problems) == 0 {
			if err := f.callers.Bind(&f.issuers); err != nil {
				add(err.Error())
			}
		}
	}
	return problems
}

// flagValue is the value of a flag of fs, or "" for a flag that fs does not hold.
func flagValue(fs *flag.FlagSet, name string) string {
	if fl := fs.Lookup(name); fl != nil {
		return fl.Value.String()
	}
	return ""
}

// serve links the drivers and the block, and serves the block until ctx ends.
func serve(ctx context.Context, f serveFlags) error {
	var stops []func()
	defer func() {
		for _, s := range slices.Backward(stops) {
			s()
		}
	}()
	// The recovery keys are read first, so that a refused file stops the start before a key is made.
	recovery, err := seal.ReadRecoveryKeys(f.recoveryFiles)
	if err != nil {
		return err
	}
	keys, stop, err := openKeys(ctx, f)
	if err != nil {
		return err
	}
	stops = append(stops, stop)
	items, stop, err := openStore(ctx, f)
	if err != nil {
		return err
	}
	stops = append(stops, stop)
	if err := strictStore(ctx, items); err != nil {
		return err
	}
	erased, stop, err := openErasure(ctx, f)
	if err != nil {
		return err
	}
	stops = append(stops, stop)
	limits := seal.NewLimits(f.callsPerSecond, f.newKeysPerHour)
	// own is the host's wrapping key, which the block gives once it is made. The block asks for the recipients at a call, never in New.
	var own *ecdh.PublicKey
	var recipients atoomseal.Recipients // nil: the host alone
	if len(recovery) > 0 {
		recipients = func(context.Context) ([]*ecdh.PublicKey, error) {
			list := []*ecdh.PublicKey{own}
			for _, k := range recovery {
				list = append(list, k.Public)
			}
			return list, nil
		}
	}
	b, err := atoomseal.New(ctx, atoomseal.Options{
		Keys: keys, Items: items, Purposes: seal.Purposes(), Rules: f.callers.Rules(f.serves, limits, erased), Installation: f.installation,
		// Proven wraps from the first record on, and no OpenFirstFormUntil: a wrap that does not say who made it never opens.
		Wraps:      atoomseal.WrapsProven,
		Recipients: recipients,
		Observe:    observer(f.callers, limits),
	})
	if err != nil {
		return err
	}
	stops = append(stops, b.Close)
	own = b.WrappingKey()
	if err := seal.CheckRecoveryKeys(own, recovery); err != nil {
		return err
	}
	sayRecovery(recovery)
	path, h := b.Handler()
	h = limits.Handler(f.callers.Name, h)
	if f.listen != "" {
		return serveNetwork(ctx, f, path, h, b.Recipient())
	}
	slog.Info("audit-seal serves", "socket", f.socket.Socket, "key_driver", f.keyDriver, "store_driver", f.storeDriver,
		"callers", f.callers.String(), "scope", f.serves.Scope, "recipient", b.Recipient())
	f.socket.ReadMaxBytes = seal.RequestMax
	return atoomsocket.Serve(ctx, f.socket, path, h)
}

// sayRecovery logs which recovery keys the host wraps for, and warns when there is none.
func sayRecovery(keys []seal.RecoveryKey) {
	if len(keys) == 0 {
		slog.Warn(noRecoveryKey)
		return
	}
	for _, k := range keys {
		slog.Info(recoveryKeyGiven, "recipient", seal.Fingerprint(k.Public), "file", k.File)
	}
}

// serveNetwork serves the block on atoom's network listener (record 0031): TLS 1.3 with the certificate the cluster's issuer renews,
// a projected ServiceAccount token of the audience audit-seal.<installation> on every call, verified against the cluster's key set before
// the message is read, and the callers' ServiceAccounts as the guard. The health port, when set, answers the readiness probe.
func serveNetwork(ctx context.Context, f serveFlags, path string, h http.Handler, recipient string) error {
	var cfg atoomsocket.TLSConfig
	if f.issuers.Given() {
		// A list of issuers (record 0038): atoom's remote-JWKS verifier, one cache per issuer, kept warm in the background.
		a, err := f.issuers.NewAuthenticator(ctx, f.audience, slog.Default())
		if err != nil {
			return fmt.Errorf("the list of issuers: %w", err)
		}
		// Ready while an issuer that vouches for the writer has its key set: an issuer of emitters alone being down must not take the
		// host out of its Service, and the writer's being down must.
		a.RequireWriter(f.callers.WriterIssuers(&f.issuers))
		a.Start(ctx)
		cfg = atoomsocket.TLSConfig{Listen: f.listen, CertFile: f.tlsCert, KeyFile: f.tlsKey, Authenticator: a}
		slog.Info("audit-seal verifies workload tokens", "audience", f.audience, "issuers", f.issuers.String())
	} else {
		var err error
		if cfg, err = f.network.Config(ctx); err != nil {
			return fmt.Errorf("the network listener: %w", err)
		}
	}
	cfg.Allow = f.callers.Allow()
	cfg.ReadMaxBytes = seal.RequestMax
	if f.healthListen != "" {
		stop, err := serveHealth(ctx, f.healthListen, cfg.Ready)
		if err != nil {
			return fmt.Errorf("the health port: %w", err)
		}
		defer stop()
	}
	slog.Info("audit-seal serves", "listen", cfg.Listen, "self", f.self, "key_driver", f.keyDriver, "store_driver", f.storeDriver,
		"callers", f.callers.String(), "scope", f.serves.Scope, "recipient", recipient)
	return atoomsocket.ServeTLS(ctx, cfg, path, h)
}

// serveHealth serves the health port in plain HTTP, for the kubelet's probes: GET /livez answers 200 while the process runs, and GET
// /readyz 200 when the listener can verify a caller's token (the key set is in), 503 otherwise. It names no caller and no key.
func serveHealth(ctx context.Context, addr string, ready func() bool) (func(), error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready() {
			http.Error(w, "the key set of the tokens is not in", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}, nil
}

// openErasure reads the installation's AuditErasure document and follows its source until ctx ends (record 0048). A host that cannot read
// it does not start, because it could not tell an erased key from any other. A later document that is refused, or a source that does not
// answer, leaves the one in force.
func openErasure(ctx context.Context, f serveFlags) (seal.Erased, func(), error) {
	so := config.SourceOptions{ConfigDir: f.configDir, AppConfig: f.appConfig}
	if f.appConfig != "" {
		var err error
		if so.AppConfigAPI, err = f.clients.appConfigClient(ctx); err != nil {
			return nil, nil, fmt.Errorf("aws appconfig: %w", err)
		}
	}
	src, stop, err := config.OpenSource(so)
	if err != nil {
		return nil, nil, err
	}
	var l *config.Loader
	told := func(o config.Outcome) {
		if o.Err != nil {
			slog.Error("the list of erased tenants was not taken; the one in force stays", "result", o.Result.String(), "err", o.Err)
		} else if l != nil {
			sayErasure(l.Current())
		}
	}
	l, err = config.New(ctx, config.Options{Source: src, Scope: f.serves.Scope, Kinds: []config.Kind{config.KindAuditErasure}, OnReload: told})
	if err != nil {
		stop()
		return nil, nil, fmt.Errorf("the list of erased tenants: %w", err)
	}
	sayErasure(l.Current())
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := l.Run(ctx); err != nil && ctx.Err() == nil {
			slog.Error("the list of erased tenants is not followed any more; the one in force stays", "err", err)
		}
	}()
	return seal.ErasedOf(l.Current), func() { cancel(); <-done; stop() }, nil
}

// sayErasure logs which list is in force, and names no tenant.
func sayErasure(set *config.Set) {
	d, _ := set.Document(config.KindAuditErasure)
	slog.Info("the list of erased tenants in force", "seq", d.Seq, "tenants", len(set.AuditErasure().GetTenants()))
}

// awsClients makes the AWS clients that the openers use; a nil member takes the one of serve.
type awsClients struct {
	kms       func(context.Context) (awskms.API, error)
	dynamoDB  func(context.Context) (storedyn.API, error)
	appConfig func(context.Context) (appconfig.API, error)
}

func (c awsClients) kmsClient(ctx context.Context) (awskms.API, error) {
	if c.kms != nil {
		return c.kms(ctx)
	}
	return newKMS(ctx)
}

func (c awsClients) dynamoDBClient(ctx context.Context) (storedyn.API, error) {
	if c.dynamoDB != nil {
		return c.dynamoDB(ctx)
	}
	return newDynamoDB(ctx)
}

func (c awsClients) appConfigClient(ctx context.Context) (appconfig.API, error) {
	if c.appConfig != nil {
		return c.appConfig(ctx)
	}
	return newAppConfig(ctx)
}

// openKeys mounts the key driver in this process with the block's declaration: the wrapping key and the log key. The KMS driver never
// makes a key: the deployment makes them and holds their key policy.
func openKeys(ctx context.Context, f serveFlags) (keyv1alpha1connect.KeyStoreServiceClient, func(), error) {
	var (
		path string
		h    http.Handler
	)
	switch f.keyDriver {
	case keySoftware:
		s, err := software.New(software.Options{StateDir: f.keyDir, Purposes: seal.KeyPurposes(), Caller: f.callers.Name})
		if err != nil {
			return nil, nil, fmt.Errorf("the software key driver: %w", err)
		}
		path, h = s.Handler()
	default:
		api, err := f.clients.kmsClient(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("aws kms: %w", err)
		}
		s, err := awskms.New(awskms.Options{KMS: api, Purposes: seal.KeyPurposes(), AliasPrefix: f.kmsAliasPrefix, KeyIDs: f.kmsKeys, Caller: f.callers.Name})
		if err != nil {
			return nil, nil, fmt.Errorf("the awskms key driver: %w", err)
		}
		path, h = s.Handler()
	}
	hc, stop := atoomsocket.InProcess(path, h)
	return keyv1alpha1connect.NewKeyStoreServiceClient(hc, "http://key", call.ClientOptions()...), stop, nil
}

// openStore mounts store/dynamodb in this process, or reaches a store driver on its socket.
func openStore(ctx context.Context, f serveFlags) (storev1alpha1connect.ItemServiceClient, func(), error) {
	if f.storeDriver == storeOnSocket {
		return storev1alpha1connect.NewItemServiceClient(atoomsocket.Client(f.storeSocket), "http://store", call.ClientOptions()...), func() {}, nil
	}
	api, err := f.clients.dynamoDBClient(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("aws dynamodb: %w", err)
	}
	s, err := storedyn.New(storedyn.Options{DynamoDB: api, Table: f.table, Caller: f.callers.Name})
	if err != nil {
		return nil, nil, fmt.Errorf("the dynamodb store driver: %w", err)
	}
	hc, stop := atoomsocket.InProcess(s.Handler())
	return storev1alpha1connect.NewItemServiceClient(hc, "http://store", call.ClientOptions()...), stop, nil
}

// strictStore refuses a store that does not declare strict durability: the wraps are the only route to the data keys, so a lost wrap is
// a record that never opens again (record 0020). A lossy store (store/memory) is refused, and so is one that declares nothing.
func strictStore(ctx context.Context, items storev1alpha1connect.ItemServiceClient) error {
	res, err := items.Capabilities(ctx, connect.NewRequest(&storev1alpha1.CapabilitiesRequest{}))
	if err != nil {
		return fmt.Errorf("the store's capabilities: %w", err)
	}
	switch d := res.Msg.GetDurability(); d {
	case storev1alpha1.Durability_DURABILITY_STRICT:
		return nil
	case storev1alpha1.Durability_DURABILITY_LOSSY:
		return fmt.Errorf("the store %q is lossy: a lost wrap is a record that never opens again; give a strict store", res.Msg.GetStore())
	default:
		return fmt.Errorf("the store %q declares no durability: the wraps need a strict store", res.Msg.GetStore())
	}
}

// observer logs the block's facts. They name no value and no key; the scope, a tenant, is left out too. The caller is named by
// callers.Name, as the drivers name it: its uid, as the socket read it, its ServiceAccount, as one issuer's token proved it, or its
// canonical name with the issuer that verified it, with a list of issuers (record 0038). A new data key counts against its caller.
func observer(callers seal.Callers, limits *seal.Limits) func(context.Context, atoomseal.Event) {
	return func(ctx context.Context, e atoomseal.Event) {
		limits.Observe(callers.Name(ctx), e)
		observe(ctx, e, callers)
	}
}

func observe(ctx context.Context, e atoomseal.Event, callers seal.Callers) {
	attrs := []any{"action", e.Action, "purpose", e.Purpose}
	if e.Op != "" {
		attrs = append(attrs, "op", string(e.Op))
	}
	if e.Generation != 0 {
		attrs = append(attrs, "generation", e.Generation)
	}
	if e.Reason != "" {
		attrs = append(attrs, "reason", e.Reason)
	}
	if e.Count != 0 {
		attrs = append(attrs, "count", e.Count)
	}
	if c := callers.Name(ctx); c != "" {
		attrs = append(attrs, "caller", c)
	}
	if caller, ok := atoomsocket.CallerFromContext(ctx); ok && callers.Canonical() && caller.Kind == atoomsocket.CallerWorkload {
		attrs = append(attrs, "issuer", caller.Workload.Issuer)
	}
	slog.InfoContext(ctx, "seal", attrs...)
}
