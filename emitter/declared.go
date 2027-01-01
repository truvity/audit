package emitter

// The path of a refusal for a schema. A member name of a record is shown only when the schema of the action declares it under
// `properties`: where a schema allows free names, a name is data of the record (0030: a record may carry what must not be
// repeated). The keywords walked here are those of the catalogue's policy (policy.go). The emitter and the writer both take the
// path from here, the Rust crate does the same, and vectors/schema-path-vectors.json holds both to it.

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

const (
	// freeName stands in a path for a member name that the schema does not declare.
	freeName = "*"
	// refPrefix is the one form of $ref that the policy allows.
	refPrefix = DefsName + "#/$defs/"
	// maxRefDepth bounds how far references and combinators are followed; the policy allows less.
	maxRefDepth = 32
	maxPath     = 128
	recordPath  = "record"
)

// Declared is the schema documents of a catalogue as JSON values, by file name: the names that the path of a refusal may show.
// A nil Declared declares nothing.
type Declared map[string]any

// DeclaredOf reads the documents. They are the ones that ParseSchemas took; one that is not JSON declares nothing.
func DeclaredOf(files map[string]string) Declared {
	d := Declared{}
	for name, text := range files {
		var v any
		if json.Unmarshal([]byte(text), &v) == nil {
			d[name] = v
		}
	}
	return d
}

// Path is the dotted path of the member of record that failed the document doc: the names that the schema declares, the
// positions in lists, and "*" for the first member that the schema does not name, where the path ends. It is "record" when the
// path cannot be told. err is what Schemas.Validate returned, and record is the record as JSON values.
func (d Declared) Path(doc string, record any, err error) string {
	var se *SchemaError
	if !errors.As(err, &se) {
		return recordPath
	}
	root, ok := d[doc]
	if p := strings.TrimPrefix(se.Path, "/"); ok && p != "" {
		return d.walk(d.apply(nil, root, 0), record, strings.Split(p, "/"))
	}
	return recordPath
}

// walk follows the segments of a JSON pointer through the value and the schemas that apply to it.
func (d Declared) walk(schemas []map[string]any, value any, segments []string) string {
	var out []string
	for _, escaped := range segments {
		seg := strings.ReplaceAll(strings.ReplaceAll(escaped, "~1", "/"), "~0", "~")
		var next []map[string]any
		switch v := value.(type) {
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(v) {
				return recordPath
			}
			value = v[i]
			for _, s := range schemas {
				next = d.apply(next, s["items"], 0)
			}
		case map[string]any:
			named := slices.ContainsFunc(schemas, func(s map[string]any) bool {
				props, _ := s["properties"].(map[string]any)
				_, ok := props[seg]
				return ok
			})
			if !named {
				return joinPath(append(out, freeName))
			}
			member, ok := v[seg]
			if !ok || !plainName(seg) {
				return recordPath
			}
			value = member
			for _, s := range schemas {
				props, _ := s["properties"].(map[string]any)
				if p, ok := props[seg]; ok {
					next = d.apply(next, p, 0)
				} else {
					next = d.apply(next, s["additionalProperties"], 0)
				}
			}
		default:
			return recordPath
		}
		out = append(out, seg)
		schemas = next
	}
	return joinPath(out)
}

// apply appends to out the schema s and every schema that it applies to the same value: its $ref, allOf, anyOf, if and then.
func (d Declared) apply(out []map[string]any, s any, depth int) []map[string]any {
	m, ok := s.(map[string]any)
	if !ok || depth > maxRefDepth {
		return out
	}
	out = append(out, m)
	if ref, ok := m["$ref"].(string); ok {
		if name, ok := strings.CutPrefix(ref, refPrefix); ok {
			doc, _ := d[DefsName].(map[string]any)
			defs, _ := doc["$defs"].(map[string]any)
			out = d.apply(out, defs[name], depth+1)
		}
	}
	for _, k := range []string{"allOf", "anyOf"} {
		list, _ := m[k].([]any)
		for _, e := range list {
			out = d.apply(out, e, depth+1)
		}
	}
	for _, k := range []string{"if", "then"} {
		out = d.apply(out, m[k], depth+1)
	}
	return out
}

// plainName reports whether a declared name can stand in a dotted path.
func plainName(s string) bool {
	return s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") == ""
}

func joinPath(parts []string) string {
	if p := strings.Join(parts, "."); len(p) <= maxPath {
		return p
	}
	return recordPath
}
