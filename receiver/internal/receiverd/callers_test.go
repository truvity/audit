package receiverd

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
)

// The cases seal.ParseAccount runs too (seal.TestParseAccountVectors).
func TestParseAccountVectors(t *testing.T) {
	var v struct {
		Accept []string          `json:"accept"`
		Reject map[string]string `json:"reject"`
	}
	readJSON(t, "../../../seal/testdata/account-vectors.json", &v)
	if len(v.Accept) == 0 || len(v.Reject) == 0 {
		t.Fatal("no cases")
	}
	for _, s := range v.Accept {
		if got, err := parseAccount(s); err != nil || got != s {
			t.Errorf("%s: %q, %v", s, got, err)
		}
	}
	for s, want := range v.Reject {
		if _, err := parseAccount(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", s, err, want)
		}
	}
}

// parseAccount and its helpers are a copy of seal's. The bodies are held to be the same text, read from seal's source, so that a change
// there shows here without importing seal.
func TestParseAccountIsTheCopyOfSeal(t *testing.T) {
	bodies := func(file string, names ...string) []string {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(names))
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if i := slices.Index(names, fn.Name.Name); i >= 0 {
				var b bytes.Buffer
				if err := format.Node(&b, fset, fn.Body); err != nil {
					t.Fatal(err)
				}
				out[i] = strings.NewReplacer("AccountPrefix", "accountPrefix", "DefaultAccount", "defaultAccount").Replace(b.String())
			}
		}
		for i, s := range out {
			if s == "" {
				t.Fatalf("%s has no function %s", file, names[i])
			}
		}
		return out
	}
	theirs := bodies("../../../seal/seal.go", "ParseAccount", "dnsLabel", "dnsSubdomain")
	ours := bodies("callers.go", "parseAccount", "dnsLabel", "dnsSubdomain")
	for i := range theirs {
		if theirs[i] != ours[i] {
			t.Errorf("function %d differs from seal's:\n%s\nours:\n%s", i, theirs[i], ours[i])
		}
	}
}

// Several workloads of different namespaces with one component are a normal case.
func TestOneComponentForSeveralCallers(t *testing.T) {
	var c Callers
	var names []string
	for _, ns := range []string{"example-a", "example-b", "example-c", "example-d", "example-e"} {
		names = append(names, "sa:"+ns+"/app")
		if err := c.add("sa:" + ns + "/app=example"); err != nil {
			t.Fatal(err)
		}
	}
	if c.Len() != 5 || !slices.Equal(c.Components(), []string{"example"}) {
		t.Fatalf("%d callers, components %v", c.Len(), c.Components())
	}
	for _, n := range names {
		if got, ok := c.Component(n); !ok || got != "example" {
			t.Errorf("%s: %q, %v", n, got, ok)
		}
	}
	if _, ok := c.Component("sa:example-f/app"); ok {
		t.Error("an unlisted caller has a component")
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // a fixed path of the repository
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
}
