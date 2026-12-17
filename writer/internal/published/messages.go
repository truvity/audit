// Package published is what the writer and audit-config read of the published documents: the writer's view of the kinds' messages.
// audit-writer and audit-config share it, so that audit-config checks a document as the writer does.
package published

import (
	"slices"

	configv1alpha1 "github.com/truvity/audit/config/gen/audit/config/v1alpha1"
	"github.com/truvity/audit/writer/internal/writerd"
)

// CatalogueOf is the writer's AuditCatalogue of the kind's message, with the meters of each action (record 0028).
func CatalogueOf(c *configv1alpha1.AuditCatalogue) writerd.AuditCatalogue {
	out := writerd.AuditCatalogue{Release: c.GetRelease(), Policy: c.GetPolicy(), Actions: slices.Clone(c.GetActions()), Schemas: map[string]string{},
		ActionMeters: map[string][]string{}}
	for _, s := range c.GetSchemas() {
		out.Schemas[s.GetName()] = s.GetJson()
	}
	for _, am := range c.GetActionMeters() {
		out.ActionMeters[am.GetAction()] = slices.Clone(am.GetMeters())
	}
	return out
}

// MetersOf is the writer's view of the Meter items in force, by name.
func MetersOf(ms map[string]*configv1alpha1.Meter) map[string]writerd.MeterDecl {
	out := make(map[string]writerd.MeterDecl, len(ms))
	for name, m := range ms {
		out[name] = writerd.MeterDecl{Unit: m.GetUnit(), Kind: m.GetKind(), Outcomes: slices.Clone(m.GetOutcomes()), Retired: m.GetRetired()}
	}
	return out
}
