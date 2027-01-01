#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The forms of names, and the sender name, against `vectors/name-vectors.json`, which the Go package reads too.

use std::sync::Arc;

use connectrpc::ConnectError;
use connectrpc::error::ErrorCode;
use serde_json::Value;

use crate::names::{valid_action_name, valid_product, valid_scope, valid_tenant};
use crate::record::validate_event;
use crate::table::{Activity, DEFS_NAME, Row, Table};
use crate::tests::{arr, parse, refusal_of};
use crate::{Action, Config, Emitter, Event, LostState, Status, sender_name};

const NAMES: &str = include_str!("../vectors/name-vectors.json");
const SEMVER: &str = include_str!("../vectors/semver-vectors.json");

/// A string of a vector, or `{"$repeat": "a", "times": n}` for n copies.
fn word(v: &Value) -> String {
    v.as_str().map_or_else(
        || {
            v["$repeat"]
                .as_str()
                .unwrap()
                .repeat(usize::try_from(v["times"].as_u64().unwrap()).unwrap())
        },
        str::to_owned,
    )
}

fn words(file: &str, group: &str, list: &str) -> Vec<String> {
    let f = parse(file);
    let v = if group.is_empty() { &f } else { &f[group] };
    let out: Vec<String> = arr(v, list).iter().map(word).collect();
    assert!(!out.is_empty(), "{group}.{list}: no cases");
    out
}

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

static SCHEMAS: &[(&str, &str)] = &[
    (DEFS_NAME, "{}"),
    ("key.sign.schema.json", r#"{"type":"object"}"#),
];

fn config() -> Config {
    Config {
        product: "example".into(),
        release: "0.0.0-dev".into(),
        scope: "dev".into(),
        component: "key".into(),
        table: Arc::new(Table::new(ROWS, SCHEMAS).unwrap()),
        transport_socket: "/nonexistent/emit.sock".into(),
        pseudonyms: None,
        correlation: None,
        now: None,
    }
}

fn sign(tenant: &str) -> Event {
    Event {
        action: Action {
            name: "key.sign".into(),
            class_uid: 6003,
            activity_id: 99,
            activity_name: "Sign".into(),
        },
        status: Status::Success,
        tenant: tenant.into(),
        caller: "signer".into(),
        operation: "Sign".into(),
        ..Event::default()
    }
}

/// Checks the code, the reason and the path of a refusal, that its message says the form, and that it does not hold the
/// value.
fn refused(err: &ConnectError, reason: &str, path: &str, form: &str, value: &str) {
    assert_eq!(err.code, ErrorCode::InvalidArgument, "{path} {value:?}");
    assert_eq!(
        refusal_of(err),
        (reason.to_owned(), path.to_owned()),
        "{value:?}"
    );
    // An empty value is refused as missing, before its form.
    if !value.is_empty() {
        let message = err.message.as_deref().unwrap_or("");
        assert!(message.contains(form), "{message:?} does not say {form:?}");
        // A short value can be a part of any sentence.
        assert!(value.len() <= 8 || !message.contains(value), "{message}");
    }
}

fn refused_new(cfg: Config, reason: &str, path: &str, form: &str, value: &str) {
    let err = Emitter::new(cfg)
        .err()
        .unwrap_or_else(|| panic!("{path} {value:?} accepted"));
    refused(&err, reason, path, form, value);
}

/// verifies: REQ-AUDIT-300, REQ-AUDIT-306
#[test]
fn new_refuses_a_release_that_is_not_a_semantic_version() {
    for release in words(SEMVER, "", "accept") {
        Emitter::new(Config {
            release: release.clone(),
            ..config()
        })
        .unwrap_or_else(|e| panic!("{release:?} refused: {e}"));
    }
    for release in words(SEMVER, "", "reject") {
        let cfg = Config {
            release: release.clone(),
            ..config()
        };
        refused_new(cfg, "schema", "release", "semantic version", &release);
    }
}

/// verifies: REQ-AUDIT-301, REQ-AUDIT-306
#[test]
fn new_refuses_a_product_that_no_project_can_be_named() {
    for product in words(NAMES, "product", "accept") {
        assert!(valid_product(&product), "{product:?}");
        Emitter::new(Config {
            product: product.clone(),
            ..config()
        })
        .unwrap_or_else(|e| panic!("{product:?} refused: {e}"));
    }
    let mut rejected = words(NAMES, "product", "reject_by_documents");
    rejected.extend(words(NAMES, "product", "reject_by_writer"));
    for product in rejected {
        let cfg = Config {
            product: product.clone(),
            ..config()
        };
        refused_new(
            cfg,
            "schema",
            "product",
            "product must be 1 to 64",
            &product,
        );
    }
}

/// verifies: REQ-AUDIT-302, REQ-AUDIT-306
#[test]
fn new_refuses_a_scope_that_no_log_can_have() {
    for scope in words(NAMES, "scope", "accept") {
        assert!(valid_scope(&scope), "{scope:?}");
        Emitter::new(Config {
            scope: scope.clone(),
            ..config()
        })
        .unwrap_or_else(|e| panic!("{scope:?} refused: {e}"));
    }
    for scope in words(NAMES, "scope", "reject") {
        let cfg = Config {
            scope: scope.clone(),
            ..config()
        };
        refused_new(cfg, "schema", "scope", "scope must be 1 to 64", &scope);
    }
}

/// verifies: REQ-AUDIT-303, REQ-AUDIT-306
#[test]
fn new_refuses_a_sender_name_above_its_bound() {
    let f = parse(NAMES);
    assert_eq!(f["sender"]["max_bytes"], 255);
    for c in arr(&f["sender"], "cases") {
        let (component, scope) = (word(&c["component"]), word(&c["scope"]));
        let cfg = Config {
            component: component.clone(),
            scope: scope.clone(),
            ..config()
        };
        if c["ok"].as_bool().unwrap() {
            let bytes = sender_name(&component, &scope).len();
            Emitter::new(cfg).unwrap_or_else(|e| panic!("{bytes} bytes refused: {e}"));
        } else {
            refused_new(cfg, "bound", "component", "at most 255 bytes", &component);
        }
    }
}

/// verifies: REQ-AUDIT-299
#[tokio::test]
async fn the_sender_name_is_the_actor_of_the_record() {
    assert_eq!(sender_name("billing", "prod"), "billing@prod");
    let e = Emitter::new(Config {
        component: "signer".into(),
        scope: "Prod".into(),
        ..config()
    })
    .unwrap();
    let (rec, _) = e.record(sign("")).await.unwrap();
    let v: Value = serde_json::from_slice(&rec).unwrap();
    assert_eq!(e.sender_name(), "signer@Prod");
    assert_eq!(v["actor"]["user"]["uid"], e.sender_name().as_str());
}

/// verifies: REQ-AUDIT-304, REQ-AUDIT-306
#[test]
fn a_table_refuses_an_action_name_no_catalogue_can_hold() {
    let table = |name: &str| {
        let name: &'static str = String::leak(name.to_owned());
        let rows = Vec::leak(vec![Row { name, ..ROWS[0] }]);
        let file: &'static str = String::leak(format!("{name}.schema.json"));
        let docs = Vec::leak(vec![(DEFS_NAME, "{}"), (file, r#"{"type":"object"}"#)]);
        Table::new(rows, docs)
    };
    for name in words(NAMES, "action", "accept") {
        assert!(valid_action_name(&name), "{name:?}");
        assert!(table(&name).is_ok(), "{name:?} refused");
    }
    for name in words(NAMES, "action", "reject") {
        let Err(e) = table(&name) else {
            panic!("{name:?} accepted");
        };
        assert!(
            e.contains("the action name of row 0 must be two or more lower-case words"),
            "{e}"
        );
        assert!(name.len() <= 2 || !e.contains(&name), "{e}");
    }
}

/// verifies: REQ-AUDIT-305, REQ-AUDIT-306
#[tokio::test]
async fn a_call_refuses_a_tenant_that_is_not_a_tenant_id() {
    let e = Emitter::new(config()).unwrap();
    for tenant in words(NAMES, "tenant", "accept") {
        assert!(valid_tenant(&tenant), "{tenant:?}");
        e.message(sign(&tenant))
            .await
            .unwrap_or_else(|err| panic!("{tenant:?} refused: {err}"));
    }
    let form = "tenant must be empty or a tenant id";
    for tenant in words(NAMES, "tenant", "reject") {
        let checked = validate_event(&sign(&tenant), "example").unwrap_err();
        refused(&checked, "schema", "tenant", form, &tenant);
        // The socket is not there: a refusal comes before it is dialled.
        for err in [
            e.message(sign(&tenant)).await.unwrap_err(),
            e.emit(sign(&tenant)).await.unwrap_err(),
            e.emit_required(sign(&tenant)).await.unwrap_err(),
            e.emit_blocking(sign(&tenant)).await.unwrap_err(),
        ] {
            refused(&err, "schema", "tenant", form, &tenant);
        }
        let mut ev = sign("acme");
        ev.subject = Some(crate::Subject {
            tenant: tenant.clone(),
            kind: "user".into(),
            value: "someone".into(),
            pseudonym: String::new(),
        });
        let err = validate_event(&ev, "example").unwrap_err();
        refused(&err, "schema", "subject.tenant", form, &tenant);
    }
    for tenant in words(NAMES, "tenant", "accept") {
        let mut ev = sign("acme");
        ev.subject = Some(crate::Subject {
            tenant,
            kind: "user".into(),
            value: "someone".into(),
            pseudonym: String::new(),
        });
        validate_event(&ev, "example").unwrap();
    }
}

/// verifies: REQ-AUDIT-307
#[test]
fn a_loss_of_a_tenant_that_is_not_a_tenant_id_is_the_operators() {
    let mut st = LostState::default();
    for (at, tenant) in ["ACME", "-", "a b"].into_iter().enumerate() {
        st.record_loss(tenant, i64::try_from(at).unwrap(), "p");
    }
    assert_eq!(st.by_tenant.len(), 1);
    assert_eq!(st.by_tenant[""].total, 3);
}

/// `send_message` takes the bytes of a message that was stored earlier as they are: it does not hold their tenant to the
/// form of a call, so that an outbox can be emptied.
///
/// verifies: REQ-AUDIT-305
#[tokio::test]
async fn send_message_does_not_check_the_tenant_of_a_stored_message() {
    let e = Emitter::new(config()).unwrap();
    let (payload, id) = e.message(sign("acme")).await.unwrap();
    let text = String::from_utf8(payload).unwrap();
    let stored = text.replacen(r#""tenant_uid":"acme""#, r#""tenant_uid":"Acme""#, 1);
    assert_ne!(stored, text, "the record names no tenant");
    e.check_message(&id, stored.as_bytes()).unwrap();
}
