package receiverd

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"atoom.id/common/secretfile"
	atoomsocket "atoom.id/socket"

	"github.com/truvity/audit/emitter"
)

// The defaults and bounds of the settings.
const (
	// audiencePrefix with the project is the audience of the callers' tokens, and no other is accepted.
	audiencePrefix = "audit-receiver."

	defaultMaxLifetime = 10 * time.Minute
	maxMaxLifetime     = time.Hour

	defaultInboxPrefix = "_INBOX"

	defaultMaxCalls          = 256
	defaultMaxCallsPerCaller = 64
	defaultMaxRequestBytes   = 1 << 20
	maxMaxRequestBytes       = 4 << 20

	// longestCall is the longest time a call may take; a stop waits at least as long.
	longestCall      = 10 * time.Second
	defaultStopDelay = longestCall
	maxStopDelay     = time.Minute

	// maxLabel is the longest pseudonym label that the emitter and the seal block both take.
	maxLabel = 1024
	// maxSender is the longest sender name, <component>@<scope>, that a transport takes (emitter.New).
	maxSender = 255
	// maxPEM bounds a certificate, key or CA file.
	maxPEM = 1 << 20
)

// The forms of the names of a project and of a scope are the emitter's (emitter/vectors/name-vectors.json), which does not export them.
var (
	projectRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	scopeRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// settings are the start-up settings of the receiver. They are flags and nothing else: no environment variable carries one, and a secret
// is never a flag, only the path of its file.
type settings struct {
	project, scope              string
	listen, healthListen        string
	tlsCert, tlsKey             string
	tokenIssuers                []string // a list in form, so that a later version takes more; one is accepted today
	tokenAudience               string
	jwksURL, jwksCA, jwksBearer string
	tokenMaxLifetime            time.Duration
	self                        string
	callers                     Callers
	table                       string
	configDir, appConfig        string
	natsURLs, natsStream        string
	natsSubject                 string
	natsCreds, natsTokenFile    string
	natsCA, natsServerName      string
	natsInboxPrefix             string
	sealURL, sealCA             string
	sealTokenFile, sealName     string
	pseudonymLabel              string
	noPseudonyms                bool
	maxCalls, maxCallsPerCaller int
	maxRequestBytes             int
	stopDelay                   time.Duration
	metrics                     atoomsocket.Metrics
}

// listFlag is a repeatable flag that only collects: the entries are checked together after the parse, so that every problem is said.
type listFlag struct{ list *[]string }

func (f listFlag) String() string {
	if f.list == nil {
		return ""
	}
	return strings.Join(*f.list, ",")
}

func (f listFlag) Set(s string) error {
	*f.list = append(*f.list, s)
	return nil
}

// parseFlags reads the flags and checks all that can be checked without a network, the files they name included. Every problem is
// collected into one error. No error holds a byte of a credential file, and none holds the value of a URL, which may carry a password.
func parseFlags(args []string, stderr io.Writer) (settings, error) {
	var f settings
	var callers []string
	fs := flag.NewFlagSet("audit-receiver", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&f.project, "project", "", "the project, which is the product of every record (required)")
	fs.StringVar(&f.scope, "scope", "", "the scope of the installation (required)")
	fs.StringVar(&f.listen, "listen", "", "the TCP address to serve on, host:port, over TLS only (required)")
	fs.StringVar(&f.tlsCert, "tls-cert", "", "the PEM file of the server certificate, with its chain (required)")
	fs.StringVar(&f.tlsKey, "tls-key", "", "the PEM file of the server certificate's key (required)")
	fs.StringVar(&f.healthListen, "health-listen", "", "the TCP address of the health port, host:port (required)")
	fs.Var(listFlag{&f.tokenIssuers}, "token-issuer", "the issuer of the callers' projected ServiceAccount tokens, an https URL (required, one)")
	fs.StringVar(&f.tokenAudience, "token-audience", "", "the audience of the callers' tokens: "+audiencePrefix+"<project>, the default, and no other")
	fs.StringVar(&f.jwksURL, "token-jwks-url", "", "the https URL of the issuer's key set (default: the issuer's discovery document)")
	fs.StringVar(&f.jwksCA, "token-jwks-ca", "", "the PEM file of the CAs of the key set's server (default: the system's roots)")
	fs.StringVar(&f.jwksBearer, "token-jwks-bearer-file", "", "a file whose token is sent as a bearer token with the fetch of the key set")
	fs.DurationVar(&f.tokenMaxLifetime, "token-max-lifetime", defaultMaxLifetime, "the longest lifetime of a token accepted, at most 1h")
	fs.StringVar(&f.self, "self", "", "the receiver's own ServiceAccount, sa:<namespace>/<name>, which no caller may be (required)")
	fs.Var(listFlag{&callers}, "caller", "a caller and its component, sa:<namespace>/<name>=COMPONENT (repeatable, at least one)")
	fs.StringVar(&f.table, "table", "", "the file of the action table (required)")
	fs.StringVar(&f.configDir, "config-dir", "", "the directory of the configuration documents (this or --source-appconfig)")
	fs.StringVar(&f.appConfig, "source-appconfig", "", "the AppConfig application and environment of the configuration documents, as APP/ENV")
	fs.StringVar(&f.natsURLs, "transport-nats", "", "the NATS server or servers, comma separated (required)")
	fs.StringVar(&f.natsStream, "nats-stream", "", "the JetStream stream of the project (required)")
	fs.StringVar(&f.natsSubject, "nats-subject", "", "the subject of the project's stream (required)")
	fs.StringVar(&f.natsCreds, "nats-creds", "", "a NATS credentials file (user JWT and seed)")
	fs.StringVar(&f.natsTokenFile, "nats-token-file", "", "a file holding the token to present, read at every connect")
	fs.StringVar(&f.natsCA, "nats-ca", "", "a PEM file of the CAs that sign the server's certificate")
	fs.StringVar(&f.natsServerName, "nats-tls-server-name", "", "the name the server's certificate must hold, when it is not the host of the URL")
	fs.StringVar(&f.natsInboxPrefix, "nats-inbox-prefix", defaultInboxPrefix, "the prefix of the subjects of the server's answers")
	fs.StringVar(&f.sealURL, "seal-url", "", "the https URL of the project's seal host, https://HOST:PORT (this or --no-pseudonyms)")
	fs.StringVar(&f.sealCA, "seal-ca", "", "a PEM file of the CAs that sign the seal host's certificate (with --seal-url)")
	fs.StringVar(&f.sealTokenFile, "seal-token-file", "", "the file of the projected token sent to the seal host (with --seal-url)")
	fs.StringVar(&f.sealName, "seal-tls-server-name", "", "the name the seal host's certificate must hold, when it is not the host of --seal-url")
	fs.StringVar(&f.pseudonymLabel, "pseudonym-label", "", "the domain label of the project's pseudonyms (with --seal-url)")
	fs.BoolVar(&f.noPseudonyms, "no-pseudonyms", false, "start without a seal host: every event with a plain subject is refused (this or --seal-url)")
	fs.IntVar(&f.maxCalls, "max-calls", defaultMaxCalls, "the calls served at once")
	fs.IntVar(&f.maxCallsPerCaller, "max-calls-per-caller", defaultMaxCallsPerCaller, "the calls of one caller served at once")
	fs.IntVar(&f.maxRequestBytes, "max-request-bytes", defaultMaxRequestBytes, "the bytes of one request, at most 4194304")
	fs.DurationVar(&f.stopDelay, "stop-delay", defaultStopDelay, "how long the receiver still answers after the signal to stop")
	f.metrics.Register(fs)
	if err := fs.Parse(args); err != nil {
		return f, err
	}
	set := map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { set[fl.Name] = true })

	p := &problems{}
	if fs.NArg() != 0 {
		p.add("no arguments after the flags")
	}
	f.checkNames(p)
	f.checkListeners(p)
	f.checkTokens(p, set)
	f.checkCallers(p, callers)
	f.checkDocuments(p)
	f.checkTransport(p)
	f.checkPseudonyms(p)
	f.checkLimits(p)
	if len(*p) > 0 {
		return f, errors.New(strings.Join(*p, "; "))
	}
	return f, nil
}

// problems collects what is wrong with the settings.
type problems []string

func (p *problems) add(format string, args ...any) { *p = append(*p, fmt.Sprintf(format, args...)) }

func (f *settings) checkNames(p *problems) {
	switch {
	case f.project == "":
		p.add("--project is required")
	case !projectRE.MatchString(f.project):
		p.add("--project is 1 to 64 of a-z, 0-9, '.', '_' and '-', starting with a letter or a digit")
	}
	switch {
	case f.scope == "":
		p.add("--scope is required")
	case !scopeRE.MatchString(f.scope):
		p.add("--scope is 1 to 64 letters, digits, '.', '_' and '-', starting with a letter or a digit")
	}
}

func (f *settings) checkListeners(p *problems) {
	for _, a := range []struct{ flag, value string }{{"listen", f.listen}, {"health-listen", f.healthListen}} {
		if a.value == "" {
			p.add("--%s is required", a.flag)
		} else if _, port, err := net.SplitHostPort(a.value); err != nil || port == "" {
			p.add("--%s is host:port", a.flag)
		}
	}
	if f.tlsCert == "" {
		p.add("--tls-cert is required")
	}
	if f.tlsKey == "" {
		p.add("--tls-key is required")
	}
	if f.tlsCert == "" || f.tlsKey == "" {
		return
	}
	cert, certOK := readFile(p, "tls-cert", f.tlsCert)
	key, keyOK := readFile(p, "tls-key", f.tlsKey)
	if !certOK || !keyOK {
		return
	}
	defer clear(key)
	// The error of the standard library is not passed on: it may describe what the files hold.
	pair, err := tls.X509KeyPair(cert, key)
	var leaf *x509.Certificate
	if err == nil {
		leaf, err = x509.ParseCertificate(pair.Certificate[0])
	}
	if err != nil {
		p.add("--tls-cert and --tls-key are not a certificate and its key (PEM)")
		return
	}
	if time.Now().After(leaf.NotAfter) {
		p.add("--tls-cert has expired")
	}
}

func (f *settings) checkTokens(p *problems, set map[string]bool) {
	switch {
	case len(f.tokenIssuers) == 0:
		p.add("--token-issuer is required")
	case len(f.tokenIssuers) > 1:
		p.add("--token-issuer is given more than once: this version takes one issuer")
	}
	for _, iss := range f.tokenIssuers {
		if !httpsURL(iss) {
			p.add("--token-issuer is an https URL without a user")
			break
		}
	}
	want := audiencePrefix + f.project
	if !set["token-audience"] {
		f.tokenAudience = want
	} else if f.tokenAudience != want {
		p.add("--token-audience is %s<project> and no other value", audiencePrefix)
	}
	if f.jwksURL != "" && !httpsURL(f.jwksURL) {
		p.add("--token-jwks-url is an https URL without a user")
	}
	if f.jwksCA != "" {
		checkCA(p, "token-jwks-ca", f.jwksCA)
	}
	if f.jwksBearer != "" {
		checkSecret(p, "token-jwks-bearer-file", f.jwksBearer)
	}
	if f.tokenMaxLifetime <= 0 || f.tokenMaxLifetime > maxMaxLifetime {
		p.add("--token-max-lifetime is more than 0 and at most %s", maxMaxLifetime)
	}
}

func (f *settings) checkCallers(p *problems, entries []string) {
	selfOK := false
	if f.self == "" {
		p.add("--self is required: the receiver's own ServiceAccount, which no caller may be")
	} else if _, err := parseAccount(f.self); err != nil {
		p.add("--self: %s", err)
	} else {
		selfOK = true
	}
	if len(entries) == 0 {
		p.add("at least one --caller is required: no one could call")
	}
	for _, e := range entries {
		if err := f.callers.add(e); err != nil {
			p.add("--caller: %s", err)
		}
	}
	if selfOK {
		if _, listed := f.callers.Component(f.self); listed {
			p.add("--caller %s is the receiver's own ServiceAccount (--self): no caller may be it", f.self)
		}
	}
	for _, c := range f.callers.Components() {
		if len(emitter.SenderName(c, f.scope)) > maxSender {
			p.add("--caller: a component, '@' and the scope are at most %d bytes", maxSender)
			break
		}
	}
}

func (f *settings) checkDocuments(p *problems) {
	if f.table == "" {
		p.add("--table is required")
	}
	if (f.configDir == "") == (f.appConfig == "") {
		p.add("exactly one of --config-dir and --source-appconfig is required")
	}
	if app, env, ok := strings.Cut(f.appConfig, "/"); f.appConfig != "" && (!ok || app == "" || env == "" || strings.Contains(env, "/")) {
		p.add("--source-appconfig is APP/ENV")
	}
}

func (f *settings) checkTransport(p *problems) {
	// A URL with a user, a password or a token would put a secret into a flag.
	tlsOnly, plainSecret := f.natsURLs != "", false
	for u := range strings.SplitSeq(f.natsURLs, ",") {
		u = strings.TrimSpace(u)
		if strings.Contains(u, "@") {
			plainSecret = true
		}
		if !strings.HasPrefix(u, "tls://") {
			tlsOnly = false
		}
	}
	if f.natsURLs == "" {
		p.add("--transport-nats is required")
	}
	if plainSecret {
		p.add("--transport-nats holds a user, password or token: a secret is never in a flag, use --nats-creds or --nats-token-file")
	}
	if f.natsStream == "" {
		p.add("--nats-stream is required")
	}
	switch {
	case f.natsSubject == "":
		p.add("--nats-subject is required")
	case !subject(f.natsSubject):
		p.add("--nats-subject is not a subject to publish to")
	}
	if !subject(f.natsInboxPrefix) {
		p.add("--nats-inbox-prefix is not a subject")
	}
	secure := tlsOnly || f.natsCA != ""
	if f.natsCreds != "" && f.natsTokenFile != "" {
		p.add("--nats-creds and --nats-token-file are exclusive")
	}
	if (f.natsCreds != "" || f.natsTokenFile != "") && !secure {
		p.add("--nats-creds and --nats-token-file need TLS: tls:// servers, or --nats-ca")
	}
	if f.natsServerName != "" && !secure {
		p.add("--nats-tls-server-name needs TLS: tls:// servers, or --nats-ca")
	}
	if f.natsCreds != "" {
		// A credentials file has several lines, so it is not read by the rule of a one-line secret.
		if b, ok := readFile(p, "nats-creds", f.natsCreds); ok {
			clear(b)
		}
	}
	if f.natsTokenFile != "" {
		checkSecret(p, "nats-token-file", f.natsTokenFile)
	}
	if f.natsCA != "" {
		checkCA(p, "nats-ca", f.natsCA)
	}
}

func (f *settings) checkPseudonyms(p *problems) {
	seal := f.sealURL != "" || f.sealCA != "" || f.sealTokenFile != "" || f.sealName != "" || f.pseudonymLabel != ""
	switch {
	case f.noPseudonyms && f.sealURL != "":
		p.add("--no-pseudonyms and --seal-url are exclusive")
	case !f.noPseudonyms && f.sealURL == "":
		p.add("one of --seal-url and --no-pseudonyms is required: without a seal host every event with a plain subject is refused")
	}
	if f.sealURL == "" {
		if seal {
			p.add("--seal-ca, --seal-token-file, --seal-tls-server-name and --pseudonym-label go with --seal-url")
		}
		return
	}
	u, err := url.Parse(f.sealURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Port() == "" || u.User != nil || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "" {
		p.add("--seal-url is https://HOST:PORT")
	}
	if f.sealCA == "" {
		p.add("--seal-url needs --seal-ca")
	} else {
		checkCA(p, "seal-ca", f.sealCA)
	}
	if f.sealTokenFile == "" {
		p.add("--seal-url needs --seal-token-file")
	} else {
		checkSecret(p, "seal-token-file", f.sealTokenFile)
	}
	switch {
	case f.pseudonymLabel == "":
		p.add("--seal-url needs --pseudonym-label")
	case len(f.pseudonymLabel) > maxLabel || !utf8.ValidString(f.pseudonymLabel):
		p.add("--pseudonym-label is at most %d bytes of UTF-8", maxLabel)
	}
}

func (f *settings) checkLimits(p *problems) {
	if f.maxCalls < 1 {
		p.add("--max-calls is at least 1")
	}
	if f.maxCallsPerCaller < 1 {
		p.add("--max-calls-per-caller is at least 1")
	}
	if f.maxCalls >= 1 && f.maxCallsPerCaller > f.maxCalls {
		p.add("--max-calls-per-caller is at most --max-calls")
	}
	if f.maxRequestBytes < 1 || f.maxRequestBytes > maxMaxRequestBytes {
		p.add("--max-request-bytes is from 1 to %d", maxMaxRequestBytes)
	}
	if f.stopDelay < longestCall || f.stopDelay > maxStopDelay {
		p.add("--stop-delay is from %s, the longest call, to %s", longestCall, maxStopDelay)
	}
}

// httpsURL says whether s is an https URL of a host, without a user.
func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

// subject says whether s is a NATS subject without a wildcard: tokens joined by dots, none empty and none with a space.
func subject(s string) bool {
	for t := range strings.SplitSeq(s, ".") {
		if t == "" || strings.ContainsAny(t, "*>") || strings.ContainsFunc(t, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return false
		}
	}
	return true
}

// readFile reads the file of a flag. The error of atoom's secretfile holds neither the path nor a byte of the content, so a person who
// gives a secret where its path belongs sees nothing of it.
func readFile(p *problems, flagName, path string) ([]byte, bool) {
	b, err := secretfile.Read(path, maxPEM)
	if err != nil {
		p.add("--%s: the file cannot be read: %s", flagName, err)
		return nil, false
	}
	return b, true
}

// checkSecret holds the file of a token to atoom's rule of a secret.
func checkSecret(p *problems, flagName, path string) {
	if _, err := secretfile.Secret(path); err != nil {
		p.add("--%s: the file cannot be read: %s", flagName, err)
	}
}

// checkCA holds the file of a certificate authority to at least one PEM certificate.
func checkCA(p *problems, flagName, path string) {
	if b, ok := readFile(p, flagName, path); ok && !x509.NewCertPool().AppendCertsFromPEM(b) {
		p.add("--%s: the file holds no PEM certificate", flagName)
	}
}
