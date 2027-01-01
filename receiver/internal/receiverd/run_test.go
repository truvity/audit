package receiverd

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// marker stands for the content of a credential file: no output may hold it in any spelling.
const marker = "MARKEDSECRETCONTENT"

const tableDoc = `{
  "version": 1,
  "rows": [
    {"name": "example.read", "component": "reader", "class": 6003, "activities": [{"id": 99, "name": "Read"}], "outcomes": ["success"]},
    {"name": "example.write", "component": "writer", "class": 6003, "activities": [{"id": 99, "name": "Write"}], "outcomes": ["success"]}
  ],
  "schemas": {"defs.schema.json": {}, "example.read.schema.json": {"type": "object"}, "example.write.schema.json": {"type": "object"}}
}`

// world is a directory with good files for every flag that names one.
type world struct {
	dir string
	t   *testing.T
}

func newWorld(t *testing.T) world {
	t.Helper()
	w := world{dir: t.TempDir(), t: t}
	cert, key := certificate(t, time.Now().Add(time.Hour))
	w.file("tls.crt", string(cert))
	w.file("tls.key", string(key))
	w.file("ca.crt", string(cert))
	old, oldKey := certificate(t, time.Now().Add(-time.Hour))
	w.file("old.crt", string(old))
	w.file("old.key", string(oldKey))
	_, otherKey := certificate(t, time.Now().Add(time.Hour))
	w.file("other.key", string(otherKey))
	w.file("table.json", tableDoc)
	w.file("bad-table.json", `{"version": 2, "rows": [], "schemas": {}}`)
	w.file("token", marker+"\n")
	w.file("creds", marker+"\n"+marker+"\n")
	w.file("junk.pem", marker+"\n")
	w.file("junk-block.pem", "-----BEGIN "+marker+"-----\n"+base64.StdEncoding.EncodeToString([]byte(marker))+"\n-----END "+marker+"-----\n")
	w.file("two-lines", marker+"\n"+marker+"\n")
	w.file("empty", "")
	return w
}

func (w world) path(name string) string { return filepath.Join(w.dir, name) }

func (w world) file(name, content string) {
	w.t.Helper()
	if err := os.WriteFile(w.path(name), []byte(content), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// good is a set of flags that passes every check.
func (w world) good() map[string][]string {
	return map[string][]string{
		"project":         {"example"},
		"scope":           {"dev"},
		"listen":          {":8443"},
		"tls-cert":        {w.path("tls.crt")},
		"tls-key":         {w.path("tls.key")},
		"health-listen":   {":8081"},
		"token-issuer":    {"https://issuer.example"},
		"self":            {"sa:example-audit/audit-receiver"},
		"caller":          {"sa:example-a/app=reader", "sa:example-b/app=reader", "sa:example-c/app=writer"},
		"table":           {w.path("table.json")},
		"config-dir":      {w.dir},
		"transport-nats":  {"tls://queue.example:4222"},
		"nats-stream":     {"audit"},
		"nats-subject":    {"audit.example"},
		"nats-token-file": {w.path("token")},
		"seal-url":        {"https://seal.example:8443"},
		"seal-ca":         {w.path("ca.crt")},
		"seal-token-file": {w.path("token")},
		"pseudonym-label": {"example-pseudonym"},
	}
}

func certificate(t *testing.T, notAfter time.Time) (cert, key []byte) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: notAfter, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw})
}

func args(flags map[string][]string) []string {
	var out []string
	names := make([]string, 0, len(flags))
	for n := range flags {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		for _, v := range flags[n] {
			out = append(out, "--"+n+"="+v)
		}
	}
	return out
}

func run(a []string) (int, string) {
	var out, errs bytes.Buffer
	code := Run(context.Background(), a, &out, &errs)
	return code, out.String() + errs.String()
}

// noSecret fails when the output holds the marker, plain, in base64 or in hex, or any line of a private key of the world.
func (w world) noSecret(t *testing.T, output string) {
	t.Helper()
	secrets := []string{marker, base64.StdEncoding.EncodeToString([]byte(marker)), hex.EncodeToString([]byte(marker))}
	for _, f := range []string{"tls.key", "old.key", "other.key"} {
		raw, err := os.ReadFile(w.path(f))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(raw), "\n") {
			if line != "" && !strings.HasPrefix(line, "-----") {
				secrets = append(secrets, line)
			}
		}
	}
	for _, s := range secrets {
		if strings.Contains(output, s) {
			t.Errorf("the output holds the content of a credential file: %s", output)
			return
		}
	}
}

func TestAGoodStartSaysThatNothingIsBuilt(t *testing.T) {
	w := newWorld(t)
	code, out := run(args(w.good()))
	sum := sha256.Sum256([]byte(tableDoc))
	for _, want := range []string{"not built yet", "nothing listens", "2 actions", "3 callers", hex.EncodeToString(sum[:])} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in: %s", want, out)
		}
	}
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	if strings.Contains(out, `"level":"WARN"`) {
		t.Errorf("a warning with every component called: %s", out)
	}
	w.noSecret(t, out)
}

func TestAComponentWithNoCallerGivesOneWarning(t *testing.T) {
	w := newWorld(t)
	g := w.good()
	g["caller"] = []string{"sa:example-a/app=reader"}
	code, out := run(args(g))
	if code != 1 || strings.Count(out, `"level":"WARN"`) != 1 || !strings.Contains(out, `"component":["writer"]`) {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestTheTableIsKept(t *testing.T) {
	w := newWorld(t)
	table, err := readTable(w.path("table.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(tableDoc))
	if table.digest != hex.EncodeToString(sum[:]) || string(table.data) != tableDoc ||
		!slices.Equal(table.actions, []string{"example.read", "example.write"}) {
		t.Errorf("%s %v", table.digest, table.actions)
	}
}

func TestDefaults(t *testing.T) {
	w := newWorld(t)
	f, err := parseFlags(args(w.good()), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if f.tokenAudience != "audit-receiver.example" || f.tokenMaxLifetime != 10*time.Minute || f.natsInboxPrefix != "_INBOX" ||
		f.maxCalls != 256 || f.maxCallsPerCaller != 64 || f.maxRequestBytes != 1<<20 || f.stopDelay != 10*time.Second ||
		f.noPseudonyms || f.metrics.Wanted() {
		t.Errorf("%+v", f)
	}
}

// The settings that are accepted beside the good ones.
func TestAccepted(t *testing.T) {
	w := newWorld(t)
	for name, change := range map[string]func(map[string][]string){
		"no pseudonyms": func(g map[string][]string) {
			delete(g, "seal-url")
			delete(g, "seal-ca")
			delete(g, "seal-token-file")
			delete(g, "pseudonym-label")
			g["no-pseudonyms"] = []string{"true"}
		},
		"the audience given": func(g map[string][]string) { g["token-audience"] = []string{"audit-receiver.example"} },
		"AppConfig":          func(g map[string][]string) { delete(g, "config-dir"); g["source-appconfig"] = []string{"app/env"} },
		"a credentials file": func(g map[string][]string) { delete(g, "nats-token-file"); g["nats-creds"] = []string{w.path("creds")} },
		"TLS by a CA": func(g map[string][]string) {
			g["transport-nats"] = []string{"nats://queue.example:4222"}
			g["nats-ca"] = []string{w.path("ca.crt")}
		},
		"no login, no TLS": func(g map[string][]string) {
			g["transport-nats"] = []string{"nats://queue.example:4222"}
			delete(g, "nats-token-file")
		},
		"the longest values": func(g map[string][]string) {
			g["token-max-lifetime"] = []string{"1h"}
			g["stop-delay"] = []string{"60s"}
			g["max-request-bytes"] = []string{"4194304"}
		},
		"the key set's flags": func(g map[string][]string) {
			g["token-jwks-url"] = []string{"https://keys.example/jwks"}
			g["token-jwks-ca"] = []string{w.path("ca.crt")}
			g["token-jwks-bearer-file"] = []string{w.path("token")}
		},
		"metrics":                func(g map[string][]string) { g["metrics"] = []string{"127.0.0.1:9100"} },
		"equal numbers of calls": func(g map[string][]string) { g["max-calls"] = []string{"8"}; g["max-calls-per-caller"] = []string{"8"} },
	} {
		t.Run(name, func(t *testing.T) {
			g := w.good()
			change(g)
			if _, err := parseFlags(args(g), &bytes.Buffer{}); err != nil {
				t.Error(err)
			}
		})
	}
}

// Every refusal at a start, one case each: the exit status, the words, and no content of a credential file.
func TestRefusals(t *testing.T) {
	w := newWorld(t)
	set := func(name string, values ...string) func(map[string][]string) {
		return func(g map[string][]string) { g[name] = values }
	}
	unset := func(names ...string) func(map[string][]string) {
		return func(g map[string][]string) {
			for _, n := range names {
				delete(g, n)
			}
		}
	}
	all := func(fs ...func(map[string][]string)) func(map[string][]string) {
		return func(g map[string][]string) {
			for _, f := range fs {
				f(g)
			}
		}
	}
	noPseudonyms := unset("seal-url", "seal-ca", "seal-token-file", "pseudonym-label")
	missing := w.path("missing")
	type refusal struct {
		name   string
		change func(map[string][]string)
		code   int
		want   string
	}
	cases := []refusal{
		{"no project", unset("project"), 2, "--project is required"},
		{"a bad project", set("project", "Example"), 2, "--project is 1 to 64"},
		{"no scope", unset("scope"), 2, "--scope is required"},
		{"a bad scope", set("scope", "a b"), 2, "--scope is 1 to 64"},
		{"no listen", unset("listen"), 2, "--listen is required"},
		{"a listen without a port", set("listen", "localhost"), 2, "--listen is host:port"},
		{"no health listen", unset("health-listen"), 2, "--health-listen is required"},
		{"a bad health listen", set("health-listen", "x"), 2, "--health-listen is host:port"},
		{"no certificate", unset("tls-cert"), 2, "--tls-cert is required"},
		{"no key", unset("tls-key"), 2, "--tls-key is required"},
		{"a certificate that is not there", set("tls-cert", missing), 2, "--tls-cert: the file cannot be read"},
		{"a key that is not there", set("tls-key", missing), 2, "--tls-key: the file cannot be read"},
		{"another key", set("tls-key", w.path("other.key")), 2, "are not a certificate and its key"},
		{"junk as a key", set("tls-key", w.path("junk.pem")), 2, "are not a certificate and its key"},
		{"a marked block as a key", set("tls-key", w.path("junk-block.pem")), 2, "are not a certificate and its key"},
		{"junk as a certificate", set("tls-cert", w.path("junk-block.pem")), 2, "are not a certificate and its key"},
		{"an expired certificate", all(set("tls-cert", w.path("old.crt")), set("tls-key", w.path("old.key"))), 2, "--tls-cert has expired"},

		{"no issuer", unset("token-issuer"), 2, "--token-issuer is required"},
		{"two issuers", set("token-issuer", "https://a.example", "https://b.example"), 2, "this version takes one issuer"},
		{"an issuer without https", set("token-issuer", "http://issuer.example"), 2, "--token-issuer is an https URL"},
		{"an issuer with a password", set("token-issuer", "https://u:"+marker+"@issuer.example"), 2, "--token-issuer is an https URL"},
		{"another audience", set("token-audience", "audit-receiver.other"), 2, "--token-audience is audit-receiver.<project>"},
		{"an empty audience", set("token-audience", ""), 2, "--token-audience is audit-receiver.<project>"},
		{"a key set URL without https", set("token-jwks-url", "http://keys.example"), 2, "--token-jwks-url is an https URL"},
		{"a key set CA that is not there", set("token-jwks-ca", missing), 2, "--token-jwks-ca: the file cannot be read"},
		{"a key set CA that is none", set("token-jwks-ca", w.path("junk.pem")), 2, "--token-jwks-ca: the file holds no PEM certificate"},
		{"a bearer file that is not there", set("token-jwks-bearer-file", missing), 2, "--token-jwks-bearer-file: the file cannot be read"},
		{"a bearer file of two lines", set("token-jwks-bearer-file", w.path("two-lines")), 2, "--token-jwks-bearer-file: the file cannot be read"},
		{"a token given as its path", set("token-jwks-bearer-file", marker), 2, "--token-jwks-bearer-file: the file cannot be read"},
		{"a lifetime over an hour", set("token-max-lifetime", "61m"), 2, "--token-max-lifetime"},
		{"a lifetime of nothing", set("token-max-lifetime", "0"), 2, "--token-max-lifetime"},
		{"a negative lifetime", set("token-max-lifetime", "-1m"), 2, "--token-max-lifetime"},

		{"no self", unset("self"), 2, "--self is required"},
		{"a bad self", set("self", "sa:example-a/default"), 2, "--self: "},
		{"self as a caller", set("caller", "sa:example-audit/audit-receiver=reader"), 2, "is the receiver's own ServiceAccount"},
		{"no caller", unset("caller"), 2, "at least one --caller is required"},
		{"a wildcard account", set("caller", "sa:example-a/*=reader"), 2, "wildcard"},
		{"a wildcard namespace", set("caller", "sa:*/app=reader"), 2, "wildcard"},
		{"a default account", set("caller", "sa:example-a/default=reader"), 2, "default ServiceAccount"},
		{"a caller without a component", set("caller", "sa:example-a/app"), 2, "is not sa:<namespace>/<name>=COMPONENT"},
		{"an empty component", set("caller", "sa:example-a/app="), 2, "is not sa:<namespace>/<name>=COMPONENT"},
		{"one caller with two components", set("caller", "sa:example-a/app=reader", "sa:example-a/app=writer"), 2, "listed twice"},
		{"one caller twice", set("caller", "sa:example-a/app=reader", "sa:example-a/app=reader"), 2, "listed twice"},
		{"a component too long for a sender name", set("caller", "sa:example-a/app="+strings.Repeat("c", 260)), 2, "at most 255 bytes"},
		{"a component too long for a record", set("caller", "sa:example-a/app="+strings.Repeat("c", 1025)), 2, "longer than a record can hold"},
		{"a component that no row names", set("caller", "sa:example-a/app=other"), 1, `no row of the table names the component "other"`},
		{"a wildcard component", set("caller", "sa:example-a/app=*"), 1, `no row of the table names the component "*"`},

		{"no table", unset("table"), 2, "--table is required"},
		{"a table that is not there", set("table", missing), 1, "--table: "},
		{"a table that ParseTable refuses", set("table", w.path("bad-table.json")), 1, "has version 2"},
		{"no source of documents", unset("config-dir"), 2, "exactly one of --config-dir and --source-appconfig"},
		{"two sources of documents", set("source-appconfig", "app/env"), 2, "exactly one of --config-dir and --source-appconfig"},
		{"a bad AppConfig", all(unset("config-dir"), set("source-appconfig", "app")), 2, "--source-appconfig is APP/ENV"},

		{"no queue", unset("transport-nats"), 2, "--transport-nats is required"},
		{"a password in the queue's URL", set("transport-nats", "tls://u:"+marker+"@queue.example"), 2, "a secret is never in a flag"},
		{"no stream", unset("nats-stream"), 2, "--nats-stream is required"},
		{"no subject", unset("nats-subject"), 2, "--nats-subject is required"},
		{"a wildcard subject", set("nats-subject", "audit.>"), 2, "--nats-subject is not a subject"},
		{"a bad inbox prefix", set("nats-inbox-prefix", "_INBOX.*"), 2, "--nats-inbox-prefix is not a subject"},
		{"an empty inbox prefix", set("nats-inbox-prefix", ""), 2, "--nats-inbox-prefix is not a subject"},
		{"credentials and a token", set("nats-creds", w.path("creds")), 2, "are exclusive"},
		{"a login without TLS", set("transport-nats", "tls://a.example,nats://b.example"), 2, "need TLS"},
		{"a server name without TLS", all(unset("nats-token-file"), set("transport-nats", "nats://q.example"), set("nats-tls-server-name", "q")), 2, "--nats-tls-server-name needs TLS"},
		{"credentials that are not there", all(unset("nats-token-file"), set("nats-creds", missing)), 2, "--nats-creds: the file cannot be read"},
		{"empty credentials", all(unset("nats-token-file"), set("nats-creds", w.path("empty"))), 2, "--nats-creds: the file cannot be read"},
		{"a token file that is not there", set("nats-token-file", missing), 2, "--nats-token-file: the file cannot be read"},
		{"a token file of two lines", set("nats-token-file", w.path("two-lines")), 2, "--nats-token-file: the file cannot be read"},
		{"a queue CA that is not there", set("nats-ca", missing), 2, "--nats-ca: the file cannot be read"},
		{"a queue CA that is none", set("nats-ca", w.path("junk.pem")), 2, "--nats-ca: the file holds no PEM certificate"},

		{"neither a seal host nor none", noPseudonyms, 2, "one of --seal-url and --no-pseudonyms is required"},
		{"both", set("no-pseudonyms", "true"), 2, "are exclusive"},
		{"a seal flag without its URL", all(unset("seal-url"), set("no-pseudonyms", "true")), 2, "go with --seal-url"},
		{"a server name alone", all(noPseudonyms, set("no-pseudonyms", "true"), set("seal-tls-server-name", "s")), 2, "go with --seal-url"},
		{"a seal URL without a port", set("seal-url", "https://seal.example"), 2, "--seal-url is https://HOST:PORT"},
		{"a seal URL without https", set("seal-url", "http://seal.example:1"), 2, "--seal-url is https://HOST:PORT"},
		{"a seal URL with a password", set("seal-url", "https://u:"+marker+"@seal.example:1"), 2, "--seal-url is https://HOST:PORT"},
		{"no seal CA", unset("seal-ca"), 2, "--seal-url needs --seal-ca"},
		{"no seal token", unset("seal-token-file"), 2, "--seal-url needs --seal-token-file"},
		{"no label", unset("pseudonym-label"), 2, "--seal-url needs --pseudonym-label"},
		{"a label too long", set("pseudonym-label", strings.Repeat("l", 1025)), 2, "--pseudonym-label is at most"},
		{"a seal CA that is none", set("seal-ca", w.path("junk.pem")), 2, "--seal-ca: the file holds no PEM certificate"},
		{"a seal token that is not there", set("seal-token-file", missing), 2, "--seal-token-file: the file cannot be read"},

		{"no calls", set("max-calls", "0"), 2, "--max-calls is at least 1"},
		{"no calls of a caller", set("max-calls-per-caller", "0"), 2, "--max-calls-per-caller is at least 1"},
		{"more for a caller than for all", set("max-calls", "8"), 2, "--max-calls-per-caller is at most --max-calls"},
		{"no bytes", set("max-request-bytes", "0"), 2, "--max-request-bytes is from 1"},
		{"too many bytes", set("max-request-bytes", "4194305"), 2, "--max-request-bytes is from 1"},
		{"a short stop", set("stop-delay", "9s"), 2, "--stop-delay is from"},
		{"a long stop", set("stop-delay", "61s"), 2, "--stop-delay is from"},
		{"bad metrics", set("metrics", "nonsense"), 2, "metrics"},
		{"an unknown flag", set("nats-token", marker), 2, "flag provided but not defined"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := w.good()
			c.change(g)
			code, out := run(args(g))
			if code != c.code || !strings.Contains(out, c.want) {
				t.Errorf("exit %d, want %d with %q: %s", code, c.code, c.want, out)
			}
			if strings.Contains(out, "not built yet") {
				t.Errorf("a refused start went on: %s", out)
			}
			w.noSecret(t, out)
		})
	}
}

func TestEveryProblemIsSaid(t *testing.T) {
	code, out := run(nil)
	if code != 2 {
		t.Fatalf("exit %d", code)
	}
	for _, f := range []string{"--project", "--scope", "--listen", "--tls-cert", "--tls-key", "--health-listen", "--token-issuer", "--self",
		"--caller", "--table", "--config-dir", "--transport-nats", "--nats-stream", "--nats-subject", "--no-pseudonyms"} {
		if !strings.Contains(out, f) {
			t.Errorf("%s is not named: %s", f, out)
		}
	}
	if code, out := run([]string{"extra"}); code != 2 || !strings.Contains(out, "no arguments after the flags") || strings.Contains(out, "extra") {
		t.Errorf("exit %d: %s", code, out)
	}
}
