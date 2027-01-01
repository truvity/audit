//! The usage part of a message (records 0006, 0007, 0017 and 0021; `docs/reference/usage-event.md`). One call builds
//! the security record and its usage events under one message id: each event is a CloudEvents 1.0 event in structured
//! mode, as RFC 8785 JSON, whose id is the record's `metadata.uid`, a slash and its position in the usage part. The Go
//! package of the same directory makes the same bytes, and `vectors/usage-vectors.json` keeps the two in step.

use connectrpc::error::ErrorCode;
use serde_json::{Map, Value};

use crate::canonical::{MAX_SAFE_INT, canonical, invalid};
use crate::{RECORD_MAX, Result, Status};

/// The most usage events one message carries (record 0022).
pub const MAX_USAGE_EVENTS: usize = 64;
/// The first byte of a payload that carries usage events: not `{`, so a writer tells it apart from a bare record without
/// guessing (`docs/reference/emitters.md`, "The message").
pub const ENVELOPE_VERSION: u8 = 0x01;
/// The width of each length and of the count of the envelope: 4 bytes, big-endian.
const LEN_BYTES: usize = 4;

/// The kind of a meter (record 0007): a count adds up over any span, a gauge is an absolute sample.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum MeterKind {
    /// `count`.
    Count,
    /// `gauge`.
    Gauge,
}

/// One meter an action may carry, as the action table names it and a `Meter` document declares it (record 0007,
/// `docs/reference/config-kinds.md`).
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Meter {
    /// The CloudEvents `type` of its events, e.g. `example.requests`.
    pub name: &'static str,
    /// A lower-case word, e.g. `requests`.
    pub unit: &'static str,
    /// Count or gauge.
    pub kind: MeterKind,
    /// For a gauge: `avg`, `max` or `last`; empty for a count.
    pub combine: &'static str,
    /// The outcomes it records (`status_id`: 1 success, 2 failure); empty is success alone.
    pub outcomes: &'static [i64],
    /// A retired meter stays in the table, and no release emits it.
    pub retired: bool,
}

impl Meter {
    /// Whether the meter records an action of the outcome: only a listed outcome becomes usage evidence, and the default
    /// is success (record 0007, "Only declared outcomes become usage evidence").
    fn records(&self, s: Status) -> bool {
        if self.outcomes.is_empty() {
            return s == Status::Success;
        }
        self.outcomes.contains(&(s as i64))
    }

    /// Whether two declarations of one meter name agree: a meter is one document, whichever rows name it.
    pub(crate) fn same_as(&self, o: &Meter) -> bool {
        self.name == o.name
            && self.unit == o.unit
            && self.kind == o.kind
            && self.combine == o.combine
            && self.retired == o.retired
            && self.records(Status::Success) == o.records(Status::Success)
            && self.records(Status::Failure) == o.records(Status::Failure)
    }
}

/// One measurement of a usage part: a meter of the action's row and a signed amount within +-(2^53-1).
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Use {
    /// The meter's name.
    pub meter: String,
    /// The amount, in the meter's unit.
    pub amount: i64,
}

/// The usage part of an event (records 0006, 0017 and 0021). It holds no personal data: the identifiers are opaque ids,
/// and a value with the shape of an e-mail address is refused.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Usage {
    /// `data.customer_id`. Required.
    pub customer_id: String,
    /// `data.product_id`. Required.
    pub product_id: String,
    /// `data.organization_id`: `None` when the product does not know the organisation, which is left out. A present and
    /// empty value is refused: absent is valid, empty is not (record 0017).
    pub organization_id: Option<String>,
    /// `data.request_id`; empty when there is none.
    pub request_id: String,
    /// The CloudEvents `subject`, the aggregation key: a key of the product's own within the tenant, never personal data.
    /// Empty is the event's tenant, and with no tenant either the event has no subject.
    pub key: String,
    /// The measurements, one usage event each, in order. At least one and at most [`MAX_USAGE_EVENTS`].
    pub uses: Vec<Use>,
}

// The forms of the names of a usage part (record 0049). `vectors/usage-names.json` holds values that each takes and refuses;
// the Go package, the writer and the configuration loader are held to the same file.

/// Whether s is 1 to max ASCII letters, digits and octets of more.
fn id_of(s: &str, max: usize, more: &[u8]) -> bool {
    (1..=max).contains(&s.len())
        && s.bytes()
            .all(|c| c.is_ascii_alphanumeric() || more.contains(&c))
}

/// Whether s is a lower-case letter, then lower-case letters, digits and octets of more, at most max in all.
fn word_of(s: &str, max: usize, more: &[u8]) -> bool {
    let b = s.as_bytes();
    (1..=max).contains(&b.len())
        && b[0].is_ascii_lowercase()
        && b[1..]
            .iter()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || more.contains(c))
}

/// The form of a request id and a key, the value type `ident` of the action table: an id, never text.
fn ident(s: &str) -> bool {
    id_of(s, 256, b"._:/+=@~*-")
}

/// The form of a customer and an organisation: an `ident` without `/`, of at most 128 characters.
fn payer(s: &str) -> bool {
    id_of(s, 128, b"._:+=@~*-")
}

/// The form of a product.
fn product(s: &str) -> bool {
    word_of(s, 63, b"-")
}

/// Whether `s` may be the `customer_id` of a usage event, and so also the `organization_id`, which has the same form: 1 to
/// 128 characters of `A-Z`, `a-z`, `0-9` and `._:+=@~*-`, with no `@` between two non-empty parts and no pseudonym (record
/// 0049). An absent `organization_id` is `None`; `""` is not valid. The same corpus, `vectors/usage-names.json`, runs
/// through the Go package; so for [`valid_product_id`], [`valid_meter`] and [`valid_unit`].
#[must_use]
pub fn valid_customer_id(s: &str) -> bool {
    ident_ok(payer, s)
}

/// Whether `s` may be the `product_id` of a usage event: a lower-case letter, then at most 62 of `a-z`, `0-9` and `-`. It
/// is not the form of [`Config::product`](crate::Config::product).
#[must_use]
pub fn valid_product_id(s: &str) -> bool {
    ident_ok(product, s)
}

/// Whether `s` may be the name of a meter: a lower-case letter, then at most 63 of `a-z`, `0-9`, `_`, `.` and `-`. It says
/// nothing about whether an action's row declares the meter.
#[must_use]
pub fn valid_meter(s: &str) -> bool {
    word_of(s, 64, b"_.-")
}

/// Whether `s` may be the unit of a meter: a lower-case letter, then at most 31 of `a-z`, `0-9` and `_`.
#[must_use]
pub fn valid_unit(s: &str) -> bool {
    word_of(s, 32, b"_")
}

/// Whether s has the form of a pseudonym (record 0011, "Pseudonyms"): `p1.<YYYYMM>.<first 128 bits, base64url, no padding>`. A
/// usage event carries no pseudonym (record 0006), so an identifier of this shape is refused, as the writer refuses it.
/// The value may hold it anywhere, behind a prefix such as `x:` too.
fn pseudonym_shaped(s: &str) -> bool {
    let b = s.as_bytes();
    (0..b.len()).any(|i| {
        let rest = &b[i..];
        rest.len() >= 3 + 6 + 1 + 22
            && rest.starts_with(b"p1.")
            && rest[3..9].iter().all(u8::is_ascii_digit)
            && rest[9] == b'.'
            && rest[10..32]
                .iter()
                .all(|&c| c.is_ascii_alphanumeric() || c == b'_' || c == b'-')
    })
}

/// Whether s holds an `@` between two non-empty parts, a dot after it or not: an address of a local domain is personal data too.
/// A usage identifier is refused for it, as the writer refuses it; the records keep the e-mail shape of `email_shaped`.
fn at_shaped(s: &str) -> bool {
    let b = s.as_bytes();
    let part = |c: u8| c != b'@' && !c.is_ascii_whitespace();
    (1..b.len().saturating_sub(1)).any(|i| b[i] == b'@' && part(b[i - 1]) && part(b[i + 1]))
}

/// Whether s is of the form, is not the shape of an address and holds no pseudonym.
fn ident_ok(form: fn(&str) -> bool, s: &str) -> bool {
    form(s) && !at_shaped(s) && !pseudonym_shaped(s)
}

/// Refuses a value that [`ident_ok`] does not take.
fn check_ident(form: fn(&str) -> bool, s: &str, path: &str) -> Result<()> {
    if !ident_ok(form, s) {
        return Err(invalid("schema", path));
    }
    Ok(())
}

/// Checks a usage part against the meters of its action's row: the identifiers, and for each use a declared, unretired
/// meter and an amount within bounds. The first refusal names its member, never a value.
pub(crate) fn validate_usage(u: &Usage, meters: &[Meter]) -> Result<()> {
    if u.uses.is_empty() {
        return Err(invalid("schema", "usage.uses"));
    }
    if u.uses.len() > MAX_USAGE_EVENTS {
        return Err(invalid("bound", "usage.uses"));
    }
    check_ident(payer, &u.customer_id, "usage.customer_id")?;
    check_ident(product, &u.product_id, "usage.product_id")?;
    if let Some(o) = &u.organization_id {
        check_ident(payer, o, "usage.organization_id")?;
    }
    for (v, path) in [
        (u.request_id.as_str(), "usage.request_id"),
        (u.key.as_str(), "usage.key"),
    ] {
        if !v.is_empty() {
            check_ident(ident, v, path)?;
        }
    }
    for (i, x) in u.uses.iter().enumerate() {
        match meters.iter().find(|m| m.name == x.meter) {
            // Record 0007: the emitter refuses a meter that no Meter document declares, and no release emits a retired one.
            Some(m) if !m.retired => {}
            _ => return Err(invalid("meter", &format!("usage.uses[{i}].meter"))),
        }
        if !(-MAX_SAFE_INT..=MAX_SAFE_INT).contains(&x.amount) {
            return Err(invalid("bound", &format!("usage.uses[{i}].amount")));
        }
    }
    Ok(())
}

/// Everything the usage events of a message depend on, resolved: [`build_usage`] takes it, so that the bytes depend on
/// no clock.
#[derive(Clone, Debug)]
pub struct UsageInput<'a> {
    /// The CloudEvents `source`: the emitting component.
    pub component: &'a str,
    /// The message id, the record's `metadata.uid`.
    pub uid: &'a str,
    /// The time of use, in Unix milliseconds: the record's time.
    pub time_ms: i64,
    /// The event's tenant, the subject when [`Usage::key`] is empty.
    pub tenant: &'a str,
    /// The outcome of the action.
    pub status: Status,
    /// The meters of the action's row.
    pub meters: &'a [Meter],
    /// The usage part.
    pub usage: &'a Usage,
    /// `data.original_id` of each event of a repair (record 0050), as [`Event::original_id`](crate::Event::original_id);
    /// empty for none.
    pub original_id: &'a str,
}

/// Checks a usage part and lays out its usage events, each as RFC 8785 bytes, in order. Only a use whose meter records
/// the outcome becomes an event, so a refusal carries none (record 0007); the position `n` of an event's id counts the
/// events built, from 0. It is the pure builder behind the emitter, for the shared vectors.
///
/// # Errors
///
/// `invalid_argument` with the reason `schema`, `meter` or `bound` and the path of the member, never a value.
pub fn build_usage(inp: &UsageInput<'_>) -> Result<Vec<Vec<u8>>> {
    let u = inp.usage;
    validate_usage(u, inp.meters)?;
    if !inp.original_id.is_empty() {
        let uid_ms = crate::parse_uuid_v7(inp.uid).unwrap_or(0);
        crate::original::check_original_id(inp.original_id, uid_ms)?;
    }
    let subject = if u.key.is_empty() { inp.tenant } else { &u.key };
    let when = rfc3339_ms(inp.time_ms);
    let mut out: Vec<Vec<u8>> = Vec::new();
    for x in &u.uses {
        let Some(m) = inp.meters.iter().find(|m| m.name == x.meter) else {
            continue; // validate_usage refused it
        };
        if !m.records(inp.status) {
            continue;
        }
        let mut data = Map::new();
        data.insert("unit".into(), m.unit.into());
        data.insert("amount".into(), x.amount.into());
        data.insert("customer_id".into(), u.customer_id.clone().into());
        data.insert("product_id".into(), u.product_id.clone().into());
        if let Some(o) = &u.organization_id {
            data.insert("organization_id".into(), o.clone().into());
        }
        if !u.request_id.is_empty() {
            data.insert("request_id".into(), u.request_id.clone().into());
        }
        if !inp.original_id.is_empty() {
            data.insert("original_id".into(), inp.original_id.into());
        }
        let mut ev = Map::new();
        ev.insert("specversion".into(), "1.0".into());
        ev.insert("id".into(), format!("{}/{}", inp.uid, out.len()).into());
        ev.insert("source".into(), inp.component.into());
        ev.insert("type".into(), m.name.into());
        ev.insert("time".into(), when.clone().into());
        ev.insert("datacontenttype".into(), "application/json".into());
        ev.insert("data".into(), Value::Object(data));
        if !subject.is_empty() {
            ev.insert("subject".into(), subject.into());
        }
        let b = canonical(&Value::Object(ev))?;
        if b.len() > RECORD_MAX {
            return Err(invalid("bound", "usage"));
        }
        out.push(b);
    }
    Ok(out)
}

/// The time of use as RFC 3339 in UTC with milliseconds, `YYYY-MM-DDTHH:MM:SS.mmmZ` (days to civil date by Howard
/// Hinnant's algorithm).
pub(crate) fn rfc3339_ms(ms: i64) -> String {
    let days = ms.div_euclid(86_400_000);
    let in_day = ms.rem_euclid(86_400_000);
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z.rem_euclid(146_097);
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let day = doy - (153 * mp + 2) / 5 + 1;
    let month = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = yoe + era * 400 + i64::from(month <= 2);
    let (h, mi, s, milli) = (
        in_day / 3_600_000,
        in_day / 60_000 % 60,
        in_day / 1000 % 60,
        in_day % 1000,
    );
    format!("{year:04}-{month:02}-{day:02}T{h:02}:{mi:02}:{s:02}.{milli:03}Z")
}

/// The payload of a message: the bare record when there are no usage events, byte for byte the payload of a message
/// without usage; otherwise the versioned envelope of record 0022: the version byte
/// `0x01`, the record's length and the record, the count of events, and each event's length and the event. Every length
/// and the count are 4 bytes, big-endian.
///
/// The framing is the one place the envelope's bytes are made, so that a change of it is a change here and in
/// [`split_payload`].
///
/// # Errors
///
/// `invalid_argument` with the reason `bound` for more than [`MAX_USAGE_EVENTS`] events.
pub fn encode_payload(record: &[u8], events: &[Vec<u8>]) -> Result<Vec<u8>> {
    if events.is_empty() {
        return Ok(record.to_vec());
    }
    if events.len() > MAX_USAGE_EVENTS {
        return Err(invalid("bound", "usage"));
    }
    let len = |n: usize| u32::try_from(n).map_err(|_| invalid("bound", "usage"));
    let mut b = Vec::with_capacity(
        1 + 2 * LEN_BYTES
            + record.len()
            + events.iter().map(|e| LEN_BYTES + e.len()).sum::<usize>(),
    );
    b.push(ENVELOPE_VERSION);
    b.extend_from_slice(&len(record.len())?.to_be_bytes());
    b.extend_from_slice(record);
    b.extend_from_slice(&len(events.len())?.to_be_bytes());
    for e in events {
        b.extend_from_slice(&len(e.len())?.to_be_bytes());
        b.extend_from_slice(e);
    }
    Ok(b)
}

/// The record and the usage events of a payload made by [`encode_payload`].
pub type Parts<'a> = (&'a [u8], Vec<&'a [u8]>);

/// Reads a payload made by [`encode_payload`]: a bare record (it begins with `{`) comes back with no events, and an
/// envelope as its record and its events. It does not check what the parts hold.
///
/// # Errors
///
/// `invalid_argument` with the reason `envelope` for an unknown version byte, a length that runs past the end, a part
/// above [`RECORD_MAX`], an envelope with no events or more than [`MAX_USAGE_EVENTS`], a count that disagrees with the
/// frames, and trailing bytes.
pub fn split_payload(payload: &[u8]) -> Result<Parts<'_>> {
    let bad = |what: &str| atoom_common::refusal::new(ErrorCode::InvalidArgument, "envelope", what);
    let Some((&first, mut rest)) = payload.split_first() else {
        return Err(bad("payload"));
    };
    if first == b'{' {
        return Ok((payload, Vec::new()));
    }
    if first != ENVELOPE_VERSION {
        return Err(bad("version"));
    }
    let read_u32 = |rest: &mut &[u8]| -> Option<usize> {
        let (head, tail) = rest.split_at_checked(LEN_BYTES)?;
        *rest = tail;
        usize::try_from(u32::from_be_bytes(head.try_into().ok()?)).ok()
    };
    let take = |rest: &mut &'_ [u8]| -> Option<usize> {
        let l = read_u32(rest)?;
        (l != 0 && l <= RECORD_MAX && l <= rest.len()).then_some(l)
    };
    let l = take(&mut rest).ok_or_else(|| bad("record"))?;
    let (record, tail) = rest.split_at(l);
    rest = tail;
    let count = read_u32(&mut rest).ok_or_else(|| bad("count"))?;
    if count == 0 || count > MAX_USAGE_EVENTS {
        return Err(bad("count"));
    }
    let mut events = Vec::with_capacity(count);
    for i in 0..count {
        let l = take(&mut rest).ok_or_else(|| bad(&format!("events[{i}]")))?;
        let (e, tail) = rest.split_at(l);
        rest = tail;
        events.push(e);
    }
    if !rest.is_empty() {
        return Err(bad("trailing"));
    }
    Ok((record, events))
}

/// Refuses the meters of a row that a `Meter` document could not declare: a name or unit not of its form (record 0049), a gauge
/// without `avg`, `max` or `last`, a count with a combination, an outcome other than success and failure or one listed
/// twice, and a meter twice in the row.
pub(crate) fn check_meters(action: &str, meters: &[Meter]) -> std::result::Result<(), String> {
    for (i, m) in meters.iter().enumerate() {
        let bad = |what: &str| {
            format!(
                "audit table: the meter {:?} of the action {action:?}: {what}",
                m.name
            )
        };
        if !valid_meter(m.name) {
            return Err(bad(
                "the name is not a lower-case letter and at most 63 of a-z, 0-9, '_', '.' and '-'",
            ));
        }
        if meters[..i].iter().any(|p| p.name == m.name) {
            return Err(bad("it is twice in the row"));
        }
        if !valid_unit(m.unit) {
            return Err(bad(
                "the unit is not a lower-case letter and at most 31 of a-z, 0-9 and '_'",
            ));
        }
        match m.kind {
            MeterKind::Count if !m.combine.is_empty() => {
                return Err(bad("a count has no combination"));
            }
            MeterKind::Gauge if !matches!(m.combine, "avg" | "max" | "last") => {
                return Err(bad("a gauge combines by avg, max or last"));
            }
            _ => {}
        }
        for (j, o) in m.outcomes.iter().enumerate() {
            if !matches!(o, 1 | 2) || m.outcomes[..j].contains(o) {
                return Err(bad("the outcomes are success and failure, each once"));
            }
        }
    }
    Ok(())
}
