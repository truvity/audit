#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The release of an event and a caller's count of lost facts (record 0052). The vectors of `caller_lost` are those the Go
//! package passes too.

use std::sync::Arc;

use connectrpc::error::ErrorCode;
use serde_json::Value;

use crate::occurred_tests::{Keys, Sent, emitter, event};
use crate::tests::{arr, parse, refusal_of, text};
use crate::{
    Activity, CallerLost, Config, DEFS_NAME, Emitter, Event, Row, STRING_MAX, Table, split_payload,
};

const CALLER_LOST: &str = include_str!("../vectors/caller-lost-vectors.json");
const SEMVER: &str = include_str!("../vectors/semver-vectors.json");

fn release_event(release: &str) -> Event {
    let mut ev = event("", None);
    ev.release = release.into();
    ev
}

fn caller_lost_of(v: &Value) -> CallerLost {
    CallerLost {
        process: text(v, "process").into(),
        total: v["total"].as_i64().unwrap(),
        since: v["since"].as_i64().unwrap(),
    }
}

fn caller_lost_event(v: &Value) -> Event {
    let mut ev = event("", None);
    ev.caller_lost = Some(caller_lost_of(v));
    ev
}

fn version_of(payload: &[u8]) -> String {
    let (rec, _) = split_payload(payload).unwrap();
    let v: Value = serde_json::from_slice(rec).unwrap();
    text(&v["metadata"]["product"], "version").into()
}

fn config(release: &str) -> Config {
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
    Config {
        product: "example".into(),
        release: release.into(),
        scope: "dev".into(),
        component: "key".into(),
        table: Arc::new(Table::new(ROWS, SCHEMAS).unwrap()),
        transport_socket: "/nonexistent/emit.sock".into(),
        pseudonyms: None,
        correlation: Some(|| None),
        now: None,
    }
}

#[tokio::test]
async fn an_event_may_name_its_release() {
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let e = emitter(&sent, &keys);
    for (release, want) in [("", "0.0.0-test"), ("2.3.4", "2.3.4")] {
        let (payload, _) = e.message(release_event(release)).await.unwrap();
        assert_eq!(version_of(&payload), want);
    }
}

#[tokio::test]
async fn the_release_of_an_event_is_a_semantic_version() {
    let f = parse(SEMVER);
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let e = emitter(&sent, &keys);
    for s in arr(&f, "accept") {
        let s = s.as_str().unwrap();
        e.record(release_event(s)).await.expect(s);
    }
    let asked = keys.epochs().len();
    let long = format!("1.0.0-{}", "a".repeat(STRING_MAX));
    let mut bad: Vec<(&str, &str)> = arr(&f, "reject")
        .iter()
        .filter_map(Value::as_str)
        .filter(|s| !s.is_empty())
        .map(|s| (s, "schema"))
        .collect();
    bad.push((&long, "bound"));
    for (s, reason) in bad {
        let err = e.emit_required(release_event(s)).await.expect_err(s);
        assert_eq!(err.code, ErrorCode::InvalidArgument, "{s}");
        assert_eq!(refusal_of(&err), (reason.into(), "release".into()), "{s}");
    }
    assert!(sent.reqs().is_empty() && keys.epochs().len() == asked);
}

#[tokio::test]
async fn an_emitter_without_a_release() {
    let refused = |err: connectrpc::ConnectError| {
        assert_eq!(err.code, ErrorCode::InvalidArgument);
        assert_eq!(refusal_of(&err), ("schema".into(), "release".into()));
    };
    refused(Emitter::new(config("")).err().unwrap());
    refused(Emitter::new_without_release(config("1.0.0")).err().unwrap());
    let e = Emitter::new_without_release(config("")).unwrap();
    let mut ev = release_event("");
    ev.subject = None;
    refused(e.record(ev.clone()).await.unwrap_err());
    refused(e.message(ev.clone()).await.unwrap_err());
    ev.release = "2.3.4".into();
    let (payload, _) = e.message(ev).await.unwrap();
    assert_eq!(version_of(&payload), "2.3.4");
}

#[tokio::test]
async fn the_caller_lost_of_an_event_vectors() {
    let f = parse(CALLER_LOST);
    assert!(!arr(&f, "cases").is_empty());
    for c in arr(&f, "cases") {
        let name = text(c, "name");
        let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
        let res = emitter(&sent, &keys)
            .emit_required(caller_lost_event(&c["caller_lost"]))
            .await;
        if c["ok"].as_bool().unwrap() {
            res.expect(name);
            assert_eq!(sent.reqs().len(), 1, "{name}");
            continue;
        }
        let err = res.expect_err(name);
        assert_eq!(err.code, ErrorCode::InvalidArgument, "{name}");
        assert_eq!(
            refusal_of(&err),
            (
                text(c, "reason").into(),
                format!("caller_lost.{}", text(c, "path"))
            ),
            "{name}"
        );
        assert!(sent.reqs().is_empty(), "{name}");
    }
}

/// The record holds the count beside `lost`, byte for byte as in the Go package, and the release of the event. A message
/// that is built to be stored takes none.
#[tokio::test]
async fn the_record_carries_the_caller_lost() {
    let f = parse(CALLER_LOST);
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let e = emitter(&sent, &keys);
    let row = &f["row"];
    let mut ev = caller_lost_event(&row["caller_lost"]);
    ev.subject = None;
    ev.release = text(row, "release").into();
    ev.message_id = Some(text(&f, "message_id").into());
    // The clock of the test emitter is that of the vectors of `occurred_at`, which the id of the row is held to.
    let (rec, _) = e.record(ev.clone()).await.unwrap();
    assert_eq!(std::str::from_utf8(&rec).unwrap(), text(row, "record"));
    let err = e.message(ev).await.unwrap_err();
    assert_eq!(err.code, ErrorCode::FailedPrecondition);
    assert_eq!(refusal_of(&err), ("call".into(), "caller_lost".into()));
}

#[tokio::test]
async fn the_product_object_may_not_carry_caller_lost() {
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let mut ev = event("", None);
    ev.product_object.insert("caller_lost".into(), "x".into());
    let err = emitter(&sent, &keys).record(ev).await.unwrap_err();
    assert_eq!(
        refusal_of(&err),
        ("schema".into(), "unmapped.example.caller_lost".into())
    );
}

/// A closed schema that does not name `caller_lost` takes a record with a caller's count, alone or beside a member of the
/// product's own, so that no catalogue is made again; and a validator holds any other value to the form.
#[tokio::test]
async fn a_closed_schema_takes_the_caller_lost() {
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
        (
            "key.sign.schema.json",
            r#"{"type":"object","additionalProperties":false,"properties":{"activity_id":{},"activity_name":{},"actor":{},"api":{},"category_uid":{},"class_uid":{},"metadata":{},"severity_id":{},"src_endpoint":{},"status_id":{},"time":{},"type_uid":{},"unmapped":{"type":"object","additionalProperties":false,"properties":{"example":{"type":"object","additionalProperties":false,"properties":{"purpose":{"type":"string"}}}}}}}"#,
        ),
    ];
    let table = Table::new(ROWS, SCHEMAS).unwrap();
    let f = parse(CALLER_LOST);
    let uid = text(&f, "message_id");
    let check = |object: String| {
        table.validate(
            format!(
                r#"{{"metadata":{{"event_code":"key.sign","product":{{"name":"example"}},"uid":"{uid}"}},"unmapped":{{"example":{object}}}}}"#
            )
            .as_bytes(),
        )
    };
    let refused = |name: &str, v: &Value| {
        let err = check(format!(r#"{{"caller_lost":{v}}}"#)).expect_err(name);
        assert_eq!(
            refusal_of(&err),
            ("schema".into(), "unmapped.example.caller_lost".into()),
            "{name}"
        );
    };
    for c in arr(&f, "cases") {
        let v = &c["caller_lost"];
        if c["ok"].as_bool().unwrap() {
            check(format!(r#"{{"caller_lost":{v}}}"#)).unwrap();
            check(format!(r#"{{"caller_lost":{v},"purpose":"signing"}}"#)).unwrap();
            assert!(check(format!(r#"{{"caller_lost":{v},"other":"x"}}"#)).is_err());
        } else {
            refused(text(c, "name"), v);
        }
    }
    // The emitter itself sends such a record.
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let e = emitter(&sent, &keys).with_table(Arc::new(Table::new(ROWS, SCHEMAS).unwrap()));
    let mut ev = caller_lost_event(&f["row"]["caller_lost"]);
    ev.subject = None;
    e.emit_required(ev.clone()).await.unwrap();
    ev.product_object.insert("purpose".into(), "signing".into());
    e.emit_required(ev.clone()).await.unwrap();
    ev.product_object.insert("other".into(), "x".into());
    assert!(e.emit_required(ev).await.is_err());
    assert_eq!(sent.reqs().len(), 2);
    for c in arr(&f, "malformed") {
        let (name, v) = (text(c, "name"), &c["value"]);
        // A float is no record at all: the profile refuses it before the member is looked at.
        if v["total"].is_f64() {
            let err = check(format!(r#"{{"caller_lost":{v}}}"#)).expect_err(name);
            assert_eq!(
                refusal_of(&err),
                ("schema".into(), "record".into()),
                "{name}"
            );
            continue;
        }
        refused(name, v);
    }
}
