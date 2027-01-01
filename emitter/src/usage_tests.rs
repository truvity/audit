#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The shared usage vectors of `vectors/usage-vectors.json`, which the Go package passes too, and the checks of the
//! meters of a table.

use serde_json::Value;

use crate::tests::{arr, parse, refusal_of as reason_path, text};
use crate::usage::rfc3339_ms;
use crate::{
    Activity, DEFS_NAME, MAX_USAGE_EVENTS, Meter, MeterKind, Row, Status, Table, Usage, UsageInput,
    Use, build_usage, encode_payload, split_payload, valid_customer_id, valid_meter,
    valid_product_id, valid_unit,
};

const USAGE: &str = include_str!("../vectors/usage-vectors.json");
const NAMES: &str = include_str!("../vectors/usage-names.json");

fn leak<T>(v: Vec<T>) -> &'static [T] {
    Box::leak(v.into_boxed_slice())
}

fn leak_str(s: &str) -> &'static str {
    Box::leak(s.to_owned().into_boxed_str())
}

fn meters_of(v: &Value) -> &'static [Meter] {
    leak(
        arr(v, "meters")
            .iter()
            .map(|m| Meter {
                name: leak_str(text(m, "name")),
                unit: leak_str(text(m, "unit")),
                kind: if text(m, "kind") == "gauge" {
                    MeterKind::Gauge
                } else {
                    MeterKind::Count
                },
                combine: leak_str(text(m, "combine")),
                outcomes: leak(
                    m.get("outcomes")
                        .and_then(Value::as_array)
                        .map(|l| l.iter().map(|o| o.as_i64().unwrap()).collect())
                        .unwrap_or_default(),
                ),
                retired: m.get("retired").and_then(Value::as_bool).unwrap_or(false),
            })
            .collect(),
    )
}

fn status_of(v: &Value) -> Status {
    if v["status"] == 2 {
        Status::Failure
    } else {
        Status::Success
    }
}

fn usage_of(v: &Value) -> Usage {
    Usage {
        customer_id: text(v, "customer_id").into(),
        product_id: text(v, "product_id").into(),
        organization_id: v.get("organization_id").map(|o| o.as_str().unwrap().into()),
        request_id: text(v, "request_id").into(),
        key: text(v, "key").into(),
        uses: arr(v, "uses")
            .iter()
            .map(|u| Use {
                meter: text(u, "meter").into(),
                amount: u["amount"].as_i64().unwrap(),
            })
            .collect(),
    }
}

fn unhex(s: &str) -> Vec<u8> {
    (0..s.len())
        .step_by(2)
        .map(|i| u8::from_str_radix(&s[i..i + 2], 16).unwrap())
        .collect()
}

fn hex(b: &[u8]) -> String {
    b.iter().map(|x| format!("{x:02x}")).collect()
}

/// verifies: REQ-AUDIT-095, REQ-AUDIT-110, REQ-AUDIT-190
#[test]
fn the_usage_vectors() {
    let v = parse(USAGE);
    assert_eq!(v["max_events"].as_u64(), Some(MAX_USAGE_EVENTS as u64));
    let meters = meters_of(&v);
    let cases = arr(&v, "cases");
    assert!(!cases.is_empty());
    for c in cases {
        let usage = usage_of(&c["usage"]);
        let got = build_usage(&UsageInput {
            component: text(c, "component"),
            uid: text(c, "uid"),
            time_ms: c["time_ms"].as_i64().unwrap(),
            tenant: text(c, "tenant"),
            status: status_of(c),
            meters,
            usage: &usage,
            original_id: "",
        })
        .unwrap_or_else(|e| panic!("{}: {e:?}", text(c, "name")));
        let want: Vec<&str> = arr(c, "expected")
            .iter()
            .map(|e| e.as_str().unwrap())
            .collect();
        let got: Vec<String> = got
            .into_iter()
            .map(|b| String::from_utf8(b).unwrap())
            .collect();
        assert_eq!(got, want, "{}", text(c, "name"));
    }
}

/// verifies: REQ-AUDIT-132, REQ-AUDIT-193, REQ-AUDIT-194, REQ-AUDIT-195
#[test]
fn the_usage_refusal_vectors() {
    let v = parse(USAGE);
    let meters = meters_of(&v);
    for c in arr(&v, "refusals") {
        let usage = usage_of(&c["usage"]);
        let err = build_usage(&UsageInput {
            component: "billing",
            uid: "01950000-0000-7000-8000-000000000001",
            time_ms: 1,
            tenant: "acme",
            status: status_of(c),
            meters,
            usage: &usage,
            original_id: "",
        })
        .expect_err(text(c, "name"));
        assert_eq!(
            reason_path(&err),
            (text(c, "reason").into(), text(c, "path").into()),
            "{}",
            text(c, "name")
        );
    }
}

#[test]
fn the_envelope_vectors() {
    let v = parse(USAGE);
    for c in arr(&v, "envelopes") {
        let name = text(c, "name");
        let record = text(c, "record").as_bytes();
        let events: Vec<Vec<u8>> = arr(c, "events")
            .iter()
            .map(|e| e.as_str().unwrap().as_bytes().to_vec())
            .collect();
        let got = encode_payload(record, &events).unwrap();
        assert_eq!(hex(&got), text(c, "payload_hex"), "{name}");
        // The bytes fix the hash: the crate has no SHA-384, and the Go package checks `sha384`.
        let (rec, evs) = split_payload(&got).unwrap();
        assert_eq!(rec, record, "{name}");
        assert_eq!(evs.len(), events.len(), "{name}");
        for (a, b) in evs.iter().zip(&events) {
            assert_eq!(*a, b.as_slice(), "{name}");
        }
    }
    for c in arr(&v, "envelope_refusals") {
        let p = unhex(text(c, "payload_hex"));
        let err = split_payload(&p).expect_err(text(c, "name"));
        assert_eq!(
            reason_path(&err),
            ("envelope".into(), text(c, "path").into()),
            "{}",
            text(c, "name")
        );
    }
}

#[test]
fn the_time_of_use_is_rfc_3339_in_utc_with_milliseconds() {
    assert_eq!(rfc3339_ms(0), "1970-01-01T00:00:00.000Z");
    assert_eq!(rfc3339_ms(1_793_750_400_123), "2026-11-04T00:00:00.123Z");
    assert_eq!(rfc3339_ms(951_825_599_999), "2000-02-29T11:59:59.999Z");
    assert_eq!(rfc3339_ms(4_102_444_800_000), "2100-01-01T00:00:00.000Z");
}

static DOCS: &[(&str, &str)] = &[
    (DEFS_NAME, "{}"),
    ("key.sign.schema.json", r#"{"type":"object"}"#),
    ("key.read.schema.json", r#"{"type":"object"}"#),
];

const COUNT: Meter = Meter {
    name: "example.requests",
    unit: "requests",
    kind: MeterKind::Count,
    combine: "",
    outcomes: &[],
    retired: false,
};

fn row(name: &'static str, meters: &'static [Meter]) -> Row {
    Row {
        name,
        component: "key",
        class: 6003,
        activities: &[Activity {
            id: 99,
            name: "Sign",
        }],
        outcomes: &[1],
        meters,
    }
}

#[test]
fn the_table_refuses_a_meter_no_document_could_declare() {
    let m = |name, unit, kind, combine, outcomes| Meter {
        name,
        unit,
        kind,
        combine,
        outcomes,
        retired: false,
    };
    let cases: Vec<(&str, Vec<Row>)> = vec![
        (
            "a name that is not a word",
            vec![row(
                "key.sign",
                leak(vec![m(
                    "Example Requests",
                    "requests",
                    MeterKind::Count,
                    "",
                    &[],
                )]),
            )],
        ),
        (
            "a unit that is not a word",
            vec![row(
                "key.sign",
                leak(vec![m(
                    "example.requests",
                    "Requests",
                    MeterKind::Count,
                    "",
                    &[],
                )]),
            )],
        ),
        (
            "a gauge without combining",
            vec![row(
                "key.sign",
                leak(vec![m(
                    "example.stored",
                    "bytes",
                    MeterKind::Gauge,
                    "",
                    &[],
                )]),
            )],
        ),
        (
            "a count with a combination",
            vec![row(
                "key.sign",
                leak(vec![m(
                    "example.requests",
                    "requests",
                    MeterKind::Count,
                    "max",
                    &[],
                )]),
            )],
        ),
        (
            "an unknown outcome",
            vec![row(
                "key.sign",
                leak(vec![m(
                    "example.requests",
                    "requests",
                    MeterKind::Count,
                    "",
                    &[3],
                )]),
            )],
        ),
        (
            "an outcome twice",
            vec![row(
                "key.sign",
                leak(vec![m(
                    "example.requests",
                    "requests",
                    MeterKind::Count,
                    "",
                    &[1, 1],
                )]),
            )],
        ),
        (
            "a meter twice in a row",
            vec![row("key.sign", leak(vec![COUNT, COUNT]))],
        ),
        (
            "two declarations differ",
            vec![
                row("key.sign", leak(vec![COUNT])),
                row(
                    "key.read",
                    leak(vec![m(
                        "example.requests",
                        "bytes",
                        MeterKind::Count,
                        "",
                        &[],
                    )]),
                ),
            ],
        ),
    ];
    for (name, rows) in cases {
        let Err(e) = Table::new(leak(rows), DOCS) else {
            panic!("{name}: accepted");
        };
        assert!(e.contains("meter"), "{name}: {e}");
    }
    // One meter named alike by two rows is one declaration.
    let rows = leak(vec![
        row("key.sign", leak(vec![COUNT])),
        row("key.read", leak(vec![COUNT])),
    ]);
    assert!(Table::new(rows, DOCS).is_ok());
}

/// Whether the emitter takes a usage part with these identifiers.
fn usage_taken(customer: &str, product: &str, organisation: &str) -> bool {
    let usage = Usage {
        customer_id: customer.into(),
        product_id: product.into(),
        organization_id: Some(organisation.into()),
        uses: vec![Use {
            meter: COUNT.name.into(),
            amount: 1,
        }],
        ..Usage::default()
    };
    build_usage(&UsageInput {
        component: "billing",
        uid: "01950000-0000-7000-8000-000000000001",
        time_ms: 1,
        tenant: "acme",
        status: Status::Success,
        meters: &[COUNT],
        usage: &usage,
        original_id: "",
    })
    .is_ok()
}

/// Whether a table takes a row with this one meter.
fn meter_taken(name: &str, unit: &str) -> bool {
    let meter = Meter {
        name: leak_str(name),
        unit: leak_str(unit),
        ..COUNT
    };
    Table::new(leak(vec![row("key.sign", leak(vec![meter]))]), DOCS).is_ok()
}

/// The names of a usage event have one form in both emitters, the writer and the configuration loader. For each value, the
/// function a product calls and the emitter's own refusal give the answer of the file.
///
/// verifies: REQ-AUDIT-297
#[test]
fn the_names_of_a_usage_event_have_one_form() {
    let names = parse(NAMES);
    type Check = fn(&str) -> bool;
    let forms: [(&str, &str, Check, Check); 5] = [
        ("meter", "meter", valid_meter, |v| {
            meter_taken(v, "requests")
        }),
        ("unit", "unit", valid_unit, |v| meter_taken("a", v)),
        ("product_id", "product_id", valid_product_id, |v| {
            usage_taken("c", v, "o")
        }),
        ("customer_id", "customer_id", valid_customer_id, |v| {
            usage_taken(v, "p", "o")
        }),
        ("organization_id", "customer_id", valid_customer_id, |v| {
            usage_taken("c", "p", v)
        }),
    ];
    for (name, key, valid, taken) in forms {
        let values = names.get(key).unwrap();
        for (list, want) in [("accept", true), ("refuse", false)] {
            let list = arr(values, list);
            assert!(!list.is_empty(), "{name}: no values");
            for v in list {
                let v = v.as_str().unwrap();
                assert_eq!(valid(v), want, "{name} {v:?}: the exported check");
                assert_eq!(taken(v), want, "{name} {v:?}: the emitter's refusal");
            }
        }
    }
}
