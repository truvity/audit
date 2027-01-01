//! A caller of a serving process counts the best-effort facts that it lost before a call or without an answer, and reports
//! the total in `caller_lost` (record 0052). The record holds it in the product object, beside the emitter's own `lost`, and has its bounds and forms.
//! The name is reserved: a product's table declares no field of it, and a caller's product object carries no member of it.
//! The Go package does the same, and `vectors/caller-lost-vectors.json` holds both to it.

use atoom_common::refusal::new as refusal;
use connectrpc::error::ErrorCode;
use serde_json::Value;

use crate::Result;
use crate::canonical::MAX_SAFE_INT;

/// The member of the product object that holds the caller's count.
pub(crate) const CALLER_LOST_KEY: &str = "caller_lost";

/// 16 lower-case hex digits, the form of the process of `lost`.
pub(crate) fn process_id(s: &str) -> bool {
    s.len() == 16 && s.bytes().all(|c| matches!(c, b'0'..=b'9' | b'a'..=b'f'))
}

/// Holds the three values to the bounds and forms of `lost`. The path names the member and never the value.
pub(crate) fn check_caller_lost(process: &str, total: i64, since: i64) -> Result<()> {
    let refuse = |reason, member: &str| {
        Err(refusal(
            ErrorCode::InvalidArgument,
            reason,
            &format!("{CALLER_LOST_KEY}.{member}"),
        ))
    };
    if !process_id(process) {
        return refuse("schema", "process");
    }
    if total > MAX_SAFE_INT {
        return refuse("bound", "total");
    }
    if total < 1 {
        return refuse("schema", "total");
    }
    if since > MAX_SAFE_INT {
        return refuse("bound", "since");
    }
    if since < 0 {
        return refuse("schema", "since");
    }
    Ok(())
}

/// Checks the `caller_lost` of the product object of a record and takes it out before the schema of the action sees the
/// record, as `original::set_aside` does and for the same reason: a catalogue made before record 0052 takes it. The value
/// is the object of the three members and no other. `Err` holds the path of a malformed value.
pub(crate) fn set_aside(record: &mut Value) -> std::result::Result<(), String> {
    crate::original::set_aside_member(record, CALLER_LOST_KEY, |value, _| {
        let Some(o) = value.as_object().filter(|o| o.len() == 3) else {
            return false;
        };
        match (
            o.get("process").and_then(Value::as_str),
            o.get("total").and_then(Value::as_i64),
            o.get("since").and_then(Value::as_i64),
        ) {
            (Some(process), Some(total), Some(since)) => {
                check_caller_lost(process, total, since).is_ok()
            }
            _ => false,
        }
    })
}
