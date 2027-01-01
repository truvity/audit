#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The shared vectors of `vectors/original-id-vectors.json` (record 0050), which the Go package passes too.

use std::sync::Arc;

use connectrpc::error::ErrorCode;
use serde_json::Value;

use crate::occurred_tests::{Keys, Sent, emitter, event};
use crate::tests::{arr, parse, refusal_of, text};
use crate::{DEFS_NAME, Event, Row, Table, Usage, Use, split_payload};

const ORIGINAL: &str = include_str!("../vectors/original-id-vectors.json");

/// The event of the row of the vectors, with the original id.
fn original_event(row: &Value, original: &str) -> Event {
    let mut ev = event(text(row, "message_id"), None);
    ev.tenant = text(row, "tenant").into();
    ev.original_id = Some(original.into());
    ev.usage = Some(Usage {
        customer_id: text(row, "customer_id").into(),
        product_id: text(row, "product_id").into(),
        uses: vec![Use {
            meter: "example.requests".into(),
            amount: row["amount"].as_i64().unwrap(),
        }],
        ..Usage::default()
    });
    ev
}

/// verifies: REQ-AUDIT-349
///
/// The emitter takes an original id that is a canonical `UUIDv7` older than the message id, and refuses any other before
/// the `Mac` is asked and anything is sent. The error holds no value.
#[tokio::test]
async fn the_original_id_of_an_event_vectors() {
    let f = parse(ORIGINAL);
    assert!(!arr(&f, "cases").is_empty());
    for c in arr(&f, "cases") {
        let name = text(c, "name");
        // An event cannot say a value that is not a string; `None` is no repair, and an empty string is refused in Rust.
        let Some(original) = c["original_id"].as_str() else {
            continue;
        };
        let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
        let res = emitter(&sent, &keys)
            .emit_required(original_event(&f["row"], original))
            .await;
        if c["ok"].as_bool().unwrap() {
            res.expect(name);
            assert_eq!(sent.reqs().len(), 1, "{name}");
            continue;
        }
        let err = res.expect_err(name);
        assert_eq!(err.code, ErrorCode::FailedPrecondition, "{name}");
        assert_eq!(
            refusal_of(&err),
            ("original_id".into(), text(c, "path").into()),
            "{name}"
        );
        assert!(
            original.is_empty() || !err.to_string().contains(original),
            "{name}"
        );
        assert!(
            sent.reqs().is_empty() && keys.epochs().is_empty(),
            "{name}: something was sent, or the Mac was asked"
        );
    }
}

/// verifies: REQ-AUDIT-349
///
/// The record and each usage event of a repair carry the original id, byte for byte as in the Go package.
#[tokio::test]
async fn the_record_and_the_usage_events_carry_the_original_id() {
    let f = parse(ORIGINAL);
    let row = &f["row"];
    let sent = Arc::<Sent>::default();
    let e = emitter(&sent, &Arc::default());
    let (payload, id) = e
        .message(original_event(row, text(row, "original_id")))
        .await
        .unwrap();
    let (rec, events) = split_payload(&payload).unwrap();
    assert_eq!(std::str::from_utf8(rec).unwrap(), text(row, "record"));
    let events: Vec<&str> = events
        .iter()
        .map(|e| std::str::from_utf8(e).unwrap())
        .collect();
    let want: Vec<&str> = arr(row, "usage_events")
        .iter()
        .map(|v| v.as_str().unwrap())
        .collect();
    assert_eq!(events, want);
    e.send_message(&id, &payload).await.unwrap();

    // Without a usage part, and with an id the emitter makes, the record carries it too.
    let mut ev = event("", None);
    ev.original_id = Some(text(row, "original_id").into());
    let (rec, _) = e.record(ev).await.unwrap();
    let rec: Value = serde_json::from_slice(&rec).unwrap();
    assert_eq!(
        rec["unmapped"]["example"]["original_id"].as_str(),
        Some(text(row, "original_id"))
    );
}

/// verifies: REQ-AUDIT-349
///
/// The member `original_id` of the product object is the emitter's own, as `lost` is: a caller cannot write it.
#[tokio::test]
async fn the_product_object_may_not_carry_original_id() {
    let mut ev = event("", None);
    ev.product_object.insert(
        "original_id".into(),
        "01a1660e-ac7b-7000-8011-223344556677".into(),
    );
    let err = emitter(&Arc::default(), &Arc::default())
        .record(ev)
        .await
        .expect_err("accepted");
    assert_eq!(err.code, ErrorCode::InvalidArgument);
    assert_eq!(
        refusal_of(&err),
        ("schema".into(), "unmapped.example.original_id".into())
    );
}

/// verifies: REQ-AUDIT-350
///
/// The validator takes a record that carries a well-formed `original_id` against a closed schema that does not name the
/// member, so that a catalogue made before record 0050 still serves, and refuses a malformed one at its path.
#[test]
fn a_validator_takes_a_well_formed_original_id_vectors() {
    static ROWS: &[Row] = &[Row {
        name: "key.sign",
        component: "key",
        class: 6003,
        activities: &[],
        outcomes: &[1],
        meters: &[],
    }];
    static SCHEMAS: &[(&str, &str)] = &[
        (DEFS_NAME, "{}"),
        (
            "key.sign.schema.json",
            r#"{"type":"object","additionalProperties":false,"properties":{"metadata":{"type":"object"},"unmapped":{"type":"object","additionalProperties":false,"properties":{"example":{"type":"object","additionalProperties":false}}}}}"#,
        ),
    ];
    let table = Table::new(ROWS, SCHEMAS).unwrap();
    let f = parse(ORIGINAL);
    let uid = text(&f, "message_id");
    for c in arr(&f, "cases") {
        let name = text(c, "name");
        let rec = format!(
            r#"{{"metadata":{{"event_code":"key.sign","product":{{"name":"example"}},"uid":"{uid}"}},"unmapped":{{"example":{{"original_id":{}}}}}}}"#,
            c["original_id"]
        );
        let res = table.validate(rec.as_bytes());
        if c["ok"].as_bool().unwrap() {
            res.expect(name);
            continue;
        }
        let err = res.expect_err(name);
        assert_eq!(
            refusal_of(&err),
            ("schema".into(), "unmapped.example.original_id".into()),
            "{name}"
        );
    }
}
