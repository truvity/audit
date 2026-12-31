// Package seal is audit's host of atoom's seal block (record 0020, "The seal host"): the purposes audit declares to the block
// (record 0011), the roles of its callers and the project each acts for (record 0047), and its rules, which decide every call by the
// role and the project of the caller's identity: its uid on the
// UNIX socket, or on the network listener its ServiceAccount, proved by a projected token of one issuer (record 0031), or its canonical
// workload name, mapped from the issuer and the subject of a token that one of a list of issuers signed (record 0038).
//
// The command audit-seal (cmd/audit-seal) links the block with its key and store drivers and serves it on a UNIX socket or on the
// network listener. This package holds what the command decides with, so that the rules are tested apart from the transport.
package seal

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"connectrpc.com/connect"

	atoomseal "atoom.id/blocks/seal"
	"atoom.id/common/refusal"
	"atoom.id/key/purpose"
	atoomsocket "atoom.id/socket"
)

// The purposes audit declares to the block (record 0011). The witness's purpose comes with the witness (plan step 5).
const (
	// PurposeLog signs the checkpoints of a project's logs. sluis's writer signs under audit-log with the same algorithm, and sluis's
	// host maps one name to the other at its switch (record 0020).
	PurposeLog = "log"
	// PurposeEvidence seals every entry of a log under the tenant's data key; the scope is the tenant.
	PurposeEvidence = "evidence"
	// PurposePseudonym makes a person's pseudonym with Mac; the caller names the generation, the epoch YYYYMM.
	PurposePseudonym = "pseudonym"
)

// LogAlgorithm is the algorithm of the log key: ES256, as sluis's audit-log key, so a log that sluis's writer started goes on under
// the same key.
const LogAlgorithm = purpose.ES256

// EvidenceCode names the evidence purpose in its envelopes: 2, sluis's code for evidence.
const EvidenceCode byte = 2

// RequestMax is the most bytes of one request message that audit-seal reads, on both listeners. It is the limit of atoom's socket
// (socket.DefaultReadMaxBytes, 4 MiB, 0.21.0), given by name so that a later default of atoom does not move it. A record or a usage
// event is at most 16 KiB.
const RequestMax = 4 << 20

// Purposes is audit's declaration to the block.
func Purposes() []atoomseal.Purpose {
	return []atoomseal.Purpose{
		{Name: PurposeLog, Use: atoomseal.UseSign, Algorithm: LogAlgorithm},
		{Name: PurposeEvidence, Use: atoomseal.UseSeal, Code: EvidenceCode},
		{Name: PurposePseudonym, Use: atoomseal.UseMac, CallerGeneration: true},
	}
}

// KeyPurposes is the block's declaration to the key driver: the wrapping key (ECDH-P384) and the log key.
func KeyPurposes() []purpose.Declaration {
	return atoomseal.KeyPurposes(atoomseal.DefaultWrappingPurpose, Purposes())
}

// Role is what a caller of the seal port is to audit.
type Role string

// The roles. An identity has one role.
const (
	// RoleWriter is a project's writer: Sign and PublicKey under log, Seal under evidence for any scope, making a missing key.
	RoleWriter Role = "writer"
	// RoleEmitter is an emitting process: Mac under pseudonym, making a missing key.
	RoleEmitter Role = "emitter"
	// RoleIndexer is planned: the indexer may Open under evidence when it moves here (plan step 3), by the grant of record 0013. Until
	// then it is refused every call, and no identity can be given it.
	RoleIndexer Role = "indexer"
	// RoleReader is planned as the indexer is (plan step 3).
	RoleReader Role = "reader"
)

// planned says whether a role is named by the records and not built yet.
func (r Role) planned() bool { return r == RoleIndexer || r == RoleReader }

// known says whether a role may be given to an identity.
func (r Role) known() bool { return r == RoleWriter || r == RoleEmitter }

// Caller is what an identity is to audit: its role, and the project it acts for (record 0047). A writer seals and signs only for its
// project, and an emitter makes only its project's pseudonyms (Installation.Decide). The zero value has no role.
type Caller struct {
	Role    Role
	Project string
}

// String is the caller as the flag --caller spells it: ROLE:PROJECT.
func (c Caller) String() string { return string(c.Role) + ":" + c.Project }

// Callers maps the identity of each caller to its role and its project (record 0031, "What audit changes"): a uid on the UNIX socket; on the network
// listener a ServiceAccount, "sa:<namespace>/<name>", with one issuer, or a canonical workload name,
// "spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>", with a list of issuers (record 0038, C3 amended). A map holds one of
// the three kinds, never two. An identity that is not in it is refused before its message is read. The zero value is empty and ready.
type Callers struct {
	uids     map[uint32]Caller
	accounts map[string]Caller
	names    map[string]Caller
	// byWorkload is who an authenticated workload is, by its issuer and the parts of its canonical name: set by Bind from the list of
	// issuers. Without it no workload has a canonical name, and every one is refused.
	byWorkload map[workloadKey]string
}

// workloadKey is what the network listener hands on of a workload that a list of issuers verified: its issuer and the parts of its
// canonical name. The trust domain is not handed on, so Bind refuses two names of one issuer that differ only in it.
type workloadKey struct{ issuer, cluster, namespace, sa string }

// The uids that no role may be given: root, and the overflow uid that the kernel reports for a uid it cannot map (nobody), which many
// unrelated processes share.
const (
	RootUID     uint32 = 0
	OverflowUID uint32 = 65534
)

// AccountPrefix starts a ServiceAccount's identity, as atoom's network listener names a workload: "sa:<namespace>/<name>".
const AccountPrefix = "sa:"

// DefaultAccount is the name of the ServiceAccount every namespace has. No role may be given to it: every pod that names no account
// runs as it (record 0031, C3).
const DefaultAccount = "default"

// Add adds one caller in the form of the flag --caller: UID=ROLE:PROJECT, sa:<namespace>/<name>=ROLE:PROJECT, or
// CANONICAL=ROLE:PROJECT. A caller with no project, a second writer of a project (record 0047), an identity given twice, root, the overflow uid, a namespace's default ServiceAccount, a wildcard or a name Kubernetes would not take, a canonical name
// the emitter's rule refuses, a role that is not a role, a role that is planned, and two kinds of identity in one map are refused.
func (c *Callers) Add(s string) error {
	id, r, ok := cutLast(s, "=")
	if !ok || id == "" || r == "" {
		return errors.New("want UID=ROLE:PROJECT, sa:<namespace>/<name>=ROLE:PROJECT or " +
			"spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>=ROLE:PROJECT")
	}
	r, project, named := strings.Cut(r, ":")
	role := Role(r)
	switch {
	case role.planned():
		return fmt.Errorf("the role %s is planned: it comes when the %s moves here (plan step 3)", role, role)
	case !role.known():
		return fmt.Errorf("unknown role %q (%s or %s)", r, RoleWriter, RoleEmitter)
	case !named:
		return fmt.Errorf("the caller names no project: want %s:PROJECT, the project it acts for (record 0047)", role)
	case !validName(project):
		return fmt.Errorf("%q is not a project's name (1 to 128 lower-case letters, digits, '-', '_' and '.')", project)
	}
	caller := Caller{Role: role, Project: project}
	if strings.HasPrefix(id, CanonicalPrefix) {
		name, err := ParseCanonical(id)
		if err != nil {
			return err
		}
		switch {
		case len(c.uids) > 0:
			return errors.New("a canonical name beside a uid: a seal host serves the socket (uids) or the network, not both")
		case len(c.accounts) > 0:
			return errors.New("a canonical name beside a ServiceAccount: with one issuer (--token-issuer) the callers are " +
				"ServiceAccounts, with a list of issuers (--issuer) canonical names")
		}
		if _, dup := c.names[name]; dup {
			return fmt.Errorf("the canonical name %s is named twice", name)
		}
		if err := c.secondWriter(caller); err != nil {
			return err
		}
		if c.names == nil {
			c.names = map[string]Caller{}
		}
		c.names[name] = caller
		return nil
	}
	if strings.HasPrefix(id, AccountPrefix) {
		account, err := ParseAccount(id)
		if err != nil {
			return err
		}
		if len(c.uids) > 0 {
			return errors.New("a ServiceAccount beside a uid: a seal host serves the socket (uids) or the network (ServiceAccounts), not both")
		}
		if len(c.names) > 0 {
			return errors.New("a ServiceAccount beside a canonical name: with one issuer (--token-issuer) the callers are " +
				"ServiceAccounts, with a list of issuers (--issuer) canonical names")
		}
		if _, dup := c.accounts[account]; dup {
			return fmt.Errorf("the ServiceAccount %s is named twice", account)
		}
		if err := c.secondWriter(caller); err != nil {
			return err
		}
		if c.accounts == nil {
			c.accounts = map[string]Caller{}
		}
		c.accounts[account] = caller
		return nil
	}
	uid, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return errors.New("a uid is a number, and a ServiceAccount is sa:<namespace>/<name>")
	}
	switch uint32(uid) {
	case RootUID:
		return errors.New("the uid 0 (root) may not be a caller: it reaches every key on the host")
	case OverflowUID:
		return errors.New("the uid 65534 (the overflow uid, nobody) may not be a caller: unrelated processes share it")
	}
	if len(c.accounts) > 0 {
		return errors.New("a uid beside a ServiceAccount: a seal host serves the socket (uids) or the network (ServiceAccounts), not both")
	}
	if len(c.names) > 0 {
		return errors.New("a uid beside a canonical name: a seal host serves the socket (uids) or the network, not both")
	}
	if _, dup := c.uids[uint32(uid)]; dup {
		return fmt.Errorf("the uid %d is named twice", uid)
	}
	if err := c.secondWriter(caller); err != nil {
		return err
	}
	if c.uids == nil {
		c.uids = map[uint32]Caller{}
	}
	c.uids[uint32(uid)] = caller
	return nil
}

// secondWriter refuses a second writer of one project: a project has one writer identity, whose replicas share it (record 0047).
func (c *Callers) secondWriter(n Caller) error {
	if n.Role == RoleWriter && slices.Contains(c.all(), n) {
		return fmt.Errorf("the project %s has two writers: a project has exactly one writer identity", n.Project)
	}
	return nil
}

// all is every caller of the map, in no order.
func (c Callers) all() []Caller {
	return slices.Concat(slices.Collect(maps.Values(c.uids)), slices.Collect(maps.Values(c.accounts)), slices.Collect(maps.Values(c.names)))
}

// Projects are the projects of the callers with the role, sorted, each once.
func (c Callers) Projects(role Role) []string {
	var out []string
	for _, n := range c.all() {
		if n.Role == role {
			out = append(out, n.Project)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// cutLast cuts s around the last sep, so that the role is the part after the last "=".
func cutLast(s, sep string) (before, after string, found bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return s, "", false
}

// ParseAccount checks a ServiceAccount's identity, sa:<namespace>/<name>, and returns it. The namespace is a DNS label and the name a
// DNS subdomain, as Kubernetes takes them, so a wildcard ("*", "?", a bracket) is refused, as is the default ServiceAccount of any
// namespace (record 0031, C3).
func ParseAccount(s string) (string, error) {
	rest, ok := strings.CutPrefix(s, AccountPrefix)
	if !ok {
		return "", fmt.Errorf("%q is not sa:<namespace>/<name>", s)
	}
	if strings.ContainsAny(rest, "*?[]{}") {
		return "", fmt.Errorf("%q holds a wildcard: name one ServiceAccount", s)
	}
	ns, name, ok := strings.Cut(rest, "/")
	switch {
	case !ok || strings.Contains(name, "/"):
		return "", fmt.Errorf("%q is not sa:<namespace>/<name>", s)
	case !dnsLabel(ns):
		return "", fmt.Errorf("%q: the namespace is not a Kubernetes name (lower-case letters, digits and '-', at most 63)", s)
	case !dnsSubdomain(name):
		return "", fmt.Errorf("%q: the ServiceAccount is not a Kubernetes name (lower-case letters, digits, '-' and '.', at most 253)", s)
	case name == DefaultAccount:
		return "", fmt.Errorf("%q is a namespace's default ServiceAccount, which every pod that names no account runs as: "+
			"give the caller an account of its own", s)
	}
	return s, nil
}

// dnsLabel is a DNS label of RFC 1123, as a Kubernetes namespace is.
func dnsLabel(s string) bool {
	if s == "" || len(s) > 63 || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// dnsSubdomain is a DNS subdomain of RFC 1123, as a ServiceAccount's name is: labels joined by dots, at most 253 octets.
func dnsSubdomain(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for l := range strings.SplitSeq(s, ".") {
		if !dnsLabel(l) {
			return false
		}
	}
	return true
}

// Len is the number of callers.
func (c Callers) Len() int { return len(c.uids) + len(c.accounts) + len(c.names) }

// Network says whether the callers are ServiceAccounts or canonical names, the callers of the network listener.
func (c Callers) Network() bool { return len(c.accounts) > 0 || len(c.names) > 0 }

// Canonical says whether the callers are canonical names, the callers of a seal host with a list of issuers (record 0038).
func (c Callers) Canonical() bool { return len(c.names) > 0 }

// RoleOfUID is the role of a uid, or "" when it has none.
func (c Callers) RoleOfUID(uid uint32) Role { return c.uids[uid].Role }

// RoleOfAccount is the role of a ServiceAccount, sa:<namespace>/<name>, or "" when it has none.
func (c Callers) RoleOfAccount(account string) Role { return c.accounts[account].Role }

// RoleOfName is the role of a canonical workload name, or "" when it has none.
func (c Callers) RoleOfName(name string) Role { return c.names[name].Role }

// NameOf is the canonical name of a workload that the authenticator of a list of issuers verified, by the list Bind took, or "" when
// it has none: a subject the issuer's entry does not list, or a workload of another authenticator.
func (c Callers) NameOf(w atoomsocket.Workload) string {
	if w.Namespace == "" || w.ServiceAccount == "" {
		return ""
	}
	return c.byWorkload[workloadKey{w.Issuer, w.Cluster, w.Namespace, w.ServiceAccount}]
}

// RoleOfWorkload is the role of a workload the network listener verified, "" when it has none (OfWorkload).
func (c Callers) RoleOfWorkload(w atoomsocket.Workload) Role { return c.OfWorkload(w).Role }

// OfWorkload is what a workload the network listener verified is to audit: by its canonical name with a list of issuers, by its
// ServiceAccount with one issuer; the zero Caller when it has no role.
func (c Callers) OfWorkload(w atoomsocket.Workload) Caller {
	if c.Canonical() {
		return c.names[c.NameOf(w)]
	}
	return c.accounts[w.String()]
}

// CheckNetwork holds the rules of the callers of the network listener that need the whole map (record 0031, C3, and record 0038, C3
// amended): the seal host's own identity, self (a ServiceAccount, or a canonical name with a list of issuers), has no role, and at least
// one project has a writer. That a project has no second writer is held by Add, and that a writer signs for no other project by
// Installation.Decide (record 0047).
func (c Callers) CheckNetwork(self string) error {
	m, kind := c.accounts, "ServiceAccount"
	if c.Canonical() {
		m, kind = c.names, "canonical name"
	}
	if r := m[self]; r.Role != "" {
		return fmt.Errorf("%s=%s: the seal host's own %s may not be a caller: it holds the cloud role of the keys "+
			"(records 0011 and 0031)", self, r, kind)
	}
	if len(c.Projects(RoleWriter)) == 0 {
		return fmt.Errorf("no %s is a writer: a seal host on the network serves the writer of at least one project", kind)
	}
	return nil
}

// Bind takes the list of issuers that verifies the callers, which are canonical names (record 0038): every caller is the name of at
// least one subject of an issuer, and every subject maps to a caller with a role. Two names that one issuer would hand on alike (they
// differ only in the trust domain) are refused. Until Bind, no workload has a name and every one is refused.
func (c *Callers) Bind(is *Issuers) error {
	if !c.Canonical() {
		return errors.New("with a list of issuers (--issuer) the callers are canonical names, " + CanonicalPrefix +
			"<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>=ROLE:PROJECT")
	}
	if err := is.Check(); err != nil {
		return err
	}
	by := map[workloadKey]string{}
	for _, s := range is.subjects {
		if c.names[s.name].Role == "" {
			return fmt.Errorf("--issuer-subject %s:%s maps to %s, which has no role: give it one with --caller, or leave the subject out",
				s.label, s.subject, s.name)
		}
		_, cluster, ns, sa := canonicalParts(s.name)
		k := workloadKey{is.issuerOf(s.label), cluster, ns, sa}
		if o, ok := by[k]; ok && o != s.name {
			return fmt.Errorf("the issuer %s vouches for %s and %s, which differ only in the trust domain", s.label, o, s.name)
		}
		by[k] = s.name
	}
	mapped := is.Names()
	for _, n := range slices.Sorted(maps.Keys(c.names)) {
		if _, ok := slices.BinarySearch(mapped, n); !ok {
			return fmt.Errorf("--caller %s=%s: no --issuer-subject maps a subject to it, so it could never call", n, c.names[n])
		}
	}
	c.byWorkload = by
	return nil
}

// String is the map as the flag spells it, sorted: uids by number, ServiceAccounts and canonical names by name.
func (c Callers) String() string {
	parts := make([]string, 0, c.Len())
	for _, u := range slices.Sorted(maps.Keys(c.uids)) {
		parts = append(parts, fmt.Sprintf("%d=%s", u, c.uids[u]))
	}
	for _, a := range slices.Sorted(maps.Keys(c.accounts)) {
		parts = append(parts, a+"="+c.accounts[a].String())
	}
	for _, n := range slices.Sorted(maps.Keys(c.names)) {
		parts = append(parts, n+"="+c.names[n].String())
	}
	return strings.Join(parts, ",")
}

// Allow is the guard of the seal port: on the socket, a uid with a role may call; on the network listener, a ServiceAccount or a
// canonical name with a role, as the token proved it. Any other caller is refused with the reason caller before its message is read: a
// subject the issuer's entry does not list among them (record 0038).
func (c Callers) Allow() atoomsocket.Allow {
	if !c.Network() {
		return atoomsocket.AllowUIDs(slices.Collect(maps.Keys(c.uids))...)
	}
	return atoomsocket.AllowCaller(func(caller atoomsocket.Caller, _ string) string {
		if caller.Kind == atoomsocket.CallerWorkload && c.RoleOfWorkload(caller.Workload) != "" {
			return ""
		}
		return atoomsocket.ReasonCaller
	})
}

// Rules are the block's rules: the role and the project of the caller's identity, as the socket or the network listener proved it, decide
// each call (Installation.Decide). A call with no caller, or from an identity with no role, is refused. A caller that has made its share
// of new data keys may use those that exist and make none (Limits; nil is no limit).
func (c Callers) Rules(in Installation, limits *Limits, erased Erased) atoomseal.Rules {
	return atoomseal.RulesFunc(func(ctx context.Context, r atoomseal.Request) (atoomseal.Decision, error) {
		caller, ok := c.of(ctx)
		if !ok {
			return atoomseal.Decision{}, errors.New("audit-seal: the caller is not known")
		}
		if caller.Role == "" {
			return atoomseal.Decision{}, errors.New("audit-seal: the caller has no role")
		}
		d, err := in.Decide(caller, r)
		if err == nil && erased != nil && erased(r.Scope, r.Purpose) {
			return atoomseal.Decision{}, refusal.New(connect.CodePermissionDenied, ReasonErased, "")
		}
		if err == nil && d.MayCreate && !limits.MayMakeKey(c.Name(ctx)) {
			d.MayCreate = false
		}
		return d, err
	})
}

// of is the caller of ctx: false when the context carries none.
func (c Callers) of(ctx context.Context) (Caller, bool) {
	caller, ok := atoomsocket.CallerFromContext(ctx)
	if !ok {
		return Caller{}, false
	}
	switch caller.Kind {
	case atoomsocket.CallerUnix:
		return c.uids[caller.Peer.UID], true
	case atoomsocket.CallerWorkload:
		return c.OfWorkload(caller.Workload), true
	}
	return Caller{}, false
}

// Name names the caller of ctx for a log line: its canonical name when a list of issuers verified it, otherwise as CallerName does.
func (c Callers) Name(ctx context.Context) string {
	if caller, ok := atoomsocket.CallerFromContext(ctx); ok && caller.Kind == atoomsocket.CallerWorkload && c.Canonical() {
		if n := c.NameOf(caller.Workload); n != "" {
			return n
		}
	}
	return CallerName(ctx)
}

// CallerName names the caller of ctx for a log line: "uid N" on the socket, "sa:<namespace>/<name>" on the network listener, or ""
// when the context carries none.
func CallerName(ctx context.Context) string {
	caller, ok := atoomsocket.CallerFromContext(ctx)
	if !ok {
		return ""
	}
	switch caller.Kind {
	case atoomsocket.CallerUnix:
		return "uid " + strconv.FormatUint(uint64(caller.Peer.UID), 10)
	case atoomsocket.CallerWorkload:
		return caller.Workload.String()
	}
	return ""
}

// Decide is audit's table of what each role may call (record 0020, "The seal host"; record 0011), before the project of the caller is
// looked at (Installation.Decide):
//
//   - the writer may Sign and PublicKey under log, and Seal under evidence for any scope, making a missing key;
//   - an emitter may Mac under pseudonym, making a missing key (record 0024);
//   - every other call is refused: the writer's Open above all (record 0011), and every call of the indexer and the reader, which are
//     planned.
//
// Rotate, Erase, Rewrap and MarkCompromised are no role's yet.
func Decide(role Role, r atoomseal.Request) (atoomseal.Decision, error) {
	switch {
	case role == RoleWriter && r.Purpose == PurposeLog && (r.Op == atoomseal.OpSign || r.Op == atoomseal.OpPublicKey):
		return atoomseal.Decision{}, nil
	case role == RoleWriter && r.Purpose == PurposeEvidence && r.Op == atoomseal.OpSeal:
		return atoomseal.Decision{MayCreate: true}, nil
	case role == RoleEmitter && r.Purpose == PurposePseudonym && r.Op == atoomseal.OpMac:
		return atoomseal.Decision{MayCreate: true}, nil
	}
	return atoomseal.Decision{}, fmt.Errorf("audit-seal: %s is not the %s's under %q", r.Op, roleName(role), r.Purpose)
}

func roleName(r Role) string {
	if r == "" {
		return "no role"
	}
	return string(r)
}

// AudiencePrefix starts the audience of a seal host's tokens: audit-seal.<installation> (record 0031, C1, as record 0047 amends it). A
// seal host accepts only its own installation's, so a token minted for one is refused by another before the callers are read.
const AudiencePrefix = "audit-seal."

// Audience is the audience of the tokens of an installation's seal host: audit-seal.<installation>.
func Audience(installation string) string { return AudiencePrefix + installation }

// InstallationOfAudience returns the installation of an audience of the form audit-seal.<installation>, and false for any other audience:
// a cloud audience, the bare "audit-seal", or an installation that is not a name (lower-case letters, digits, '-', '_' and '.').
func InstallationOfAudience(aud string) (string, bool) {
	p, ok := strings.CutPrefix(aud, AudiencePrefix)
	if !ok || !validName(p) {
		return "", false
	}
	return p, true
}

// validName reports whether s is one part of an address, as a project is: 1 to 128 characters of lower-case letters, digits, "-", "_"
// and ".", and never "." or "..". It is the writer's rule of a project's name.
func validName(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}
