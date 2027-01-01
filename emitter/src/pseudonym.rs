//! A pseudonym is `p1.<YYYYMM>.<22 characters>` (record 0011, "Pseudonyms"). The emitter makes one from a subject's identifier
//! with the [`Mac`](crate::Mac), or takes a ready one that the caller made itself
//! ([`Subject::pseudonym`](crate::Subject::pseudonym), record 0054).

use base64::Engine as _;
use base64::engine::general_purpose::URL_SAFE_NO_PAD;
use connectrpc::ConnectError;
use connectrpc::error::ErrorCode;

use atoom_common::refusal::new as refusal;

use crate::uuid::parse_uuid_v7;
use crate::{Result, epoch_of};

/// How much of the MAC a pseudonym keeps: the first 128 bits.
const PSEUDONYM_BYTES: usize = 16;
const PREFIX: &str = "p1.";
const EPOCH_LEN: usize = 6;
/// 16 bytes in base64url without padding are 22 characters.
const VALUE_LEN: usize = 22;
/// The tolerance of the month of a ready pseudonym at the edge of a month, on both sides (record 0054), in milliseconds.
const EDGE_MS: i64 = 120_000;

/// The input of the keyed hash of a pseudonym (record 0011, "Pseudonyms"): the scope, the tenant, the kind of identity and its
/// identifier, each with its length in bytes as a 4-byte big-endian integer in front, so that the parts are unambiguous:
/// `("ab","c")` and `("a","bc")` differ. The label is not in it: the host of the key binds it in
/// ([`MacRequest::label`](crate::MacRequest::label)), so a product that hashes with a key of its own binds what its `Mac` bound.
/// [`format_pseudonym`] turns the hash into the pseudonym. The emitter makes its pseudonyms with these two functions.
#[must_use]
pub fn pseudonym_input(scope: &str, tenant: &str, kind: &str, identifier: &str) -> Vec<u8> {
    let mut b = Vec::new();
    for part in [scope, tenant, kind, identifier] {
        // An identifier is far below 4 GiB.
        b.extend_from_slice(&u32::try_from(part.len()).unwrap_or(u32::MAX).to_be_bytes());
        b.extend_from_slice(part.as_bytes());
    }
    b
}

/// The pseudonym of a keyed hash in the month `epoch`, as `YYYYMM` in UTC: `p1.<epoch>.<the first 128 bits of mac, base64url
/// without padding>`. `mac` is the whole output of the keyed hash, HMAC-SHA384 in record 0011, or at least its first 16 bytes.
///
/// # Errors
///
/// `invalid_argument`, reason `schema`, path `subject.pseudonym`, for an epoch that is not a month; `internal`, reason `schema`,
/// path `subject`, for a shorter `mac`, a fault of its host. The error holds no value.
pub fn format_pseudonym(epoch: &str, mac: &[u8]) -> Result<String> {
    if !valid_epoch(epoch.as_bytes()) {
        return Err(refuse_pseudonym());
    }
    let Some(head) = mac.get(..PSEUDONYM_BYTES) else {
        return Err(refusal(ErrorCode::Internal, "schema", "subject"));
    };
    Ok(format!("{PREFIX}{epoch}.{}", URL_SAFE_NO_PAD.encode(head)))
}

/// Whether `s` is `YYYYMM` with a month from 01 to 12.
fn valid_epoch(s: &[u8]) -> bool {
    s.len() == EPOCH_LEN
        && s.iter().all(u8::is_ascii_digit)
        && matches!((s[4], s[5]), (b'0', b'1'..=b'9') | (b'1', b'0'..=b'2'))
}

/// Whether `s` is exactly of the form of [`format_pseudonym`]. The last of the 22 characters holds two bits of the 16 bytes and
/// four zero bits, so it is one of `A`, `Q`, `g` and `w`.
pub(crate) fn valid_pseudonym(s: &str) -> bool {
    const VALUE: usize = PREFIX.len() + EPOCH_LEN + 1;
    let b = s.as_bytes();
    b.len() == VALUE + VALUE_LEN
        && b.starts_with(PREFIX.as_bytes())
        && b[VALUE - 1] == b'.'
        && valid_epoch(&b[PREFIX.len()..VALUE - 1])
        && b[VALUE..]
            .iter()
            .all(|&c| c.is_ascii_alphanumeric() || c == b'-' || c == b'_')
        && matches!(b[b.len() - 1], b'A' | b'Q' | b'g' | b'w')
}

/// Holds the month of a ready pseudonym, whose form is checked already, to the time of the record (record 0054): the month of
/// `time_ms`, or of a time at most two minutes from it across the edge of a month. With `original_id`, a canonical `UUIDv7`, the
/// month of the old id's time is taken too, in the same way.
pub(crate) fn check_pseudonym_month(
    pseudonym: &str,
    time_ms: i64,
    original_id: Option<&str>,
) -> Result<()> {
    let month = pseudonym
        .get(PREFIX.len()..PREFIX.len() + EPOCH_LEN)
        .unwrap_or("");
    // The tolerance is far shorter than a month, so the two ends and the time itself name every month in reach.
    let near = |ms: i64| {
        [ms.saturating_sub(EDGE_MS), ms, ms.saturating_add(EDGE_MS)]
            .into_iter()
            .any(|at| epoch_of(at) == month)
    };
    if near(time_ms) || original_id.and_then(parse_uuid_v7).is_some_and(near) {
        return Ok(());
    }
    Err(refuse_pseudonym())
}

/// The refusal of a ready pseudonym of the wrong form or month: a fault of the row that holds it.
pub(crate) fn refuse_pseudonym() -> ConnectError {
    refusal(ErrorCode::InvalidArgument, "schema", "subject.pseudonym")
}
