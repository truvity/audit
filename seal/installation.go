package seal

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	atoomseal "atoom.id/blocks/seal"
)

// An Installation is what one seal host serves (record 0047): one scope, and the projects of its callers. All of them share the log key
// and the data keys of the scope's tenants, so the rules, and not the keys, keep one project's callers from acting for another.
type Installation struct {
	// Scope is the scope of the installation, the first part of every address and the second of every log's origin.
	Scope string
	// Labels is the domain label of each project's pseudonyms (record 0018), by project. An emitter may hash under its project's alone.
	Labels map[string]string
}

// noTenant is the tenant part of the address of a record that names no tenant (docs/reference/record-format.md).
const noTenant = "-"

// AddLabel adds one label in the form of the flag --pseudonym-label: PROJECT=LABEL. A project named twice, and a label of two projects,
// are refused: a label is a pseudonym space, and one project's emitter must not make another's pseudonyms.
func (in *Installation) AddLabel(s string) error {
	project, label, ok := strings.Cut(s, "=")
	switch {
	case !ok || project == "" || label == "":
		return errors.New("want PROJECT=LABEL")
	case !validName(project):
		return fmt.Errorf("%q is not a project's name (1 to 128 lower-case letters, digits, '-', '_' and '.')", project)
	case len(label) > atoomseal.MaxLabel:
		return fmt.Errorf("the label of %s is longer than %d bytes", project, atoomseal.MaxLabel)
	}
	if _, dup := in.Labels[project]; dup {
		return fmt.Errorf("the project %s has two labels", project)
	}
	for p, l := range in.Labels {
		if l == label {
			return fmt.Errorf("the projects %s and %s have the same label: a label is one project's", p, project)
		}
	}
	if in.Labels == nil {
		in.Labels = map[string]string{}
	}
	in.Labels[project] = label
	return nil
}

// LabelString is the labels as the flag spells them, sorted by project.
func (in Installation) LabelString() string {
	parts := make([]string, 0, len(in.Labels))
	for _, p := range slices.Sorted(maps.Keys(in.Labels)) {
		parts = append(parts, p+"="+in.Labels[p])
	}
	return strings.Join(parts, ",")
}

// Check holds what the installation and its callers must agree on: a scope that is one part of an address, a label for each project that
// has an emitter, and no label of a project that has none.
func (in Installation) Check(c Callers) error {
	if !validScope(in.Scope) {
		return errors.New("the scope is 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or a digit")
	}
	emitters := c.Projects(RoleEmitter)
	for _, p := range emitters {
		if in.Labels[p] == "" {
			return fmt.Errorf("the project %s has an emitter and no pseudonym label", p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(in.Labels)) {
		if !slices.Contains(emitters, p) {
			return fmt.Errorf("the project %s has a pseudonym label and no emitter", p)
		}
	}
	return nil
}

// Decide is audit's rule for one call (record 0047): the table of the roles (Decide), and then that the caller acts for its own project:
//
//   - a writer's Seal is bound to an address of the installation's scope, of the tenant whose key is used, and of the writer's project;
//   - a writer's Sign is over a checkpoint whose origin names the installation's scope and the writer's project;
//   - an emitter's Mac is under its project's label.
//
// PublicKey names no project: the log key is the installation's.
func (in Installation) Decide(c Caller, r atoomseal.Request) (atoomseal.Decision, error) {
	d, err := Decide(c.Role, r)
	if err != nil {
		return atoomseal.Decision{}, err
	}
	// The key of a Seal and of a Mac is a tenant's, or the scope's own (""): a key is made at its first use, so no other name is taken.
	if (r.Op == atoomseal.OpSeal || r.Op == atoomseal.OpMac) && r.Scope != "" && (!validName(r.Scope) || r.Scope == noTenant) {
		return atoomseal.Decision{}, errors.New("audit-seal: the key is not named by a tenant id")
	}
	switch r.Op {
	case atoomseal.OpSeal:
		err = in.checkAddress(c.Project, r.Scope, r.Address)
	case atoomseal.OpSign:
		err = in.checkOrigin(c.Project, r.Content)
	case atoomseal.OpMac:
		if l := in.Labels[c.Project]; l == "" || r.Label != l {
			err = errors.New("audit-seal: the label is not the one of the emitter's project")
		}
	}
	if err != nil {
		return atoomseal.Decision{}, err
	}
	return d, nil
}

// checkAddress refuses an address that is not [scope, tenant or "-", kind, "<project>/..."] of the installation, the tenant whose key the
// call asks for, and the project. A project's name holds no "/", so no other project's id begins with it.
func (in Installation) checkAddress(project, tenant string, address []string) error {
	if tenant == "" {
		tenant = noTenant
	}
	switch {
	case len(address) != 4:
		return errors.New("audit-seal: the address is not [scope, tenant, kind, id]")
	case address[0] != in.Scope:
		return errors.New("audit-seal: the address names another scope")
	case address[1] != tenant:
		return errors.New("audit-seal: the address names another tenant than the key")
	case project == "" || !strings.HasPrefix(address[3], project+"/"):
		return errors.New("audit-seal: the address is not of the writer's project")
	}
	return nil
}

// checkOrigin refuses a text whose first line is not the origin of a log of the project, <host>/<scope>/<project>/<kind>/<log>
// (record 0008). A checkpoint names its log in that line alone.
func (in Installation) checkOrigin(project string, content []byte) error {
	line, _, ok := bytes.Cut(content, []byte("\n"))
	parts := strings.Split(string(line), "/")
	switch {
	case !ok || len(parts) != 5 || slices.Contains(parts, ""):
		return errors.New("audit-seal: the text is not a checkpoint of a log, <host>/<scope>/<project>/<kind>/<log>")
	case parts[1] != in.Scope:
		return errors.New("audit-seal: the checkpoint is of another scope")
	case project == "" || parts[2] != project:
		return errors.New("audit-seal: the checkpoint is not of the writer's project")
	}
	return nil
}

// validScope reports whether s is a scope's name, as the AuditLog document takes it.
func validScope(s string) bool {
	if s == "" || len(s) > 64 || strings.ContainsRune("._-", rune(s[0])) {
		return false
	}
	return validName(strings.ToLower(s))
}
