package seal_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	atoomsocket "atoom.id/socket"
	"atoom.id/socket/jwks"
	"atoom.id/socket/sockettest"

	"github.com/truvity/audit/seal"
)

// The canonical names of the tests: the writer of example-a in cluster dev-1, an emitter in cluster dev-2, and the seal host itself.
const (
	writerName  = "spiffe://example.org/k8s/dev-1/ns/example-a/sa/audit-writer"
	emitterName = "spiffe://example.org/k8s/dev-2/ns/example-c/sa/app"
	selfName    = "spiffe://example.org/k8s/dev-1/ns/example-a/sa/audit-seal"
	audience    = "audit-seal.example-a"
)

// refusal is one value a test gives and a part of the error it wants.
type refusal struct{ in, want string }

// TestIssuersAdd is the form of --issuer (record 0038, C1 amended, choices 1 and 3): the label, the exact issuer, a closed list of
// algorithms with no default, the lifetime cap (300 s by default, at most 1 h) and a skew of at most 5 minutes.
//
// verifies: REQ-AUDIT-279, REQ-AUDIT-280
func TestIssuersAdd(t *testing.T) {
	var is seal.Issuers
	for _, s := range []string{
		"name=cluster,iss=https://oidc.cluster.example/id/a,alg=RS256,alg=ES256,max-lifetime=600s,jwks-ca=/etc/ca.pem,allow-private=true",
		"name=cloud,iss=sts.example,jwks-url=https://keys.example/jwks,alg=ES384,typ=JWT,typ=at+jwt,skew=30s,jwks-bearer-file=/run/token",
	} {
		if err := is.Add(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	l := is.List()
	if len(l) != 2 || is.Len() != 2 || !is.Given() {
		t.Fatalf("the list: %+v", l)
	}
	c, o := l[0], l[1]
	if c.Name != "cluster" || c.Issuer != "https://oidc.cluster.example/id/a" || c.MaxLifetime != 600*time.Second || !c.AllowPrivate ||
		c.JWKSCAFile != "/etc/ca.pem" || len(c.Algorithms) != 2 || c.Algorithms[0] != jwks.RS256 || c.Algorithms[1] != jwks.ES256 {
		t.Errorf("cluster: %+v", c)
	}
	if o.Issuer != "sts.example" || o.JWKSURL != "https://keys.example/jwks" || o.Skew != 30*time.Second || o.MaxLifetime != 0 ||
		strings.Join(o.Types, ",") != "JWT,at+jwt" || o.JWKSBearerFile != "/run/token" {
		t.Errorf("cloud: %+v", o)
	}
	if got := is.String(); !strings.Contains(got, "cluster=https://oidc.cluster.example/id/a (alg RS256+ES256, max-lifetime 10m0s") ||
		!strings.Contains(got, "cloud=sts.example (alg ES384, max-lifetime 5m0s") {
		t.Errorf("String %q", got)
	}
	const good = "name=x,iss=https://x.example,alg=RS256"
	for _, tc := range []refusal{
		{"", "not key=value"},
		{"name=x", "iss= is required"},
		{"iss=https://x.example,alg=RS256", "name= is required"},
		{"name=x,iss=https://x.example", "alg= is required"},
		{good + ",alg=HS256", "RS256, ES256 or ES384"},
		{good + ",alg=none", "RS256, ES256 or ES384"},
		{good + ",alg=RS256", "given twice"},
		{good + ",typ=jwt", "one of none, JWT and at+jwt"},
		{good + ",max-lifetime=0s", "positive duration"},
		{good + ",max-lifetime=-5s", "positive duration"},
		{good + ",max-lifetime=long", "positive duration"},
		{good + ",max-lifetime=1h0m1s", "is above 1h0m0s"},
		{good + ",max-lifetime=24h", "is above 1h0m0s"},
		{good + ",skew=6m", "at most 5m0s"},
		{good + ",skew=0s", "above 0"},
		{good + ",jwks-url=http://x.example", "not an https URL"},
		{good + ",allow-private=yes", "true or false"},
		{good + ",colour=blue", "unknown key"},
		{good + ",name=y", "given twice"},
		{good + ",iss", "not key=value"},
		{"name=X,iss=https://x.example,alg=RS256", "not a label"},
		{"name=1x,iss=https://x.example,alg=RS256", "not a label"},
		{"name=x,iss=x.example,alg=RS256", "an https URL"},
		{"name=x,iss=https://a b,alg=RS256", "space"},
		{"name=cluster,iss=https://x.example,alg=RS256", "name cluster is given twice"},
		{"name=y,iss=sts.example,jwks-url=https://k.example,alg=ES256", "is given twice (as cloud and y)"},
		{"name=y,iss=other.example,jwks-url=https://keys.example/jwks,alg=ES256", "jwks-url https://keys.example/jwks is given twice (by cloud and y)"},
	} {
		if err := is.Add(tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.in, err, tc.want)
		}
	}
	if is.Len() != 2 {
		t.Fatalf("a refused entry changed the list: %d", is.Len())
	}
	// An hour is the ceiling and is taken.
	if err := is.Add("name=hour,iss=https://hour.example,alg=ES256,max-lifetime=1h"); err != nil {
		t.Errorf("max-lifetime=1h: %v", err)
	}
}

// TestIssuersAddSubject is the form of --issuer-subject: LABEL:SUBJECT=CANONICAL, the subject from the first ":" to the last "=", the
// canonical name by the emitter's rule, with no wildcard and no default ServiceAccount (record 0038, C3 amended).
//
// verifies: REQ-AUDIT-282, REQ-AUDIT-284
func TestIssuersAddSubject(t *testing.T) {
	var is seal.Issuers
	for _, s := range []string{
		"cluster:system:serviceaccount:example-a:audit-writer=" + writerName,
		// The same subject of another issuer: another identity.
		"cloud:system:serviceaccount:example-a:audit-writer=" + writerName,
		// A subject may hold ":" and "=".
		"cloud:arn:aws:iam::role/name=with=equals=" + emitterName,
	} {
		if err := is.AddSubject(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if got := strings.Join(is.Names(), ","); got != writerName+","+emitterName {
		t.Fatalf("Names %q", got)
	}
	for _, tc := range []refusal{
		{"cluster:a\tsub=" + writerName, "space"},
		{"cluster:a sub=" + writerName, "space"},
		{"cluster=" + writerName, "LABEL:SUBJECT=CANONICAL"},
		{"Cluster:sub=" + writerName, "LABEL:SUBJECT=CANONICAL"},
		{"cluster:=" + writerName, "LABEL:SUBJECT=CANONICAL"},
		{"cluster:sub", "LABEL:SUBJECT=CANONICAL"},
		{"cluster:sub=", "LABEL:SUBJECT=CANONICAL"},
		{"cluster:sub=sa:example-a/audit-writer", "not a canonical workload name"},
		{"cluster:sub=spiffe://example.org/ns/example-a/sa/w", "not a canonical workload name"},
		{"cluster:sub=spiffe://example.org/k8s/dev-1/ns/a/sa/*", "wildcard"},
		{"cluster:sub=spiffe://example.org/k8s/*/ns/a/sa/w", "wildcard"},
		{"cluster:sub=spiffe://example.org/k8s/dev-1/ns/a/sa/default", "default ServiceAccount"},
		{"cluster:system:serviceaccount:example-a:audit-writer=spiffe://example.org/k8s/dev-2/ns/example-a/sa/audit-writer", "given twice"},
	} {
		if err := is.AddSubject(tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.in, err, tc.want)
		}
	}
}

// TestIssuersAddSubjectBinding: a subject of the form system:serviceaccount:<namespace>:<name> maps only to a canonical name of that
// namespace and ServiceAccount, and is never the default ServiceAccount, so the refusals of the default and of the seal host's own account
// bind to the token's identity and not to a label (record 0031, C3). A subject of another form is unchanged.
//
// verifies: REQ-AUDIT-265, REQ-AUDIT-284
func TestIssuersAddSubjectBinding(t *testing.T) {
	const sub = "cluster:system:serviceaccount:example-a:"
	for _, tc := range []struct{ name, in, want string }{
		{"default sa", sub + "default=" + writerName, "default ServiceAccount"},
		{"default sa of the name", sub + "default=spiffe://example.org/k8s/dev-1/ns/example-a/sa/default", "default ServiceAccount"},
		{"namespace mismatch", "cluster:system:serviceaccount:example-b:audit-writer=" + writerName, "maps only to its own namespace"},
		{"sa mismatch", sub + "audit-seal=" + writerName, "maps only to its own namespace"},
		{"the seal host's own account", sub + "audit-seal=" + emitterName, "maps only to its own namespace"},
		{"too few parts", "cluster:system:serviceaccount:example-a=" + writerName, "no Kubernetes ServiceAccount"},
		{"too many parts", sub + "audit-writer:x=" + writerName, "no Kubernetes ServiceAccount"},
		{"empty namespace", "cluster:system:serviceaccount::audit-writer=" + writerName, "no Kubernetes ServiceAccount"},
		{"empty sa", sub + "=" + writerName, "no Kubernetes ServiceAccount"},
		{"nothing after the prefix", "cluster:system:serviceaccount:=" + writerName, "no Kubernetes ServiceAccount"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var is seal.Issuers
			if err := is.AddSubject(tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%q: %v, want %q", tc.in, err, tc.want)
			}
			if len(is.Names()) != 0 {
				t.Fatalf("a refused subject was added: %v", is.Names())
			}
		})
	}

	t.Run("a matching subject", func(t *testing.T) {
		var is seal.Issuers
		if err := is.AddSubject(sub + "audit-writer=" + writerName); err != nil {
			t.Fatal(err)
		}
		// Another cluster's name of the same namespace and account is the same workload by another issuer, and is taken.
		if err := is.AddSubject("cloud:" + "system:serviceaccount:example-a:audit-writer=spiffe://example.org/k8s/dev-2/ns/example-a/sa/audit-writer"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a subject that is no Kubernetes one", func(t *testing.T) {
		var is seal.Issuers
		for _, in := range []string{"cloud:0000-app=" + emitterName, "cloud:system:serviceaccountx:a:b=" + writerName, "cloud:arn:aws:iam::role/x=" + writerName} {
			if err := is.AddSubject(in); err != nil {
				t.Errorf("%q: %v", in, err)
			}
		}
	})

	// The seal host's own account: a subject of it can map only to the host's own name, which CheckNetwork refuses a role, and Bind a
	// subject with no role.
	t.Run("the seal host's own account bound", func(t *testing.T) {
		is, c := listOf(t,
			[]string{"name=cluster,iss=https://cluster.example,alg=RS256"},
			[]string{sub + "audit-writer=" + writerName, sub + "audit-seal=" + selfName},
			[]string{writerName + "=writer:project-a"})
		if err := c.Bind(is); err == nil || !strings.Contains(err.Error(), "has no role") {
			t.Fatalf("Bind: %v, want a subject with no role", err)
		}
		_, c = listOf(t,
			[]string{"name=cluster,iss=https://cluster.example,alg=RS256"},
			[]string{sub + "audit-writer=" + writerName, sub + "audit-seal=" + selfName},
			[]string{writerName + "=writer:project-a", selfName + "=emitter:project-c"})
		if err := c.CheckNetwork(selfName); err == nil || !strings.Contains(err.Error(), "own canonical name") {
			t.Fatalf("CheckNetwork: %v, want the seal host's own canonical name refused", err)
		}
	})
}

// TestIssuersOneClusterPerIssuer: the Kubernetes subjects of one issuer map to canonical names of one trust domain and one cluster, the
// first one said which; two issuers may map to two clusters; a subject of another form is not counted.
//
// verifies: REQ-AUDIT-284
func TestIssuersOneClusterPerIssuer(t *testing.T) {
	const (
		w1    = "cluster:system:serviceaccount:example-a:audit-writer=" + writerName
		other = "spiffe://example.org/k8s/dev-2/ns/example-b/sa/app"
		td    = "spiffe://example.net/k8s/dev-1/ns/example-b/sa/app"
	)
	var is seal.Issuers
	if err := is.AddSubject(w1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []refusal{
		{"cluster:system:serviceaccount:example-b:app=" + other, "the issuer cluster vouches for the cluster dev-1 of example.org; the subject " +
			"system:serviceaccount:example-b:app maps to the cluster dev-2 of example.org"},
		{"cluster:system:serviceaccount:example-b:app=" + td, "the issuer cluster vouches for the cluster dev-1 of example.org; the subject " +
			"system:serviceaccount:example-b:app maps to the cluster dev-1 of example.net"},
	} {
		if err := is.AddSubject(tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.in, err, tc.want)
		}
	}
	for name, in := range map[string]string{
		"the same cluster":                "cluster:system:serviceaccount:example-b:app=spiffe://example.org/k8s/dev-1/ns/example-b/sa/app",
		"another issuer, another cluster": "cloud:system:serviceaccount:example-b:app=" + other,
		"a subject of another form":       "cluster:0000-app=" + emitterName,
	} {
		if err := is.AddSubject(in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestIssuersCheckSelf: a Kubernetes subject whose canonical name has the namespace and ServiceAccount of the seal host is refused in any
// cluster; the same account by an opaque subject, and another account, are not this rule's.
//
// verifies: REQ-AUDIT-265, REQ-AUDIT-284
func TestIssuersCheckSelf(t *testing.T) {
	for _, tc := range []struct{ name, sub, want string }{
		{"its own name", "cluster:system:serviceaccount:example-a:audit-seal=" + selfName, "the seal host's own"},
		{"in another cluster", "cloud:system:serviceaccount:example-a:audit-seal=spiffe://example.org/k8s/dev-2/ns/example-a/sa/audit-seal", "the seal host's own"},
		{"in another trust domain", "cloud:system:serviceaccount:example-a:audit-seal=spiffe://example.net/k8s/dev-2/ns/example-a/sa/audit-seal", "the seal host's own"},
		{"another account", "cloud:system:serviceaccount:example-a:audit-writer=spiffe://example.org/k8s/dev-2/ns/example-a/sa/audit-writer", ""},
		{"another namespace", "cloud:system:serviceaccount:example-b:audit-seal=spiffe://example.org/k8s/dev-2/ns/example-b/sa/audit-seal", ""},
		{"an opaque subject", "cloud:0000-seal=spiffe://example.org/k8s/dev-2/ns/example-a/sa/audit-seal", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var is seal.Issuers
			if err := is.AddSubject(tc.sub); err != nil {
				t.Fatal(err)
			}
			err := is.CheckSelf(selfName)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}

// TestCallersAddCanonical: a caller of a list of issuers is a canonical name; a canonical name beside a uid or a ServiceAccount, and a
// name the emitter's rule refuses, are refused (record 0038, C3 amended).
func TestCallersAddCanonical(t *testing.T) {
	var c seal.Callers
	for _, s := range []string{writerName + "=writer:project-a", emitterName + "=emitter:project-c"} {
		if err := c.Add(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if !c.Network() || !c.Canonical() || c.RoleOfName(writerName) != seal.RoleWriter || c.RoleOfName(selfName) != "" {
		t.Fatalf("the map: %v", c)
	}
	if got := c.String(); got != writerName+"=writer:project-a,"+emitterName+"=emitter:project-c" {
		t.Fatalf("String %q", got)
	}
	for _, tc := range []refusal{
		{writerName + "=emitter:project-c", "named twice"},
		{"spiffe://example.org/k8s/dev-1/ns/example-a/sa/default=writer:project-a", "default ServiceAccount"},
		{"spiffe://example.org/k8s/dev-1/ns/*/sa/w=writer:project-a", "wildcard"},
		{"spiffe://Example.org/k8s/dev-1/ns/a/sa/w=writer:project-a", "not a canonical workload name"},
		{"spiffe://example.org/k8s/dev-1/ns/a/sa/w:443=writer:project-a", "not a canonical workload name"},
		{"sa:example-a/w=writer:project-a", "beside a canonical name"},
		{"10001=writer:project-a", "beside a canonical name"},
		{emitterName + "=indexer", "planned"},
	} {
		if err := c.Add(tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.in, err, tc.want)
		}
	}
	var accounts seal.Callers
	if err := accounts.Add("sa:example-a/w=writer:project-a"); err != nil {
		t.Fatal(err)
	}
	if err := accounts.Add(writerName + "=emitter:project-c"); err == nil || !strings.Contains(err.Error(), "beside a ServiceAccount") {
		t.Errorf("a canonical name beside a ServiceAccount: %v", err)
	}
}

// TestCheckNetworkCanonical: exactly one writer canonical name, whichever issuer vouches for it, and no role for the seal host's own.
//
// verifies: REQ-AUDIT-265, REQ-AUDIT-266, REQ-AUDIT-284
func TestCheckNetworkCanonical(t *testing.T) {
	for _, tc := range []struct {
		name    string
		callers []string
		want    string
	}{
		{"one writer", []string{writerName + "=writer:project-a", emitterName + "=emitter:project-c"}, ""},
		{"no writer", []string{emitterName + "=emitter:project-c"}, "no canonical name is a writer"},
		{"writers of two projects", []string{writerName + "=writer:project-a", emitterName + "=writer:project-c"}, ""},
		{"self", []string{writerName + "=writer:project-a", selfName + "=emitter:project-c"}, "own canonical name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c seal.Callers
			for _, s := range tc.callers {
				if err := c.Add(s); err != nil {
					t.Fatal(err)
				}
			}
			err := c.CheckNetwork(selfName)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}

// listOf makes a list of issuers and callers from flag values.
func listOf(t *testing.T, issuers, subjects, callers []string) (*seal.Issuers, *seal.Callers) {
	t.Helper()
	is, c := &seal.Issuers{}, &seal.Callers{}
	for _, s := range issuers {
		if err := is.Add(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range subjects {
		if err := is.AddSubject(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range callers {
		if err := c.Add(s); err != nil {
			t.Fatal(err)
		}
	}
	return is, c
}

// workload is what the network listener hands on of a workload the authenticator of a list verified.
func workload(issuer, cluster, namespace, sa string) atoomsocket.Workload {
	return atoomsocket.Workload{Issuer: issuer, Cluster: cluster, Namespace: namespace, ServiceAccount: sa}
}

// TestBind: the callers and the subjects of the list are the same set of canonical names; a subject names an issuer of the list; an
// issuer vouches for someone; and the name map is what decides a workload's role.
//
// verifies: REQ-AUDIT-282
func TestBind(t *testing.T) {
	const (
		clusterIss = "name=cluster,iss=https://cluster.example,alg=RS256,max-lifetime=600s"
		cloudIss   = "name=cloud,iss=https://cloud.example,alg=ES256"
		writerSub  = "cluster:system:serviceaccount:example-a:audit-writer=" + writerName
		emitterSub = "cloud:0000-app=" + emitterName
		cluster    = "https://cluster.example"
		cloud      = "https://cloud.example"
	)
	is, c := listOf(t, []string{clusterIss, cloudIss}, []string{writerSub, emitterSub}, []string{writerName + "=writer:project-a", emitterName + "=emitter:project-c"})
	if err := c.Bind(is); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		w    atoomsocket.Workload
		want string
		role seal.Role
	}{
		{"the writer by the cluster", workload(cluster, "dev-1", "example-a", "audit-writer"), writerName, seal.RoleWriter},
		{"the emitter by the cloud", workload(cloud, "dev-2", "example-c", "app"), emitterName, seal.RoleEmitter},
		{"the writer's name by the cloud", workload(cloud, "dev-1", "example-a", "audit-writer"), "", ""},
		{"an unlisted subject", workload(cloud, "", "", ""), "", ""},
		{"another issuer", workload("https://other.example", "dev-1", "example-a", "audit-writer"), "", ""},
	} {
		if got := c.NameOf(tc.w); got != tc.want {
			t.Errorf("%s: name %q, want %q", tc.name, got, tc.want)
		}
		if got := c.RoleOfWorkload(tc.w); got != tc.role {
			t.Errorf("%s: role %q, want %q", tc.name, got, tc.role)
		}
	}

	const otherDomain = "spiffe://example.net/k8s/dev-1/ns/example-a/sa/audit-writer"
	for _, tc := range []struct {
		name                       string
		issuers, subjects, callers []string
		want                       string
	}{
		{"a subject of no issuer", []string{clusterIss}, []string{writerSub, emitterSub}, []string{writerName + "=writer:project-a", emitterName + "=emitter:project-c"},
			"names the issuer cloud, which no --issuer names"},
		{"an issuer that admits nobody", []string{clusterIss, cloudIss}, []string{writerSub}, []string{writerName + "=writer:project-a"},
			"the issuer cloud has no --issuer-subject"},
		{"a subject with no role", []string{clusterIss, cloudIss}, []string{writerSub, emitterSub}, []string{writerName + "=writer:project-a"},
			"which has no role"},
		{"a caller no subject maps to", []string{clusterIss}, []string{writerSub}, []string{writerName + "=writer:project-a", emitterName + "=emitter:project-c"},
			"no --issuer-subject maps a subject to it"},
		{"two trust domains alike", []string{clusterIss}, []string{writerSub, "cluster:other=" + otherDomain},
			[]string{writerName + "=writer:project-a", otherDomain + "=emitter:project-c"}, "differ only in the trust domain"},
		{"no issuer", nil, []string{writerSub}, []string{writerName + "=writer:project-a"}, "no issuer is listed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			is, c := listOf(t, tc.issuers, tc.subjects, tc.callers)
			if err := c.Bind(is); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
			if c.RoleOfWorkload(workload(cluster, "dev-1", "example-a", "audit-writer")) != "" {
				t.Fatal("a refused list admits a workload")
			}
		})
	}
	var accounts seal.Callers
	if err := accounts.Add("sa:example-a/w=writer:project-a"); err != nil {
		t.Fatal(err)
	}
	if err := accounts.Bind(is); err == nil || !strings.Contains(err.Error(), "canonical names") {
		t.Fatalf("ServiceAccounts bound to a list: %v", err)
	}
}

// authEnv is two fake issuers on the loopback, each with its own key set: a cluster that signs RS256 and ES256 with a cap of 600 s, and
// a cloud that signs ES256 only with the default cap of 300 s; and a third issuer that is on no list.
type authEnv struct {
	cluster, cloud, stranger *sockettest.Issuer
	is                       *seal.Issuers
	callers                  *seal.Callers
}

func newAuthEnv(t *testing.T) *authEnv {
	t.Helper()
	e := &authEnv{cluster: sockettest.NewIssuer(t), cloud: sockettest.NewIssuer(t), stranger: sockettest.NewIssuer(t)}
	e.is, e.callers = listOf(t,
		[]string{
			"name=cluster,iss=" + e.cluster.URL + ",jwks-ca=" + e.cluster.CAFile + ",allow-private=true,alg=RS256,alg=ES256,max-lifetime=600s",
			"name=cloud,iss=" + e.cloud.URL + ",jwks-url=" + e.cloud.JWKSURL() + ",jwks-ca=" + e.cloud.CAFile + ",allow-private=true,alg=ES256",
		},
		[]string{
			"cluster:system:serviceaccount:example-a:audit-writer=" + writerName,
			"cloud:0000-app=" + emitterName,
		},
		[]string{writerName + "=writer:project-a", emitterName + "=emitter:project-c"})
	if err := e.callers.Bind(e.is); err != nil {
		t.Fatal(err)
	}
	return e
}

// mint makes a token of the issuer for the subject, issued now and living life, after change edits its claims; kid "" is the issuer's
// RSA key.
func mint(t *testing.T, iss *sockettest.Issuer, kid, sub string, life time.Duration, change func(map[string]any)) string {
	t.Helper()
	now := time.Now()
	claims := map[string]any{"iss": iss.URL, "aud": audience, "sub": sub, "iat": now.Unix(), "nbf": now.Unix(),
		"exp": now.Add(life).Unix(), "jti": "jti-" + sub}
	if change != nil {
		change(claims)
	}
	return iss.Mint(t, sockettest.Token{Kid: kid, Claims: claims})
}

func bearer(token string) http.Header {
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

// TestAuthenticator verifies tokens of a list of issuers with atoom's remote-JWKS verifier (record 0038): the token of each issuer is
// accepted under its own algorithms and cap, and its issuer and subject map to the canonical name; the audience is exactly the seal
// host's own; an issuer not on the list, a wrong or second audience, a token that lives longer than its issuer's cap, an expired one, a
// bad signature and an algorithm the issuer's entry does not list are refused with a fixed word; a verified subject that the issuer does
// not list has no name, so the guard refuses it with the reason caller.
//
// verifies: REQ-AUDIT-263, REQ-AUDIT-279, REQ-AUDIT-280, REQ-AUDIT-281, REQ-AUDIT-282
func TestAuthenticator(t *testing.T) {
	e := newAuthEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, err := e.is.NewAuthenticator(ctx, audience, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Start(ctx)
	waitFor(t, func() bool { return a.IssuerReady(e.cluster.URL) && a.IssuerReady(e.cloud.URL) })

	const writerSub, emitterSub = "system:serviceaccount:example-a:audit-writer", "0000-app"
	listOfOurs := func(c map[string]any) { c["aud"] = []string{audience} }
	for _, tc := range []struct {
		name, token, want string
		role              seal.Role
	}{
		{"the writer by the cluster, RS256, 600 s", mint(t, e.cluster, "", writerSub, 600*time.Second, nil), writerName, seal.RoleWriter},
		{"the writer by the cluster, ES256", mint(t, e.cluster, "ec-1", writerSub, 60*time.Second, nil), writerName, seal.RoleWriter},
		{"the emitter by the cloud, 300 s", mint(t, e.cloud, "ec-1", emitterSub, 300*time.Second, nil), emitterName, seal.RoleEmitter},
		{"the cloud's subject by the cluster", mint(t, e.cluster, "", emitterSub, 60*time.Second, nil), "", ""},
		{"the cluster's subject by the cloud", mint(t, e.cloud, "ec-1", writerSub, 60*time.Second, nil), "", ""},
		{"an aud that is a list of ours", mint(t, e.cloud, "ec-1", emitterSub, 60*time.Second, listOfOurs), emitterName, seal.RoleEmitter},
	} {
		w, err := a.Authenticate(ctx, bearer(tc.token), nil)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got := e.callers.NameOf(w); got != tc.want {
			t.Errorf("%s: the name %q, want %q", tc.name, got, tc.want)
		}
		if got := e.callers.RoleOfWorkload(w); got != tc.role {
			t.Errorf("%s: the role %q, want %q", tc.name, got, tc.role)
		}
		if w.Issuer == "" || w.TokenID == "" {
			t.Errorf("%s: the workload %+v names no issuer or token id", tc.name, w)
		}
	}

	e.cluster.AddKey(t, "rsa-unpublished", "RS256")
	e.cluster.Unpublish("rsa-unpublished")
	now := time.Now()
	badSignature := e.cluster.Mint(t, sockettest.Token{Kid: "rsa-unpublished", Header: map[string]any{"kid": "rsa-1"},
		Claims: map[string]any{"iss": e.cluster.URL, "aud": audience, "sub": writerSub, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()}})
	expired := func(c map[string]any) {
		old := time.Now().Add(-time.Hour)
		c["iat"], c["nbf"], c["exp"] = old.Unix(), old.Unix(), old.Add(60*time.Second).Unix()
	}
	// A typ the cloud's entry does not list (it lists none and JWT), under a key that the cloud does publish.
	atJWT := e.cloud.Mint(t, sockettest.Token{Kid: "ec-1", Header: map[string]any{"typ": "at+jwt"},
		Claims: map[string]any{"iss": e.cloud.URL, "aud": audience, "sub": emitterSub, "iat": now.Unix(), "nbf": now.Unix(),
			"exp": now.Add(time.Minute).Unix(), "jti": "jti-typ"}})
	for _, tc := range []struct {
		name, token string
		want        jwks.Error
	}{
		// Every sockettest issuer names its keys alike (ec-1), so only the key itself tells them apart: a token that claims the cloud
		// as its issuer, signed by the cluster's ec-1, must fail the cloud's ec-1.
		{"the cloud's iss signed by the cluster's key", mint(t, e.cluster, "ec-1", emitterSub, time.Minute, func(c map[string]any) { c["iss"] = e.cloud.URL }), jwks.ErrSignature},
		{"a typ the cloud's entry does not list", atJWT, jwks.ErrType},
		{"no token", "", jwks.ErrNoToken},
		{"another project's audience", mint(t, e.cluster, "", writerSub, time.Minute, func(c map[string]any) { c["aud"] = "audit-seal.example-b" }), jwks.ErrAudience},
		{"a cloud's default audience", mint(t, e.cloud, "ec-1", emitterSub, time.Minute, func(c map[string]any) { c["aud"] = "sts.amazonaws.com" }), jwks.ErrAudience},
		{"ours and another audience", mint(t, e.cloud, "ec-1", emitterSub, time.Minute, func(c map[string]any) { c["aud"] = []string{audience, "other"} }), jwks.ErrAudience},
		{"an issuer not on the list", mint(t, e.stranger, "", writerSub, time.Minute, nil), jwks.ErrIssuer},
		{"longer than the cloud's cap", mint(t, e.cloud, "ec-1", emitterSub, 301*time.Second, nil), jwks.ErrLifetime},
		{"longer than the cluster's", mint(t, e.cluster, "", writerSub, 601*time.Second, nil), jwks.ErrLifetime},
		{"expired", mint(t, e.cluster, "", writerSub, time.Minute, expired), jwks.ErrExpired},
		{"not yet valid", mint(t, e.cluster, "", writerSub, time.Minute, func(c map[string]any) { c["nbf"] = time.Now().Add(time.Hour).Unix() }), jwks.ErrNotYetValid},
		{"an algorithm the cloud does not list", mint(t, e.cloud, "", emitterSub, time.Minute, nil), jwks.ErrAlgorithm},
		{"a bad signature", badSignature, jwks.ErrSignature},
		{"an unknown key", mint(t, e.cluster, "rsa-unpublished", writerSub, time.Minute, nil), jwks.ErrKid},
		{"an ID token", mint(t, e.cloud, "ec-1", emitterSub, time.Minute, func(c map[string]any) { c["nonce"] = "n" }), jwks.ErrIDToken},
	} {
		w, err := a.Authenticate(ctx, bearer(tc.token), nil)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v (%+v), want %s", tc.name, err, w, tc.want)
		}
		if err != nil && err.Error() != string(tc.want) {
			t.Errorf("%s: the refusal %q is not atoom's fixed word", tc.name, err.Error())
		}
	}
	if !a.Ready() {
		t.Fatal("not ready with both key sets in")
	}
}

// TestAuthenticatorFailsClosed: while an issuer's key set cannot be fetched, its tokens are refused with the word keys (answered
// unavailable), and the other issuer's are still accepted; the seal host stays ready while one issuer has its key set, and is not ready
// while none has (record 0038, choice 2: each issuer has its own cache).
//
// verifies: REQ-AUDIT-263, REQ-AUDIT-283
func TestAuthenticatorFailsClosed(t *testing.T) {
	e := newAuthEnv(t)
	e.cloud.SetFailing(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, err := e.is.NewAuthenticator(ctx, audience, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.Start(ctx)
	waitFor(t, func() bool { return a.IssuerReady(e.cluster.URL) })
	if a.IssuerReady(e.cloud.URL) || !a.Ready() {
		t.Fatalf("ready %v, the cloud ready %v", a.Ready(), a.IssuerReady(e.cloud.URL))
	}
	_, err = a.Authenticate(ctx, bearer(mint(t, e.cloud, "ec-1", "0000-app", time.Minute, nil)), nil)
	if err == nil || err.Error() != atoomsocket.DetailKeys {
		t.Fatalf("the cloud's token without its key set: %v, want %s", err, atoomsocket.DetailKeys)
	}
	w, err := a.Authenticate(ctx, bearer(mint(t, e.cluster, "", "system:serviceaccount:example-a:audit-writer", time.Minute, nil)), nil)
	if err != nil || e.callers.NameOf(w) != writerName {
		t.Fatalf("the cluster's token while the cloud is down: %v %+v", err, w)
	}

	none := newAuthEnv(t)
	none.cluster.SetFailing(true)
	none.cloud.SetFailing(true)
	b, err := none.is.NewAuthenticator(ctx, audience, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.Start(ctx)
	time.Sleep(200 * time.Millisecond)
	if b.Ready() {
		t.Fatal("ready with no key set")
	}
}

// TestReadyForTheWriter: the seal host is ready while an issuer that vouches for the writer holds its key set. An issuer of emitters
// alone being down does not make it unready; the writer's issuer being down does; when several issuers vouch for the writer, any one of
// them is enough. The way back from unready to ready is not tested: it waits on atoom's retry timing of a failed key-set fetch, more than
// 20 s, which is atoom's to test and too slow here.
//
// verifies: REQ-AUDIT-285
func TestReadyForTheWriter(t *testing.T) {
	// settle gives a failing issuer the time to try and fail its first fetch.
	settle := func() { time.Sleep(300 * time.Millisecond) }
	start := func(t *testing.T, e *authEnv) *seal.Authenticator {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		a, err := e.is.NewAuthenticator(ctx, audience, nil)
		if err != nil {
			t.Fatal(err)
		}
		a.RequireWriter(e.callers.WriterIssuers(e.is))
		a.Start(ctx)
		return a
	}

	t.Run("the writer's issuers", func(t *testing.T) {
		e := newAuthEnv(t)
		if got := e.callers.WriterIssuers(e.is); len(got) != 1 || got[0] != e.cluster.URL {
			t.Fatalf("the issuers of the writer: %v, want only the cluster's %s", got, e.cluster.URL)
		}
	})
	t.Run("an issuer of emitters alone is down", func(t *testing.T) {
		e := newAuthEnv(t)
		e.cloud.SetFailing(true)
		a := start(t, e)
		waitFor(t, a.Ready)
		settle()
		if a.IssuerReady(e.cloud.URL) || !a.Ready() {
			t.Fatalf("ready %v, the cloud ready %v", a.Ready(), a.IssuerReady(e.cloud.URL))
		}
	})
	t.Run("the writer's issuer is down", func(t *testing.T) {
		e := newAuthEnv(t)
		e.cluster.SetFailing(true)
		a := start(t, e)
		waitFor(t, func() bool { return a.IssuerReady(e.cloud.URL) })
		settle()
		if a.IssuerReady(e.cluster.URL) || a.Ready() {
			t.Fatalf("ready %v with the writer's issuer down, the cluster ready %v", a.Ready(), a.IssuerReady(e.cluster.URL))
		}
	})
	t.Run("several issuers vouch for the writer", func(t *testing.T) {
		cluster, cloud := sockettest.NewIssuer(t), sockettest.NewIssuer(t)
		is, c := listOf(t,
			[]string{
				"name=cluster,iss=" + cluster.URL + ",jwks-ca=" + cluster.CAFile + ",allow-private=true,alg=ES256",
				"name=cloud,iss=" + cloud.URL + ",jwks-url=" + cloud.JWKSURL() + ",jwks-ca=" + cloud.CAFile + ",allow-private=true,alg=ES256",
			},
			[]string{"cluster:system:serviceaccount:example-a:audit-writer=" + writerName, "cloud:0000-writer=" + writerName},
			[]string{writerName + "=writer:project-a"})
		if got := c.WriterIssuers(is); len(got) != 2 {
			t.Fatalf("the issuers of the writer: %v", got)
		}
		cluster.SetFailing(true)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		a, err := is.NewAuthenticator(ctx, audience, nil)
		if err != nil {
			t.Fatal(err)
		}
		a.RequireWriter(c.WriterIssuers(is))
		a.Start(ctx)
		waitFor(t, a.Ready)
		if a.IssuerReady(cluster.URL) {
			t.Fatal("the failing issuer is ready")
		}
	})
}

// TestNewAuthenticatorRefuses: an audience that is not audit-seal.<project>, and a list that does not pass Check.
func TestNewAuthenticatorRefuses(t *testing.T) {
	is, _ := listOf(t, []string{"name=x,iss=https://x.example,alg=RS256"}, []string{"x:sub=" + writerName}, nil)
	for _, aud := range []string{"", "sts.amazonaws.com", "audit-seal"} {
		if _, err := is.NewAuthenticator(context.Background(), aud, nil); err == nil {
			t.Errorf("the audience %q was taken", aud)
		}
	}
	empty := &seal.Issuers{}
	if _, err := empty.NewAuthenticator(context.Background(), audience, nil); err == nil {
		t.Error("an empty list was taken")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
