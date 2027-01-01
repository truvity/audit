#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The action table: what it refuses, with an example table of one action, and the policy of the schema documents of a
//! catalogue against the shared vectors of `vectors/` that the Go package reads too. A product tests its own table with its
//! own vectors.

use std::sync::Arc;

use serde_json::Value;

use crate::record::{RecordInput, build_record, validate_event};
use crate::table::{Activity, DEFS_NAME, Row, Table};
use crate::tests::{arr, parse, refusal_of, text};
use crate::{Action, Event, LostNote, Status};

/// The rows of the example table: one action of API Activity.
static ROWS: &[Row] = &[Row {
    name: "key.sign",
    component: "key",
    class: 6003,
    activities: &[Activity {
        id: 99,
        name: "Sign",
    }],
    outcomes: &[1],
    meters: &[],
}];

/// The schemas of the example table, in the shape a generator makes: the record's product object is closed, and the note
/// of lost facts is allowed in it. The member `issuer`, of the type `ident`, is optional: it is the member of record 0038 that
/// names the issuer that verified a workload caller.
static SCHEMAS: &[(&str, &str)] = &[
    (
        DEFS_NAME,
        r#"{"$schema":"https://json-schema.org/draft/2020-12/schema","$defs":{"ident":{"type":"string","pattern":"^[A-Za-z0-9._:/+=@~*-]{1,256}$"},"word":{"type":"string","pattern":"^[a-z][a-z0-9_.-]{0,63}$"},"lost":{"type":"object","additionalProperties":false,"required":["process","since","total"],"properties":{"process":{"type":"string","pattern":"^[0-9a-f]{16}$"},"since":{"type":"integer","minimum":0,"maximum":9007199254740991},"total":{"type":"integer","minimum":1,"maximum":9007199254740991}}}}}"#,
    ),
    (
        "key.sign.schema.json",
        r#"{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","required":["metadata"],"properties":{"metadata":{"type":"object","required":["event_code"],"properties":{"event_code":{"const":"key.sign"}}},"unmapped":{"type":"object","additionalProperties":false,"properties":{"example":{"type":"object","additionalProperties":false,"properties":{"key_id":{"$ref":"defs.schema.json#/$defs/word"},"issuer":{"$ref":"defs.schema.json#/$defs/ident"},"lost":{"$ref":"defs.schema.json#/$defs/lost"}}}}}}}"#,
    ),
];

pub(crate) fn example_table() -> Arc<Table> {
    Arc::new(Table::new(ROWS, SCHEMAS).unwrap())
}

fn sign() -> Event {
    Event {
        caller: "signer".into(),
        operation: "Sign".into(),
        action: Action {
            name: "key.sign".into(),
            class_uid: 6003,
            activity_id: 99,
            activity_name: "Sign".into(),
        },
        status: Status::Success,
        ..Event::default()
    }
}

/// verifies: REQ-AUDIT-022
#[test]
fn the_table_refuses_an_action_that_is_not_one_of_its_rows() {
    let t = example_table();
    t.check_action(&sign().action).unwrap();
    for (name, a) in [
        (
            "a name that is no row",
            Action {
                name: "key.open".into(),
                activity_name: "Open".into(),
                ..sign().action
            },
        ),
        (
            "another class",
            Action {
                class_uid: 3004,
                ..sign().action
            },
        ),
        (
            "another activity",
            Action {
                activity_id: 1,
                activity_name: String::new(),
                ..sign().action
            },
        ),
        (
            "another activity name",
            Action {
                activity_name: "Open".into(),
                ..sign().action
            },
        ),
    ] {
        let e = t.check_action(&a).expect_err(name);
        assert_eq!(refusal_of(&e).0, "schema", "{name}");
    }
}

/// verifies: REQ-AUDIT-099
#[test]
fn the_table_refuses_a_record_whose_member_is_not_in_the_row_and_names_no_value() {
    let t = example_table();
    let good = serde_json::json!({
        "metadata": {"event_code": "key.sign"},
        "unmapped": {"example": {"key_id": "k1"}},
    });
    t.validate(good.to_string().as_bytes()).unwrap();
    let mut rec = good.clone();
    rec["unmapped"] = serde_json::json!({"example": {"a_secret_value": "x"}});
    let e = t.validate(rec.to_string().as_bytes()).unwrap_err();
    let (reason, path) = refusal_of(&e);
    assert_eq!(reason, "schema");
    assert_eq!(path, "unmapped.example");
    assert!(!e.to_string().contains("\"x\""), "{e}");
    assert!(!e.to_string().contains("a_secret_value"), "{e}");
    let mut other = good;
    other["unmapped"] = serde_json::json!({"other": {"key_id": "k1"}});
    let e = t.validate(other.to_string().as_bytes()).unwrap_err();
    assert_eq!(refusal_of(&e).0, "schema");
}

/// A table refuses an action that is twice among its rows and an action with no schema.
#[test]
fn a_table_needs_one_row_and_one_schema_for_each_action() {
    static TWICE: &[Row] = &[ROWS[0], ROWS[0]];
    assert!(Table::new(TWICE, SCHEMAS).is_err());
    static NO_SCHEMA: &[(&str, &str)] = &[(DEFS_NAME, "{}")];
    assert!(Table::new(ROWS, NO_SCHEMA).is_err());
    static NO_DEFS: &[(&str, &str)] = &[("key.sign.schema.json", "{}")];
    assert!(Table::new(ROWS, NO_DEFS).is_err());
}

/// verifies: REQ-AUDIT-022
///
/// The emitter refuses an unknown action as an action, before it builds a record, and not as a record that fails its
/// schema: the path of the refusal is `action`.
#[tokio::test]
async fn the_emitter_refuses_an_unknown_action_by_name() {
    let e = crate::Emitter::new(crate::Config {
        product: "example".into(),
        release: "0.0.0-test".into(),
        scope: "dev".into(),
        component: "key".into(),
        table: example_table(),
        transport_socket: "/nonexistent/emit.sock".into(),
        pseudonyms: None,
        correlation: None,
        now: None,
    })
    .unwrap();
    let mut ev = sign();
    ev.action.name = "key.open".into();
    let err = e.record(ev).await.unwrap_err();
    let (reason, path) = refusal_of(&err);
    assert_eq!((reason.as_str(), path.as_str()), ("schema", "action"));
}

const POLICY: &str = include_str!("../vectors/schema-policy-vectors.json");
const SEMVER: &str = include_str!("../vectors/semver-vectors.json");

/// verifies: REQ-AUDIT-149
///
/// The policy of the schema documents of an `AuditCatalogue`, on the corpus the Go package reads too: the closed keywords, the
/// references to the shared definitions only, patterns RE2 and Rust read alike, bounded depth and size. A document the policy
/// takes also compiles.
#[test]
fn the_policy_of_the_catalogue_schemas_gives_the_verdicts_of_the_shared_vectors() {
    let f = parse(POLICY);
    assert!(
        arr(&f, "cases").len() >= 50,
        "the vector file lost its cases"
    );
    for c in arr(&f, "cases") {
        let docs: Vec<(String, String)> = c["docs"]
            .as_object()
            .unwrap()
            .iter()
            .map(|(k, v)| (k.clone(), v.as_str().unwrap().to_owned()))
            .collect();
        let ok = c["ok"].as_bool().unwrap();
        let verdict = crate::check_documents(&docs);
        assert_eq!(verdict.is_ok(), ok, "{}: {verdict:?}", text(c, "name"));
        if ok {
            assert!(crate::check_policy(&docs).is_ok(), "{}", text(c, "name"));
        }
    }
}

/// verifies: REQ-AUDIT-149
#[test]
fn the_releases_of_the_shared_vectors() {
    let f = parse(SEMVER);
    assert!(arr(&f, "accept").len() >= 10 && arr(&f, "reject").len() >= 20);
    for s in arr(&f, "accept") {
        assert!(crate::valid_release(s.as_str().unwrap()), "{s} refused");
    }
    for s in arr(&f, "reject") {
        assert!(!crate::valid_release(s.as_str().unwrap()), "{s} taken");
    }
}

/// verifies: REQ-AUDIT-149
///
/// The patterns the policy takes mean the same in both engines: each accepted pattern matches and refuses the strings of the
/// corpus, here through the engine the Rust library uses (and the `regex` crate), in Go through RE2.
#[test]
fn accepted_patterns_match_as_the_corpus_says() {
    let f = parse(POLICY);
    assert!(
        arr(&f, "matches").len() >= 8,
        "the vector file lost its matches"
    );
    for m in arr(&f, "matches") {
        let p = text(m, "pattern");
        let docs = vec![
            (
                crate::DEFS_NAME.to_owned(),
                r#"{"$schema":"https://json-schema.org/draft/2020-12/schema"}"#.to_owned(),
            ),
            (
                "x.a.schema.json".to_owned(),
                serde_json::json!({"$schema":"https://json-schema.org/draft/2020-12/schema","properties":{"a":{"type":"string","pattern":p}}}).to_string(),
            ),
        ];
        crate::check_documents(&docs).unwrap_or_else(|e| panic!("{p}: refused by the policy: {e}"));
        let v =
            jsonschema::validator_for(&serde_json::json!({"type":"string","pattern":p})).unwrap();
        let re = regex::Regex::new(p).unwrap();
        for (key, want) in [("yes", true), ("no", false)] {
            for s in arr(m, key) {
                let s = s.as_str().unwrap();
                assert_eq!(
                    v.is_valid(&serde_json::json!(s)),
                    want,
                    "{p} on {s:?} (the library)"
                );
                assert_eq!(re.is_match(s), want, "{p} on {s:?} (the regex crate)");
            }
        }
    }
}

fn corpus_docs(c: &Value) -> Vec<(String, String)> {
    c["docs"]
        .as_object()
        .unwrap()
        .iter()
        .map(|(k, v)| (k.clone(), v.as_str().unwrap().to_owned()))
        .collect()
}

/// verifies: REQ-AUDIT-149
///
/// The policy is linear: every case of the corpus is checked in well under a second, the pathological ones included (a check
/// that walked every duplicate reference did not finish in a minute).
#[test]
fn the_policy_is_fast_on_every_case_of_the_corpus() {
    let f = parse(POLICY);
    let start = std::time::Instant::now();
    for c in arr(&f, "cases") {
        let t0 = std::time::Instant::now();
        let _ = crate::check_policy(&corpus_docs(c));
        assert!(
            t0.elapsed() < std::time::Duration::from_millis(500),
            "{}: {:?}",
            text(c, "name"),
            t0.elapsed()
        );
    }
    assert!(
        start.elapsed() < std::time::Duration::from_secs(3),
        "{:?}",
        start.elapsed()
    );
}

/// The record of an event of the example table, as the emitter builds it.
fn record_of(ev: &Event) -> Vec<u8> {
    build_record(&RecordInput {
        product: "example",
        component: "key",
        scope: "dev",
        release: "0.0.0-test",
        uid: "01950000-0000-7000-8000-000000000001",
        time_ms: 1_793_750_400_000,
        correlation: None,
        pseudonym: None,
        ev,
        lost: LostNote::default(),
    })
    .unwrap()
}

/// verifies: REQ-AUDIT-090, REQ-AUDIT-099
///
/// A verified workload caller (record 0038) is the actor of the record: its canonical name in clear, type 4, and the issuer that
/// verified it is an optional member of the product object. The member is present, absent or malformed; a malformed one is
/// refused with the path of the member and never its value. The transport's name of the peer stays `src_endpoint.name`.
#[test]
fn a_verified_workload_caller_is_the_actor_and_the_issuer_is_an_optional_member() {
    const NAME: &str = "spiffe://example.org/k8s/prod/ns/billing/sa/api";
    let t = example_table();
    let object = |issuer: Option<Value>| {
        let mut m = serde_json::Map::new();
        m.insert("key_id".into(), "k1".into());
        if let Some(i) = issuer {
            m.insert("issuer".into(), i);
        }
        m
    };
    for issuer in [Some(Value::from("https://issuer.example/oidc")), None] {
        let mut ev = sign();
        ev.verified_caller = NAME.into();
        ev.product_object = object(issuer.clone());
        validate_event(&ev, "example").unwrap();
        let rec = record_of(&ev);
        t.validate(&rec).unwrap();
        let v: Value = serde_json::from_slice(&rec).unwrap();
        assert_eq!(v["actor"]["user"]["uid"], NAME);
        assert_eq!(v["actor"]["user"]["type_id"], 4);
        assert_eq!(v["src_endpoint"]["name"], "signer");
        assert_eq!(v["unmapped"]["example"].get("issuer").cloned(), issuer);
    }
    // Without a verified caller the actor is the component.
    let v: Value = serde_json::from_slice(&record_of(&sign())).unwrap();
    assert_eq!(v["actor"]["user"]["uid"], "key@dev");
    assert_eq!(v["actor"]["user"]["type_id"], 3);
    // A malformed issuer is refused by the schema, with the path of the member and no value.
    for bad in [
        Value::from("an issuer"),
        Value::from(""),
        Value::from("a".repeat(257)),
        Value::from(7),
    ] {
        let mut ev = sign();
        ev.verified_caller = NAME.into();
        let mut rec: Value = serde_json::from_slice(&record_of(&ev)).unwrap();
        rec["unmapped"] = serde_json::json!({"example": {"issuer": bad}});
        let e = t.validate(rec.to_string().as_bytes()).unwrap_err();
        let (reason, path) = refusal_of(&e);
        assert_eq!(reason, "schema");
        assert_eq!(path, "unmapped.example.issuer");
        assert!(!e.to_string().contains("an issuer"), "{e}");
    }
    // A verified caller that is not a canonical name is refused by the emitter, with the path of the actor and no value.
    for bad in [
        "p1.202611.AAAAAAAAAAAAAAAAAAAAAA",
        "key@dev",
        "alice@example.com",
        "spiffe://example.org/k8s/prod/ns/billing",
        "spiffe://example.org/k8s/prod/ns/*/sa/api",
    ] {
        let mut ev = sign();
        ev.verified_caller = bad.into();
        let e = validate_event(&ev, "example").unwrap_err();
        let (reason, path) = refusal_of(&e);
        assert_eq!(
            (reason.as_str(), path.as_str()),
            ("schema", "actor.user.uid")
        );
        assert!(
            !e.to_string().contains("AAAA") && !e.to_string().contains("alice"),
            "{e}"
        );
    }
}

/// verifies: REQ-AUDIT-090
///
/// A receiving gate's refusal of a caller it could not verify names no verified caller (record 0039): with `unverified_caller`
/// the actor is `unknown` with type 0, and `src_endpoint.name` and the status are the event's. The emitter takes it only on class
/// 6003 API Activity with [`Status::Failure`], and never beside a `verified_caller`; any other use is refused with the reason
/// `schema` and the path `actor.user.uid`. The zero value changes nothing: the actor is the component, or the verified caller.
#[test]
fn a_gates_refusal_of_an_unverified_caller_names_the_unknown_actor() {
    const NAME: &str = "spiffe://example.org/k8s/prod/ns/billing/sa/api";
    let refusal = |verified: &str| {
        let mut ev = sign();
        ev.status = Status::Failure;
        ev.status_code = "signature".into();
        ev.verified_caller = verified.into();
        ev
    };
    let actor = |ev: &Event| {
        validate_event(ev, "example").unwrap();
        let v: Value = serde_json::from_slice(&record_of(ev)).unwrap();
        assert_eq!(v["src_endpoint"]["name"], "signer");
        v["actor"]["user"].clone()
    };
    let mut ev = refusal("");
    ev.unverified_caller = true;
    assert_eq!(
        actor(&ev),
        serde_json::json!({"type_id": 0, "uid": "unknown"})
    );
    let v: Value = serde_json::from_slice(&record_of(&ev)).unwrap();
    assert_eq!(v["status_id"], 2);
    assert_eq!(v["class_uid"], 6003);
    // The zero value: the component on a failure and on a success, and the verified caller beside it.
    assert_eq!(
        actor(&refusal("")),
        serde_json::json!({"type_id": 3, "uid": "key@dev"})
    );
    assert_eq!(
        actor(&sign()),
        serde_json::json!({"type_id": 3, "uid": "key@dev"})
    );
    assert_eq!(
        actor(&refusal(NAME)),
        serde_json::json!({"type_id": 4, "uid": NAME})
    );
    // Refused: beside a verified caller, on a success, and on a class other than 6003.
    let other_class = |class_uid: u32, activity_id: u32| Event {
        action: Action {
            name: "session.signin".into(),
            class_uid,
            activity_id,
            activity_name: String::new(),
        },
        status: Status::Failure,
        status_code: "signature".into(),
        ..Event::default()
    };
    for (name, mut ev) in [
        ("beside a verified caller", refusal(NAME)),
        ("on a success", sign()),
        ("on class 3002", other_class(3002, 1)),
        ("on class 6002", other_class(6002, 3)),
    ] {
        // Without the flag each of them is taken.
        validate_event(&ev, "example").unwrap_or_else(|e| panic!("{name}: {e}"));
        ev.unverified_caller = true;
        let e = validate_event(&ev, "example").expect_err(name);
        let (reason, path) = refusal_of(&e);
        assert_eq!(
            (reason.as_str(), path.as_str()),
            ("schema", "actor.user.uid"),
            "{name}"
        );
        assert!(!e.to_string().contains("spiffe"), "{e}");
    }
}

const PATHS: &str = include_str!("../vectors/schema-path-vectors.json");

/// The path of a refusal for a schema holds only names that the schema declares, as the Go package and the writer do it.
///
/// verifies: REQ-AUDIT-343
#[test]
fn the_path_of_a_schema_refusal_holds_only_declared_names() {
    fn keep(s: String) -> &'static str {
        Box::leak(s.into_boxed_str())
    }
    let v = parse(PATHS);
    let action = keep(text(&v, "action").to_owned());
    let rows = Box::leak(Box::new([Row {
        name: action,
        ..ROWS[0]
    }]));
    let schemas = Box::leak(Box::new([
        (DEFS_NAME, keep(v["defs"].to_string())),
        (
            keep(format!("{action}.schema.json")),
            keep(v["schema"].to_string()),
        ),
    ]));
    let t = Table::new(rows, schemas).unwrap();
    for c in arr(&v, "cases") {
        let mut rec = c["record"].clone();
        rec["metadata"] = serde_json::json!({"event_code": action});
        let e = t.validate(rec.to_string().as_bytes()).expect_err("refused");
        let (reason, path) = refusal_of(&e);
        assert_eq!(
            (reason.as_str(), path.as_str()),
            ("schema", text(c, "path")),
            "{}",
            text(c, "name")
        );
    }
}
