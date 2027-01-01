package receiverd

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/truvity/audit/emitter"
)

// Callers is the reviewed list of callers (record 0052, "Who calls"): each workload has one component, and two workloads may have the
// same one. The zero value is an empty list.
//
// The key is the caller's name as the token proves it. Today that is a ServiceAccount of the one issuer, sa:<namespace>/<name>. The
// canonical names of a list of issuers (record 0038) are longer names of the same kind, so they are further keys of this list and need
// no other type; they are not read yet.
type Callers struct{ components map[string]string }

// add takes one entry in the form of the flag --caller, sa:<namespace>/<name>=COMPONENT.
func (c *Callers) add(entry string) error {
	account, component, ok := strings.Cut(entry, "=")
	if !ok || component == "" {
		return fmt.Errorf("%q is not sa:<namespace>/<name>=COMPONENT", entry)
	}
	if _, err := parseAccount(account); err != nil {
		return err
	}
	if len(component) > emitter.StringMax || !utf8.ValidString(component) {
		return errors.New("a component is longer than a record can hold, or is not UTF-8")
	}
	if _, dup := c.components[account]; dup {
		return fmt.Errorf("%s is listed twice: a workload has one component and one entry", account)
	}
	if c.components == nil {
		c.components = map[string]string{}
	}
	c.components[account] = component
	return nil
}

// Len is the number of callers.
func (c Callers) Len() int { return len(c.components) }

// Component is the component of a caller, and false for a name that is not on the list.
func (c Callers) Component(name string) (string, bool) {
	component, ok := c.components[name]
	return component, ok
}

// Components returns the components that have a caller, sorted, each once.
func (c Callers) Components() []string {
	return slices.Compact(slices.Sorted(maps.Values(c.components)))
}

// accountPrefix begins the name of a ServiceAccount, as in the flags of audit-seal.
const accountPrefix = "sa:"

// defaultAccount is the ServiceAccount that every pod of a namespace runs as when it names none.
const defaultAccount = "default"

// parseAccount checks a ServiceAccount's identity, sa:<namespace>/<name>, and returns it.
//
// It is a copy of seal.ParseAccount and its two helpers (record 0031, C3): importing the module seal would put the key drivers into the
// receiver's program. The tests hold the two to the same text and to the same cases (seal/testdata/account-vectors.json).
func parseAccount(s string) (string, error) {
	rest, ok := strings.CutPrefix(s, accountPrefix)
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
	case name == defaultAccount:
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
