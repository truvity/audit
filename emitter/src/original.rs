//! A repair (record 0050) is a new message that names, in `original_id`, the id of the message whose row was too old to be
//! sent, or whose content a person had to correct. The record holds it in the product object, beside `lost`, and each usage event in `data`. The name is reserved: a
//! product's table declares no field of it, and a caller's product object carries no member of it. The Go package does the
//! same, and `vectors/original-id-vectors.json` holds both to it.

use atoom_common::refusal::new as refusal;
use connectrpc::error::ErrorCode;
use serde_json::Value;

use crate::{Result, parse_uuid_v7};

/// The member of the product object and of a usage event's `data` that holds the original id.
pub(crate) const ORIGINAL_ID_KEY: &str = "original_id";

/// Says whether `original` may be the `original_id` of a message whose id has the time `message_ms`: a `UUIDv7` in the
/// canonical form (`failed_precondition`, reason `original_id`, path `original_id`) whose time is earlier, to the
/// millisecond (path `original_id.time`). The error never holds either id.
pub(crate) fn check_original_id(original: &str, message_ms: i64) -> Result<()> {
    let refuse = |path| refusal(ErrorCode::FailedPrecondition, ORIGINAL_ID_KEY, path);
    match parse_uuid_v7(original) {
        None => Err(refuse(ORIGINAL_ID_KEY)),
        Some(ms) if ms >= message_ms => Err(refuse("original_id.time")),
        Some(_) => Ok(()),
    }
}

/// Checks the `original_id` of the product object of a record and takes it out before the schema of the action sees the
/// record: the member is the emitter's own and a catalogue need not name it, so that a catalogue made before record 0050
/// takes a repair. `Err` holds the path of a malformed value.
pub(crate) fn set_aside(record: &mut Value) -> std::result::Result<(), String> {
    set_aside_member(record, ORIGINAL_ID_KEY, |value, message_ms| {
        match (value.as_str(), message_ms) {
            (Some(original), Some(ms)) => check_original_id(original, ms).is_ok(),
            _ => false,
        }
    })
}

/// Takes the member `key` out of the product object of a record, if it is there and well formed: `ok` is given its value and
/// the time of `metadata.uid`. The product object that held nothing else goes with it. `Err` holds the path of a malformed
/// value.
pub(crate) fn set_aside_member(
    record: &mut Value,
    key: &str,
    ok: impl Fn(&Value, Option<i64>) -> bool,
) -> std::result::Result<(), String> {
    let name = record["metadata"]["product"]["name"]
        .as_str()
        .unwrap_or("")
        .to_owned();
    let message_ms = record["metadata"]["uid"].as_str().and_then(parse_uuid_v7);
    let Some(root) = record.as_object_mut() else {
        return Ok(());
    };
    let Some(unmapped) = root.get_mut("unmapped").and_then(Value::as_object_mut) else {
        return Ok(());
    };
    let Some(object) = unmapped.get_mut(&name).and_then(Value::as_object_mut) else {
        return Ok(());
    };
    let Some(value) = object.remove(key) else {
        return Ok(());
    };
    if !ok(&value, message_ms) {
        let plain = !name.is_empty()
            && name
                .bytes()
                .all(|c| c.is_ascii_alphanumeric() || b"_.-".contains(&c));
        return Err(if plain {
            format!("unmapped.{name}.{key}")
        } else {
            "record".to_owned()
        });
    }
    if object.is_empty() {
        unmapped.remove(&name);
        if unmapped.is_empty() {
            root.remove("unmapped");
        }
    }
    Ok(())
}
