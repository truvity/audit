package emitter

import "strings"

const (
	// UserTypeWorkload is actor.user.type_id 4: a workload that a gate or a seal host verified (record 0038, "How a
	// record names a verified caller"). It is an extension beyond the user types of OCSF 1.9.0 (0, 1, 2, 3 and 99), which
	// record 0004 defines as "workload or client".
	UserTypeWorkload = 4

	// WorkloadNameMax is the longest canonical workload name, in bytes: the bound of the type ident of the table.
	WorkloadNameMax = 256

	workloadScheme = "spiffe://"
	labelMax       = 63
)

// CanonicalWorkloadName says whether s is the canonical name of a workload (record 0038):
//
//	spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>
//
// It is a name only: no port, user, query or fragment, and no wildcard. The trust domain is dot-separated DNS labels, the
// cluster and the namespace are one DNS label each, and the service account is one or more dot-separated DNS labels (a
// DNS-1123 subdomain, as Kubernetes names it). A label is 1 to 63 lower-case letters, digits and hyphens that begins and ends
// with a letter or a digit. The whole name is at most WorkloadNameMax bytes. A pseudonym (it begins `p1.`), an e-mail
// address and a component name (`key@dev`) are not canonical names.
func CanonicalWorkloadName(s string) bool {
	if len(s) > WorkloadNameMax || !strings.HasPrefix(s, workloadScheme) {
		return false
	}
	parts := strings.Split(s[len(workloadScheme):], "/")
	if len(parts) != 7 || parts[1] != "k8s" || parts[3] != "ns" || parts[5] != "sa" {
		return false
	}
	return dnsName(parts[0]) && dnsLabel(parts[2]) && dnsLabel(parts[4]) && dnsName(parts[6])
}

// dnsName says whether s is one or more dot-separated DNS labels.
func dnsName(s string) bool {
	for _, l := range strings.Split(s, ".") {
		if !dnsLabel(l) {
			return false
		}
	}
	return true
}

// dnsLabel says whether s is a DNS label of the canonical name: 1 to 63 of a-z, 0-9 and -, with a letter or a digit at both ends.
func dnsLabel(s string) bool {
	if s == "" || len(s) > labelMax || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}
