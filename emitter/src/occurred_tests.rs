#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The shared vectors of `vectors/occurred-at-vectors.json` (record 0046), which the Go package passes too.

use std::sync::{Arc, Mutex, PoisonError};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use atoom_transport::atoom::transport::v1alpha1::EmitRequest;
use connectrpc::error::ErrorCode;
use serde_json::Value;

use crate::tests::{arr, parse, refusal_of, text};
use crate::{
    Action, Activity, Config, DEFS_NAME, EmitFuture, Emitter, Event, Mac, MacFuture, MacRequest,
    Meter, MeterKind, OCCURRED_AT_MAX_AGE_MS, OCCURRED_AT_MAX_AHEAD_MS, Pseudonyms, Row, Sink,
    Subject, Table, Usage, Use, split_payload,
};

const OCCURRED: &str = include_str!("../vectors/occurred-at-vectors.json");

/// The clock of the vectors, their `now_ms`.
const NOW_MS: u64 = 1_793_750_400_000;

fn fixed_now() -> SystemTime {
    UNIX_EPOCH + Duration::from_millis(NOW_MS)
}

/// The transport: it keeps what was sent.
#[derive(Default)]
pub(crate) struct Sent(Mutex<Vec<EmitRequest>>);

impl Sent {
    pub(crate) fn reqs(&self) -> Vec<EmitRequest> {
        self.0
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .clone()
    }
}

impl Sink for Sent {
    fn emit(&self, req: EmitRequest) -> EmitFuture<'_> {
        self.0
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .push(req);
        Box::pin(async { Ok(()) })
    }
}

/// The host of the Mac: the bytes 0 to 47, and the epochs it was asked for.
#[derive(Default)]
pub(crate) struct Keys(Mutex<Vec<String>>);

impl Keys {
    pub(crate) fn epochs(&self) -> Vec<String> {
        self.0
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .clone()
    }
}

impl Mac for Keys {
    fn mac(&self, request: MacRequest) -> MacFuture<'_> {
        self.0
            .lock()
            .unwrap_or_else(PoisonError::into_inner)
            .push(request.epoch);
        Box::pin(async { Ok((0..48).collect()) })
    }
}

/// The emitter of the row of the vectors.
pub(crate) fn emitter(sent: &Arc<Sent>, keys: &Arc<Keys>) -> Emitter {
    static ROWS: &[Row] = &[Row {
        name: "key.sign",
        component: "key",
        class: 6003,
        activities: &[Activity {
            id: 99,
            name: "Sign",
        }],
        outcomes: &[1],
        meters: &[Meter {
            name: "example.requests",
            unit: "requests",
            kind: MeterKind::Count,
            combine: "",
            outcomes: &[],
            retired: false,
        }],
    }];
    static SCHEMAS: &[(&str, &str)] = &[
        (DEFS_NAME, "{}"),
        ("key.sign.schema.json", r#"{"type":"object"}"#),
    ];
    let mut e = Emitter::new(Config {
        product: "example".into(),
        release: "0.0.0-test".into(),
        scope: "dev".into(),
        component: "key".into(),
        table: Arc::new(Table::new(ROWS, SCHEMAS).unwrap()),
        transport_socket: "/nonexistent/emit.sock".into(),
        pseudonyms: Some(Pseudonyms {
            mac: Arc::clone(keys) as Arc<dyn Mac>,
            label: "example-pseudonym-v1".into(),
        }),
        correlation: Some(|| None),
        now: Some(fixed_now),
    })
    .unwrap();
    e.transport = Arc::clone(sent) as Arc<dyn Sink>;
    e
}

pub(crate) fn event(message_id: &str, occurred_at_ms: Option<i64>) -> Event {
    Event {
        caller: "signer".into(),
        operation: "Sign".into(),
        action: Action {
            name: "key.sign".into(),
            class_uid: 6003,
            activity_id: 99,
            activity_name: "Sign".into(),
        },
        subject: Some(Subject {
            tenant: "acme".into(),
            kind: "person".into(),
            value: "person-1".into(),
            pseudonym: String::new(),
        }),
        message_id: (!message_id.is_empty()).then(|| message_id.into()),
        occurred_at: occurred_at_ms
            .map(|ms| UNIX_EPOCH + Duration::from_millis(u64::try_from(ms).unwrap())),
        ..Event::default()
    }
}

/// verifies: REQ-AUDIT-330, REQ-AUDIT-331, REQ-AUDIT-332, REQ-AUDIT-333, REQ-AUDIT-334
#[tokio::test]
async fn the_occurred_at_vectors() {
    let f = parse(OCCURRED);
    assert_eq!(f["now_ms"].as_u64(), Some(NOW_MS));
    assert_eq!(f["max_age_ms"].as_i64(), Some(OCCURRED_AT_MAX_AGE_MS));
    assert_eq!(f["max_ahead_ms"].as_i64(), Some(OCCURRED_AT_MAX_AHEAD_MS));
    assert!(!arr(&f, "cases").is_empty());
    for c in arr(&f, "cases") {
        let name = text(c, "name");
        let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
        let id = text(c, "message_id");
        let res = emitter(&sent, &keys)
            .emit_required(event(id, c["occurred_at_ms"].as_i64()))
            .await;
        if !c["ok"].as_bool().unwrap() {
            let err = res.expect_err(name);
            assert_eq!(err.code, ErrorCode::FailedPrecondition, "{name}");
            let (reason, path) = refusal_of(&err);
            assert_eq!(reason, text(c, "reason"), "{name}");
            assert_eq!(path, text(c, "path"), "{name}");
            assert!(id.is_empty() || !err.to_string().contains(id), "{name}");
            assert!(
                sent.reqs().is_empty() && keys.epochs().is_empty(),
                "{name}: something was sent, or the Mac was asked"
            );
            continue;
        }
        res.expect(name);
        let rec: Value = serde_json::from_slice(&sent.reqs()[0].message.payload).unwrap();
        let want = c["record_time_ms"]
            .as_i64()
            .or_else(|| f["now_ms"].as_i64());
        assert_eq!(rec["time"].as_i64(), want, "{name}");
    }
}

/// verifies: REQ-AUDIT-335, REQ-AUDIT-336
///
/// A stored row comes to the same bytes each time it is built, the bytes of the Go package, and its time is that of the
/// record, of the usage events and of the month of the pseudonym.
#[tokio::test]
async fn a_row_built_late_is_the_same_each_time() {
    let f = parse(OCCURRED);
    let row = &f["row"];
    let (sent, keys) = (Arc::<Sent>::default(), Arc::<Keys>::default());
    let e = emitter(&sent, &keys);
    let mut ev = event(text(row, "message_id"), row["occurred_at_ms"].as_i64());
    ev.tenant = text(row, "tenant").into();
    ev.usage = Some(Usage {
        customer_id: text(row, "customer_id").into(),
        product_id: text(row, "product_id").into(),
        uses: vec![Use {
            meter: "example.requests".into(),
            amount: row["amount"].as_i64().unwrap(),
        }],
        ..Usage::default()
    });
    let (first, uid) = e.message(ev.clone()).await.unwrap();
    // Sub-millisecond digits are not part of the record's time.
    ev.occurred_at = ev.occurred_at.map(|t| t + Duration::from_micros(999));
    let (again, _) = e.message(ev).await.unwrap();
    assert_eq!(first, again);
    assert_eq!(uid, text(row, "message_id"));
    let (rec, events) = split_payload(&first).unwrap();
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
    assert_eq!(keys.epochs()[0], "202610", "the month of the action");
}

fn at_ms(ms: i64) -> SystemTime {
    UNIX_EPOCH + Duration::from_millis(u64::try_from(ms).unwrap())
}

fn thirteen_days_later() -> SystemTime {
    at_ms(1_793_750_400_000 + OCCURRED_AT_MAX_AGE_MS)
}

fn thirteen_days_and_1ms_later() -> SystemTime {
    at_ms(1_793_750_400_000 + OCCURRED_AT_MAX_AGE_MS + 1)
}

fn thirty_days_later() -> SystemTime {
    at_ms(1_793_750_400_000 + 30 * 24 * 60 * 60 * 1000)
}

fn a_day_before() -> SystemTime {
    at_ms(1_793_750_400_000 - 24 * 60 * 60 * 1000)
}

/// verifies: REQ-AUDIT-346
///
/// `send_message` takes a message whose id is 13 days behind the emitter's clock and refuses one that is a millisecond
/// older, with the reason `too_old`. An id ahead of the clock is taken, as before.
#[tokio::test]
async fn send_message_refuses_a_message_more_than_thirteen_days_old() {
    // The message as a product stores it in its outbox row: built at the clock, with an id of that millisecond.
    let id = "01a1a3da-fc00-7000-8000-000000000000";
    let mut ev = event(id, None);
    ev.usage = Some(Usage {
        customer_id: "cust-42".into(),
        product_id: "example".into(),
        uses: vec![Use {
            meter: "example.requests".into(),
            amount: 1,
        }],
        ..Usage::default()
    });
    let (payload, _) = emitter(&Arc::default(), &Arc::default())
        .message(ev)
        .await
        .unwrap();
    type Clock = fn() -> SystemTime;
    let cases: [(&str, Clock, bool); 5] = [
        ("at once", fixed_now, false),
        ("13 days later", thirteen_days_later, false),
        ("13 days and 1 ms later", thirteen_days_and_1ms_later, true),
        ("30 days later", thirty_days_later, true),
        ("a clock behind the id", a_day_before, false),
    ];
    for (name, clock, old) in cases {
        let sent = Arc::<Sent>::default();
        let mut relay = emitter(&sent, &Arc::default());
        relay.now = clock;
        let res = relay.send_message(id, &payload).await;
        if !old {
            res.expect(name);
            assert_eq!(sent.reqs().len(), 1, "{name}");
            continue;
        }
        let err = res.expect_err(name);
        assert_eq!(err.code, ErrorCode::FailedPrecondition, "{name}");
        assert_eq!(
            refusal_of(&err),
            ("too_old".into(), "message_id.time".into()),
            "{name}"
        );
        assert!(!err.to_string().contains(id), "{name}");
        assert!(sent.reqs().is_empty() && relay.lost() == 0, "{name}");
    }
}
