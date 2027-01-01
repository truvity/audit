//! `lost` is the emitter's own note of the best-effort facts of a record's tenant that it failed to deliver (record 0005):
//! `{"process": id, "total": n, "since": ms}`. The emitter writes it into the product object; no product's schema needs to
//! name it.
//!
//! The Go package does the same.

use serde_json::Value;

use crate::canonical::MAX_SAFE_INT;
use crate::record::LOST_KEY;

/// Checks the `lost` of the product object of a record and takes it out. `Ok` says whether there was one. The value is the
/// object of the three members and no other, with the bounds and forms of `caller_lost`. `Err` holds the path of the member
/// that is wrong, or of `lost` when the object itself is.
pub(crate) fn set_aside(record: &mut Value) -> std::result::Result<bool, String> {
    let present = std::cell::Cell::new(false);
    let wrong = std::cell::Cell::new("");
    crate::original::set_aside_member(record, LOST_KEY, |value, _| {
        present.set(true);
        let Some(o) = value.as_object().filter(|o| o.len() == 3) else {
            return false;
        };
        let (Some(process), Some(total), Some(since)) =
            (o.get("process"), o.get("total"), o.get("since"))
        else {
            return false;
        };
        let at_least = |v: &Value, min| {
            v.as_i64()
                .is_some_and(|i| (min..=MAX_SAFE_INT).contains(&i))
        };
        let member = if !process.as_str().is_some_and(crate::caller_lost::process_id) {
            ".process"
        } else if !at_least(total, 1) {
            ".total"
        } else if !at_least(since, 0) {
            ".since"
        } else {
            return true;
        };
        wrong.set(member);
        false
    })
    .map_err(|path| {
        if path == "record" {
            path
        } else {
            format!("{path}{}", wrong.get())
        }
    })?;
    Ok(present.get())
}
