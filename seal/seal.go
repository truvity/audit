// Package seal is audit's host of atoom's seal block (record 0020, "The seal host"): the purposes audit declares to the block
// (record 0011), the roles of its callers, and its rules, which decide every call by the role of the caller's identity: its uid on the
// UNIX socket, or its ServiceAccount on the network listener, proved by a projected token (record 0031).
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

	atoomseal "github.com/truvity/atoom/blocks/seal"
	"github.com/truvity/atoom/key/purpose"
	atoomsocket "github.com/truvity/atoom/socket"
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

// Callers maps the identity of each caller to its role (record 0031, "What audit changes"): a uid on the UNIX socket, or a
// ServiceAccount, "sa:<namespace>/<name>", on the network listener. One seal host serves one of the two, so a map holds uids or
// ServiceAccounts, never both. An identity that is not in it is refused before its message is read. The zero value is empty and
// ready.
type Callers struct {
	uids     map[uint32]Role
	accounts map[string]Role
}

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

// Add adds one caller in the form of the flag --caller: UID=ROLE, or sa:<namespace>/<name>=ROLE. An identity given twice, root, the
// overflow uid, a namespace's default ServiceAccount, a wildcard or a name Kubernetes would not take, a role that is not a role, a role
// that is planned, and a uid beside a ServiceAccount are refused.
func (c *Callers) Add(s string) error {
	id, r, ok := cutLast(s, "=")
	if !ok || id == "" || r == "" {
		return errors.New("want UID=ROLE or sa:<namespace>/<name>=ROLE")
	}
	role := Role(r)
	switch {
	case role.planned():
		return fmt.Errorf("the role %s is planned: it comes when the %s moves here (plan step 3)", role, role)
	case !role.known():
		return fmt.Errorf("unknown role %q (%s or %s)", r, RoleWriter, RoleEmitter)
	}
	if strings.HasPrefix(id, AccountPrefix) {
		account, err := ParseAccount(id)
		if err != nil {
			return err
		}
		if len(c.uids) > 0 {
			return errors.New("a ServiceAccount beside a uid: a seal host serves the socket (uids) or the network (ServiceAccounts), not both")
		}
		if _, dup := c.accounts[account]; dup {
			return fmt.Errorf("the ServiceAccount %s is named twice", account)
		}
		if c.accounts == nil {
			c.accounts = map[string]Role{}
		}
		c.accounts[account] = role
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
	if _, dup := c.uids[uint32(uid)]; dup {
		return fmt.Errorf("the uid %d is named twice", uid)
	}
	if c.uids == nil {
		c.uids = map[uint32]Role{}
	}
	c.uids[uint32(uid)] = role
	return nil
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
func (c Callers) Len() int { return len(c.uids) + len(c.accounts) }

// Network says whether the callers are ServiceAccounts, the callers of the network listener.
func (c Callers) Network() bool { return len(c.accounts) > 0 }

// RoleOfUID is the role of a uid, or "" when it has none.
func (c Callers) RoleOfUID(uid uint32) Role { return c.uids[uid] }

// RoleOfAccount is the role of a ServiceAccount, sa:<namespace>/<name>, or "" when it has none.
func (c Callers) RoleOfAccount(account string) Role { return c.accounts[account] }

// CheckNetwork holds record 0031's rules of the callers of the network listener, which need the whole map (C3): the seal host's own
// ServiceAccount, self, has no role, and exactly one ServiceAccount is a writer, so that another project's writer cannot sign this
// project's checkpoints.
func (c Callers) CheckNetwork(self string) error {
	if r := c.accounts[self]; r != "" {
		return fmt.Errorf("%s=%s: the seal host's own ServiceAccount may not be a caller: it holds the cloud role of the keys "+
			"(records 0011 and 0031)", self, r)
	}
	var writers []string
	for _, a := range slices.Sorted(maps.Keys(c.accounts)) {
		if c.accounts[a] == RoleWriter {
			writers = append(writers, a)
		}
	}
	switch len(writers) {
	case 1:
		return nil
	case 0:
		return errors.New("no ServiceAccount is the writer: a seal host on the network serves exactly one project's writer")
	default:
		return fmt.Errorf("%d writers (%s): a seal host on the network serves exactly one project's writer", len(writers),
			strings.Join(writers, ", "))
	}
}

// String is the map as the flag spells it, sorted: uids by number, ServiceAccounts by name.
func (c Callers) String() string {
	parts := make([]string, 0, c.Len())
	for _, u := range slices.Sorted(maps.Keys(c.uids)) {
		parts = append(parts, fmt.Sprintf("%d=%s", u, c.uids[u]))
	}
	for _, a := range slices.Sorted(maps.Keys(c.accounts)) {
		parts = append(parts, a+"="+string(c.accounts[a]))
	}
	return strings.Join(parts, ",")
}

// Allow is the guard of the seal port: on the socket, a uid with a role may call; on the network listener, a ServiceAccount with a
// role, as the token proved it. Any other caller is refused with the reason caller before its message is read.
func (c Callers) Allow() atoomsocket.Allow {
	if !c.Network() {
		return atoomsocket.AllowUIDs(slices.Collect(maps.Keys(c.uids))...)
	}
	return atoomsocket.AllowCaller(func(caller atoomsocket.Caller, _ string) string {
		if caller.Kind == atoomsocket.CallerWorkload && c.accounts[caller.Workload.String()] != "" {
			return ""
		}
		return atoomsocket.ReasonCaller
	})
}

// Rules are the block's rules: the role of the caller's identity, as the socket or the network listener proved it, decides each call
// (Decide). A call with no caller, or from an identity with no role, is refused.
func (c Callers) Rules() atoomseal.Rules {
	return atoomseal.RulesFunc(func(ctx context.Context, r atoomseal.Request) (atoomseal.Decision, error) {
		role, ok := c.roleOf(ctx)
		if !ok {
			return atoomseal.Decision{}, errors.New("audit-seal: the caller is not known")
		}
		if role == "" {
			return atoomseal.Decision{}, errors.New("audit-seal: the caller has no role")
		}
		return Decide(role, r)
	})
}

// roleOf is the role of the caller of ctx: false when the context carries no caller.
func (c Callers) roleOf(ctx context.Context) (Role, bool) {
	caller, ok := atoomsocket.CallerFromContext(ctx)
	if !ok {
		return "", false
	}
	switch caller.Kind {
	case atoomsocket.CallerUnix:
		return c.uids[caller.Peer.UID], true
	case atoomsocket.CallerWorkload:
		return c.accounts[caller.Workload.String()], true
	}
	return "", false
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

// Decide is audit's rule for one call of a caller of a role (record 0020, "The seal host"; record 0011):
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

// AudiencePrefix starts the audience of a seal host's tokens: audit-seal.<project> (record 0031, C1). A seal host accepts only its own
// project's, so a token minted for one project's seal host is refused by another's before the callers are read.
const AudiencePrefix = "audit-seal."

// Audience is the audience of the tokens of a project's seal host: audit-seal.<project>.
func Audience(project string) string { return AudiencePrefix + project }

// ProjectOfAudience returns the project of an audience of the form audit-seal.<project>, and false for any other audience: a cloud
// audience, the bare "audit-seal", or a project that is not a name of an address.
func ProjectOfAudience(aud string) (string, bool) {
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
