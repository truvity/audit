package seal

import (
	"sync/atomic"

	"github.com/truvity/audit/config"
)

// ReasonErased is the reason of a call under a data key that is erased (record 0048): the tenant is in the installation's AuditErasure
// document. No key is opened or made for it, whatever the store of the wraps holds.
const ReasonErased = "erased"

// Erased says whether the keys of a tenant under a purpose are erased. The rules ask it at every call.
type Erased func(tenant, purpose string) bool

// ErasedOf is Erased over the AuditErasure document that current gives, the one in force at each call.
func ErasedOf(current func() *config.Set) Erased {
	type key struct{ tenant, purpose string }
	type list struct {
		of   *config.Set
		keys map[key]bool
	}
	var held atomic.Pointer[list] // the document in force as a map, made once for each set
	return func(tenant, purpose string) bool {
		set := current()
		l := held.Load()
		if l == nil || l.of != set {
			l = &list{of: set, keys: map[key]bool{}}
			for _, t := range set.AuditErasure().GetTenants() {
				l.keys[key{t.GetTenant(), PurposePseudonym}] = t.GetPseudonym() != ""
				l.keys[key{t.GetTenant(), PurposeEvidence}] = t.GetEvidence() != ""
			}
			held.Store(l)
		}
		return l.keys[key{tenant, purpose}]
	}
}
