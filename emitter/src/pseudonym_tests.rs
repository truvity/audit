#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! A ready pseudonym in place of a subject's identifier (record 0054). The vectors are those the Go package passes too.

use std::sync::Arc;

use connectrpc::error::ErrorCode;
use ring::hmac;

use crate::occurred_tests::{Keys, Sent, emitter, event};
use crate::pseudonym::{check_pseudonym_month, valid_pseudonym};
use crate::tests::{arr, parse, refusal_of, text};
use crate::{
    Emitter, Event, RefusalKind, Status, Subject, format_pseudonym, pseudonym_input, refusal_kind,
    split_payload,
};

const VECTORS: &str = include_str!("../vectors/pseudonym-vectors.json");
/// The month of the clock of the tests' emitter.
const READY: &str = "p1.202611.AAECAwQFBgcICQoLDA0ODw";

fn hex(b: &[u8]) -> String {
    b.iter().map(|b| format!("{b:02x}")).collect()
}

fn unhex(s: &str) -> Vec<u8> {
    (0..s.len() / 2)
        .map(|i| u8::from_str_radix(&s[2 * i..2 * i + 2], 16).unwrap())
        .collect()
}

fn ready_event(kind: &str, value: &str, pseudonym: &str) -> Event {
    let mut ev = event("", None);
    ev.tenant = "acme".into();
    ev.subject = Some(Subject {
        tenant: "acme".into(),
        kind: kind.into(),
        value: value.into(),
        pseudonym: pseudonym.into(),
    });
    ev
}

fn without_keys(sent: &Arc<Sent>, keys: &Arc<Keys>) -> Emitter {
    let mut e = emitter(sent, keys);
    e.pseudonyms = None;
    e
}

/// verifies: REQ-AUDIT-406
#[test]
fn the_public_input_and_form_make_the_shared_pseudonyms() {
    let f = parse(VECTORS);
    let key = hmac::Key::new(hmac::HMAC_SHA384, &unhex(text(&f, "key_hex")));
    assert!(!arr(&f, "cases").is_empty());
    for c in arr(&f, "cases") {
        let input = pseudonym_input(
            text(c, "scope"),
            text(c, "tenant"),
            text(c, "kind"),
            text(c, "identifier"),
        );
        assert_eq!(hex(&input), text(c, "input_hex"), "{}", text(c, "name"));
        let mac = hmac::sign(&key, &input);
        assert_eq!(hex(mac.as_ref()), text(c, "mac_hex"));
        for m in [mac.as_ref(), &mac.as_ref()[..16]] {
            let p = format_pseudonym(text(c, "month"), m).unwrap();
            assert_eq!(p, text(c, "pseudonym"));
            assert!(valid_pseudonym(&p));
        }
    }
    let short = format_pseudonym("202612", &[0; 15]).unwrap_err();
    assert_eq!(short.code, ErrorCode::Internal);
    for month in ["", "2026", "202600", "202613", "2026-1", "20261201"] {
        let err = format_pseudonym(month, &[0; 16]).unwrap_err();
        assert_eq!(
            refusal_of(&err),
            ("schema".into(), "subject.pseudonym".into())
        );
    }
}

/// verifies: REQ-AUDIT-401, REQ-AUDIT-402, REQ-AUDIT-403
#[test]
fn the_form_and_the_month_agree_with_the_vectors() {
    let f = parse(VECTORS);
    assert!(!arr(&f, "forms").is_empty() && !arr(&f, "months").is_empty());
    for c in arr(&f, "forms") {
        let p = text(c, "pseudonym");
        assert_eq!(valid_pseudonym(p), c["ok"].as_bool().unwrap(), "{p:?}");
    }
    for c in arr(&f, "months") {
        let p = format!("p1.{}.{}", text(c, "month"), "A".repeat(22));
        let original = c.get("original_id").map(|_| text(c, "original_id"));
        let got = check_pseudonym_month(&p, c["time_ms"].as_i64().unwrap(), original);
        assert_eq!(
            got.is_ok(),
            c["ok"].as_bool().unwrap(),
            "{}",
            text(c, "name")
        );
    }
}

/// verifies: REQ-AUDIT-404
#[tokio::test]
async fn a_ready_pseudonym_is_written_as_it_is() {
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    for e in [emitter(&sent, &keys), without_keys(&sent, &keys)] {
        let (payload, _) = e.message(ready_event("person", "", READY)).await.unwrap();
        let (rec, _) = split_payload(&payload).unwrap();
        let rec = std::str::from_utf8(rec).unwrap();
        assert!(
            rec.contains(&format!(
                r#""resources":[{{"type":"person","uid":"{READY}"}}]"#
            )),
            "{rec}"
        );
    }
    assert!(keys.epochs().is_empty(), "the Mac was asked");
}

/// verifies: REQ-AUDIT-400, REQ-AUDIT-401
#[tokio::test]
async fn a_subject_has_a_value_or_a_pseudonym() {
    const VALUE: &str = "person-123456789";
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let e = emitter(&sent, &keys);
    for (kind, value, pseudonym, path) in [
        ("person", VALUE, READY, "subject"),
        ("person", "", "", "subject"),
        ("", "", READY, "subject.kind"),
        ("person", "", VALUE, "subject.pseudonym"),
        (
            "person",
            "",
            "p1.202609.AAECAwQFBgcICQoLDA0ODw",
            "subject.pseudonym",
        ),
    ] {
        for best_effort in [false, true] {
            let mut ev = ready_event(kind, value, pseudonym);
            ev.status = Status::Failure;
            ev.subject_best_effort = best_effort;
            let err = e.message(ev).await.unwrap_err();
            assert_eq!(err.code, ErrorCode::InvalidArgument);
            assert_eq!(refusal_of(&err), ("schema".into(), path.into()));
            assert_eq!(refusal_kind(&err), RefusalKind::RowWrong);
            let said = format!("{err:?}");
            assert!(!said.contains(VALUE) && !said.contains(READY), "{said}");
        }
    }
    let err = without_keys(&sent, &keys)
        .message(ready_event("person", VALUE, ""))
        .await
        .unwrap_err();
    assert_eq!(refusal_of(&err).0, "keys");
}

/// verifies: REQ-AUDIT-402, REQ-AUDIT-403
#[tokio::test]
async fn the_month_follows_the_records_time() {
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let e = without_keys(&sent, &keys);
    let october = "p1.202610.AAECAwQFBgcICQoLDA0ODw";
    // The tests' clock is on 4 November 2026: five days before it is in October.
    let at = 1_793_750_400_000 - 5 * 86_400_000;
    let id = crate::new_uuid_v7(at);
    let late = |id: &str| {
        let mut ev = ready_event("person", "", october);
        ev.message_id = Some(id.into());
        ev.occurred_at =
            Some(std::time::UNIX_EPOCH + std::time::Duration::from_millis(at.unsigned_abs()));
        ev
    };
    e.message(late(&id)).await.unwrap();
    let mut now = ready_event("person", "", october);
    let err = e.message(now.clone()).await.unwrap_err();
    assert_eq!(
        refusal_of(&err),
        ("schema".into(), "subject.pseudonym".into())
    );
    now.original_id = Some(id);
    e.message(now).await.unwrap();
}
