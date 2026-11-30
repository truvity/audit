// Command audit-seal is audit's host of atoom's seal block (record 0020, "The seal host"): it links the block with a key driver and a
// store driver in its process and serves the seal port on a UNIX socket, beside each writer replica on a board, or on atoom's network
// listener, as a Deployment of its own on Kubernetes (record 0031). It holds keys and writes no log.
//
//	audit-seal serve (--socket PATH [--socket-gid GID] [--socket-mode MODE] --caller UID=ROLE [--caller UID=ROLE]...
//	                  | --listen ADDR --tls-cert FILE --tls-key FILE --token-issuer URL --token-audience audit-seal.<project>
//	                    [--token-jwks-url URL] [--token-jwks-ca FILE] [--token-jwks-bearer-file FILE] [--token-max-lifetime D]
//	                    --self sa:<namespace>/<name> [--health-listen ADDR] --caller sa:<namespace>/<name>=ROLE...)
//	                 --installation NAME
//	                 --key-driver software --key-dir DIR | --key-driver awskms [--kms-alias-prefix PREFIX] [--kms-key PURPOSE=KEY]...
//	                 --store-driver dynamodb --dynamodb-table NAME | --store-driver socket --store-socket PATH
//	audit-seal key-purposes   the declaration the key driver holds (the wrapping key and the log key), as JSON
//	audit-seal version        (also --version)
//
// The start-up settings are these flags and nothing else; no environment variable carries one (records 0016 and 0020). The AWS
// drivers take their region and credentials from the AWS SDK's own chain: the workload identity of the host.
//
// The rules are audit's (package github.com/truvity/audit/seal): each --caller gives an identity a role, the transport admits those
// identities and no other, and the role of the caller's identity decides each call. On the socket the identity is the peer's uid; no
// role may be given to root, the overflow uid or audit-seal's own uid. On the network listener it is the ServiceAccount that a projected
// token of the audience audit-seal.<project> proves, over TLS 1.3; no role may be given to audit-seal's own ServiceAccount (--self), to a
// default ServiceAccount or to a wildcard, and exactly one ServiceAccount is the writer (record 0031, C1 to C3).
// The store must declare strict durability: a lossy store (store/memory) is refused at the start, because a lost wrap is a record that
// never opens again. The exit status is 0 on success, 1 on a failure, 2 on a usage error.
package main

import (
	"context"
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
	"github.com/aws/aws-sdk-go-v2/config"
	awsdynamodb "github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/kms"

	atoomseal "github.com/truvity/atoom/blocks/seal"
	"github.com/truvity/atoom/common/call"
	"github.com/truvity/atoom/key/awskms"
	"github.com/truvity/atoom/key/gen/atoom/key/v1alpha1/keyv1alpha1connect"
	"github.com/truvity/atoom/key/purpose"
	"github.com/truvity/atoom/key/software"
	atoomsocket "github.com/truvity/atoom/socket"
	storedyn "github.com/truvity/atoom/store/dynamodb"
	storev1alpha1 "github.com/truvity/atoom/store/gen/atoom/store/v1alpha1"
	"github.com/truvity/atoom/store/gen/atoom/store/v1alpha1/storev1alpha1connect"

	"github.com/truvity/audit/seal"
)

// version is stamped at build time (-ldflags "-X main.version=..."); a build without it reports the module version.
var version = ""

// The key and store drivers audit-seal links.
const (
	keySoftware   = "software"
	keyAWSKMS     = "awskms"
	storeDynamo   = "dynamodb"
	storeOnSocket = "socket"
)

// newKMS and newDynamoDB make the AWS clients from the SDK's default chain; a test replaces them, so that no test reaches AWS.
var (
	newKMS = func(ctx context.Context) (awskms.API, error) {
		cfg, err := config.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, err
		}
		return kms.NewFromConfig(cfg), nil
	}
	newDynamoDB = func(ctx context.Context) (storedyn.API, error) {
		cfg, err := config.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, err
		}
		return awsdynamodb.NewFromConfig(cfg), nil
	}
)

// selfUID is the uid this process runs as. Only a test replaces it (from _test.go), so that the end-to-end test can give a role to its
// own uid, which audit-seal refuses otherwise.
var selfUID = func() uint32 { return uint32(os.Geteuid()) }

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: audit-seal serve|key-purposes|version")
		return 2
	}
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, versionString())
		return 0
	case "key-purposes":
		return keyPurposes(args[1:], stdout, stderr)
	case "serve":
		f, err := parseServe(args[1:], stderr)
		if err != nil {
			if !errors.Is(err, flag.ErrHelp) {
				_, _ = fmt.Fprintln(stderr, "audit-seal serve:", err)
			}
			return 2
		}
		if err := serve(ctx, f); err != nil {
			_, _ = fmt.Fprintln(stderr, "audit-seal:", err)
			return 1
		}
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "audit-seal: unknown command %q (serve, key-purposes or version)\n", args[0])
		return 2
	}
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

// serveFlags are the start-up settings of serve: the socket, or the network listener.
type serveFlags struct {
	socket       atoomsocket.Config
	network      *atoomsocket.TLSFlags // read only when listen is set
	listen       string
	self         string
	healthListen string
	installation string
	callers      seal.Callers

	keyDriver      string
	keyDir         string
	kmsAliasPrefix string
	kmsKeys        map[string]string

	storeDriver string
	table       string
	storeSocket string
}

// callerFlag is the repeatable --caller UID=ROLE or sa:<namespace>/<name>=ROLE.
type callerFlag struct{ c *seal.Callers }

func (f callerFlag) String() string     { return f.c.String() }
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
	fs.StringVar(&f.self, "self", "", "audit-seal's own ServiceAccount, sa:<namespace>/<name>, which no caller may be (required with --listen)")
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
	fs.StringVar(&f.installation, "installation", "", "the installation's name in every wrap's key derivation; every seal host of a project names the same (required)")
	fs.Var(callerFlag{&f.callers}, "caller", "a caller: UID=ROLE on the socket, sa:<namespace>/<name>=ROLE on the network; the role writer or emitter (repeatable, at least one)")
	fs.StringVar(&f.keyDriver, "key-driver", "", "the key driver of the wrapping key and the log key: software or awskms (required)")
	fs.StringVar(&f.keyDir, "key-dir", "", "the state directory of the software key driver, mode 0700 (required with --key-driver software)")
	fs.StringVar(&f.kmsAliasPrefix, "kms-alias-prefix", "", "the prefix of the KMS aliases, alias/<prefix>/<purpose>; empty is the driver's default")
	fs.Var(kmsKeyFlag{f.kmsKeys}, "kms-key", "the KMS key of a purpose, PURPOSE=KEY (a key ID, key ARN or alias name), over its alias (repeatable)")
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
	}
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
		problems = append(problems, networkProblems(f, set, func(name string) string { return flagValue(fs, name) })...)
	} else {
		for _, name := range networkOnly {
			if set[name] {
				add(fmt.Sprintf("--%s goes with --listen", name))
			}
		}
		if f.callers.Network() {
			add("--socket takes callers by uid, UID=ROLE: a ServiceAccount is a caller of the network listener (--listen)")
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
	"token-jwks-bearer-file", "token-max-lifetime", "spiffe-trust-domain", "spiffe-bundle", "self", "health-listen"}

// networkProblems checks the flags of the network listener (record 0031): the TLS pair and the token's issuer, an audience of
// audit-seal.<project>, no SPIFFE certificates (callers present a token, C2), audit-seal's own ServiceAccount, and callers that are
// ServiceAccounts with exactly one writer (C3). atoom checks the rest when it makes the listener.
func networkProblems(f serveFlags, set map[string]bool, value func(name string) string) []string {
	var problems []string
	add := func(s string) { problems = append(problems, s) }
	for _, name := range []string{"tls-cert", "tls-key", "token-issuer", "token-audience"} {
		if value(name) == "" {
			add(fmt.Sprintf("--%s is required with --listen", name))
		}
	}
	if aud := value("token-audience"); aud != "" {
		if _, ok := seal.ProjectOfAudience(aud); !ok {
			add(fmt.Sprintf("--token-audience %q is not %s<project>: a seal host accepts only the tokens of its own project's audience "+
				"(record 0031, C1)", aud, seal.AudiencePrefix))
		}
	}
	if set["spiffe-trust-domain"] || set["spiffe-bundle"] {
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
	case !f.callers.Network():
		add("--listen takes callers by ServiceAccount, sa:<namespace>/<name>=ROLE: a uid is a caller of the socket")
	case f.self != "":
		if err := f.callers.CheckNetwork(f.self); err != nil {
			add(err.Error())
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
	b, err := atoomseal.New(ctx, atoomseal.Options{
		Keys: keys, Items: items, Purposes: seal.Purposes(), Rules: f.callers.Rules(), Installation: f.installation,
		Observe: observe,
	})
	if err != nil {
		return err
	}
	stops = append(stops, b.Close)
	path, h := b.Handler()
	if f.listen != "" {
		return serveNetwork(ctx, f, path, h, b.Recipient())
	}
	slog.Info("audit-seal serves", "socket", f.socket.Socket, "key_driver", f.keyDriver, "store_driver", f.storeDriver,
		"callers", f.callers.String(), "recipient", b.Recipient())
	return atoomsocket.Serve(ctx, f.socket, path, h)
}

// serveNetwork serves the block on atoom's network listener (record 0031): TLS 1.3 with the certificate the cluster's issuer renews,
// a projected ServiceAccount token of the audience audit-seal.<project> on every call, verified against the cluster's key set before
// the message is read, and the callers' ServiceAccounts as the guard. The health port, when set, answers the readiness probe.
func serveNetwork(ctx context.Context, f serveFlags, path string, h http.Handler, recipient string) error {
	cfg, err := f.network.Config(ctx)
	if err != nil {
		return fmt.Errorf("the network listener: %w", err)
	}
	cfg.Allow = f.callers.Allow()
	if f.healthListen != "" {
		stop, err := serveHealth(ctx, f.healthListen, cfg.Ready)
		if err != nil {
			return fmt.Errorf("the health port: %w", err)
		}
		defer stop()
	}
	slog.Info("audit-seal serves", "listen", cfg.Listen, "self", f.self, "key_driver", f.keyDriver, "store_driver", f.storeDriver,
		"callers", f.callers.String(), "recipient", recipient)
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

// openKeys mounts the key driver in this process with the block's declaration: the wrapping key and the log key. The KMS driver never
// makes a key: the deployment makes them and holds their key policy.
func openKeys(ctx context.Context, f serveFlags) (keyv1alpha1connect.KeyStoreServiceClient, func(), error) {
	var (
		path string
		h    http.Handler
	)
	switch f.keyDriver {
	case keySoftware:
		s, err := software.New(software.Options{StateDir: f.keyDir, Purposes: seal.KeyPurposes(), Caller: callerName})
		if err != nil {
			return nil, nil, fmt.Errorf("the software key driver: %w", err)
		}
		path, h = s.Handler()
	default:
		api, err := newKMS(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("aws kms: %w", err)
		}
		s, err := awskms.New(awskms.Options{KMS: api, Purposes: seal.KeyPurposes(), AliasPrefix: f.kmsAliasPrefix, KeyIDs: f.kmsKeys, Caller: callerName})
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
	api, err := newDynamoDB(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("aws dynamodb: %w", err)
	}
	s, err := storedyn.New(storedyn.Options{DynamoDB: api, Table: f.table, Caller: callerName})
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

// callerName names the caller of a call for a driver's line of a refusal and for the block's facts: its uid, as the socket read it,
// or its ServiceAccount, as the token proved it.
func callerName(ctx context.Context) string { return seal.CallerName(ctx) }

// observe logs the block's facts. They name no value and no key; the scope, a tenant, is left out too.
func observe(ctx context.Context, e atoomseal.Event) {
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
	if c := callerName(ctx); c != "" {
		attrs = append(attrs, "caller", c)
	}
	slog.InfoContext(ctx, "seal", attrs...)
}
