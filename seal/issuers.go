package seal

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	atoomsocket "github.com/truvity/atoom/socket"
	"github.com/truvity/atoom/socket/jwks"

	"github.com/truvity/audit/emitter"
)

// CanonicalPrefix starts a canonical workload name, spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa> (record 0038). It is
// a name only: no certificate comes with it.
const CanonicalPrefix = "spiffe://"

// The figures of an issuer of the list (record 0038, C1 amended, and its choice 3).
const (
	// DefaultMaxLifetime is the longest lifetime (exp - iat) an issuer's token may have when its entry names none: 300 s. The
	// cluster's own issuer is set to 600 s in its entry.
	DefaultMaxLifetime = 300 * time.Second
	// DefaultSkew is the clock skew allowed on exp, iat and nbf when an entry names none; MaxSkew is the most an entry may name.
	DefaultSkew = jwks.DefaultSkew
	MaxSkew     = jwks.MaxSkew
	// MaxLifetimeCeiling is the most an entry's max-lifetime may name: 1 h. A cap above it is a token that is a credential for a day.
	MaxLifetimeCeiling = time.Hour
)

// The values of an entry's typ: the typ headers its tokens may carry.
const (
	TypNone  = "none"   // no typ header
	TypJWT   = "JWT"    // "typ": "JWT"
	TypATJWT = "at+jwt" // "typ": "at+jwt" (RFC 9068)
)

// Issuer is one entry of a seal host's list of issuers (record 0038, C1 amended): the issuer, where its key set is read, the algorithms
// it may sign with, the longest lifetime it accepts and its clock skew. The callers it vouches for are added with [Issuers.AddSubject].
type Issuer struct {
	// Name is the entry's label, which an --issuer-subject names: a lower-case word. It is not the issuer.
	Name string
	// Issuer is the token's iss, compared as an exact string.
	Issuer string
	// JWKSURL is the https URL of the key set; empty, the key set is found by the issuer's discovery document, and Issuer is then an
	// https URL.
	JWKSURL string
	// JWKSCAFile is the PEM file of the CAs the key endpoint is verified against; empty, the system's roots.
	JWKSCAFile string
	// JWKSBearerFile is a file whose content is sent as a bearer token with each fetch of the key set (the pod's own token, for the API
	// server's key set).
	JWKSBearerFile string
	// AllowPrivate allows the key endpoint on a loopback, private or shared address: the cluster's own API server.
	AllowPrivate bool
	// Algorithms is the closed list the issuer may sign with, from RS256, ES256 and ES384; required, with no default (record 0038,
	// choice 1).
	Algorithms []jwks.Algorithm
	// Types are the typ headers its tokens may carry, from TypNone, TypJWT and TypATJWT; empty is TypNone and TypJWT.
	Types []string
	// MaxLifetime is the longest exp - iat accepted; 0 is DefaultMaxLifetime.
	MaxLifetime time.Duration
	// Skew is the clock skew allowed; 0 is DefaultSkew, and it is never above MaxSkew.
	Skew time.Duration
}

// Issuers is a seal host's list of issuers and, for each, the subjects it vouches for, each mapped to the canonical workload name it
// stands for (record 0038, "Identity is the issuer plus the subject"). The zero value is empty and ready.
type Issuers struct {
	list     []Issuer
	subjects []subjectEntry
}

// subjectEntry is one --issuer-subject: the label of an entry, a subject, and the canonical name it maps to.
type subjectEntry struct{ label, subject, name string }

// issuerKeys are the keys of the --issuer flag; alg and typ may repeat.
var issuerKeys = []string{"name", "iss", "jwks-url", "jwks-ca", "jwks-bearer-file", "allow-private", "alg", "typ", "max-lifetime", "skew"}

// Add adds one entry in the form of the flag --issuer: comma-separated key=value pairs,
//
//	name=LABEL,iss=ISSUER,alg=ALG[,alg=ALG]...[,typ=TYP]...[,max-lifetime=D][,skew=D]
//	  [,jwks-url=URL][,jwks-ca=FILE][,jwks-bearer-file=FILE][,allow-private=true]
//
// A value holds no comma. The name, the issuer and at least one algorithm are required; an unknown key, a key given twice (but alg and
// typ), an algorithm outside RS256, ES256 and ES384, a typ outside none, JWT and at+jwt, a lifetime that is not positive, a skew above 5
// minutes, a lifetime above an hour, an issuer that is no https URL without jwks-url, a jwks-url that is no https URL, and a name, an
// issuer or a jwks-url named twice are refused.
func (is *Issuers) Add(spec string) error {
	e := Issuer{}
	seen := map[string]bool{}
	for part := range strings.SplitSeq(spec, ",") {
		key, value, ok := strings.Cut(part, "=")
		if !ok || value == "" {
			return fmt.Errorf("%q is not key=value: want name=LABEL,iss=ISSUER,alg=ALG and more key=value pairs", part)
		}
		if !slices.Contains(issuerKeys, key) {
			return fmt.Errorf("unknown key %q (%s)", key, strings.Join(issuerKeys, ", "))
		}
		if seen[key] && key != "alg" && key != "typ" {
			return fmt.Errorf("the key %s is given twice", key)
		}
		seen[key] = true
		if err := e.set(key, value); err != nil {
			return err
		}
	}
	switch {
	case e.Name == "":
		return errors.New("name= is required: the label an --issuer-subject names")
	case e.Issuer == "":
		return fmt.Errorf("the issuer %s: iss= is required, the token's iss as an exact string", e.Name)
	case len(e.Algorithms) == 0:
		return fmt.Errorf("the issuer %s: alg= is required, the algorithms it signs with (RS256, ES256, ES384); there is no default "+
			"(record 0038, choice 1)", e.Name)
	case e.JWKSURL == "" && !httpsURL(e.Issuer):
		return fmt.Errorf("the issuer %s: without jwks-url= the issuer is an https URL, whose discovery document names the key set", e.Name)
	}
	for _, o := range is.list {
		switch {
		case o.Name == e.Name:
			return fmt.Errorf("the issuer name %s is given twice", e.Name)
		case o.Issuer == e.Issuer:
			return fmt.Errorf("the issuer %s is given twice (as %s and %s)", e.Issuer, o.Name, e.Name)
		case e.JWKSURL != "" && o.JWKSURL == e.JWKSURL:
			return fmt.Errorf("the jwks-url %s is given twice (by %s and %s): one key set vouches for one issuer", e.JWKSURL, o.Name, e.Name)
		}
	}
	is.list = append(is.list, e)
	return nil
}

// set reads one key of an --issuer.
func (e *Issuer) set(key, value string) error {
	switch key {
	case "name":
		if !label(value) {
			return fmt.Errorf("name=%q is not a label: a lower-case letter, then lower-case letters, digits and '-', at most 63", value)
		}
		e.Name = value
	case "iss":
		if strings.ContainsFunc(value, notPrintable) {
			return errors.New("iss= holds a space or a control character")
		}
		e.Issuer = value
	case "jwks-url":
		if !httpsURL(value) {
			return fmt.Errorf("jwks-url=%q is not an https URL", value)
		}
		e.JWKSURL = value
	case "jwks-ca":
		e.JWKSCAFile = value
	case "jwks-bearer-file":
		e.JWKSBearerFile = value
	case "allow-private":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("allow-private=%q is not true or false", value)
		}
		e.AllowPrivate = b
	case "alg":
		a := jwks.Algorithm(value)
		if a != jwks.RS256 && a != jwks.ES256 && a != jwks.ES384 {
			return fmt.Errorf("alg=%q: an issuer signs with RS256, ES256 or ES384; none and the symmetric algorithms are refused", value)
		}
		if slices.Contains(e.Algorithms, a) {
			return fmt.Errorf("alg=%s is given twice", value)
		}
		e.Algorithms = append(e.Algorithms, a)
	case "typ":
		if value != TypNone && value != TypJWT && value != TypATJWT {
			return fmt.Errorf("typ=%q: one of %s, %s and %s", value, TypNone, TypJWT, TypATJWT)
		}
		if slices.Contains(e.Types, value) {
			return fmt.Errorf("typ=%s is given twice", value)
		}
		e.Types = append(e.Types, value)
	case "max-lifetime":
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 {
			return fmt.Errorf("max-lifetime=%q is not a positive duration, such as 300s", value)
		}
		if d > MaxLifetimeCeiling {
			return fmt.Errorf("max-lifetime=%q is above %s, the most an issuer's cap may be", value, MaxLifetimeCeiling)
		}
		e.MaxLifetime = d
	case "skew":
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 || d > MaxSkew {
			return fmt.Errorf("skew=%q is not a duration above 0 and at most %s", value, MaxSkew)
		}
		e.Skew = d
	}
	return nil
}

// AddSubject adds one caller of an issuer in the form of the flag --issuer-subject: LABEL:SUBJECT=CANONICAL, where LABEL is the name of
// an --issuer, SUBJECT the token's sub as an exact string, and CANONICAL the canonical workload name it maps to. The subject is what lies
// between the first ":" and the last "=", so it may hold ":" and "=". A subject given twice for one issuer is refused; the same subject
// of two issuers is two identities (record 0038).
func (is *Issuers) AddSubject(spec string) error {
	lbl, rest, ok := strings.Cut(spec, ":")
	if !ok || !label(lbl) {
		return errors.New("want LABEL:SUBJECT=CANONICAL, LABEL the name of an --issuer")
	}
	sub, name, ok := cutLast(rest, "=")
	switch {
	case !ok || sub == "" || name == "":
		return errors.New("want LABEL:SUBJECT=CANONICAL, such as cluster:system:serviceaccount:<namespace>:<name>=" + CanonicalPrefix +
			"<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<name>")
	case strings.ContainsFunc(sub, notPrintable):
		return errors.New("the subject holds a space or a control character")
	}
	canonical, err := ParseCanonical(name)
	if err != nil {
		return err
	}
	if err := checkSubjectBinding(sub, canonical); err != nil {
		return err
	}
	for _, o := range is.subjects {
		if o.label == lbl && o.subject == sub {
			return fmt.Errorf("the subject %s of the issuer %s is given twice", sub, lbl)
		}
	}
	if err := is.checkOneCluster(lbl, sub, canonical); err != nil {
		return err
	}
	is.subjects = append(is.subjects, subjectEntry{label: lbl, subject: sub, name: canonical})
	return nil
}

// k8sSubjectPrefix opens the sub of a Kubernetes ServiceAccount token: system:serviceaccount:<namespace>:<name>.
const k8sSubjectPrefix = "system:serviceaccount:"

// checkSubjectBinding binds a Kubernetes subject to the workload it names (record 0031, C3, which record 0038 keeps): a subject of the form
// system:serviceaccount:<namespace>:<name> may map only to a canonical name of that namespace and ServiceAccount, and never to the
// namespace's default ServiceAccount. Without it the refusals of the default account and of the seal host's own account, which CheckNetwork
// and ParseCanonical make on the canonical name, would bind to a label and not to the token's identity. Any other subject, such as a
// cloud issuer's opaque one, is taken as it is.
func checkSubjectBinding(subject, canonical string) error {
	rest, ok := strings.CutPrefix(subject, k8sSubjectPrefix)
	if !ok {
		return nil
	}
	ns, sa, ok := strings.Cut(rest, ":")
	if !ok || ns == "" || sa == "" || strings.Contains(sa, ":") {
		return fmt.Errorf("the subject %q is no Kubernetes ServiceAccount: want %s<namespace>:<name>", subject, k8sSubjectPrefix)
	}
	if sa == DefaultAccount {
		return fmt.Errorf("the subject %q is a namespace's default ServiceAccount, which every pod that names no account runs as: "+
			"give the caller an account of its own", subject)
	}
	if _, _, cns, csa := canonicalParts(canonical); cns != ns || csa != sa {
		return fmt.Errorf("the subject %q maps to %s, which is the ServiceAccount %s of the namespace %s: a Kubernetes subject maps only "+
			"to its own namespace and ServiceAccount", subject, canonical, csa, cns)
	}
	return nil
}

// checkOneCluster holds that the Kubernetes subjects of one issuer map to canonical names of one trust domain and one cluster: an issuer
// signs for the pods of one cluster, so the first such subject says which, and a second that maps elsewhere is refused. A subject of
// another form is not counted.
func (is *Issuers) checkOneCluster(lbl, subject, canonical string) error {
	if !strings.HasPrefix(subject, k8sSubjectPrefix) {
		return nil
	}
	td, cluster, _, _ := canonicalParts(canonical)
	for _, o := range is.subjects {
		if o.label != lbl || !strings.HasPrefix(o.subject, k8sSubjectPrefix) {
			continue
		}
		if otd, ocluster, _, _ := canonicalParts(o.name); otd != td || ocluster != cluster {
			return fmt.Errorf("the issuer %s vouches for the cluster %s of %s; the subject %s maps to the cluster %s of %s: the Kubernetes "+
				"subjects of one issuer are the pods of one cluster", lbl, ocluster, otd, subject, cluster, td)
		}
	}
	return nil
}

// CheckSelf refuses a Kubernetes subject that maps to the namespace and ServiceAccount of the seal host itself, self (its canonical
// name), in any cluster: no seal host calls another seal host, and its own account holds the cloud role of the keys. A subject of another
// form is not counted.
func (is *Issuers) CheckSelf(self string) error {
	_, _, ns, sa := canonicalParts(self)
	for _, s := range is.subjects {
		if !strings.HasPrefix(s.subject, k8sSubjectPrefix) {
			continue
		}
		if _, _, sns, ssa := canonicalParts(s.name); sns == ns && ssa == sa {
			return fmt.Errorf("--issuer-subject %s:%s maps to %s, whose namespace and ServiceAccount are the seal host's own (--self %s): "+
				"no seal host calls another, and its own account holds the cloud role of the keys", s.label, s.subject, s.name, self)
		}
	}
	return nil
}

// Given says whether any --issuer or --issuer-subject was given: the seal host then takes a list of issuers.
func (is *Issuers) Given() bool { return len(is.list) > 0 || len(is.subjects) > 0 }

// Len is the number of issuers.
func (is *Issuers) Len() int { return len(is.list) }

// List is the entries, in the order given.
func (is *Issuers) List() []Issuer { return slices.Clone(is.list) }

// Check holds the rules that need the whole list: at least one issuer, every --issuer-subject names an issuer of the list, and every
// issuer vouches for at least one subject.
func (is *Issuers) Check() error {
	if len(is.list) == 0 {
		return errors.New("--issuer-subject goes with --issuer: no issuer is listed")
	}
	used := map[string]bool{}
	for _, s := range is.subjects {
		if !slices.ContainsFunc(is.list, func(e Issuer) bool { return e.Name == s.label }) {
			return fmt.Errorf("--issuer-subject %s:%s names the issuer %s, which no --issuer names", s.label, s.subject, s.label)
		}
		used[s.label] = true
	}
	for _, e := range is.list {
		if !used[e.Name] {
			return fmt.Errorf("the issuer %s has no --issuer-subject: it would admit nobody", e.Name)
		}
	}
	return nil
}

// Names is every canonical name a subject maps to, sorted.
func (is *Issuers) Names() []string {
	set := map[string]bool{}
	for _, s := range is.subjects {
		set[s.name] = true
	}
	return slices.Sorted(maps.Keys(set))
}

// issuerOf is the issuer (iss) of an entry's label, or "".
func (is *Issuers) issuerOf(lbl string) string {
	for _, e := range is.list {
		if e.Name == lbl {
			return e.Issuer
		}
	}
	return ""
}

// String is the list as the flags spell it, for a log line: the issuers with their figures, and the subjects.
func (is *Issuers) String() string {
	parts := make([]string, 0, len(is.list))
	for _, e := range is.list {
		algs := make([]string, len(e.Algorithms))
		for n, a := range e.Algorithms {
			algs[n] = string(a)
		}
		parts = append(parts, fmt.Sprintf("%s=%s (alg %s, max-lifetime %s, %d subjects)", e.Name, e.Issuer, strings.Join(algs, "+"),
			e.maxLifetime(), is.count(e.Name)))
	}
	return strings.Join(parts, ", ")
}

func (is *Issuers) count(lbl string) int {
	n := 0
	for _, s := range is.subjects {
		if s.label == lbl {
			n++
		}
	}
	return n
}

func (e Issuer) maxLifetime() time.Duration {
	if e.MaxLifetime == 0 {
		return DefaultMaxLifetime
	}
	return e.MaxLifetime
}

// types are the entry's typ allow-set in atoom's words.
func (e Issuer) types() []string {
	if len(e.Types) == 0 {
		return []string{jwks.TypeAbsent, jwks.TypeJWT}
	}
	out := make([]string, len(e.Types))
	for n, t := range e.Types {
		if t == TypNone {
			t = jwks.TypeAbsent
		}
		out[n] = t
	}
	return out
}

// issuerSubject is an identity: the issuer that verified a token and the token's subject.
type issuerSubject struct{ issuer, subject string }

// Authenticator is the authenticator of the network listener of a seal host with a list of issuers (record 0038): it verifies the
// token of the request's Authorization header with atoom's remote-JWKS verifier (socket/jwks) against the key set of the token's issuer,
// with the seal host's own audience as the only one accepted, each issuer's algorithms, lifetime cap and skew; then it maps the issuer
// and the subject to the canonical workload name. A refusal is atoom's fixed word, never the token: "keys", while the issuer has no key
// set recent enough, is answered unavailable; every other word unauthenticated with the reason token. A verified token whose subject the
// issuer's entry does not list is handed on with no name, and the callers' guard refuses it with the reason caller.
type Authenticator struct {
	v      *jwks.Verifier
	names  map[issuerSubject]string
	issuer []string
	// writer is the issuers that vouch for the writer, set by RequireWriter before Start; until then any issuer counts.
	writer        []string
	requireWriter bool
	log           *slog.Logger
}

// NewAuthenticator makes the authenticator of the list for the seal host's audience, audit-seal.<project>. It makes no request: Start
// fetches the key sets. ctx bounds every fetch. The list must pass Check.
func (is *Issuers) NewAuthenticator(ctx context.Context, audience string, log *slog.Logger) (*Authenticator, error) {
	if _, ok := ProjectOfAudience(audience); !ok {
		return nil, fmt.Errorf("the audience %q is not %s<project>", audience, AudiencePrefix)
	}
	if err := is.Check(); err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	o := jwks.Options{
		// The audience is the seal host's own and only that, exactly one value in aud, for every issuer (record 0038, C1).
		Profile: jwks.Profile{Audiences: []string{audience}, Audience: jwks.AudienceExact},
		Logger:  log,
	}
	a := &Authenticator{names: map[issuerSubject]string{}, log: log}
	for _, e := range is.list {
		skew := e.Skew
		if skew == 0 {
			skew = DefaultSkew
		}
		o.Issuers = append(o.Issuers, jwks.Issuer{
			Name: e.Issuer, JWKSURI: e.JWKSURL, CAFile: e.JWKSCAFile, BearerFile: e.JWKSBearerFile, AllowPrivate: e.AllowPrivate,
			Algorithms: slices.Clone(e.Algorithms), Types: e.types(), MaxLifetime: e.maxLifetime(), Skew: skew,
		})
		a.issuer = append(a.issuer, e.Issuer)
	}
	for _, s := range is.subjects {
		a.names[issuerSubject{is.issuerOf(s.label), s.subject}] = s.name
	}
	v, err := jwks.New(ctx, o)
	if err != nil {
		return nil, err
	}
	a.v = v
	return a, nil
}

// Start fetches every issuer's key set in the background, now and at each refresh, until ctx ends, so that the readiness does not wait
// for a first call.
func (a *Authenticator) Start(ctx context.Context) { a.v.Start(ctx) }

// Authenticate verifies the request's token: see [Authenticator].
func (a *Authenticator) Authenticate(ctx context.Context, h http.Header, _ *tls.ConnectionState) (atoomsocket.Workload, error) {
	res, err := a.v.VerifyRequest((&http.Request{Header: h}).WithContext(ctx), "Authorization")
	if err != nil {
		var word jwks.Error
		if errors.As(err, &word) {
			return atoomsocket.Workload{}, word
		}
		return atoomsocket.Workload{}, jwks.ErrMalformed
	}
	w := atoomsocket.Workload{Issuer: res.Issuer, TokenID: res.Claims.ID}
	name, ok := a.names[issuerSubject{res.Issuer, res.Claims.Subject}]
	if !ok {
		// The token verified, so its subject is no text of the caller's choosing; it is logged so that an operator can see whom the
		// list is missing. The guard refuses the call with the reason caller.
		a.log.DebugContext(ctx, "a verified token of a subject its issuer's entry does not list", "issuer", res.Issuer,
			"subject", res.Claims.Subject)
		return w, nil
	}
	_, w.Cluster, w.Namespace, w.ServiceAccount = canonicalParts(name)
	return w, nil
}

// WriterIssuers is the issuers (their iss) that vouch for the writer: the issuers of the subjects that map to the writer's canonical name,
// each once, in the order of the list. It is empty while no caller has the writer role.
func (c Callers) WriterIssuers(is *Issuers) []string {
	var out []string
	for _, s := range is.subjects {
		if c.names[s.name] != RoleWriter {
			continue
		}
		if iss := is.issuerOf(s.label); !slices.Contains(out, iss) {
			out = append(out, iss)
		}
	}
	return out
}

// RequireWriter says which issuers vouch for the writer (see [Callers.WriterIssuers]), for [Authenticator.Ready]. Call it before Start.
func (a *Authenticator) RequireWriter(issuers []string) {
	a.writer, a.requireWriter = slices.Clone(issuers), true
}

// Ready reports whether the seal host can serve its writer, for its readiness: at least one issuer that vouches for the writer holds a
// key set recent enough to verify with, whichever of them. An outage of an issuer that vouches only for emitters stops only those
// callers (record 0038, choice 2), so it does not take the seal host out of its Service; without the writer the host is of no use there.
// Before RequireWriter is called, any issuer's key set counts.
func (a *Authenticator) Ready() bool {
	if a.requireWriter {
		return slices.ContainsFunc(a.writer, a.v.IssuerReady)
	}
	return slices.ContainsFunc(a.issuer, a.v.IssuerReady)
}

// IssuerReady reports whether the issuer (its iss) holds a key set recent enough to verify with.
func (a *Authenticator) IssuerReady(issuer string) bool { return a.v.IssuerReady(issuer) }

// ParseCanonical checks a canonical workload name, spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>, by the emitter's rule
// (emitter.CanonicalWorkloadName), and returns it. A name with a wildcard anywhere, and one whose last part is default, the ServiceAccount
// every pod that names none runs as, are refused (record 0038, C3 amended).
func ParseCanonical(s string) (string, error) {
	switch {
	case strings.ContainsAny(s, "*?[]{}"):
		return "", fmt.Errorf("%q holds a wildcard: name one workload", s)
	case !emitter.CanonicalWorkloadName(s):
		return "", fmt.Errorf("%q is not a canonical workload name, %s<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>", s, CanonicalPrefix)
	}
	if _, _, _, sa := canonicalParts(s); sa == DefaultAccount {
		return "", fmt.Errorf("%q names a namespace's default ServiceAccount, which every pod that names no account runs as: "+
			"give the caller an account of its own", s)
	}
	return s, nil
}

// canonicalParts splits a canonical name that CanonicalWorkloadName accepted.
func canonicalParts(s string) (trustDomain, cluster, namespace, sa string) {
	p := strings.Split(strings.TrimPrefix(s, CanonicalPrefix), "/")
	if len(p) != 7 {
		return "", "", "", ""
	}
	return p[0], p[2], p[4], p[6]
}

// label is the label of an --issuer: a lower-case letter, then lower-case letters, digits and '-', at most 63.
func label(s string) bool {
	return s != "" && s[0] >= 'a' && s[0] <= 'z' && dnsLabel(s)
}

// httpsURL is an https URL with a host and no user.
func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// notPrintable is a space or a control character.
func notPrintable(r rune) bool { return r <= ' ' || r == 0x7f }
