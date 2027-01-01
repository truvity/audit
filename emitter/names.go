package emitter

import (
	"fmt"
	"regexp"

	"connectrpc.com/connect"

	"atoom.id/common/refusal"
)

// The forms of the names that a writer can ever accept. The emitter holds a configuration, an action table and a call to
// them, so that a value that no writer takes is refused by the process that has it. They are the forms of the
// configuration documents (config/) and of the writer (writer/), which the emitter does not import;
// vectors/name-vectors.json keeps them, and the Rust crate, in step.

// releaseForm says the form of a release, of the configuration and of an event.
const releaseForm = "release must be a semantic version MAJOR.MINOR.PATCH, without a v"

// senderNameMax is the longest sender name, in bytes: the bound of a transport driver.
const senderNameMax = 255

var (
	// productRE: a product is the writer's project, a segment of the documents that is also a name of the writer's
	// addresses, which is in lower case.
	productRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	// scopeRE: the scope of a log, as the AuditLog document has it.
	scopeRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	// actionNameRE: an action name, as the AuditCatalogue document has it.
	actionNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]*(-[a-z0-9_]+)*(\.[a-z][a-z0-9_]*(-[a-z0-9_]+)*)+$`)
	// tenantRE and the three words it does not take: a tenant id of the writer.
	tenantRE = regexp.MustCompile(`^[a-z0-9._-]{1,128}$`)
)

// SenderName is the sender name that a transport driver must be told: <component>@<scope>, from the same two values as
// Config.Component and Config.Scope. It is the actor of the records (actor.user.uid), and the writer refuses a record whose
// actor is not the name the transport gives its sender. A host passes this to its driver and never writes the name by hand.
func SenderName(component, scope string) string { return component + "@" + scope }

// SenderName is the sender name that the transport driver of this emitter must be told (the function SenderName).
func (e *Emitter) SenderName() string { return SenderName(e.cfg.Component, e.cfg.Scope) }

// validTenant reports whether a record may name the tenant: empty is the operator's own tenant, which the record leaves
// out; "-" stands for no tenant in the writer's addresses and is not an id.
func validTenant(t string) bool {
	return t == "" || (t != "-" && t != "." && t != ".." && tenantRE.MatchString(t))
}

// checkConfigForms refuses a configuration that no writer can accept. The values are present and bounded already.
func checkConfigForms(cfg Config) error {
	switch {
	case !cfg.NoRelease && !ValidRelease(cfg.Release):
		return refuseForm("schema", "release", releaseForm)
	case !productRE.MatchString(cfg.Product):
		return refuseForm("schema", "product", "product must be 1 to 64 of a-z, 0-9, '.', '_' or '-', starting with a letter or digit, "+
			"because it is the writer's project")
	case !scopeRE.MatchString(cfg.Scope):
		return refuseForm("schema", "scope", "scope must be 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit")
	case len(SenderName(cfg.Component, cfg.Scope)) > senderNameMax:
		return refuseForm("bound", "component", "the sender name, the component, '@' and the scope, must be at most 255 bytes")
	}
	return nil
}

// refuseForm is the refusal of a value of the wrong form: invalid_argument with the reason and the path, as every other
// check of a form, under a message that says the right form. Neither holds the value.
func refuseForm(reason, path, form string) error {
	return fmt.Errorf("audit: %s: %w", form, refusal.New(connect.CodeInvalidArgument, reason, path))
}
