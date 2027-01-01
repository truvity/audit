//! The path of a refusal for a schema. A member name of a record is shown only when the schema of the action declares it
//! under `properties`: where a schema allows free names, a name is data of the record. The keywords walked here are those
//! of the catalogue's policy (`policy.rs`). The Go package does the same, and `vectors/schema-path-vectors.json` holds both
//! to it.

use serde_json::{Map, Value};

/// Stands in a path for a member name that the schema does not declare.
const FREE_NAME: &str = "*";
/// The one form of `$ref` that the policy allows.
const REF_PREFIX: &str = "defs.schema.json#/$defs/";
/// How far references and combinators are followed; the policy allows less.
const MAX_REF_DEPTH: usize = 32;
const MAX_PATH: usize = 128;
const RECORD_PATH: &str = "record";

type Schemas<'a> = Vec<&'a Map<String, Value>>;

/// The dotted path of the member of `record` at the JSON pointer `pointer`, where it failed the schema `schema` with the
/// shared definitions `defs`: the names that the schema declares, the positions in lists, and `*` for the first member that
/// the schema does not name, where the path ends. It is `record` when the path cannot be told.
pub(crate) fn path(schema: &Value, defs: Option<&Value>, record: &Value, pointer: &str) -> String {
    let Some(segments) = pointer.strip_prefix('/').filter(|p| !p.is_empty()) else {
        return RECORD_PATH.into();
    };
    let mut schemas = Vec::new();
    apply(defs, &mut schemas, Some(schema), 0);
    let mut value = record;
    let mut out: Vec<String> = Vec::new();
    for segment in segments.split('/') {
        let seg = segment.replace("~1", "/").replace("~0", "~");
        let mut next = Vec::new();
        match value {
            Value::Array(a) => {
                let Some(member) = seg.parse::<usize>().ok().and_then(|i| a.get(i)) else {
                    return RECORD_PATH.into();
                };
                value = member;
                for s in &schemas {
                    apply(defs, &mut next, s.get("items"), 0);
                }
            }
            Value::Object(o) => {
                if !schemas.iter().any(|s| property(s, &seg).is_some()) {
                    out.push(FREE_NAME.into());
                    return join(&out);
                }
                let Some(member) = o.get(&seg).filter(|_| plain_name(&seg)) else {
                    return RECORD_PATH.into();
                };
                value = member;
                for s in &schemas {
                    let declared = property(s, &seg).or_else(|| s.get("additionalProperties"));
                    apply(defs, &mut next, declared, 0);
                }
            }
            _ => return RECORD_PATH.into(),
        }
        out.push(seg);
        schemas = next;
    }
    join(&out)
}

fn property<'a>(schema: &'a Map<String, Value>, name: &str) -> Option<&'a Value> {
    schema.get("properties")?.as_object()?.get(name)
}

/// Appends to `out` the schema `s` and every schema that it applies to the same value: its `$ref`, `allOf`, `anyOf`, `if`
/// and `then`.
fn apply<'a>(defs: Option<&'a Value>, out: &mut Schemas<'a>, s: Option<&'a Value>, depth: usize) {
    let Some(m) = s.and_then(Value::as_object) else {
        return;
    };
    if depth > MAX_REF_DEPTH {
        return;
    }
    out.push(m);
    if let Some(name) = m
        .get("$ref")
        .and_then(Value::as_str)
        .and_then(|r| r.strip_prefix(REF_PREFIX))
    {
        let referred = defs.and_then(|d| d.get("$defs")).and_then(|d| d.get(name));
        apply(defs, out, referred, depth + 1);
    }
    for keyword in ["allOf", "anyOf"] {
        for e in m
            .get(keyword)
            .and_then(Value::as_array)
            .into_iter()
            .flatten()
        {
            apply(defs, out, Some(e), depth + 1);
        }
    }
    for keyword in ["if", "then"] {
        apply(defs, out, m.get(keyword), depth + 1);
    }
}

/// Whether a declared name can stand in a dotted path.
fn plain_name(s: &str) -> bool {
    !s.is_empty()
        && s.bytes()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, b'_' | b'.' | b'-'))
}

fn join(parts: &[String]) -> String {
    let p = parts.join(".");
    if p.len() <= MAX_PATH {
        p
    } else {
        RECORD_PATH.into()
    }
}
