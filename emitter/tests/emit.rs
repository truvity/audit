#![allow(refining_impl_trait)] // the generated trait returns `impl Encodable`; a concrete type is fine
#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The emitter against a fake `TransportService` over a Unix socket of `atoom-socket`, and a fake
//! `Mac` in process.

use std::ops::Not as _;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime};

use atoom_common::refusal::{new as refusal, reason as refusal_reason};
use atoom_socket::ServerConfig;
use atoom_socket::call::{self, Call};
use atoom_transport::atoom::transport::v1alpha1::{
    AckRequest, AckResponse, CapabilitiesRequest, CapabilitiesResponse, EmitRequest, EmitResponse,
    ReceiveRequest, ReceiveResponse, TransportService, TransportServiceExt,
};
use audit_emitter::{
    Action, Activity, Config, DEFS_NAME, ENVELOPE_VERSION, Emitter, Event, Mac, MacFuture,
    MacRequest, Meter, MeterKind, Pseudonyms, Row, Status, Subject, Table, Usage, Use, new_uuid_v7,
    split_payload,
};
use connectrpc::error::ErrorCode;
use connectrpc::{RequestContext, Response, Router, ServiceRequest, ServiceResult, ServiceStream};
use serde_json::Value;

/// 2026-11-04T00:00:00Z.
fn fixed_now() -> SystemTime {
    SystemTime::UNIX_EPOCH + Duration::from_millis(1_793_750_400_000)
}

fn mac_bytes() -> Vec<u8> {
    (0..48).collect()
}

/// The label the tests configure. The emitter has none of its own (record 0011 leaves the neutral label open).
const LABEL: &str = "example-pseudonym-v1";

#[derive(Default)]
struct Spool {
    reqs: Mutex<Vec<EmitRequest>>,
    fail: Mutex<Option<ErrorCode>>,
    /// How long the spool takes to answer; a test sets it to be slower than a caller's timeout.
    delay: Mutex<Duration>,
}

impl TransportService for Spool {
    async fn emit(
        &self,
        _ctx: RequestContext,
        request: ServiceRequest<'_, EmitRequest>,
    ) -> ServiceResult<EmitResponse> {
        self.reqs.lock().unwrap().push(request.to_owned_message());
        let delay = *self.delay.lock().unwrap();
        if !delay.is_zero() {
            tokio::time::sleep(delay).await;
        }
        if let Some(code) = *self.fail.lock().unwrap() {
            return Err(refusal(code, "engine", ""));
        }
        Response::ok(EmitResponse::default())
    }

    async fn receive(
        &self,
        _ctx: RequestContext,
        _request: ServiceRequest<'_, ReceiveRequest>,
    ) -> ServiceResult<ServiceStream<ReceiveResponse>> {
        Err(refusal(ErrorCode::Unimplemented, "unsupported", ""))
    }

    async fn ack(
        &self,
        _ctx: RequestContext,
        _request: ServiceRequest<'_, AckRequest>,
    ) -> ServiceResult<AckResponse> {
        Err(refusal(ErrorCode::Unimplemented, "unsupported", ""))
    }

    async fn capabilities(
        &self,
        _ctx: RequestContext,
        _request: ServiceRequest<'_, CapabilitiesRequest>,
    ) -> ServiceResult<CapabilitiesResponse> {
        Err(refusal(ErrorCode::Unimplemented, "unsupported", ""))
    }
}

/// A stand-in for the host of the `seal` block: it records each request and answers with a MAC.
#[derive(Default)]
struct Keys {
    reqs: Mutex<Vec<MacRequest>>,
    fail: Mutex<bool>,
    /// When set, the answer depends on this key and on the input of the request, as a keyed Mac does;
    /// when not, it is `mac_bytes()` whatever the input.
    key: Mutex<Option<u8>>,
}

/// A stand-in for HMAC-SHA384 under a key: 48 bytes that change with the key and with every byte of
/// the input.
fn keyed_mac(key: u8, input: &[u8]) -> Vec<u8> {
    (0..48_usize)
        .map(|i| {
            input
                .iter()
                .enumerate()
                .fold(key ^ (i as u8), |acc, (j, b)| {
                    acc.rotate_left(1) ^ b ^ (j as u8).wrapping_mul(31)
                })
        })
        .collect()
}

impl Mac for Keys {
    fn mac(&self, request: MacRequest) -> MacFuture<'_> {
        Box::pin(async move {
            let mac = match *self.key.lock().unwrap() {
                Some(k) => keyed_mac(k, &request.input),
                None => mac_bytes(),
            };
            self.reqs.lock().unwrap().push(request);
            if *self.fail.lock().unwrap() {
                return Err(refusal(ErrorCode::Unavailable, "engine", ""));
            }
            Ok(mac)
        })
    }
}

struct Up {
    spool: Arc<Spool>,
    keys: Arc<Keys>,
    emit_socket: PathBuf,
    _stop: Vec<tokio::sync::oneshot::Sender<()>>,
}

async fn serve(
    dir: &Path,
    name: &str,
    router: Router,
    stop: &mut Vec<tokio::sync::oneshot::Sender<()>>,
) -> PathBuf {
    let socket = dir.join(name);
    let mut cfg = ServerConfig::new(socket.clone());
    cfg.default_deadline = Duration::from_secs(5);
    let (tx, rx) = tokio::sync::oneshot::channel::<()>();
    stop.push(tx);
    tokio::spawn(atoom_socket::serve(cfg, router, async move {
        let _ = rx.await;
    }));
    for _ in 0..200 {
        if socket.exists() {
            break;
        }
        tokio::time::sleep(Duration::from_millis(10)).await;
    }
    socket
}

async fn up(dir: &Path) -> Up {
    let spool = Arc::new(Spool::default());
    let keys = Arc::new(Keys::default());
    let mut stop = Vec::new();
    let emit_socket = serve(
        dir,
        "emit.sock",
        Arc::clone(&spool).register(Router::new()),
        &mut stop,
    )
    .await;
    Up {
        spool,
        keys,
        emit_socket,
        _stop: stop,
    }
}

/// A table whose schemas accept any object, for the tests of the emitter's own rules (the transport, the note of lost
/// facts, the pseudonym): they probe the mechanics with events that a closed schema would refuse. What a closed schema
/// refuses is in `closed_table` and in the tests at the end of this file.
fn open_table() -> Arc<Table> {
    static ROWS: &[Row] = &[Row {
        name: "key.sign",
        component: "key",
        class: 6003,
        activities: &[Activity {
            id: 99,
            name: "Sign",
        }],
        outcomes: &[1, 2],
        meters: &[],
    }];
    static SCHEMAS: &[(&str, &str)] = &[
        (DEFS_NAME, "{}"),
        ("key.sign.schema.json", r#"{"type":"object"}"#),
    ];
    Arc::new(Table::new(ROWS, SCHEMAS).unwrap())
}

/// A table of one action whose product object is closed: `purpose`, `key_id` and `caller` are required words, nothing
/// else may be in it, and the note of lost facts is allowed, as a generator makes it.
fn closed_table() -> Arc<Table> {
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
        (
            DEFS_NAME,
            r#"{"$schema":"https://json-schema.org/draft/2020-12/schema","$defs":{"word":{"type":"string","pattern":"^[a-z0-9][a-z0-9_.-]{0,63}$"},"lost":{"type":"object","additionalProperties":false,"required":["process","since","total"],"properties":{"process":{"type":"string","pattern":"^[0-9a-f]{16}$"},"since":{"type":"integer","minimum":0,"maximum":9007199254740991},"total":{"type":"integer","minimum":1,"maximum":9007199254740991}}}}}"#,
        ),
        (
            "key.sign.schema.json",
            r#"{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","required":["metadata","unmapped"],"properties":{"metadata":{"type":"object","properties":{"event_code":{"const":"key.sign"},"product":{"type":"object","properties":{"name":{"const":"example"}}}}},"unmapped":{"type":"object","additionalProperties":false,"required":["example"],"properties":{"example":{"type":"object","additionalProperties":false,"required":["purpose","key_id","caller"],"properties":{"purpose":{"$ref":"defs.schema.json#/$defs/word"},"key_id":{"$ref":"defs.schema.json#/$defs/word"},"caller":{"$ref":"defs.schema.json#/$defs/word"},"lost":{"$ref":"defs.schema.json#/$defs/lost"}}}}}}}"#,
        ),
    ];
    Arc::new(Table::new(ROWS, SCHEMAS).unwrap())
}

fn config(u: &Up, with_keys: bool, table: Arc<Table>) -> Config {
    Config {
        product: "example".into(),
        release: "0.0.0-test".into(),
        scope: "dev".into(),
        component: "key".into(),
        table,
        transport_socket: u.emit_socket.clone(),
        pseudonyms: with_keys.then(|| Pseudonyms {
            mac: Arc::clone(&u.keys) as Arc<dyn Mac>,
            label: LABEL.into(),
        }),
        correlation: None,
        now: Some(fixed_now),
    }
}

fn emitter(u: &Up, with_keys: bool) -> Emitter {
    Emitter::new(config(u, with_keys, open_table())).unwrap()
}

fn closed_emitter(u: &Up) -> Emitter {
    Emitter::new(config(u, false, closed_table())).unwrap()
}

fn sign_event() -> Event {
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

#[tokio::test]
async fn emit_and_emit_blocking_set_the_flag_and_send_the_record_once() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);

    e.emit(sign_event()).await.unwrap();
    let mut ev = sign_event();
    ev.correlation_id = Some("req-9".into());
    e.emit_blocking(ev).await.unwrap();

    let reqs = u.spool.reqs.lock().unwrap();
    assert_eq!(reqs.len(), 2);
    assert!(!reqs[0].blocking);
    assert!(reqs[1].blocking);
    for r in reqs.iter() {
        let m = &*r.message;
        let rec: Value = serde_json::from_slice(&m.payload).unwrap();
        assert_eq!(rec["metadata"]["uid"], m.id.as_str());
        assert_eq!(
            m.payload.first(),
            Some(&b'{'),
            "the payload is not the bare record"
        );
    }
    let second: Value = serde_json::from_slice(&reqs[1].message.payload).unwrap();
    assert_eq!(second["metadata"]["correlation_uid"], "req-9");
    assert_ne!(reqs[0].message.id, reqs[1].message.id);
}

#[tokio::test]
async fn a_blocking_emit_returns_the_transports_error_and_does_not_retry() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    *u.spool.fail.lock().unwrap() = Some(ErrorCode::Unavailable);
    let e = emitter(&u, false);

    let err = e.emit_blocking(sign_event()).await.unwrap_err();
    assert_eq!(err.code, ErrorCode::Unavailable);
    assert_eq!(refusal_reason(&err).as_deref(), Some("engine"));
    tokio::time::sleep(Duration::from_millis(100)).await;
    let reqs = u.spool.reqs.lock().unwrap();
    assert_eq!(reqs.len(), 1, "the transport saw a retry");
    assert!(reqs[0].blocking);
}

#[tokio::test]
async fn the_pseudonym_comes_from_the_tenants_pseudonym_key() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, true);
    let mut ev = sign_event();
    ev.tenant = "acme".into();
    ev.subject = Some(Subject {
        tenant: "acme".into(),
        kind: "person".into(),
        value: "person-123".into(),
        pseudonym: String::new(),
    });

    let (rec, uid) = e.record(ev).await.unwrap();
    {
        let reqs = u.keys.reqs.lock().unwrap();
        assert_eq!(reqs.len(), 1);
        let m = &reqs[0];
        assert_eq!(
            (
                m.purpose.as_str(),
                m.tenant.as_str(),
                m.label.as_str(),
                m.epoch.as_str()
            ),
            ("pseudonym", "acme", LABEL, "202611")
        );
        // scope, tenant, kind, identifier, each with a 4-byte big-endian length in front
        let mut want = Vec::new();
        for part in ["dev", "acme", "person", "person-123"] {
            want.extend_from_slice(&u32::try_from(part.len()).unwrap().to_be_bytes());
            want.extend_from_slice(part.as_bytes());
        }
        assert_eq!(m.input, want);
    }
    let v: Value = serde_json::from_slice(&rec).unwrap();
    // API Activity has no user: the subject of a call is its resource.
    assert_eq!(v["resources"][0]["uid"], "p1.202611.AAECAwQFBgcICQoLDA0ODw");
    assert_eq!(v["metadata"]["uid"], uid.as_str());
    assert_eq!(v["time"], 1_793_750_400_000_i64);
    assert!(!String::from_utf8(rec).unwrap().contains("person-123"));
}

/// A person, a workload and a client, as the subject of an event, each under a pseudonym that the
/// Mac computed with a key, and under nothing else: the raw identifier is in neither the record nor the
/// message, and the pseudonym changes with the key, the tenant, the kind and the identifier.
///
/// verifies: REQ-AUDIT-023
#[tokio::test]
async fn an_external_actor_is_recorded_under_a_keyed_pseudonym() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, true);
    let subject = |tenant: &str, kind: &str, value: &str| Subject {
        tenant: tenant.into(),
        kind: kind.into(),
        value: value.into(),
        pseudonym: String::new(),
    };
    // The pseudonym of the one record the spool received last.
    let pseudonym_of = |u: &Up| -> (String, Vec<u8>) {
        let reqs = u.spool.reqs.lock().unwrap();
        let m = &*reqs.last().unwrap().message;
        let rec: Value = serde_json::from_slice(&m.payload).unwrap();
        (
            rec["resources"][0]["uid"].as_str().unwrap().to_owned(),
            [m.payload.clone(), m.id.clone().into_bytes()].concat(),
        )
    };
    let ev = |s: Subject| {
        let mut ev = sign_event();
        ev.subject = Some(s);
        ev
    };

    *u.keys.key.lock().unwrap() = Some(7);
    let mut seen = Vec::new();
    for (kind, value) in [
        ("person", "person-123"),
        ("person", "ada.lovelace@example.org"), // an e-mail address is a fine subject: it is hashed
        ("workload", "spiffe://example.org/ns/pay/sa/api"),
        ("client", "client-abc"),
    ] {
        e.emit(ev(subject("acme", kind, value))).await.unwrap();
        let (got, sent) = pseudonym_of(&u);
        let shape = got
            .strip_prefix("p1.202611.")
            .unwrap_or_else(|| panic!("{got}"));
        assert_eq!(shape.len(), 22, "{got}: 128 bits, base64url, no padding");
        assert!(
            shape
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
        );
        // 16 bytes of the Mac, which this test computes from the key and the input of record 0011.
        let mut input = Vec::new();
        for part in ["dev", "acme", kind, value] {
            input.extend_from_slice(&u32::try_from(part.len()).unwrap().to_be_bytes());
            input.extend_from_slice(part.as_bytes());
        }
        let want = {
            use base64::Engine as _;
            base64::engine::general_purpose::URL_SAFE_NO_PAD.encode(&keyed_mac(7, &input)[..16])
        };
        assert_eq!(shape, want, "{kind} {value}");
        for raw in [value, value.split('@').next().unwrap()] {
            assert!(
                !sent.windows(raw.len()).any(|w| w == raw.as_bytes()),
                "{raw} is in what was sent"
            );
        }
        assert!(!seen.contains(&got), "{got} is shared");
        seen.push(got.clone());
        // The same key and subject give the same pseudonym; another key gives another one.
        e.emit(ev(subject("acme", kind, value))).await.unwrap();
        assert_eq!(pseudonym_of(&u).0, got);
        *u.keys.key.lock().unwrap() = Some(8);
        e.emit(ev(subject("acme", kind, value))).await.unwrap();
        assert_ne!(pseudonym_of(&u).0, got, "another key, the same pseudonym");
        *u.keys.key.lock().unwrap() = Some(7);
    }

    e.emit(ev(subject("acme", "person", "x"))).await.unwrap();
    let base = pseudonym_of(&u).0;
    for other in [
        subject("globex", "person", "x"),
        subject("acme", "client", "x"),
    ] {
        e.emit(ev(other)).await.unwrap();
        assert_ne!(pseudonym_of(&u).0, base);
    }

    // No subject: no Mac call and no user.
    let macs = u.keys.reqs.lock().unwrap().len();
    e.emit(sign_event()).await.unwrap();
    assert_eq!(u.keys.reqs.lock().unwrap().len(), macs);
    let reqs = u.spool.reqs.lock().unwrap();
    let rec: Value = serde_json::from_slice(&reqs.last().unwrap().message.payload).unwrap();
    assert!(rec.get("user").is_none());
}

/// verifies: REQ-AUDIT-023
#[tokio::test]
async fn a_subject_without_pseudonyms_is_an_error_and_nothing_is_sent() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    let mut ev = sign_event();
    ev.subject = Some(Subject {
        tenant: "acme".into(),
        kind: "person".into(),
        value: "person-123".into(),
        pseudonym: String::new(),
    });

    assert!(e.record(ev.clone()).await.is_err());
    let err = e.emit(ev.clone()).await.unwrap_err();
    assert_eq!(refusal_reason(&err).as_deref(), Some("keys"));
    assert!(e.emit_blocking(ev).await.is_err());
    assert!(u.spool.reqs.lock().unwrap().is_empty());
}

/// The id of a record, `metadata.uid`, is a UUIDv7 in the lower-case form of RFC 9562 (version 7, variant
/// 10), its first 48 bits are the emitter's clock in milliseconds, and the emitter sets it: an event has
/// no member for an id, two identical events get two ids that increase, and the message carries the id the
/// record holds.
///
/// verifies: REQ-AUDIT-051
#[tokio::test]
async fn the_record_id_is_a_uuid_v7_the_emitter_sets() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    for _ in 0..3 {
        e.emit(sign_event()).await.unwrap();
    }
    let (_, via_record) = e.record(sign_event()).await.unwrap();

    let mut ids: Vec<String> = u
        .spool
        .reqs
        .lock()
        .unwrap()
        .iter()
        .map(|r| {
            let rec: Value = serde_json::from_slice(&r.message.payload).unwrap();
            assert_eq!(rec["metadata"]["uid"], r.message.id.as_str());
            r.message.id.clone()
        })
        .collect();
    ids.push(via_record);
    assert_eq!(ids.len(), 4);
    let now_ms = 1_793_750_400_000_u64;
    for (i, id) in ids.iter().enumerate() {
        let b = id.as_bytes();
        assert_eq!(b.len(), 36, "{id}");
        for (at, c) in b.iter().enumerate() {
            match at {
                8 | 13 | 18 | 23 => assert_eq!(*c, b'-', "{id}"),
                14 => assert_eq!(*c, b'7', "{id}: version 7 (RFC 9562 section 5.7)"),
                19 => assert!(b"89ab".contains(c), "{id}: variant 10 (section 4.1)"),
                _ => assert!(
                    c.is_ascii_digit() || (b'a'..=b'f').contains(c),
                    "{id}: lower-case hex"
                ),
            }
        }
        let ms = u64::from_str_radix(&id.replace('-', "")[..12], 16).unwrap();
        assert_eq!(ms, now_ms, "{id} does not carry the emitter's clock");
        if i > 0 {
            assert!(*id > ids[i - 1], "{id} does not follow {}", ids[i - 1]);
        }
    }
}

#[tokio::test]
async fn a_key_failure_stops_the_emit() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    *u.keys.fail.lock().unwrap() = true;
    let e = emitter(&u, true);
    let mut ev = sign_event();
    ev.subject = Some(Subject {
        tenant: "acme".into(),
        kind: "person".into(),
        value: "p".into(),
        pseudonym: String::new(),
    });

    let err = e.emit(ev).await.unwrap_err();
    assert_eq!(err.code, ErrorCode::Unavailable);
    assert!(
        u.spool.reqs.lock().unwrap().is_empty(),
        "sent without a pseudonym"
    );
}

/// verifies: REQ-AUDIT-188
///
/// A refusal worth more than the name of its subject is written when the Mac cannot make the pseudonym: the record goes without
/// a subject, where without the flag the emit fails and nothing is sent.
#[tokio::test]
async fn a_record_whose_subject_is_best_effort_is_written_when_the_mac_cannot_name_it() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    *u.keys.fail.lock().unwrap() = true;
    let e = emitter(&u, true);
    let mut ev = sign_event();
    ev.subject = Some(Subject {
        tenant: "acme".into(),
        kind: "client".into(),
        value: "c".into(),
        pseudonym: String::new(),
    });
    ev.subject_best_effort = true;
    ev.status = Status::Failure;
    ev.status_code = "grant".into();

    e.emit(ev).await.unwrap();
    let reqs = u.spool.reqs.lock().unwrap();
    assert_eq!(reqs.len(), 1, "the record was not sent");
    let rec: serde_json::Value =
        serde_json::from_slice(&reqs[0].message.as_option().unwrap().payload).unwrap();
    assert!(
        rec.get("user").is_none() && rec.get("resources").is_none(),
        "{rec}"
    );
}

#[tokio::test]
async fn new_refuses_an_incomplete_config() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let ok = config(&u, true, open_table());
    Emitter::new(ok.clone()).unwrap();
    let no_label = Pseudonyms {
        mac: Arc::clone(&u.keys) as Arc<dyn Mac>,
        label: String::new(),
    };
    for (name, bad) in [
        (
            "product",
            Config {
                product: String::new(),
                ..ok.clone()
            },
        ),
        (
            "release",
            Config {
                release: String::new(),
                ..ok.clone()
            },
        ),
        (
            "scope",
            Config {
                scope: String::new(),
                ..ok.clone()
            },
        ),
        (
            "component",
            Config {
                component: String::new(),
                ..ok.clone()
            },
        ),
        (
            "pseudonyms.label",
            Config {
                pseudonyms: Some(no_label),
                ..ok.clone()
            },
        ),
        (
            "product",
            Config {
                product: "p".repeat(1025),
                ..ok.clone()
            },
        ),
    ] {
        let err = Emitter::new(bad)
            .err()
            .unwrap_or_else(|| panic!("{name} accepted"));
        assert_eq!(err.code, ErrorCode::InvalidArgument, "{name}");
    }
}

/// The product names the product object and `metadata.product.name`, and the scope and the component make the actor.
#[tokio::test]
async fn the_product_scope_and_component_are_the_configurations() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let mut cfg = config(&u, false, open_table());
    cfg.product = "other".into();
    cfg.scope = "prod".into();
    cfg.component = "signer".into();
    let e = Emitter::new(cfg).unwrap();
    let mut ev = sign_event();
    ev.product_object.insert("k".into(), Value::from("v"));
    let (rec, _) = e.record(ev).await.unwrap();
    let v: Value = serde_json::from_slice(&rec).unwrap();
    assert_eq!(v["metadata"]["product"]["name"], "other");
    assert_eq!(v["metadata"]["log_name"], "prod");
    assert_eq!(v["actor"]["user"]["uid"], "signer@prod");
    assert_eq!(v["unmapped"], serde_json::json!({"other": {"k": "v"}}));
    let mut ev = sign_event();
    ev.product_object.insert("n".into(), Value::from(1.5));
    let err = e.record(ev).await.unwrap_err();
    assert_eq!(
        atoom_common::refusal::detail(&err).unwrap().field_path,
        "unmapped.other.*"
    );
}

#[tokio::test]
async fn the_correlation_id_of_the_call_being_served_is_taken_when_none_is_given() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);

    let (inside, _) = call::scope(
        Call::new().with_correlation("req-amb"),
        e.record(sign_event()),
    )
    .await
    .unwrap();
    let v: Value = serde_json::from_slice(&inside).unwrap();
    assert_eq!(v["metadata"]["correlation_uid"], "req-amb");

    // An id on the event wins over the ambient one.
    let mut ev = sign_event();
    ev.correlation_id = Some("req-own".into());
    let (own, _) = call::scope(Call::new().with_correlation("req-amb"), e.record(ev))
        .await
        .unwrap();
    let v: Value = serde_json::from_slice(&own).unwrap();
    assert_eq!(v["metadata"]["correlation_uid"], "req-own");

    // Outside a handler there is none.
    let (outside, _) = e.record(sign_event()).await.unwrap();
    let v: Value = serde_json::from_slice(&outside).unwrap();
    assert!(v["metadata"].get("correlation_uid").is_none());
}

/// A handler of a server of `atoom-socket` that emits from inside the call it serves: it keeps the bytes of the record.
struct Front {
    emitter: Emitter,
    records: Mutex<Vec<Vec<u8>>>,
}

impl TransportService for Front {
    async fn emit(
        &self,
        _ctx: RequestContext,
        _request: ServiceRequest<'_, EmitRequest>,
    ) -> ServiceResult<EmitResponse> {
        let (rec, _) = self.emitter.record(sign_event()).await?;
        self.records.lock().unwrap().push(rec);
        Response::ok(EmitResponse::default())
    }

    async fn receive(
        &self,
        _ctx: RequestContext,
        _request: ServiceRequest<'_, ReceiveRequest>,
    ) -> ServiceResult<ServiceStream<ReceiveResponse>> {
        Err(refusal(ErrorCode::Unimplemented, "unsupported", ""))
    }

    async fn ack(
        &self,
        _ctx: RequestContext,
        _request: ServiceRequest<'_, AckRequest>,
    ) -> ServiceResult<AckResponse> {
        Err(refusal(ErrorCode::Unimplemented, "unsupported", ""))
    }

    async fn capabilities(
        &self,
        _ctx: RequestContext,
        _request: ServiceRequest<'_, CapabilitiesRequest>,
    ) -> ServiceResult<CapabilitiesResponse> {
        Err(refusal(ErrorCode::Unimplemented, "unsupported", ""))
    }
}

/// The default reader is the one the server of the same `atoom-socket` fills: an id that a caller sends on the wire reaches
/// `metadata.correlation_uid` of a record emitted inside the handler, with no plumbing. A product that pins another release
/// of atoom than the emitter's would have two copies of the task-local, and this is the test that would stop it.
#[tokio::test]
async fn the_correlation_id_a_server_reads_from_the_wire_reaches_the_record() {
    let dir = tempfile::tempdir().unwrap();
    let mut u = up(dir.path()).await;
    let front = Arc::new(Front {
        emitter: emitter(&u, false),
        records: Mutex::new(Vec::new()),
    });
    let socket = serve(
        dir.path(),
        "front.sock",
        Arc::clone(&front).register(Router::new()),
        &mut u._stop,
    )
    .await;
    let c = atoom_socket::dial(&socket);
    let client = atoom_transport::atoom::transport::v1alpha1::TransportServiceClient::new(
        c.transport(),
        c.config(),
    );
    call::scope(
        Call::new().with_correlation("req-wire"),
        client.emit(EmitRequest::default()),
    )
    .await
    .unwrap();
    client.emit(EmitRequest::default()).await.unwrap();

    let records = front.records.lock().unwrap();
    assert_eq!(records.len(), 2);
    let v: Value = serde_json::from_slice(&records[0]).unwrap();
    assert_eq!(v["metadata"]["correlation_uid"], "req-wire", "{v}");
    let v: Value = serde_json::from_slice(&records[1]).unwrap();
    assert!(v["metadata"].get("correlation_uid").is_none(), "{v}");
}

/// A product whose server keeps the call elsewhere gives its own reader of the correlation id.
#[tokio::test]
async fn a_product_gives_its_own_reader_of_the_correlation_id() {
    fn own() -> Option<String> {
        Some("req-product".into())
    }
    fn invalid() -> Option<String> {
        Some("not valid!".into())
    }
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let mut cfg = config(&u, false, open_table());
    cfg.correlation = Some(own);
    let e = Emitter::new(cfg.clone()).unwrap();
    let (rec, _) = e.record(sign_event()).await.unwrap();
    let v: Value = serde_json::from_slice(&rec).unwrap();
    assert_eq!(v["metadata"]["correlation_uid"], "req-product");
    cfg.correlation = Some(invalid);
    let e = Emitter::new(cfg).unwrap();
    let (rec, _) = e.record(sign_event()).await.unwrap();
    let v: Value = serde_json::from_slice(&rec).unwrap();
    assert!(v["metadata"].get("correlation_uid").is_none(), "{v}");
}

/// Another client transport carries the emits, and the socket of the configuration is not dialled.
#[tokio::test]
async fn another_client_transport_carries_the_emits() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let mut cfg = config(&u, false, open_table());
    cfg.transport_socket = dir.path().join("nothing-here.sock");
    let client = atoom_socket::dial(&u.emit_socket);
    let e = Emitter::new(cfg)
        .unwrap()
        .with_transport(client.transport(), client.config());
    e.emit(sign_event()).await.unwrap();
    assert_eq!(u.spool.reqs.lock().unwrap().len(), 1);
}

// ---- the note of lost facts (record 0005, "Loss is counted while the process lives")

/// `unmapped.example.lost` of the `n`th request the spool saw: `(process, total, since)`, `None` when absent.
fn lost_of(u: &Up, n: usize) -> Option<(String, i64, i64)> {
    let reqs = u.spool.reqs.lock().unwrap();
    let rec: Value = serde_json::from_slice(&reqs[n].message.payload).unwrap();
    let l = &rec["unmapped"]["example"]["lost"];
    l.is_null().not().then(|| {
        (
            l["process"].as_str().unwrap().to_owned(),
            l["total"].as_i64().unwrap(),
            l["since"].as_i64().unwrap(),
        )
    })
}

/// Emits `ev` and drops the call, as a caller's timeout does, at the moment the spool has the request and has not
/// answered: the cut is made by the spool having the request, not by a clock. A timeout of a few milliseconds is not
/// that: the first call of a process builds the record and dials the socket, which under load takes longer than the
/// timeout, and then the spool has seen nothing. The spool answers only after `CUT_OFF_DELAY`, so the call cannot
/// have finished first; the timeout here only keeps a test that never gets there from hanging.
async fn cut_off_once_the_spool_has_it(e: &Emitter, u: &Up, ev: Event) {
    const CUT_OFF_DELAY: Duration = Duration::from_secs(30);
    let seen = u.spool.reqs.lock().unwrap().len();
    *u.spool.delay.lock().unwrap() = CUT_OFF_DELAY;
    let taken = tokio::time::timeout(Duration::from_secs(20), async {
        while u.spool.reqs.lock().unwrap().len() <= seen {
            tokio::time::sleep(Duration::from_millis(5)).await;
        }
    });
    tokio::select! {
        done = e.emit(ev) => panic!("the spool answered before the call was cut off: {done:?}"),
        taken = taken => taken.expect("the spool never took the request"),
    }
    *u.spool.delay.lock().unwrap() = Duration::ZERO;
}

fn total_of(u: &Up, n: usize) -> Option<i64> {
    lost_of(u, n).map(|l| l.1)
}

fn fail(u: &Up, on: bool) {
    *u.spool.fail.lock().unwrap() = on.then_some(ErrorCode::Unavailable);
}

fn for_tenant(t: &str) -> Event {
    let mut ev = sign_event();
    ev.tenant = t.into();
    ev
}

const FIXED_MS: i64 = 1_793_750_400_000;

/// A failing transport, then a success: the record that gets through names the process, the running
/// total and when the first loss was; the next record carries nothing, because a record that
/// carried the total has been delivered.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn the_next_delivered_record_carries_the_total_of_lost_facts_and_then_stops() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    for _ in 0..3 {
        let err = e.emit(sign_event()).await.unwrap_err();
        assert_eq!(err.code, ErrorCode::Unavailable);
    }
    assert_eq!(u.spool.reqs.lock().unwrap().len(), 3, "no retry");
    assert_eq!(lost_of(&u, 0), None, "nothing was lost before the first");

    fail(&u, false);
    e.emit(sign_event()).await.unwrap();
    let (process, total, since) = lost_of(&u, 3).unwrap();
    assert_eq!((total, since), (3, FIXED_MS));
    assert_eq!(process.len(), 16);
    assert!(
        process
            .bytes()
            .all(|b| b.is_ascii_hexdigit() && !b.is_ascii_uppercase())
    );
    assert_eq!(e.lost(), 3);

    e.emit(sign_event()).await.unwrap();
    assert_eq!(
        lost_of(&u, 4),
        None,
        "the note was carried after it was delivered"
    );
    // A later loss goes on from the same total, in the same process.
    fail(&u, true);
    e.emit(sign_event()).await.unwrap_err();
    fail(&u, false);
    e.emit(sign_event()).await.unwrap();
    let (p2, t2, _) = lost_of(&u, 6).unwrap();
    assert_eq!((p2, t2), (process, 4));
}

/// A blocking emit's failure fails the operation it belongs to, and so does `emit_required`'s:
/// neither is counted. A success of either carries the note like any other record.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn a_failure_the_caller_fails_on_is_not_counted_and_a_success_carries_the_note() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    e.emit_blocking(sign_event()).await.unwrap_err();
    e.emit_required(sign_event()).await.unwrap_err();
    assert_eq!(e.lost(), 0, "a failure the caller fails on was counted");
    fail(&u, false);
    e.emit(sign_event()).await.unwrap();
    assert_eq!(total_of(&u, 2), None);

    fail(&u, true);
    e.emit(sign_event()).await.unwrap_err();
    fail(&u, false);
    e.emit_blocking(sign_event()).await.unwrap();
    assert_eq!(total_of(&u, 4), Some(1));
    fail(&u, true);
    e.emit(sign_event()).await.unwrap_err();
    fail(&u, false);
    e.emit_required(sign_event()).await.unwrap();
    assert_eq!(total_of(&u, 6), Some(2));
}

/// A caller that carries on when a blocking emit fails (a revocation, a change of the ring) loses
/// the fact, so that failure is counted.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn a_blocking_emit_the_caller_carries_on_from_is_counted() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    e.emit_blocking_best_effort(sign_event()).await.unwrap_err();
    assert!(u.spool.reqs.lock().unwrap()[0].blocking);
    fail(&u, false);
    e.emit(sign_event()).await.unwrap();
    assert_eq!(total_of(&u, 1), Some(1));
}

/// A record that carries the note and does not get through leaves it owed: the next record carries
/// it again, with the same time of the first loss.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn a_note_stays_owed_until_a_record_that_carries_it_is_delivered() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    e.emit(sign_event()).await.unwrap_err();
    e.emit(sign_event()).await.unwrap_err(); // total 2
    e.emit(sign_event()).await.unwrap_err(); // carries 2, fails: total 3
    assert_eq!(total_of(&u, 2), Some(2));
    e.emit_blocking(sign_event()).await.unwrap_err(); // carries 3, fails; the total stays 3
    assert_eq!(total_of(&u, 3), Some(3));
    fail(&u, false);
    e.emit(sign_event()).await.unwrap();
    let (_, total, since) = lost_of(&u, 4).unwrap();
    assert_eq!((total, since), (3, FIXED_MS));
}

/// A record that carries the note reaches the spool and its caller then times out. The fact is
/// counted again, so the log holds a total of 1 and then 2 about the same losses: a reader takes
/// the highest and never sums, and nothing is counted twice.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn a_record_delivered_but_cut_off_repeats_the_total_harmlessly() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    e.emit(sign_event()).await.unwrap_err(); // total 1
    fail(&u, false);
    // The record carries 1, the spool takes it, and the caller gives up before the answer.
    cut_off_once_the_spool_has_it(&e, &u, sign_event()).await;
    e.emit(sign_event()).await.unwrap();
    let (a, b) = (lost_of(&u, 1).unwrap(), lost_of(&u, 2).unwrap());
    assert_eq!((a.1, b.1), (1, 2), "the log holds 1 and 2");
    assert_eq!(a.0, b.0, "one process");
    assert_eq!(e.lost(), 2);
    e.emit(sign_event()).await.unwrap();
    assert_eq!(lost_of(&u, 3), None, "the current total was delivered");
}

/// An event the library refuses, or a pseudonym the Mac cannot make, never reaches the transport; as a
/// best-effort fact it is lost and counted, against its own tenant, and the caller still gets the
/// error.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn a_fact_that_never_reaches_the_transport_is_counted_when_best_effort() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, true);
    let mut bad = for_tenant("acme");
    bad.action.activity_name = String::new(); // activity 99 needs a name
    assert_eq!(
        e.emit(bad).await.unwrap_err().code,
        ErrorCode::InvalidArgument
    );
    *u.keys.fail.lock().unwrap() = true;
    let mut person = for_tenant("acme");
    person.subject = Some(Subject {
        tenant: "acme".into(),
        kind: "person".into(),
        value: "p".into(),
        pseudonym: String::new(),
    });
    e.emit(person).await.unwrap_err();
    assert!(u.spool.reqs.lock().unwrap().is_empty());
    e.emit(for_tenant("acme")).await.unwrap();
    assert_eq!(total_of(&u, 0), Some(2));
}

/// One emitter serves many tenants. A loss belongs to the tenant of the lost event, and a record
/// carries only its own tenant's note; a fact with no tenant is the operator's own.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn a_record_carries_only_its_own_tenants_note() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    e.emit(for_tenant("acme")).await.unwrap_err();
    e.emit(for_tenant("acme")).await.unwrap_err();
    e.emit(for_tenant("globex")).await.unwrap_err();
    e.emit(for_tenant("")).await.unwrap_err();
    fail(&u, false);
    for t in ["initech", "globex", "acme", "", "acme"] {
        e.emit(for_tenant(t)).await.unwrap();
    }
    let got: Vec<Option<i64>> = (4..9).map(|n| total_of(&u, n)).collect();
    assert_eq!(got, [None, Some(1), Some(2), Some(1), None]);
    assert_eq!(e.lost(), 4);
}

/// The tenants an emitter keeps a total for are bounded; past the bound a loss is counted in the
/// operator's own bucket, and a tenant past the bound sees no note.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn the_tenants_an_emitter_keeps_a_total_for_are_bounded() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    let over = 20;
    for i in 0..256 + over {
        e.emit(for_tenant(&format!("t{i}"))).await.unwrap_err();
    }
    fail(&u, false);
    let n0 = u.spool.reqs.lock().unwrap().len();
    e.emit(for_tenant(&format!("t{}", 256 + over - 1)))
        .await
        .unwrap();
    assert_eq!(total_of(&u, n0), None, "a tenant past the bound saw a note");
    e.emit(for_tenant("")).await.unwrap();
    assert_eq!(total_of(&u, n0 + 1), Some(i64::from(over)));
}

/// A record that is within the bound only without the note is sent without it and the note stays
/// owed: the fact is not lost to the note, and the next smaller record carries it.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn a_record_too_large_for_the_note_is_sent_without_it_and_the_note_stays_owed() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    e.emit(sign_event()).await.unwrap_err();
    fail(&u, false);
    let mut big = sign_event();
    for i in 0..15 {
        big.product_object
            .insert(format!("k{i:02}"), Value::from("a".repeat(1024)));
    }
    let (base, _) = e.record(big.clone()).await.unwrap();
    let pad = audit_emitter::RECORD_MAX - base.len() - 20 - r#","pad":"""#.len();
    big.product_object
        .insert("pad".into(), Value::from("b".repeat(pad)));
    let (rec, _) = e.record(big.clone()).await.unwrap();
    assert!(rec.len() > audit_emitter::RECORD_MAX - 40, "setup");
    e.emit(big)
        .await
        .expect("the large fact was lost to the note");
    assert_eq!(
        lost_of(&u, 1),
        None,
        "the note was carried by a record it does not fit"
    );
    assert_eq!(e.lost(), 1, "the large fact was counted as lost");
    e.emit(sign_event()).await.unwrap();
    assert_eq!(total_of(&u, 2), Some(1));
}

/// A call dropped before it finishes (a caller's timeout) is a failure too: its
/// fact is counted, and the clones of the emitter share the totals.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn a_call_dropped_by_a_timeout_is_counted_and_clones_share_the_totals() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    cut_off_once_the_spool_has_it(&e, &u, sign_event()).await;
    let clone = e.clone();
    clone.emit(sign_event()).await.unwrap();
    // The first request was cut off after the spool had it; the second carries the loss.
    assert_eq!(total_of(&u, 1), Some(1));
    assert_eq!(e.lost(), 1);
}

/// A caller cannot write the member itself, and the note sits beside the caller's own fields.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn the_note_sits_beside_the_callers_fields_and_a_caller_cannot_write_it() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    e.emit(sign_event()).await.unwrap_err();
    fail(&u, false);
    let mut ev = sign_event();
    ev.product_object
        .insert("purpose".into(), Value::from("token-signing"));
    e.emit(ev).await.unwrap();
    {
        let reqs = u.spool.reqs.lock().unwrap();
        let rec: Value = serde_json::from_slice(&reqs[1].message.payload).unwrap();
        assert_eq!(rec["unmapped"]["example"]["purpose"], "token-signing");
        assert_eq!(rec["unmapped"]["example"]["lost"]["total"], 1);
    }
    let mut ev = sign_event();
    ev.product_object
        .insert("lost".into(), serde_json::json!({"total": 0}));
    let err = e.emit(ev).await.unwrap_err();
    assert_eq!(err.code, ErrorCode::InvalidArgument);
    assert_eq!(
        refusal_reason(&err).as_deref(),
        Some("schema"),
        "a caller wrote unmapped.example.lost"
    );
}

/// `record` builds a message and neither carries a note nor changes a total.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn record_does_not_carry_or_change_the_note() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    e.emit(sign_event()).await.unwrap_err();
    let (rec, _) = e.record(sign_event()).await.unwrap();
    let v: Value = serde_json::from_slice(&rec).unwrap();
    assert!(v.get("unmapped").is_none(), "record carried the note");
    fail(&u, false);
    e.emit(sign_event()).await.unwrap();
    assert_eq!(total_of(&u, 1), Some(1));
}

/// Concurrent failures are all counted, and the total is delivered and then stops.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn concurrent_losses_are_all_counted() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    let n = 40;
    let tasks: Vec<_> = (0..n)
        .map(|_| {
            let e = e.clone();
            tokio::spawn(async move { e.emit(sign_event()).await.unwrap_err() })
        })
        .collect();
    for t in tasks {
        t.await.unwrap();
    }
    fail(&u, false);
    e.emit(sign_event()).await.unwrap();
    e.emit(sign_event()).await.unwrap();
    let last = u.spool.reqs.lock().unwrap().len();
    assert_eq!(total_of(&u, last - 2), Some(n));
    assert_eq!(total_of(&u, last - 1), None);
}

/// Two emitters have different process names, so a reader tells the totals of two processes of one
/// actor apart; a restart is a new one.
///
/// verifies: REQ-AUDIT-186
#[tokio::test]
async fn each_emitter_has_a_process_of_its_own() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let (a, b) = (emitter(&u, false), emitter(&u, false));
    fail(&u, true);
    a.emit(sign_event()).await.unwrap_err();
    b.emit(sign_event()).await.unwrap_err();
    fail(&u, false);
    a.emit(sign_event()).await.unwrap();
    b.emit(sign_event()).await.unwrap();
    assert_ne!(lost_of(&u, 2).unwrap().0, lost_of(&u, 3).unwrap().0);
}

/// The emitter returns the transport's failure and keeps no record for later: when the transport is
/// back it is sent nothing until the next call.
///
/// verifies: REQ-AUDIT-033
#[tokio::test]
async fn a_failed_record_is_returned_and_not_kept_in_memory_for_later() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = emitter(&u, false);
    fail(&u, true);
    for blocking in [false, true] {
        let err = if blocking {
            e.emit_blocking(sign_event()).await
        } else {
            e.emit(sign_event()).await
        }
        .unwrap_err();
        assert_eq!(err.code, ErrorCode::Unavailable);
    }
    fail(&u, false);
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert_eq!(
        u.spool.reqs.lock().unwrap().len(),
        2,
        "a record was sent again"
    );
    e.emit_blocking(sign_event()).await.unwrap();
    let reqs = u.spool.reqs.lock().unwrap();
    let uids: std::collections::HashSet<_> = reqs.iter().map(|r| r.message.id.clone()).collect();
    assert_eq!(uids.len(), 3, "a failed record was sent again");
}

// ---- the action table (record 0004, "The action table, the catalogue and validation")

/// verifies: REQ-AUDIT-022, REQ-AUDIT-099
///
/// With a closed table, an action that is not a row and a record that does not validate are refused before the
/// transport sees anything; a record that validates is sent.
#[tokio::test]
async fn the_emitter_refuses_an_unknown_action_and_a_record_that_does_not_validate() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = closed_emitter(&u);

    let mut unknown = sign_event();
    unknown.action.name = "key.open".into();
    unknown.action.activity_name = "Open".into();
    let err = e.emit(unknown).await.unwrap_err();
    assert_eq!(err.code, ErrorCode::InvalidArgument);
    assert_eq!(refusal_reason(&err).as_deref(), Some("schema"));

    let mut good = serde_json::Map::new();
    for (k, v) in [
        ("purpose", "token-signing"),
        ("key_id", "k1"),
        ("caller", "signer"),
    ] {
        good.insert(k.into(), Value::from(v));
    }
    let mut extra = good.clone();
    extra.insert("extra".into(), Value::from("x"));
    let mut missing = good.clone();
    missing.remove("key_id");
    let mut spaced = good.clone();
    spaced.insert("key_id".into(), Value::from("a secret value"));
    for (name, object) in [
        ("a member the row lacks", extra),
        ("a required member missing", missing),
        ("a name with a space", spaced),
    ] {
        let mut ev = sign_event();
        ev.product_object = object;
        let err = e.emit(ev).await.unwrap_err();
        assert_eq!(err.code, ErrorCode::InvalidArgument, "{name}");
        assert_eq!(refusal_reason(&err).as_deref(), Some("schema"), "{name}");
    }
    assert!(
        u.spool.reqs.lock().unwrap().is_empty(),
        "something reached the transport"
    );

    let mut ev = sign_event();
    ev.product_object = good;
    e.emit(ev).await.unwrap();
    assert_eq!(u.spool.reqs.lock().unwrap().len(), 1);
}

/// verifies: REQ-AUDIT-186
///
/// The note of lost facts is part of the record, so the schema covers it: after a failed emit, the next record of any
/// action carries `unmapped.<product>.lost`, and the emitter's own validation accepts it.
#[tokio::test]
async fn the_record_that_carries_the_note_of_lost_facts_validates() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = closed_emitter(&u);
    let mut begin = sign_event();
    for (k, v) in [
        ("purpose", "token-signing"),
        ("key_id", "k1"),
        ("caller", "signer"),
    ] {
        begin.product_object.insert(k.into(), Value::from(v));
    }
    *u.spool.fail.lock().unwrap() = Some(ErrorCode::Unavailable);
    // The first fails at the spool (the record is valid), and is counted.
    e.emit(begin.clone()).await.unwrap_err();
    *u.spool.fail.lock().unwrap() = None;
    e.emit(begin).await.unwrap();
    assert_eq!(e.lost(), 1);
    let reqs = u.spool.reqs.lock().unwrap();
    let rec: Value = serde_json::from_slice(&reqs.last().unwrap().message.payload).unwrap();
    assert_eq!(rec["unmapped"]["example"]["lost"]["total"], 1, "{rec}");
}

/// The action of `open_table` with two meters: a count of success, and a count of success and failure.
fn metered_table() -> Arc<Table> {
    static ROWS: &[Row] = &[Row {
        name: "key.sign",
        component: "key",
        class: 6003,
        activities: &[Activity {
            id: 99,
            name: "Sign",
        }],
        outcomes: &[1, 2],
        meters: &[
            Meter {
                name: "example.requests",
                unit: "requests",
                kind: MeterKind::Count,
                combine: "",
                outcomes: &[],
                retired: false,
            },
            Meter {
                name: "example.attempts",
                unit: "requests",
                kind: MeterKind::Count,
                combine: "",
                outcomes: &[1, 2],
                retired: false,
            },
        ],
    }];
    static SCHEMAS: &[(&str, &str)] = &[
        (DEFS_NAME, "{}"),
        ("key.sign.schema.json", r#"{"type":"object"}"#),
    ];
    Arc::new(Table::new(ROWS, SCHEMAS).unwrap())
}

fn metered_event(status: Status, uses: &[(&str, i64)]) -> Event {
    let mut ev = sign_event();
    ev.status = status;
    ev.tenant = "acme".into();
    if status == Status::Failure {
        ev.status_code = "refused".into();
    }
    ev.usage = Some(Usage {
        customer_id: "cust-42".into(),
        product_id: "example".into(),
        organization_id: Some("org-7".into()),
        uses: uses
            .iter()
            .map(|(m, a)| Use {
                meter: (*m).into(),
                amount: *a,
            })
            .collect(),
        ..Usage::default()
    });
    ev
}

fn reason_and_path(e: &connectrpc::ConnectError) -> (String, String) {
    let r = atoom_common::refusal::detail(e).expect("a Refusal detail");
    (r.reason, r.field_path)
}

/// verifies: REQ-AUDIT-108, REQ-AUDIT-110, REQ-AUDIT-189
#[tokio::test]
async fn one_call_builds_the_record_and_its_usage_events_under_one_message_id() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = Emitter::new(config(&u, false, metered_table())).unwrap();
    let ev = metered_event(
        Status::Success,
        &[("example.requests", 2), ("example.attempts", 1)],
    );
    e.emit_required(ev.clone()).await.unwrap();
    e.emit_blocking(ev).await.unwrap();

    let reqs = u.spool.reqs.lock().unwrap();
    assert_eq!(reqs.len(), 2);
    for r in reqs.iter() {
        assert!(
            r.blocking,
            "a message with usage must wait until it is durable"
        );
        let m = &*r.message;
        assert_eq!(m.payload.first(), Some(&ENVELOPE_VERSION));
        let (rec, events) = split_payload(&m.payload).unwrap();
        let rec: Value = serde_json::from_slice(rec).unwrap();
        assert_eq!(rec["metadata"]["uid"], m.id.as_str());
        assert_eq!(events.len(), 2);
        for (i, raw) in events.iter().enumerate() {
            let ev: Value = serde_json::from_slice(raw).unwrap();
            assert_eq!(ev["id"], format!("{}/{i}", m.id));
            assert_eq!(ev["source"], "key");
            assert_eq!(ev["subject"], "acme");
            assert_eq!(ev["time"], "2026-11-04T00:00:00.000Z");
            assert_eq!(ev["data"]["customer_id"], "cust-42");
            assert_eq!(ev["data"]["product_id"], "example");
            assert_eq!(ev["data"]["organization_id"], "org-7");
        }
    }
    assert_ne!(reqs[0].message.id, reqs[1].message.id);
}

/// A failure that no listed meter records writes its record and carries no usage (record 0007), so its
/// message is the bare record, sent as the call sends it.
#[tokio::test]
async fn a_message_without_usage_events_is_the_bare_record() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = Emitter::new(config(&u, false, metered_table())).unwrap();
    e.emit_required(metered_event(Status::Failure, &[("example.requests", 1)]))
        .await
        .unwrap();
    e.emit_required(sign_event()).await.unwrap();
    let (msg, _) = e.message(sign_event()).await.unwrap();
    assert_eq!(msg.first(), Some(&b'{'));
    let reqs = u.spool.reqs.lock().unwrap();
    for r in reqs.iter() {
        assert_eq!(r.message.payload.first(), Some(&b'{'));
        assert!(!r.blocking);
    }
}

/// verifies: REQ-AUDIT-189
#[tokio::test]
async fn a_best_effort_call_that_carries_usage_is_refused_not_downgraded() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = Emitter::new(config(&u, false, metered_table())).unwrap();
    let ev = metered_event(Status::Success, &[("example.requests", 1)]);
    for err in [
        e.emit(ev.clone()).await.unwrap_err(),
        e.emit_blocking_best_effort(ev.clone()).await.unwrap_err(),
    ] {
        assert_eq!(err.code, ErrorCode::FailedPrecondition);
        assert_eq!(reason_and_path(&err), ("call".into(), "usage".into()));
    }
    assert!(u.spool.reqs.lock().unwrap().is_empty());
    assert_eq!(e.lost(), 0, "a usage record is never counted as lost");
}

/// verifies: REQ-AUDIT-189
#[tokio::test]
async fn an_operation_whose_usage_the_transport_does_not_accept_fails_and_counts_no_loss() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = Emitter::new(config(&u, false, metered_table())).unwrap();
    fail(&u, true);
    e.emit_required(metered_event(Status::Success, &[("example.requests", 1)]))
        .await
        .unwrap_err();
    assert_eq!(e.lost(), 0);
    // A best-effort security fact under the same failure is lost and counted (record 0005).
    e.emit(sign_event()).await.unwrap_err();
    assert_eq!(e.lost(), 1);
}

#[tokio::test]
async fn an_undeclared_meter_is_refused_before_anything_is_sent() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let metered = Emitter::new(config(&u, false, metered_table())).unwrap();
    let err = metered
        .emit_required(metered_event(Status::Success, &[("example.unknown", 1)]))
        .await
        .unwrap_err();
    assert_eq!(
        reason_and_path(&err),
        ("meter".into(), "usage.uses[0].meter".into())
    );
    // An action whose row declares no meter carries none.
    let err = emitter(&u, false)
        .emit_required(metered_event(Status::Success, &[("example.requests", 1)]))
        .await
        .unwrap_err();
    assert_eq!(
        reason_and_path(&err),
        ("meter".into(), "usage.uses[0].meter".into())
    );
    assert!(u.spool.reqs.lock().unwrap().is_empty());
}

/// verifies: REQ-AUDIT-272
#[tokio::test]
async fn a_caller_supplied_message_id_is_the_records_and_the_events_prefix() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = Emitter::new(config(&u, false, metered_table())).unwrap();
    let id = new_uuid_v7(1_793_750_400_000);
    let mut ev = metered_event(
        Status::Success,
        &[("example.requests", 2), ("example.attempts", 1)],
    );
    ev.message_id = Some(id.clone());
    // The same operation, tried twice: the product passes the id of the first attempt.
    e.emit_required(ev.clone()).await.unwrap();
    e.emit_required(ev.clone()).await.unwrap();
    {
        let reqs = u.spool.reqs.lock().unwrap();
        assert_eq!(reqs.len(), 2);
        for r in reqs.iter() {
            let m = &*r.message;
            assert!(m.id == id);
            let (rec, events) = split_payload(&m.payload).unwrap();
            let rec: Value = serde_json::from_slice(rec).unwrap();
            assert!(rec["metadata"]["uid"] == id.as_str());
            for (i, raw) in events.iter().enumerate() {
                let ue: Value = serde_json::from_slice(raw).unwrap();
                assert!(ue["id"] == format!("{id}/{i}").as_str());
            }
        }
        // Both attempts built the same bytes at the same clock: the writer's dedup by message id stores them once.
        assert_eq!(reqs[0].message.payload, reqs[1].message.payload);
    }
    assert!(e.message(ev.clone()).await.unwrap().1 == id);
    assert!(e.record(ev.clone()).await.unwrap().1 == id);
    // Without an id the emitter still makes a fresh one for each call.
    ev.message_id = None;
    e.emit_required(ev.clone()).await.unwrap();
    e.emit_required(ev).await.unwrap();
    let reqs = u.spool.reqs.lock().unwrap();
    let (a, b) = (&reqs[2].message.id, &reqs[3].message.id);
    assert!(a != b && *a != id && *b != id);
}

/// verifies: REQ-AUDIT-272
#[tokio::test]
async fn a_message_id_that_is_not_a_uuid_v7_or_is_far_from_the_clock_is_refused_before_anything_is_sent()
 {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = Emitter::new(config(&u, true, metered_table())).unwrap();
    let hour = 3_600_000;
    for (id, path) in [
        ("order-1234".to_owned(), "message_id"),
        (
            "01a1a3da-fc00-4000-8011-223344556677".to_owned(),
            "message_id",
        ),
        (new_uuid_v7(1_793_750_400_000 - hour), "message_id.time"),
        (new_uuid_v7(1_793_750_400_000 + hour), "message_id.time"),
    ] {
        let mut ev = metered_event(Status::Success, &[("example.requests", 1)]);
        ev.subject = Some(Subject {
            tenant: "acme".into(),
            kind: "person".into(),
            value: "u-1".into(),
            pseudonym: String::new(),
        });
        ev.message_id = Some(id.clone());
        let err = e.emit_required(ev).await.unwrap_err();
        assert_eq!(err.code, ErrorCode::FailedPrecondition);
        assert_eq!(reason_and_path(&err), ("message_id".into(), path.into()));
        assert!(!err.to_string().contains(&id), "the error shows the id");
    }
    assert!(u.spool.reqs.lock().unwrap().is_empty());
    assert!(
        u.keys.reqs.lock().unwrap().is_empty(),
        "the id is checked before the seal host is asked"
    );
    // A refused usage call is the operation's failure, not a lost fact.
    assert_eq!(e.lost(), 0);
    // A best-effort call with a bad id is a lost fact, like any other refusal of an event.
    let mut ev = sign_event();
    ev.message_id = Some("order-1234".into());
    e.emit(ev).await.unwrap_err();
    assert_eq!(e.lost(), 1);
}

fn an_hour_before_now() -> SystemTime {
    fixed_now() - Duration::from_secs(3600)
}

/// verifies: REQ-AUDIT-272
#[tokio::test]
async fn a_message_prebuilt_an_hour_earlier_is_sent_unchanged_under_its_own_id() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    // The product builds the whole message at action time, and stores the bytes with its action.
    let mut cfg = config(&u, false, metered_table());
    cfg.now = Some(an_hour_before_now);
    let builder = Emitter::new(cfg).unwrap();
    let id = new_uuid_v7(1_793_750_400_000 - 3_600_000);
    let mut ev = metered_event(Status::Success, &[("example.requests", 2)]);
    ev.message_id = Some(id.clone());
    let (stored, mid) = builder.message(ev.clone()).await.unwrap();
    assert!(mid == id);

    // An hour later the relay sends the stored bytes through an emitter whose clock has moved on.
    let relay = Emitter::new(config(&u, false, metered_table())).unwrap();
    // Building and sending at once is checked against the clock: the same id is an hour away from it.
    let err = relay.emit_required(ev).await.unwrap_err();
    assert_eq!(
        reason_and_path(&err),
        ("message_id".into(), "message_id.time".into())
    );
    assert!(u.spool.reqs.lock().unwrap().is_empty());
    // Sending the prebuilt bytes is not.
    relay.send_message(&id, &stored).await.unwrap();
    relay.send_message(&id, &stored).await.unwrap();
    {
        let reqs = u.spool.reqs.lock().unwrap();
        assert_eq!(reqs.len(), 2);
        for r in reqs.iter() {
            assert!(r.message.id == id);
            assert_eq!(r.message.payload, stored, "the payload changed");
            assert!(r.blocking, "not blocking");
        }
    }
    // A repeat is the same id and the same bytes: the writer's dedup by id stores it once (the writer's
    // `TestAMessageBuiltHoursEarlierIsSealedLateOnceAndStaleOnlyPastTheWindow`).
    assert_eq!(relay.lost(), 0);
    // A failure of the transport is the relay's to retry, and is not counted either.
    *u.spool.fail.lock().unwrap() = Some(ErrorCode::Unavailable);
    relay.send_message(&id, &stored).await.unwrap_err();
    assert_eq!(relay.lost(), 0);
}

/// verifies: REQ-AUDIT-272
#[tokio::test]
async fn send_message_refuses_a_frame_that_the_writer_would_not_take() {
    let dir = tempfile::tempdir().unwrap();
    let u = up(dir.path()).await;
    let e = Emitter::new(config(&u, false, metered_table())).unwrap();
    let id = new_uuid_v7(1_793_750_400_000);
    let mut ev = metered_event(Status::Success, &[("example.requests", 1)]);
    ev.message_id = Some(id.clone());
    let (good, _) = e.message(ev.clone()).await.unwrap();
    // The record of the same id with its time an hour away, bare: no emitter makes it.
    let (record, _) = split_payload(&good).unwrap();
    let mut rec: Value = serde_json::from_slice(record).unwrap();
    rec["time"] = Value::from(1_793_750_400_000_i64 + 3_600_000);
    let skewed = serde_json::to_vec(&rec).unwrap();
    let other = new_uuid_v7(1_793_750_400_000);
    let bare = format!(r#"{{"metadata":{{"uid":"{id}"}}}}"#).into_bytes();
    let cases: [(&str, &str, &[u8], &str, &str); 5] = [
        (
            "not a UUIDv7",
            "order-1234",
            &good,
            "message_id",
            "message_id",
        ),
        (
            "not the record's",
            &other,
            &good,
            "message_id",
            "metadata.uid",
        ),
        (
            "far from the time",
            &id,
            &skewed,
            "message_id",
            "message_id.time",
        ),
        ("no envelope", &id, b"garbage", "envelope", "version"),
        (
            "not the schema's",
            &id,
            &bare,
            "schema",
            "metadata.event_code",
        ),
    ];
    for (name, id, payload, reason, path) in cases {
        let err = e.send_message(id, payload).await.unwrap_err();
        assert_eq!(
            reason_and_path(&err),
            (reason.into(), path.into()),
            "{name}"
        );
        assert!(
            !err.to_string().contains(id),
            "{name}: the error shows the id"
        );
    }
    assert!(u.spool.reqs.lock().unwrap().is_empty());
    e.send_message(&id, &good).await.unwrap();
    assert_eq!(u.spool.reqs.lock().unwrap().len(), 1);
}
