package health

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/truvity/audit/config"
	"github.com/truvity/audit/emitter/emitterblock"
	"github.com/truvity/audit/receiver/internal/catalogue"
)

// TestADisagreeingCatalogueIsNotReady runs the follower of the catalogue over a directory, with the health port's answers on it.
func TestADisagreeingCatalogueIsNotReady(t *testing.T) {
	t.Parallel()
	const tableDoc = `{"version": 1,
	  "rows": [{"name": "example.read", "component": "reader", "class": 6003, "activities": [{"id": 99, "name": "Read"}], "outcomes": ["success"]}],
	  "schemas": {"defs.schema.json": {}, "example.read.schema.json": {"type": "object"}}}`
	parsed, err := emitterblock.ParseTable(strings.NewReader(tableDoc))
	if err != nil {
		t.Fatal(err)
	}
	table, err := catalogue.NewTable(parsed, []byte(tableDoc))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// The catalogue has the action with another schema.
	doc := `{"kind":"AuditCatalogue","seq":1,"payload":{"default":{"release":"1.0.0","policy":1,"actions":["example.read"],"schemas":[` +
		`{"name":"defs.schema.json","json":"{}"},{"name":"example.read.schema.json","json":"{\"type\":\"string\"}"}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "audit-catalogue.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	f := catalogue.NewFollower(config.SourceOptions{ConfigDir: dir}, table, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	h := New(Info{})
	h.SetTokenKeys(func() bool { return true })
	h.SetQueue(func() bool { return true })
	h.SetCatalogue(f.Status)
	for end := time.Now().Add(5 * time.Second); f.Status().State != catalogue.Differs; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the status is %+v", f.Status())
		}
	}
	if code, body := get(h.Handler(), http.MethodGet, "/readyz"); code != 503 || body != "catalogue_differs\n" {
		t.Errorf("GET /readyz: %d %q", code, body)
	}
}
