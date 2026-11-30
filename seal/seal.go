// Package seal is audit's host of atoom's seal block (record 0020, "The seal host"): the purposes audit declares to the block
// (record 0011), the roles of its callers, and its rules, which decide every call by the role of the caller's uid on the socket.
//
// The command audit-seal (cmd/audit-seal) links the block with its key and store drivers and serves it on a UNIX socket. This package
// holds what the command decides with, so that the rules are tested apart from the socket.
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

// Role is what a caller of the socket is to audit.
type Role string

// The roles. A uid has one role.
const (
	// RoleWriter is a project's writer: Sign and PublicKey under log, Seal under evidence for any scope, making a missing key.
	RoleWriter Role = "writer"
	// RoleEmitter is an emitting process: Mac under pseudonym, making a missing key.
	RoleEmitter Role = "emitter"
	// RoleIndexer is planned: the indexer may Open under evidence when it moves here (plan step 3), by the grant of record 0013. Until
	// then it is refused every call, and a uid cannot be given it.
	RoleIndexer Role = "indexer"
	// RoleReader is planned as the indexer is (plan step 3).
	RoleReader Role = "reader"
)

// planned says whether a role is named by the records and not built yet.
func (r Role) planned() bool { return r == RoleIndexer || r == RoleReader }

// known says whether a role may be given to a uid.
func (r Role) known() bool { return r == RoleWriter || r == RoleEmitter }

// Callers maps the uid of each caller to its role. A uid that is not in it is refused at the socket.
type Callers map[uint32]Role

// The uids that no role may be given: root, and the overflow uid that the kernel reports for a uid it cannot map (nobody), which many
// unrelated processes share.
const (
	RootUID     uint32 = 0
	OverflowUID uint32 = 65534
)

// Add adds one UID=ROLE (the form of the flag --caller). A uid given twice, root, the overflow uid, a role that is not a role and a role
// that is planned are refused.
func (c Callers) Add(s string) error {
	u, r, ok := strings.Cut(s, "=")
	if !ok || u == "" || r == "" {
		return errors.New("want UID=ROLE")
	}
	uid, err := strconv.ParseUint(u, 10, 32)
	if err != nil {
		return errors.New("a uid is a number")
	}
	switch uint32(uid) {
	case RootUID:
		return errors.New("the uid 0 (root) may not be a caller: it reaches every key on the host")
	case OverflowUID:
		return errors.New("the uid 65534 (the overflow uid, nobody) may not be a caller: unrelated processes share it")
	}
	role := Role(r)
	switch {
	case role.planned():
		return fmt.Errorf("the role %s is planned: it comes when the %s moves here (plan step 3)", role, role)
	case !role.known():
		return fmt.Errorf("unknown role %q (%s or %s)", r, RoleWriter, RoleEmitter)
	}
	if _, dup := c[uint32(uid)]; dup {
		return fmt.Errorf("the uid %d is named twice", uid)
	}
	c[uint32(uid)] = role
	return nil
}

// String is the map as the flag spells it, sorted by uid.
func (c Callers) String() string {
	parts := make([]string, 0, len(c))
	for _, u := range slices.Sorted(maps.Keys(c)) {
		parts = append(parts, fmt.Sprintf("%d=%s", u, c[u]))
	}
	return strings.Join(parts, ",")
}

// Allow is the socket's guard: a uid with a role may call, and any other is refused with the reason caller before its message is read.
func (c Callers) Allow() atoomsocket.Allow {
	return atoomsocket.AllowUIDs(slices.Collect(maps.Keys(c))...)
}

// Rules are the block's rules: the role of the caller's uid, as the socket read it, decides each call (Decide). A call with no peer, or
// from a uid with no role, is refused.
func (c Callers) Rules() atoomseal.Rules {
	return atoomseal.RulesFunc(func(ctx context.Context, r atoomseal.Request) (atoomseal.Decision, error) {
		p, ok := atoomsocket.PeerFromContext(ctx)
		if !ok {
			return atoomseal.Decision{}, errors.New("audit-seal: the caller is not known")
		}
		role, ok := c[p.UID]
		if !ok {
			return atoomseal.Decision{}, errors.New("audit-seal: the caller has no role")
		}
		return Decide(role, r)
	})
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
