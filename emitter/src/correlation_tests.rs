#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The shared vectors of `vectors/correlation-id-vectors.json`, which the Go package passes too.

use std::cell::RefCell;
use std::sync::Arc;

use connectrpc::error::ErrorCode;
use serde_json::Value;

use crate::occurred_tests::{Keys, Sent, emitter, event};
use crate::tests::{arr, parse, refusal_of, text};
use crate::{Event, split_payload};

const CORRELATION: &str = include_str!("../vectors/correlation-id-vectors.json");

fn correlated(id: &str) -> Event {
    let mut ev = event("", None);
    ev.subject = None;
    ev.correlation_id = Some(id.into());
    ev
}

#[tokio::test]
async fn the_correlation_id_of_an_event_vectors() {
    let f = parse(CORRELATION);
    assert!(!arr(&f, "cases").is_empty());
    for c in arr(&f, "cases") {
        let name = text(c, "name");
        let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
        let res = emitter(&sent, &keys)
            .emit_required(correlated(text(c, "correlation_id")))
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
            ("schema".into(), "correlation_id".into()),
            "{name}"
        );
        assert!(sent.reqs().is_empty(), "{name}");
    }
}

thread_local! {
    static OF_THE_CALL: RefCell<String> = RefCell::default();
}

/// The same cases as the id of the call, the event having none: one of the form is in the record, and any other is dropped
/// and the event is sent all the same.
#[tokio::test]
async fn the_correlation_id_of_a_call_vectors() {
    let f = parse(CORRELATION);
    assert!(!arr(&f, "cases").is_empty());
    for c in arr(&f, "cases") {
        let (name, id) = (text(c, "name"), text(c, "correlation_id"));
        let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
        let mut e = emitter(&sent, &keys);
        OF_THE_CALL.with_borrow_mut(|v| *v = id.into());
        e.correlation = || Some(OF_THE_CALL.with_borrow(Clone::clone));
        let mut ev = event("", None);
        ev.subject = None;
        e.emit_required(ev).await.expect(name);
        let reqs = sent.reqs();
        assert_eq!(reqs.len(), 1, "{name}");
        let (rec, _) = split_payload(&reqs[0].message.payload).unwrap();
        let v: Value = serde_json::from_slice(rec).unwrap();
        let got = v["metadata"]["correlation_uid"].as_str();
        assert_eq!(got, c["ok"].as_bool().unwrap().then_some(id), "{name}");
    }
}

/// The id of the event wins over that of the call, byte for byte as in the Go package. An empty one is none: the call's is
/// taken, and a call's that is not of the form is dropped as before.
#[tokio::test]
async fn the_events_correlation_id_wins() {
    let f = parse(CORRELATION);
    let row = &f["row"];
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let mut e = emitter(&sent, &keys);
    e.correlation = || Some("req-of-the-call".into());
    assert_eq!(text(row, "context"), "req-of-the-call");
    let mut ev = correlated(text(row, "correlation_id"));
    ev.message_id = Some(text(&f, "message_id").into());
    let (rec, _) = e.record(ev.clone()).await.unwrap();
    assert_eq!(std::str::from_utf8(&rec).unwrap(), text(row, "record"));
    ev.correlation_id = Some(String::new());
    let (rec, _) = e.record(ev.clone()).await.unwrap();
    let v: Value = serde_json::from_slice(&rec).unwrap();
    assert_eq!(v["metadata"]["correlation_uid"], "req-of-the-call");
    e.correlation = || Some("not of the form".into());
    let (rec, _) = e.record(ev).await.unwrap();
    let v: Value = serde_json::from_slice(&rec).unwrap();
    assert!(v["metadata"].get("correlation_uid").is_none());
}
