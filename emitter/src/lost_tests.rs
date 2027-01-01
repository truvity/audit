#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! `lost` against a schema that does not name it. The vectors are those the Go package and the writer pass too.

use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};

use connectrpc::ConnectError;
use serde_json::Value;

use crate::occurred_tests::{Keys, Sent, emitter, event};
use crate::tests::{arr, parse, refusal_of, text};
use crate::{Activity, DEFS_NAME, EmitFuture, EmitRequest, Row, Sink, Table, split_payload};

const LOST: &str = include_str!("../vectors/lost-vectors.json");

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

/// A closed document of an action whose product object is the one given.
fn table(object: &str) -> Table {
    let document = format!(
        r#"{{"type":"object","additionalProperties":false,"properties":{{"activity_id":{{}},"activity_name":{{}},"actor":{{}},"api":{{}},"category_uid":{{}},"class_uid":{{}},"metadata":{{}},"severity_id":{{}},"src_endpoint":{{}},"status_id":{{}},"time":{{}},"type_uid":{{}},"unmapped":{{"type":"object","additionalProperties":false,"properties":{{"example":{object}}}}}}}}}"#
    );
    let schemas: &'static [(&str, &str)] = Box::leak(Box::new([
        (DEFS_NAME, "{}"),
        ("key.sign.schema.json", &*document.leak()),
    ]));
    Table::new(ROWS, schemas).unwrap()
}

/// A transport that fails while it is told to.
#[derive(Default)]
struct Failing {
    fail: AtomicBool,
    sent: Arc<Sent>,
}

impl Sink for Failing {
    fn emit(&self, req: EmitRequest) -> EmitFuture<'_> {
        if self.fail.load(Ordering::SeqCst) {
            return Box::pin(async { Err(ConnectError::unavailable("spool full")) });
        }
        self.sent.emit(req)
    }
}

/// A closed product object that does not name `lost` takes the records that follow a lost fact: they carry `lost`.
#[tokio::test]
async fn a_closed_schema_takes_the_lost() {
    let transport = Arc::new(Failing::default());
    let (sent, keys) = (Arc::clone(&transport.sent), Arc::<Keys>::default());
    let mut e = emitter(&sent, &keys).with_table(Arc::new(table(
        r#"{"type":"object","additionalProperties":false,"properties":{"purpose":{"type":"string"}}}"#,
    )));
    e.transport = Arc::clone(&transport) as Arc<dyn Sink>;
    let mut ev = event("", None);
    ev.subject = None;
    ev.tenant = "t-1".into();
    transport.fail.store(true, Ordering::SeqCst);
    e.emit(ev.clone()).await.expect_err("the fact is lost");
    transport.fail.store(false, Ordering::SeqCst);
    ev.product_object.insert("purpose".into(), "signing".into());
    e.emit(ev.clone()).await.unwrap();
    ev.product_object.clear();
    e.emit(ev).await.unwrap();
    let reqs = sent.reqs();
    assert_eq!(reqs.len(), 2);
    let (rec, _) = split_payload(&reqs[0].message.payload).unwrap();
    let rec: Value = serde_json::from_slice(rec).unwrap();
    assert_eq!(rec["unmapped"]["example"]["lost"]["total"], 1);
}

/// A validator takes a well-formed `lost` against a closed schema that does not name it and refuses any other value at the
/// member. A schema that declares `lost` keeps what it accepted, also one that requires it.
#[test]
fn a_validator_holds_the_lost() {
    let documents = [
        r#"{"type":"object","additionalProperties":false}"#,
        r#"{"type":"object","additionalProperties":false,"properties":{"lost":{"type":"object"}}}"#,
        r#"{"type":"object","additionalProperties":false,"required":["lost"],"properties":{"lost":{"type":"object"}}}"#,
    ];
    let f = parse(LOST);
    for object in documents {
        let table = table(object);
        for c in arr(&f, "cases") {
            let (name, lost) = (text(c, "name"), &c["lost"]);
            let got = table.validate(
                format!(
                    r#"{{"metadata":{{"event_code":"key.sign","product":{{"name":"example"}}}},"unmapped":{{"example":{{"lost":{lost}}}}}}}"#
                )
                .as_bytes(),
            );
            if c["ok"].as_bool() == Some(true) {
                got.unwrap();
            } else {
                assert_eq!(
                    refusal_of(&got.expect_err(name)),
                    (
                        "schema".into(),
                        format!("unmapped.example.lost{}", text(c, "at"))
                    ),
                    "{object}: {name}"
                );
            }
        }
    }
}
