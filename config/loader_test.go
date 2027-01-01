package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"atoom.id/socket"
	sourcev1alpha1 "atoom.id/source/gen/atoom/source/v1alpha1"
	"atoom.id/source/gen/atoom/source/v1alpha1/sourcev1alpha1connect"
)

// A plain document with the members kind, seq and payload, and no signature, is read and applied.
//
// verifies: REQ-AUDIT-278
func TestAValidSetIsLoadedAndTyped(t *testing.T) {
	c := newConfigDir(t)
	c.writerSet()
	var told []Outcome
	opts := c.options()
	opts.OnReload = func(o Outcome) { told = append(told, o) }
	l := c.load(opts)

	s := l.Current()
	al := s.AuditLog()
	if al.GetProject() != testProject || al.GetScope() != testScope || al.GetBucket().GetLockMode() != "compliance" {
		t.Fatalf("AuditLog: %v", al)
	}
	if got := al.GetLogs()[0]; got.GetOrigin() != "audit.example.com/dev/example-a/audit/main" || got.GetRetentionDays() != 400 ||
		got.GetTiers()[0].GetStorageClass() != "GLACIER_IR" {
		t.Fatalf("the audit log: %v", got)
	}
	if cat := s.AuditCatalogue(); cat.GetRelease() != "1.4.0" || len(cat.GetActions()) != 2 || len(cat.GetSchemas()) != 3 {
		t.Fatalf("AuditCatalogue: %v", cat)
	}
	if s.AuditWitnesses() != nil || s.Meters() != nil {
		t.Fatal("a kind the host did not ask for is in the set")
	}
	d, ok := s.Document(KindAuditLog)
	if !ok || d.Seq != 1 || len(d.DigestHex()) != 96 {
		t.Fatalf("the AuditLog document: %+v", d)
	}
	if len(told) != 1 || told[0].Result != Applied || !slices.Equal(told[0].Changed, []Kind{KindAuditLog, KindAuditCatalogue}) {
		t.Fatalf("the start is told as %+v", told)
	}
}

func TestAllKinds(t *testing.T) {
	c := newConfigDir(t)
	c.writerSet()
	c.put(KindAuditWitnesses, 1, map[string]any{"audit/main": witnessesItem()})
	gauge := meterItem("example.storage.bytes")
	gauge["unit"], gauge["kind"], gauge["combine"] = "bytes", "gauge", "max"
	c.put(KindMeter, 1, map[string]any{"example.api.requests": meterItem("example.api.requests"), "example.storage.bytes": gauge})
	c.put(KindAuditErasure, 1, one(erasureItem()))
	opts := c.options()
	opts.Kinds = Kinds
	s := c.load(opts).Current()
	if w := s.AuditWitnesses()["audit/main"]; w.GetRequired() != 1 || w.GetWitnesses()[0].GetVerifierKey() != verifierKey {
		t.Fatalf("AuditWitnesses: %v", s.AuditWitnesses())
	}
	m := s.Meters()
	if !slices.Equal(m["example.api.requests"].GetOutcomes(), []string{"success"}) {
		t.Fatalf("a meter with no outcomes records %v, want success alone", m["example.api.requests"].GetOutcomes())
	}
	if m["example.storage.bytes"].GetCombine() != "max" {
		t.Fatalf("the gauge: %v", m["example.storage.bytes"])
	}
	if e := s.AuditErasure(); len(e.GetTenants()) != 2 || e.GetTenants()[1].GetEvidence() != "2034-03-01" {
		t.Fatalf("AuditErasure: %v", e)
	}
}

// A start does not go on without a valid set: a document that is missing, one that is not a plain document of its kind, and one whose
// payload does not fit its kind each stop it.
//
// verifies: REQ-AUDIT-278
func TestColdStartRefusesWithoutAValidSet(t *testing.T) {
	cases := []struct {
		name  string
		setup func(c *configDir)
		want  func(error) bool
	}{
		{"no documents", func(*configDir) {}, func(err error) bool { return connect.CodeOf(err) == connect.CodeNotFound }},
		{"no catalogue", func(c *configDir) { c.put(KindAuditLog, 1, one(auditLogItem())) },
			func(err error) bool { return connect.CodeOf(err) == connect.CodeNotFound }},
		{"a document with a member besides kind, seq and payload", func(c *configDir) {
			c.writerSet()
			c.raw(KindAuditLog, mustJSON(t, map[string]any{"kind": "AuditLog", "seq": 1, "payload": one(auditLogItem()), "signatures": []any{}}))
		}, invalidField("document")},
		{"a document of another kind", func(c *configDir) {
			c.writerSet()
			c.putAs(KindAuditLog, KindAuditCatalogue, 1, one(auditLogItem()))
		}, invalidField("document")},
		{"a payload that does not fit its kind", func(c *configDir) {
			c.writerSet()
			al := auditLogItem()
			delete(al, "bucket")
			c.put(KindAuditLog, 1, one(al))
		}, invalidField("bucket")},
		{"another project", func(c *configDir) {
			c.writerSet()
			al := auditLogItem()
			al["project"] = "example-b"
			c.put(KindAuditLog, 1, one(al))
		}, invalidField("logs[0].origin")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newConfigDir(t)
			tc.setup(c)
			l, err := New(context.Background(), c.options())
			if l != nil || err == nil || !tc.want(err) {
				t.Fatalf("New = %v, %v", l, err)
			}
		})
	}
}

func invalidField(field string) func(error) bool {
	return func(err error) bool {
		var iv *Invalid
		return errors.As(err, &iv) && iv.Field == field
	}
}

func TestTheDocumentMustNameTheHostsProjectAndScope(t *testing.T) {
	for _, f := range []string{"project", "scope"} {
		t.Run(f, func(t *testing.T) {
			c := newConfigDir(t)
			c.writerSet()
			opts := c.options()
			if f == "project" {
				opts.Project = "example-b"
			} else {
				opts.Scope = "stage"
			}
			if _, err := New(context.Background(), opts); !invalidField(f)(err) {
				t.Fatalf("New: %v, want the %s refused", err, f)
			}
		})
	}
}

// reloadCase is a loader with a good set at seq 1 and the outcomes it told.
type reloadCase struct {
	c    *configDir
	l    *Loader
	mu   sync.Mutex
	told []Outcome
}

func newReloadCase(t *testing.T) *reloadCase {
	r := &reloadCase{c: newConfigDir(t)}
	r.c.writerSet()
	opts := r.c.options()
	opts.OnReload = func(o Outcome) { r.mu.Lock(); r.told = append(r.told, o); r.mu.Unlock() }
	r.l = r.c.load(opts)
	return r
}

func (r *reloadCase) reload(t *testing.T, want Result) Outcome {
	t.Helper()
	before := r.l.Current()
	out := r.l.Reload(context.Background())
	if out.Result != want {
		t.Fatalf("Reload = %v (%v), want %v", out.Result, out.Err, want)
	}
	if want != Applied && r.l.Current() != before {
		t.Fatal("a pass that was not applied changed the set in force")
	}
	return out
}

func TestAReloadAppliesANewerDocument(t *testing.T) {
	r := newReloadCase(t)
	al := auditLogItem()
	al["bucket"].(map[string]any)["name"] = "example-b-audit"
	r.c.put(KindAuditLog, 2, one(al))
	out := r.reload(t, Applied)
	if !slices.Equal(out.Changed, []Kind{KindAuditLog}) {
		t.Fatalf("changed %v", out.Changed)
	}
	if got := r.l.Current().AuditLog().GetBucket().GetName(); got != "example-b-audit" {
		t.Fatalf("bucket %q", got)
	}
	if d, _ := r.l.Current().Document(KindAuditLog); d.Seq != 2 {
		t.Fatalf("seq %d", d.Seq)
	}
	r.reload(t, Unchanged)
	if n := len(r.told); n != 2 || r.told[1].Result != Applied {
		t.Fatalf("the host was told %+v", r.told)
	}
}

// A document with a member besides kind, seq and payload is refused, and so is one that carries a signature in the old form.
//
// verifies: REQ-AUDIT-278
func TestADocumentWithAnUnknownMemberIsRefused(t *testing.T) {
	r := newReloadCase(t)
	for name, doc := range map[string]map[string]any{
		"a signatures member": {"kind": "AuditLog", "seq": 2, "payload": one(auditLogItem()), "signatures": []any{}},
		"a kid member":        {"kind": "AuditLog", "seq": 2, "payload": one(auditLogItem()), "kid": "example"},
	} {
		r.c.raw(KindAuditLog, mustJSON(t, doc))
		if out := r.reload(t, Rejected); !invalidField("document")(out.Err) {
			t.Fatalf("%s: err %v, want the document refused", name, out.Err)
		}
	}
	// A signed document of the old form is no plain document either.
	r.c.raw(KindAuditLog, mustJSON(t, map[string]any{"payload": "eyJkZWZhdWx0Ijp7fX0", "signatures": []any{}}))
	if out := r.reload(t, Rejected); !invalidField("document")(out.Err) {
		t.Fatalf("a signed document: err %v, want the document refused", out.Err)
	}
}

// A document that names another kind than the one asked for is refused, so that a document put at the wrong name is never read as
// another kind.
//
// verifies: REQ-AUDIT-278
func TestADocumentOfTheWrongKindIsRefused(t *testing.T) {
	r := newReloadCase(t)
	r.c.putAs(KindAuditCatalogue, KindAuditLog, 2, one(catalogueItem()))
	if out := r.reload(t, Rejected); !invalidField("document")(out.Err) {
		t.Fatalf("err %v, want the document refused", out.Err)
	}
}

// A payload that does not fit its kind is refused, and the set in force stays.
//
// verifies: REQ-AUDIT-278
func TestAMalformedPayloadIsRefused(t *testing.T) {
	r := newReloadCase(t)
	good := r.l.Current()
	al := auditLogItem()
	delete(al, "bucket")
	r.c.put(KindAuditLog, 2, one(al))
	if out := r.reload(t, Rejected); !invalidField("bucket")(out.Err) {
		t.Fatalf("err %v, want the bucket refused", out.Err)
	}
	r.c.raw(KindAuditLog, plain(t, KindAuditLog, 3, []byte(`["not an object of items"]`)))
	if out := r.reload(t, Rejected); !errors.As(out.Err, new(*Invalid)) {
		t.Fatalf("err %v, want the payload refused", out.Err)
	}
	if r.l.Current() != good {
		t.Fatal("a refused document changed the set")
	}
}

// verifies: REQ-AUDIT-210
func TestTheSequenceMustNotGoBack(t *testing.T) {
	r := newReloadCase(t)
	r.c.put(KindAuditLog, 5, one(auditLogItem()))
	r.reload(t, Applied)

	r.c.put(KindAuditLog, 4, one(auditLogItem()))
	if out := r.reload(t, Rejected); !errors.Is(out.Err, ErrOlder) {
		t.Fatalf("an older seq: %v", out.Err)
	}
	al := auditLogItem()
	al["bucket"].(map[string]any)["name"] = "example-b-audit"
	r.c.put(KindAuditLog, 5, one(al))
	if out := r.reload(t, Rejected); !errors.Is(out.Err, ErrConflict) {
		t.Fatalf("the same seq with another payload: %v", out.Err)
	}
	r.c.put(KindAuditLog, 5, one(auditLogItem())) // the same seq and payload, written again
	r.reload(t, Unchanged)
}

// A reload that is refused keeps the last good set, and the documents of a pass are applied together or not at all.
//
// verifies: REQ-AUDIT-211
func TestAFailedReloadKeepsTheLastGoodSet(t *testing.T) {
	r := newReloadCase(t)
	good := r.l.Current()

	// A newer good catalogue and a bad AuditLog in the same pass: neither is applied.
	cat := catalogueItem()
	cat["release"] = "1.5.0"
	r.c.put(KindAuditCatalogue, 2, one(cat))
	al := auditLogItem()
	al["bucket"].(map[string]any)["lock_mode"] = "strict"
	r.c.put(KindAuditLog, 2, one(al))
	if out := r.reload(t, Rejected); !invalidField("bucket.lock_mode")(out.Err) {
		t.Fatalf("err %v", out.Err)
	}
	if r.l.Current() != good || r.l.Current().AuditCatalogue().GetRelease() != "1.4.0" {
		t.Fatal("a refused pass changed the set")
	}

	// The host's own check refuses a set.
	r.c.put(KindAuditLog, 3, one(auditLogItem()))
	r.l.opts.Check = func(s *Set) error {
		if s.AuditCatalogue().GetRelease() == "1.5.0" {
			return errors.New("a schema does not compile")
		}
		return nil
	}
	r.reload(t, Rejected)
	r.l.opts.Check = nil

	// Once both are good, both are applied together.
	out := r.reload(t, Applied)
	if !slices.Equal(out.Changed, []Kind{KindAuditLog, KindAuditCatalogue}) || r.l.Current().AuditCatalogue().GetRelease() != "1.5.0" {
		t.Fatalf("changed %v", out.Changed)
	}
}

// downSource is a source whose reads fail.
type downSource struct {
	sourcev1alpha1connect.UnimplementedSourceServiceHandler
	inner sourcev1alpha1connect.SourceServiceClient
	mu    sync.Mutex
	down  bool
}

func (d *downSource) Read(ctx context.Context, req *connect.Request[sourcev1alpha1.ReadRequest]) (*connect.Response[sourcev1alpha1.ReadResponse], error) {
	d.mu.Lock()
	down := d.down
	d.mu.Unlock()
	if down {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("down"))
	}
	return d.inner.Read(ctx, req)
}

func (d *downSource) Capabilities(context.Context, *connect.Request[sourcev1alpha1.CapabilitiesRequest]) (*connect.Response[sourcev1alpha1.CapabilitiesResponse], error) {
	return connect.NewResponse(&sourcev1alpha1.CapabilitiesResponse{Watch: sourcev1alpha1.Watch_POLL}), nil
}

func TestAnUnavailableSourceKeepsTheLastGoodSet(t *testing.T) {
	c := newConfigDir(t)
	c.writerSet()
	opts := c.options()
	ds := &downSource{inner: opts.Source}
	hc, stop := socket.InProcess(sourcev1alpha1connect.NewSourceServiceHandler(ds))
	t.Cleanup(stop)
	opts.Source = sourcev1alpha1connect.NewSourceServiceClient(hc, "http://source")
	l := c.load(opts)
	good := l.Current()

	ds.mu.Lock()
	ds.down = true
	ds.mu.Unlock()
	c.put(KindAuditLog, 2, one(auditLogItem()))
	if out := l.Reload(context.Background()); out.Result != Unavailable || connect.CodeOf(out.Err) != connect.CodeUnavailable {
		t.Fatalf("Reload = %+v", out)
	}
	if l.Current() != good {
		t.Fatal("an unavailable source changed the set")
	}
	ds.mu.Lock()
	ds.down = false
	ds.mu.Unlock()
	if out := l.Reload(context.Background()); out.Result != Applied {
		t.Fatalf("Reload = %+v", out)
	}
}

func TestWitnessesMustNameALogOfTheAuditLog(t *testing.T) {
	c := newConfigDir(t)
	c.writerSet()
	c.put(KindAuditWitnesses, 1, map[string]any{"audit/other": witnessesItem()})
	opts := c.options()
	opts.Kinds = []Kind{KindAuditLog, KindAuditWitnesses}
	var iv *Invalid
	if _, err := New(context.Background(), opts); !errors.As(err, &iv) || iv.Kind != KindAuditWitnesses || iv.Item != "audit/other" {
		t.Fatalf("New: %v", err)
	}
}

func TestOptionsAreChecked(t *testing.T) {
	c := newConfigDir(t)
	c.writerSet()
	good := c.options()
	cases := map[string]func(o *Options){
		"no source":                      func(o *Options) { o.Source = nil },
		"an unknown kind":                func(o *Options) { o.Kinds = []Kind{"Boundary"} },
		"a kind twice":                   func(o *Options) { o.Kinds = []Kind{KindMeter, KindMeter} },
		"an optional kind not asked for": func(o *Options) { o.Optional = []Kind{KindMeter} },
		"AuditLog with no project":       func(o *Options) { o.Project = "" },
		"AuditLog with no scope":         func(o *Options) { o.Scope = "" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			o := good
			change(&o)
			if l, err := New(context.Background(), o); l != nil || err == nil {
				t.Fatalf("New = %v, %v", l, err)
			}
		})
	}
}

func TestTheSourceIsExactlyOne(t *testing.T) {
	cases := map[string]SourceOptions{
		"neither": {},
		"both":    {ConfigDir: t.TempDir(), AppConfig: "example-app/example-env"},
	}
	for name, o := range cases {
		if _, _, err := OpenSource(o); !errors.Is(err, ErrSource) {
			t.Errorf("%s: %v, want ErrSource", name, err)
		}
	}
	for _, v := range []string{"example-app", "/example-env", "example-app/", "a/b/c"} {
		if _, _, err := OpenSource(SourceOptions{AppConfig: v, AppConfigAPI: nil}); err == nil {
			t.Errorf("AppConfig %q was accepted", v)
		}
	}
	if _, _, err := OpenSource(SourceOptions{AppConfig: "example-app/example-env"}); err == nil {
		t.Error("an AppConfig source without a client was accepted")
	}
	if _, _, err := OpenSource(SourceOptions{ConfigDir: "/nonexistent/example"}); err == nil {
		t.Error("a missing directory was accepted")
	}
}

func TestRunFollowsTheDirectory(t *testing.T) {
	r := newReloadCase(t)
	r.l.opts.MinInterval = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.l.Run(ctx) }()

	cat := catalogueItem()
	cat["release"] = "1.6.0"
	r.c.put(KindAuditCatalogue, 2, one(cat))
	deadline := time.Now().Add(10 * time.Second)
	for r.l.Current().AuditCatalogue().GetRelease() != "1.6.0" {
		if time.Now().After(deadline) {
			t.Fatal("Run did not apply the new catalogue")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// An optional kind that the source does not serve is absent from the set, and a start does not need it; once it is served it is
// checked as any document, and once one is in force a pass that does not find it keeps the set in force.
//
// verifies: REQ-AUDIT-249
func TestAnOptionalKindMayBeAbsent(t *testing.T) {
	c := newConfigDir(t)
	c.writerSet()
	opts := c.options()
	opts.Kinds = []Kind{KindAuditLog, KindAuditCatalogue, KindMeter}
	opts.Optional = []Kind{KindMeter}
	l := c.load(opts)
	if _, ok := l.Current().Document(KindMeter); ok || l.Current().Meters() != nil {
		t.Fatal("an absent optional document is in the set")
	}
	if out := l.Reload(context.Background()); out.Result != Unchanged {
		t.Fatalf("a pass with the optional document still absent: %+v", out)
	}

	c.put(KindMeter, 1, map[string]any{"example.api.requests": meterItem("example.api.requests")})
	if out := l.Reload(context.Background()); out.Result != Applied {
		t.Fatalf("the optional document once served: %+v", out)
	}
	if _, ok := l.Current().Meters()["example.api.requests"]; !ok {
		t.Fatal("the served optional document is not in the set")
	}

	if err := os.Remove(filepath.Join(c.dir, KindMeter.Name()+".json")); err != nil {
		t.Fatal(err)
	}
	if out := l.Reload(context.Background()); out.Result != Unavailable {
		t.Fatalf("an optional document in force that is gone: %+v, want Unavailable", out)
	}
	if _, ok := l.Current().Meters()["example.api.requests"]; !ok {
		t.Fatal("the set in force lost its optional document")
	}

	// Without the option the kind is required.
	opts.Optional = nil
	c2 := newConfigDir(t)
	c2.writerSet()
	o2 := c2.options()
	o2.Kinds = opts.Kinds
	if l, err := New(context.Background(), o2); l != nil || err == nil {
		t.Fatal("a required kind that is not served started")
	}
}

// A line of an AuditErasure is never taken back: a newer document that lacks a tenant or a purpose of the one in force is refused, and
// the one in force stays. A tenant or a purpose more, and a corrected day, are taken.
//
// verifies: REQ-AUDIT-293
func TestAnErasureIsNeverTakenBack(t *testing.T) {
	c := newConfigDir(t)
	c.put(KindAuditErasure, 1, one(erasureItem()))
	opts := c.options()
	opts.Kinds, opts.Project = []Kind{KindAuditErasure}, ""
	l := c.load(opts)
	for name, tenants := range map[string][]any{
		"no tenant":      {},
		"a tenant less":  {map[string]any{"tenant": "tenant-1", "pseudonym": "2027-02-01"}},
		"a purpose less": {map[string]any{"tenant": "tenant-1", "pseudonym": "2027-02-01"}, map[string]any{"tenant": "tenant-2", "pseudonym": "2027-03-01"}},
		"another tenant in its place": {map[string]any{"tenant": "tenant-3", "pseudonym": "2027-02-01"},
			map[string]any{"tenant": "tenant-2", "pseudonym": "2027-03-01", "evidence": "2034-03-01"}},
	} {
		c.put(KindAuditErasure, 2, one(map[string]any{"scope": testScope, "tenants": tenants}))
		out := l.Reload(context.Background())
		var inv *Invalid
		if out.Result != Rejected || !errors.As(out.Err, &inv) || inv.Field != "tenants" {
			t.Errorf("%s: %+v", name, out)
		}
		if n := len(l.Current().AuditErasure().GetTenants()); n != 2 {
			t.Fatalf("%s: %d tenants in force, want the 2 of before", name, n)
		}
	}
	c.put(KindAuditErasure, 2, one(map[string]any{"scope": testScope, "tenants": []any{
		map[string]any{"tenant": "tenant-3", "pseudonym": "2028-01-01"},
		map[string]any{"tenant": "tenant-2", "pseudonym": "2027-03-02", "evidence": "2034-03-01"},
		map[string]any{"tenant": "tenant-1", "pseudonym": "2027-02-01", "evidence": "2034-02-01"},
	}}))
	if out := l.Reload(context.Background()); out.Result != Applied || len(l.Current().AuditErasure().GetTenants()) != 3 {
		t.Fatalf("a longer list: %+v", out)
	}
}

// verifies: REQ-AUDIT-293
func TestAnErasureIsOfTheHostsScope(t *testing.T) {
	c := newConfigDir(t)
	c.put(KindAuditErasure, 1, one(erasureItem()))
	opts := c.options()
	opts.Kinds = []Kind{KindAuditErasure}
	opts.Scope = "other"
	var inv *Invalid
	if _, err := New(context.Background(), opts); !errors.As(err, &inv) || inv.Field != "scope" {
		t.Fatalf("the list of another scope: %v", err)
	}
	opts.Scope = ""
	if _, err := New(context.Background(), opts); err == nil {
		t.Fatal("a host with no scope reads a list")
	}
}
