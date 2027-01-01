package writerd

import (
	"testing"

	audit "github.com/truvity/audit/emitter"
)

// REQ-AUDIT-340: the path of a refusal holds only names that the schema declares, positions in lists and `*` for a free name.
func TestThePathOfARefusalHoldsOnlyDeclaredNames(t *testing.T) {
	var base exampleCase
	for _, ex := range exampleCases(t) {
		base = ex
		break
	}
	defs := `{"$defs":{` +
		`"limits":{"type":"object","maxProperties":4,"additionalProperties":{"type":"integer"}},` +
		`"item":{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"}}}}}`
	doc := `{"type":"object","properties":{"unmapped":{"type":"object","maxProperties":4,` +
		`"additionalProperties":{"type":"object","properties":{"count":{"type":"integer"}}},` +
		`"properties":{"example":{"type":"object","additionalProperties":false,"properties":{` +
		`"approver":{"type":"string"},` +
		`"labels":{"type":"object","maxProperties":4,"additionalProperties":{"type":"object","properties":{"count":{"type":"integer"}}}},` +
		`"mixed":{"type":"object","maxProperties":4,"properties":{"count":{"type":"integer"}},"additionalProperties":{"type":"integer"}},` +
		`"limits":{"$ref":"defs.schema.json#/$defs/limits"},` +
		`"items":{"type":"array","maxItems":4,"items":{"$ref":"defs.schema.json#/$defs/item"}},` +
		`"both":{"type":"object","allOf":[{"properties":{"first":{"type":"string"}}}],` +
		`"if":{"required":["first"]},"then":{"properties":{"second":{"type":"string"}}}},` +
		`"tags":{"type":"object","maxProperties":4,"propertyNames":{"pattern":"^[a-z]+$"}},` +
		`"open":{"type":"object","required":["must"]}` +
		`}}}}}}`
	files := map[string]string{audit.DefsName: defs, base.Action + ".schema.json": doc}
	s, err := audit.ParseSchemas(files)
	if err != nil {
		t.Fatal(err)
	}
	c := checker{scope: "dev", project: testProject, actions: catalogue{base.Action: {}}, schemas: s, declared: audit.DeclaredOf(files),
		workloadEmitters: map[string]struct{}{exampleGate: {}}}

	type object = map[string]any
	example := func(member string, v any) object { return object{"example": object{member: v}} }
	for name, tc := range map[string]struct {
		unmapped object
		path     string
	}{
		"a declared nested name":               {example("approver", int64(7)), "unmapped.example.approver"},
		"a free name":                          {example("labels", object{"private": "x"}), "unmapped.example.labels.*"},
		"nothing after a free name":            {example("labels", object{"private": object{"count": "x"}}), "unmapped.example.labels.*"},
		"a free name under a declared object":  {object{"private": "x"}, "unmapped.*"},
		"a free name that reads as a position": {example("labels", object{"12": "x"}), "unmapped.example.labels.*"},
		"a free name that reads as a path":     {example("labels", object{"approver/private": "x"}), "unmapped.example.labels.*"},
		"a free name beside declared ones":     {example("mixed", object{"private": "x"}), "unmapped.example.mixed.*"},
		"a declared name beside free ones":     {example("mixed", object{"count": "x"}), "unmapped.example.mixed.count"},
		"a free name through a reference":      {example("limits", object{"private": "x"}), "unmapped.example.limits.*"},
		"a position and a referenced name":     {example("items", []any{object{"name": "a"}, object{"name": int64(1)}}), "unmapped.example.items.1.name"},
		"an unknown member of a list element":  {example("items", []any{object{"private": "x"}}), "unmapped.example.items.0"},
		"a name declared under allOf":          {example("both", object{"first": int64(1)}), "unmapped.example.both.first"},
		"a name declared under then":           {example("both", object{"first": "a", "second": int64(1)}), "unmapped.example.both.second"},
		"an unknown member of a closed object": {object{"example": object{"private": "x"}}, "unmapped.example"},
		// The library gives the place of such a failure inside the name, not in the record, so nothing is said.
		"a member name that fails propertyNames": {example("tags", object{"Private": "x"}), "record"},
		"a required member missing":              {example("open", object{"private": "x"}), "unmapped.example.open"},
	} {
		t.Run(name, func(t *testing.T) {
			v, err := parseStrict([]byte(base.Expected))
			if err != nil {
				t.Fatal(err)
			}
			v.(object)["unmapped"] = tc.unmapped
			_, rej := c.check(base.UID, base.Actor, canonical(t, v.(object)))
			if rej == nil || rej.Reason != reasonSchema || rej.Path != tc.path {
				t.Fatalf("rejection = %v, want schema at %s", rej, tc.path)
			}
		})
	}
}

// A path that the schema documents and the record cannot account for is "record".
func TestAPathThatCannotBeToldIsTheRecord(t *testing.T) {
	record := map[string]any{"a": []any{"x"}, "b": "x"}
	d := audit.DeclaredOf(map[string]string{"k.schema.json": `{"properties":{"a":{"items":{}},"b":{},"c":{}}}`})
	for name, tc := range map[string]struct {
		d    audit.Declared
		doc  string
		path string
	}{
		"no documents":                {nil, "k.schema.json", "/b"},
		"no such document":            {d, "other.schema.json", "/b"},
		"no path":                     {d, "k.schema.json", "/"},
		"a member the record lacks":   {d, "k.schema.json", "/c"},
		"a position beyond the list":  {d, "k.schema.json", "/a/1"},
		"a name where the list is":    {d, "k.schema.json", "/a/x"},
		"a step below a plain member": {d, "k.schema.json", "/b/x"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.d.Path(tc.doc, record, &audit.SchemaError{Path: tc.path}); got != "record" {
				t.Fatalf("path = %q, want record", got)
			}
		})
	}
}
