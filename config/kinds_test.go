package config

import (
	"errors"
	"strings"
	"testing"
)

// payloadCase changes a valid payload and names the field the decoder must refuse ("" for a rule of the whole document or item).
type payloadCase struct {
	name   string
	change func(p map[string]any)
	field  string
}

func runPayloadCases(t *testing.T, kind Kind, valid func() map[string]any, cases []payloadCase) {
	t.Helper()
	if _, err := decode(kind, mustJSON(t, valid())); err != nil {
		t.Fatalf("the valid payload: %v", err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := valid()
			tc.change(p)
			_, err := decode(kind, mustJSON(t, p))
			var iv *Invalid
			if !errors.As(err, &iv) || iv.Kind != kind || iv.Field != tc.field {
				t.Fatalf("decode: %v, want the field %q refused", err, tc.field)
			}
		})
	}
}

func alOf(p map[string]any) map[string]any { return p[DefaultItem].(map[string]any) }
func logOf(p map[string]any, i int) map[string]any {
	return alOf(p)["logs"].([]any)[i].(map[string]any)
}

func TestAuditLogPayloads(t *testing.T) {
	valid := func() map[string]any { return one(auditLogItem()) }
	runPayloadCases(t, KindAuditLog, valid, []payloadCase{
		{"a second item", func(p map[string]any) { p["other"] = auditLogItem() }, ""},
		{"an item that is not default", func(p map[string]any) { p["main"] = p[DefaultItem]; delete(p, DefaultItem) }, ""},
		{"an unknown member", func(p map[string]any) { alOf(p)["tenant"] = "x" }, ""},
		{"a camelCase member", func(p map[string]any) {
			b := alOf(p)["bucket"].(map[string]any)
			b["lockMode"] = b["lock_mode"]
			delete(b, "lock_mode")
		}, ""},
		{"no project", func(p map[string]any) { delete(alOf(p), "project") }, "project"},
		{"a project with a slash", func(p map[string]any) { alOf(p)["project"] = "a/b" }, "project"},
		{"no scope", func(p map[string]any) { delete(alOf(p), "scope") }, "scope"},
		{"no bucket", func(p map[string]any) { delete(alOf(p), "bucket") }, "bucket"},
		{"no lock mode", func(p map[string]any) { delete(alOf(p)["bucket"].(map[string]any), "lock_mode") }, "bucket.lock_mode"},
		{"another lock mode", func(p map[string]any) { alOf(p)["bucket"].(map[string]any)["lock_mode"] = "governance" }, "bucket.lock_mode"},
		{"another bucket guard", func(p map[string]any) { alOf(p)["bucket"].(map[string]any)["bucket_guard"] = "warn" }, "bucket.bucket_guard"},
		{"a role twice", func(p map[string]any) {
			alOf(p)["bucket"].(map[string]any)["breakglass_roles"] = []string{"r", "r"}
		}, "bucket.breakglass_roles[1]"},
		{"no driver", func(p map[string]any) { delete(alOf(p)["bucket"].(map[string]any), "driver") }, "bucket.driver"},
		{"no logs", func(p map[string]any) { alOf(p)["logs"] = []any{} }, "logs"},
		{"another log kind", func(p map[string]any) { logOf(p, 0)["kind"] = "security" }, "logs[0].kind"},
		{"a log declared twice", func(p map[string]any) { logOf(p, 1)["kind"] = "audit"; logOf(p, 1)["origin"] = logOf(p, 0)["origin"] }, "logs[1]"},
		{"an origin of another project", func(p map[string]any) { logOf(p, 0)["origin"] = "audit.example.com/dev/example-b/audit/main" }, "logs[0].origin"},
		{"an origin of another log", func(p map[string]any) { logOf(p, 0)["origin"] = "audit.example.com/dev/example-a/usage/main" }, "logs[0].origin"},
		{"an origin with no host", func(p map[string]any) { logOf(p, 0)["origin"] = "/dev/example-a/audit/main" }, "logs[0].origin"},
		{"an origin with a path in its host", func(p map[string]any) { logOf(p, 0)["origin"] = "a/b/dev/example-a/audit/main" }, "logs[0].origin"},
		{"another floors", func(p map[string]any) { logOf(p, 0)["floors"] = "warn" }, "logs[0].floors"},
		{"a tier of age zero", func(p map[string]any) {
			logOf(p, 0)["tiers"] = []any{map[string]any{"storage_class": "GLACIER_IR"}}
		}, "logs[0].tiers[0].after_days"},
		{"tiers out of order", func(p map[string]any) {
			logOf(p, 0)["tiers"] = []any{
				map[string]any{"after_days": 90, "storage_class": "DEEP_ARCHIVE"},
				map[string]any{"after_days": 30, "storage_class": "GLACIER_IR"},
			}
		}, "logs[0].tiers[1].after_days"},
		{"a tier with no class", func(p map[string]any) {
			logOf(p, 0)["tiers"] = []any{map[string]any{"after_days": 30}}
		}, "logs[0].tiers[0].storage_class"},
		{"a profile twice", func(p map[string]any) { logOf(p, 0)["profiles"] = []string{"dora", "dora"} }, "logs[0].profiles[1]"},
		{"no products", func(p map[string]any) { delete(alOf(p), "products") }, "products"},
		{"an empty list of products", func(p map[string]any) { alOf(p)["products"] = []string{} }, "products"},
		{"a product that is not the project", func(p map[string]any) { alOf(p)["products"] = []string{"example-b"} }, "products"},
		{"a second product", func(p map[string]any) { alOf(p)["products"] = []string{testProject, "example-b"} }, "products"},
		{"the project twice", func(p map[string]any) { alOf(p)["products"] = []string{testProject, testProject} }, "products"},
		{"a negative retention", func(p map[string]any) { logOf(p, 0)["retention_days"] = -1 }, ""},
	})
}

func TestAuditLogDefaults(t *testing.T) {
	p := one(auditLogItem())
	b := alOf(p)["bucket"].(map[string]any)
	delete(b, "bucket_guard")
	delete(b, "breakglass_roles")
	l := logOf(p, 0)
	for _, k := range []string{"floors", "tiers", "profiles", "retention_days"} {
		delete(l, k)
	}
	v, err := decodeAuditLog(mustJSON(t, p))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	// What is absent stays absent: the reader of a field applies its default (floors enforce, bucket_guard report), so the
	// document shows only what was declared.
	if got := v.GetLogs()[0]; got.GetFloors() != "" || got.GetRetentionDays() != 0 || v.GetBucket().GetBucketGuard() != "" {
		t.Fatalf("decoded %v", v)
	}
}

func catOf(p map[string]any) map[string]any { return p[DefaultItem].(map[string]any) }

func TestAuditCataloguePayloads(t *testing.T) {
	valid := func() map[string]any { return one(catalogueItem()) }
	schema := func(name, json string) map[string]any { return map[string]any{"name": name, "json": json} }
	runPayloadCases(t, KindAuditCatalogue, valid, []payloadCase{
		{"an item that is not default", func(p map[string]any) { p["v1"] = p[DefaultItem]; delete(p, DefaultItem) }, ""},
		{"a table member, not yet in the kind", func(p map[string]any) { catOf(p)["table"] = map[string]any{} }, ""},
		{"a release with a v", func(p map[string]any) { catOf(p)["release"] = "v1.4.0" }, "release"},
		{"no policy", func(p map[string]any) { delete(catOf(p), "policy") }, "policy"},
		{"no actions", func(p map[string]any) { catOf(p)["actions"] = []string{} }, "actions"},
		{"a one-word action", func(p map[string]any) { catOf(p)["actions"] = []string{"create"} }, "actions[0]"},
		{"an action with a hyphen at the start of a word", func(p map[string]any) { catOf(p)["actions"] = []string{"-url.link.create"} }, "actions[0]"},
		{"an action with a hyphen at the end of a word", func(p map[string]any) { catOf(p)["actions"] = []string{"url-.link.create"} }, "actions[0]"},
		{"an action with two hyphens", func(p map[string]any) { catOf(p)["actions"] = []string{"url--shortener.link.create"} }, "actions[0]"},
		{"an action with a hyphen after a dot", func(p map[string]any) { catOf(p)["actions"] = []string{"url.-link.create"} }, "actions[0]"},
		{"an action with an upper-case letter", func(p map[string]any) { catOf(p)["actions"] = []string{"Url-shortener.link.create"} }, "actions[0]"},
		{"an action twice", func(p map[string]any) {
			catOf(p)["actions"] = []string{"example.thing.create", "example.thing.create"}
		}, "actions[1]"},
		{"an action without its schema", func(p map[string]any) {
			catOf(p)["actions"] = []string{"example.thing.create", "example.thing.delete", "example.thing.read"}
		}, "actions[2]"},
		{"a schema without its action", func(p map[string]any) {
			catOf(p)["schemas"] = append(catOf(p)["schemas"].([]any), schema("example.thing.read.schema.json", "{}"))
		}, "schemas[3].name"},
		{"no shared definitions", func(p map[string]any) { catOf(p)["schemas"] = catOf(p)["schemas"].([]any)[1:] }, "schemas"},
		{"a schema twice", func(p map[string]any) {
			catOf(p)["schemas"] = append(catOf(p)["schemas"].([]any), schema("defs.schema.json", "{}"))
		}, "schemas[3].name"},
		{"a schema that is not a JSON object", func(p map[string]any) {
			catOf(p)["schemas"].([]any)[1] = schema("example.thing.create.schema.json", "[1]")
		}, "schemas[1].json"},
		{"a schema that is not JSON", func(p map[string]any) {
			catOf(p)["schemas"].([]any)[1] = schema("example.thing.create.schema.json", "{")
		}, "schemas[1].json"},
		{"meters of an action the catalogue lacks", func(p map[string]any) {
			catOf(p)["action_meters"] = []any{meters("example.thing.read", "example.api.requests")}
		}, "action_meters[0].action"},
		{"the meters of an action twice", func(p map[string]any) {
			catOf(p)["action_meters"] = []any{meters("example.thing.create", "example.api.requests"), meters("example.thing.create", "example.storage.bytes")}
		}, "action_meters[1].action"},
		{"an action with no meter", func(p map[string]any) {
			catOf(p)["action_meters"] = []any{meters("example.thing.create")}
		}, "action_meters[0].meters"},
		{"a meter twice", func(p map[string]any) {
			catOf(p)["action_meters"] = []any{meters("example.thing.create", "example.api.requests", "example.api.requests")}
		}, "action_meters[0].meters[1]"},
		{"a meter that is no name", func(p map[string]any) {
			catOf(p)["action_meters"] = []any{meters("example.thing.create", "example api")}
		}, "action_meters[0].meters[0]"},
		{"an unknown member of action_meters", func(p map[string]any) {
			am := meters("example.thing.create", "example.api.requests")
			am["unit"] = "requests"
			catOf(p)["action_meters"] = []any{am}
		}, ""},
	})
	item := catalogueItem()
	item["action_meters"] = []any{meters("example.thing.create", "example.api.requests", "example.storage.bytes")}
	v, err := decodeAuditCatalogue(mustJSON(t, one(item)))
	if err != nil {
		t.Fatalf("a catalogue with the meters of an action: %v", err)
	}
	if am := v.GetActionMeters(); len(am) != 1 || am[0].GetAction() != "example.thing.create" || len(am[0].GetMeters()) != 2 {
		t.Fatalf("decoded %v", am)
	}
}

// meters is one entry of action_meters.
func meters(action string, names ...string) map[string]any {
	return map[string]any{"action": action, "meters": append([]string{}, names...)}
}

func TestAuditWitnessesPayloads(t *testing.T) {
	valid := func() map[string]any {
		return map[string]any{"audit/main": witnessesItem(), "usage/main": witnessesItem()}
	}
	w := func(p map[string]any) map[string]any { return p["audit/main"].(map[string]any) }
	wt := func(p map[string]any) map[string]any { return w(p)["witnesses"].([]any)[0].(map[string]any) }
	runPayloadCases(t, KindAuditWitnesses, valid, []payloadCase{
		{"an id that is no log", func(p map[string]any) { p["main"] = witnessesItem() }, ""},
		{"an id of another kind", func(p map[string]any) { p["security/main"] = witnessesItem() }, ""},
		{"another driver", func(p map[string]any) { wt(p)["driver"] = "notary" }, "witnesses[0].driver"},
		{"no verifier key", func(p map[string]any) { delete(wt(p), "verifier_key") }, "witnesses[0].verifier_key"},
		{"a verifier key with no id", func(p map[string]any) { wt(p)["verifier_key"] = "witness.example.com+AhEiM0RVZneImaq7zN3u/w==" }, "witnesses[0].verifier_key"},
		{"a verifier key with an upper-case id", func(p map[string]any) {
			wt(p)["verifier_key"] = strings.Replace(verifierKey, "0a1b2c3d", "0A1B2C3D", 1)
		}, "witnesses[0].verifier_key"},
		{"a verifier key that is not base64", func(p map[string]any) { wt(p)["verifier_key"] = "witness.example.com+0a1b2c3d+!!" }, "witnesses[0].verifier_key"},
		{"a witness twice", func(p map[string]any) {
			w(p)["witnesses"] = append(w(p)["witnesses"].([]any), wt(p))
		}, "witnesses[1].verifier_key"},
		{"no address", func(p map[string]any) { delete(wt(p), "address") }, "witnesses[0].address"},
		{"an address that is no URL", func(p map[string]any) { wt(p)["address"] = "witness.example.com" }, "witnesses[0].address"},
		{"none with a key", func(p map[string]any) { wt(p)["driver"] = "none" }, "witnesses[0]"},
		{"more required than cosigners", func(p map[string]any) { w(p)["required"] = 2 }, "required"},
		{"required with only none", func(p map[string]any) {
			w(p)["witnesses"] = []any{map[string]any{"driver": "none"}}
		}, "required"},
	})
	if _, err := decodeAuditWitnesses(mustJSON(t, map[string]any{"audit/main": map[string]any{"witnesses": []any{map[string]any{"driver": "none"}}}})); err != nil {
		t.Fatalf("a log with the witness none and nothing required: %v", err)
	}
}

func TestMeterPayloads(t *testing.T) {
	valid := func() map[string]any {
		g := meterItem("example.storage.bytes")
		g["kind"], g["combine"], g["unit"] = "gauge", "avg", "bytes"
		return map[string]any{"example.api.requests": meterItem("example.api.requests"), "example.storage.bytes": g}
	}
	m := func(p map[string]any) map[string]any { return p["example.api.requests"].(map[string]any) }
	g := func(p map[string]any) map[string]any { return p["example.storage.bytes"].(map[string]any) }
	runPayloadCases(t, KindMeter, valid, []payloadCase{
		{"a name that is not the id", func(p map[string]any) { m(p)["name"] = "example.api.calls" }, "name"},
		{"an upper-case unit", func(p map[string]any) { m(p)["unit"] = "Requests" }, "unit"},
		{"no unit", func(p map[string]any) { delete(m(p), "unit") }, "unit"},
		{"another kind", func(p map[string]any) { m(p)["kind"] = "delta" }, "kind"},
		{"a count that combines", func(p map[string]any) { m(p)["combine"] = "max" }, "combine"},
		{"a gauge that does not combine", func(p map[string]any) { delete(g(p), "combine") }, "combine"},
		{"a gauge that sums", func(p map[string]any) { g(p)["combine"] = "sum" }, "combine"},
		{"another outcome", func(p map[string]any) { m(p)["outcomes"] = []string{"refused"} }, "outcomes[0]"},
		{"an outcome twice", func(p map[string]any) { m(p)["outcomes"] = []string{"success", "success"} }, "outcomes[1]"},
		{"an unknown member", func(p map[string]any) { m(p)["price"] = 1 }, ""},
	})
	v, err := decodeMeters(mustJSON(t, map[string]any{"example.api.attempts": map[string]any{
		"name": "example.api.attempts", "unit": "requests", "kind": "count", "outcomes": []string{"success", "failure"}, "retired": true,
	}}))
	if err != nil {
		t.Fatal(err)
	}
	if a := v["example.api.attempts"]; len(a.GetOutcomes()) != 2 || !a.GetRetired() {
		t.Fatalf("decoded %v", a)
	}
}

func TestAPayloadIsAnObjectOfItems(t *testing.T) {
	for _, p := range []string{`[]`, `"x"`, `{"default":{}} {}`, `{"default":{},"default":{}}`, `{"default":[]}`, `{"default":1}`} {
		if _, err := decode(KindAuditLog, []byte(p)); err == nil {
			t.Errorf("%s was accepted", p)
		} else if strings.Contains(err.Error(), "x") && p == `"x"` {
			t.Errorf("the error quotes the document: %v", err)
		}
	}
}

// An action of a product whose name has a hyphen fits, as the emitter's table accepts it, and so does a metered one.
func TestAnActionMayHoldAHyphenInsideAWord(t *testing.T) {
	for _, a := range []string{"url-shortener.link.create", "url-shortener.short-link.create", "a-b-c.d_e-f.g9"} {
		cat := catalogueItem()
		cat["actions"] = []string{a}
		cat["schemas"] = []any{
			map[string]any{"name": "defs.schema.json", "json": `{"$defs":{}}`},
			map[string]any{"name": a + ".schema.json", "json": `{"type":"object"}`},
		}
		cat["action_meters"] = []any{map[string]any{"action": a, "meters": []string{"example.api.requests"}}}
		if _, err := decodeAuditCatalogue(mustJSON(t, one(cat))); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
}

// erasureItem is a valid AuditErasure item: a tenant whose pseudonym keys are erased, and one whose evidence keys are erased as well.
func erasureItem() map[string]any {
	return map[string]any{"scope": testScope, "tenants": []any{
		map[string]any{"tenant": "tenant-1", "pseudonym": "2027-02-01"},
		map[string]any{"tenant": "tenant-2", "pseudonym": "2027-03-01", "evidence": "2034-03-01"},
	}}
}

// verifies: REQ-AUDIT-293
func TestAuditErasurePayloads(t *testing.T) {
	first := func(p map[string]any) map[string]any {
		return p[DefaultItem].(map[string]any)["tenants"].([]any)[0].(map[string]any)
	}
	runPayloadCases(t, KindAuditErasure, func() map[string]any { return one(erasureItem()) }, []payloadCase{
		{"no scope", func(p map[string]any) { delete(p[DefaultItem].(map[string]any), "scope") }, "scope"},
		{"no tenant", func(p map[string]any) { delete(first(p), "tenant") }, "tenants[0].tenant"},
		{"the scope's own", func(p map[string]any) { first(p)["tenant"] = "-" }, "tenants[0].tenant"},
		{"a tenant of an upper case", func(p map[string]any) { first(p)["tenant"] = "Tenant-1" }, "tenants[0].tenant"},
		{"a tenant of two parts", func(p map[string]any) { first(p)["tenant"] = "a/b" }, "tenants[0].tenant"},
		{"a tenant twice", func(p map[string]any) { first(p)["tenant"] = "tenant-2" }, "tenants[1].tenant"},
		{"no purpose", func(p map[string]any) { delete(first(p), "pseudonym") }, "tenants[0].pseudonym"},
		{"evidence alone", func(p map[string]any) { delete(first(p), "pseudonym"); first(p)["evidence"] = "2034-02-01" }, "tenants[0].pseudonym"},
		{"a day that is none", func(p map[string]any) { first(p)["pseudonym"] = "2027-02-30" }, "tenants[0].pseudonym"},
		{"a time", func(p map[string]any) { first(p)["evidence"] = "2034-02-01T00:00:00Z" }, "tenants[0].evidence"},
		{"an unknown member", func(p map[string]any) { first(p)["log"] = "2027-02-01" }, ""},
		{"another item", func(p map[string]any) { p["other"] = erasureItem() }, ""},
	})
	if e, err := decodeAuditErasure(mustJSON(t, one(map[string]any{"scope": testScope}))); err != nil || len(e.GetTenants()) != 0 {
		t.Fatalf("a list of nobody: %v, %v", e, err)
	}
}
