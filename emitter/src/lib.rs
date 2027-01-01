//! The audit emitter (record 0002, "Five pieces"): a library inside each emitting process. It holds
//! no credential, and from one call it builds one message, an OCSF 1.9.0 security record as RFC
//! 8785 canonical JSON (record 0004, "The record format"), checked against the product's action
//! table, and hands it to atoom's transport port.
//!
//! The emitter speaks audit's neutral model (record 0003): a product, its components, a scope and
//! a tenant. A product configures it with its own names ([`Config`]), its action table
//! ([`Table`]) and, for records that name a person, a [`Mac`] of the `pseudonym` purpose. The
//! product's own facts go into one object, `unmapped.<product>`.
//!
//! A person is never named in a record. The emitter asks the [`Mac`] under the tenant's
//! `pseudonym` key before the record leaves the process (record 0011, "Pseudonyms"), so a
//! [`Subject`] becomes `p1.<YYYYMM>.<first 128 bits of the MAC>`. A caller that holds a pseudonym key of its own gives the
//! pseudonym itself instead ([`Subject::pseudonym`], record 0054).
//!
//! [`Emitter::emit`] hands the message over and returns; [`Emitter::emit_blocking`] returns only
//! when the transport says the message is durable (record 0002, "The transport"). Delivery is at
//! least once and the writer removes a repeat by `metadata.uid`. The library keeps no queue and
//! does not retry: the transport driver behind the socket is the durable buffer, and a failure is
//! returned to the caller, who logs it.
//!
//! A best-effort fact that cannot be delivered ([`Emitter::emit`], or
//! [`Emitter::emit_blocking_best_effort`]) is lost, and the emitter counts it in memory, for the
//! tenant of the event. A record of that tenant carries the running total of the process as
//! `unmapped.<product>.lost` (`process`, `total`, `since`) until a record that carries the current
//! total has been delivered, so a repeat is harmless and a reader takes the highest total of a
//! process and never sums (record 0005, "Loss is counted while the process lives"). The total is
//! not a queue and nothing is resent; a process that exits with an unreported total takes it with
//! it. A call that is dropped before it finishes (a caller's timeout) counts as a failure.
//! [`Emitter::emit_required`] is `emit` for a caller that fails its operation on an error: that
//! fact is not lost and is not counted.
//!
//! The usage part (records 0006, 0007, 0017 and 0021): an event of a metered action carries
//! [`Event::usage`], the measurements of the meters its row declares. The same call builds one
//! usage event, a CloudEvents 1.0 event as RFC 8785 JSON with the id `<metadata.uid>/<n>`, for
//! each use whose meter records the outcome, and the message carries the record and its events in
//! the versioned envelope ([`encode_payload`]). Only [`Emitter::emit_required`] and
//! [`Emitter::emit_blocking`] carry a usage part; a message with usage events waits until the
//! transport holds it durably, and the best-effort calls refuse an event with usage, because a
//! usage record is never dropped and never counted as lost.
//!
//! The Go package of the same directory produces the same bytes from the same input, and the
//! shared vectors of `vectors/` keep the two in step.

mod caller_lost;
mod canonical;
mod declared;
mod lost;
mod names;
mod original;
mod policy;
mod pseudonym;
mod record;
mod refusal_kind;
mod table;
mod usage;
mod uuid;

use std::collections::HashMap;
use std::fmt;
use std::future::Future;
use std::path::PathBuf;
use std::pin::Pin;
use std::sync::{Arc, Mutex, PoisonError};
use std::time::{SystemTime, UNIX_EPOCH};

use atoom_common::refusal::new as refusal;
use atoom_transport::atoom::transport::v1alpha1::{EmitRequest, Message, TransportServiceClient};
use connectrpc::ConnectError;
use connectrpc::client::{ClientConfig, ClientTransport};
use connectrpc::error::ErrorCode;
use serde_json::{Map, Value};

pub use canonical::canonical;
pub use names::sender_name;
pub use policy::{POLICY_VERSION, check_policy, max_cost, valid_release};
pub use pseudonym::{format_pseudonym, pseudonym_input};
pub use record::{USER_TYPE_WORKLOAD, WORKLOAD_NAME_MAX, is_canonical_workload_name};
pub use refusal_kind::{RefusalKind, refusal_kind};
pub use table::{Activity, DEFS_NAME, Row, Table, check_documents};
pub use usage::{
    ENVELOPE_VERSION, MAX_USAGE_EVENTS, Meter, MeterKind, Parts, Usage, UsageInput, Use,
    build_usage, encode_payload, split_payload, valid_customer_id, valid_meter, valid_product_id,
    valid_unit,
};
pub use uuid::{MESSAGE_ID_SKEW_MS, new_uuid_v7, parse_uuid_v7};

/// Says whether `id` may be the message id of a record made at `time_ms`: a UUIDv7 in the canonical form
/// (`failed_precondition`, reason `message_id`, path `message_id`), whose time is within [`MESSAGE_ID_SKEW_MS`] of
/// `time_ms` (`failed_precondition`, reason `message_id`, path `message_id.time`). The error never holds the id.
///
/// # Errors
///
/// The refusal above.
pub fn check_message_id(id: &str, time_ms: i64) -> Result<()> {
    let Some(ms) = parse_uuid_v7(id) else {
        return Err(refusal(
            ErrorCode::FailedPrecondition,
            "message_id",
            "message_id",
        ));
    };
    if ms.abs_diff(time_ms) > MESSAGE_ID_SKEW_MS.unsigned_abs() {
        return Err(refusal(
            ErrorCode::FailedPrecondition,
            "message_id",
            "message_id.time",
        ));
    }
    Ok(())
}

/// How far behind the emitter's clock [`Event::occurred_at`] may be, and how far the id of a message that
/// [`Emitter::send_message`] sends may be, in milliseconds: 13 days (records 0046 and 0050). The writer quarantines after
/// 14 days, where the product does not see it: one day is the margin.
pub const OCCURRED_AT_MAX_AGE_MS: i64 = 13 * 24 * 60 * 60 * 1000;
/// How far ahead of the emitter's clock [`Event::occurred_at`] may be, in milliseconds.
pub const OCCURRED_AT_MAX_AHEAD_MS: i64 = 120_000;

/// The time of the record of an event that is built at the clock `now_ms`: [`Event::occurred_at`] when the event carries
/// it, and `now_ms` otherwise. It holds the caller's message id to that time (record 0034), and the time to the bounds of
/// record 0046. Every refusal is `failed_precondition` and holds no value.
fn record_time(ev: &Event, now_ms: i64) -> Result<i64> {
    let Some(at) = ev.occurred_at else {
        if let Some(id) = &ev.message_id {
            check_message_id(id, now_ms)?;
        }
        return Ok(now_ms);
    };
    let refuse = |path| refusal(ErrorCode::FailedPrecondition, "occurred_at", path);
    let Some(id) = &ev.message_id else {
        return Err(refuse("message_id"));
    };
    let at_ms = unix_ms(at);
    check_message_id(id, at_ms)?;
    if at_ms < now_ms.saturating_sub(OCCURRED_AT_MAX_AGE_MS) {
        return Err(refuse("occurred_at.past"));
    }
    if at_ms > now_ms.saturating_add(OCCURRED_AT_MAX_AHEAD_MS) {
        return Err(refuse("occurred_at.future"));
    }
    Ok(at_ms)
}

/// The result of every call: a Connect error with atoom's `Refusal` detail, whose reason and field
/// path name a rule and a member, never a value.
pub type Result<T> = std::result::Result<T, ConnectError>;

/// The OCSF release every record pins (record 0004: the first release pins 1.9.0).
pub const OCSF_VERSION: &str = "1.9.0";
/// The longest string a record may carry, in bytes (record 0004: free text is bounded).
pub const STRING_MAX: usize = 1024;
/// The largest record, in bytes.
pub const RECORD_MAX: usize = 16 << 10;

/// The purpose of the key a pseudonym is made under (record 0011, "The purposes audit declares").
pub const PSEUDONYM_PURPOSE: &str = "pseudonym";

/// OCSF's `status_id`.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
#[repr(i64)]
pub enum Status {
    /// The action succeeded.
    #[default]
    Success = 1,
    /// The action failed.
    Failure = 2,
}

/// The action of an event, as a row of the product's action table names it (record 0004: the table is code).
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Action {
    /// `metadata.event_code`, e.g. `key.sign`.
    pub name: String,
    /// The OCSF class, e.g. 6003 API Activity.
    pub class_uid: u32,
    /// The OCSF activity within the class, e.g. 99 Other.
    pub activity_id: u32,
    /// `activity_name`. Required when `activity_id` is 99 (record 0004: "`activity_name` only for
    /// activity 99 or where the table names one"), e.g. `Sign` or `Open` for key use.
    pub activity_name: String,
}

/// The person or external actor an event concerns. It carries either `value` or `pseudonym`, never both and never none
/// (`invalid_argument`, reason `schema`, path `subject`).
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Subject {
    /// The tenant whose pseudonym key is used.
    pub tenant: String,
    /// The kind of identity (record 0011, "Pseudonyms"), e.g. `person`, `workload` or `client`. It
    /// is part of the pseudonym's input, so the same identifier of two kinds gives two pseudonyms.
    /// Required.
    pub kind: String,
    /// The stable identifier of that kind: the subject of a person; the upstream's issuer and
    /// subject for an identity with no assigned subject; the workload id or client id of a workload
    /// or client; a product's own stable subject id for a person of a product. The emitter turns it
    /// into a pseudonym and never sends it.
    pub value: String,
    /// A ready pseudonym in place of `value`, for a product that holds a pseudonym key of its own (record 0054):
    /// `p1.<YYYYMM>.<22 characters>`, as [`pseudonym_input`] and [`format_pseudonym`] make it. It is written into the record as
    /// it is, the [`Mac`] is not asked and no [`Pseudonyms`] need be configured. Its month, in UTC, is that of the record's time,
    /// with two minutes of tolerance at the edge of a month; with [`Event::original_id`] it may also be that of the old id's
    /// time. Anything else is refused (`invalid_argument`, reason `schema`, path `subject.pseudonym`). `tenant` and `kind` are
    /// held to their rules as with `value`. The emitter checks the form and the month, not that the key is the right one.
    pub pseudonym: String,
}

/// The outcome of a policy decision: OCSF's `security_control` `action_id`.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
#[repr(i64)]
pub enum Decision {
    /// Allowed (`action_id` 1).
    Allowed = 1,
    /// Denied (`action_id` 2).
    Denied = 2,
}

impl Decision {
    pub(crate) fn caption(self) -> &'static str {
        match self {
            Decision::Allowed => "Allowed",
            Decision::Denied => "Denied",
        }
    }
}

/// The decision that gated an action (record 0004: part of the record of the action it gates).
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct PolicyRef {
    /// The decision id: `policy.uid`. Required, because the OCSF policy object needs a uid; a
    /// digest or a list of policies without one is refused.
    pub decision_id: String,
    /// The digest of the policy bundle: `policy.version`.
    pub digest: String,
    /// The policies that took part: `authorizations[].policy.uid`.
    pub policy_ids: Vec<String>,
    /// `action_id` and `authorizations[].decision`; `None` records none.
    pub decision: Option<Decision>,
    /// The authorization results of an action that several decisions gated, such as a read of several tenants that
    /// asked policy once for each (REQ-AUDIT-074). When it is not empty these are `authorizations`, one entry for
    /// each, in this order, and `policy_ids` is not used; `policy` and `action_id` stay the one decision named above,
    /// which the caller chooses as the one that settled the action (the denying one when one denied). With none here
    /// the record is as it always was. At most [`RESULTS_MAX`].
    pub results: Vec<Decided>,
}

/// The most results one record names (the `authorizations` of the generated schemas hold 128).
pub const RESULTS_MAX: usize = 128;

/// One entry of `authorizations`: the verdict of a decision and the policy that determined it.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Decided {
    /// `authorizations[].policy.uid`; empty for a decision no policy determined, which has the verdict alone.
    pub policy_id: String,
    /// `authorizations[].decision`.
    pub decision: Option<Decision>,
}

/// The thing an Entity Management action changed (OCSF `entity`): a key of the signing ring, a data key and the wrap of
/// it for a recipient, a document at an export destination. `kind` is a closed word that names the kind of thing and
/// is the row's own (the schema of the row holds it to that word). `name`, `uid` and `version` identify it; at least one
/// of `name` and `uid` is required. They are names, ids and counts the component knows, never text a request carried.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Entity {
    /// `entity.type`.
    pub kind: String,
    /// `entity.name`; empty for none.
    pub name: String,
    /// `entity.uid`; empty for none.
    pub uid: String,
    /// `entity.version`: a decimal number, such as the generation of a data key; empty for none.
    pub version: String,
}

/// One audit event.
#[derive(Clone, Debug, Default)]
pub struct Event {
    /// The action.
    pub action: Action,
    /// The outcome.
    pub status: Status,
    /// A closed reason, e.g. `grant`; empty on success.
    pub status_code: String,
    /// `metadata.tenant_uid`; empty is the operator's own tenant (the writer fills it).
    pub tenant: String,
    /// The person concerned, as `user.uid` (a pseudonym).
    pub subject: Option<Subject>,
    /// The decision that gated this action.
    pub policy: Option<PolicyRef>,
    /// The product object, `unmapped.<product>`: the product's own facts that OCSF has no attribute
    /// for (record 0004, "One product object"). Strings, booleans, integers within +-(2^53-1), lists
    /// of strings and nested objects. A float, a null or a list of anything else is refused, and so
    /// are the members `lost`, `caller_lost` and `original_id`, which only the emitter writes.
    pub product_object: Map<String, Value>,
    /// The correlation id for `metadata.correlation_uid`: 1 to 64 characters of `[A-Za-z0-9_-]`. Set, it wins over the id
    /// of the call being served, and one that is not of that form is refused (`invalid_argument`, reason `schema`, path
    /// `correlation_id`). `None` or empty, the emitter asks [`Config::correlation`] for the id of the call, so a handler need
    /// not pass it; that id is dropped when it is not of the form. The records of one action, such as "asked for" and its
    /// later result, carry the same id, so that a reader finds a request without a result; where one request causes several
    /// such actions, the product uses an id of its own for each.
    pub correlation_id: Option<String>,
    /// The thing an Entity Management action (class 3004) changed; required there and refused elsewhere.
    pub entity: Option<Entity>,
    /// The canonical workload name of a caller that a gate or a seal host verified (record 0038), as
    /// `spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>` ([`is_canonical_workload_name`]). Empty, the actor is the
    /// emitting component. Set, the actor of the record is the caller: `actor.user.uid` is this name, in clear and never a
    /// pseudonym, and `actor.user.type_id` is [`USER_TYPE_WORKLOAD`] (4). The emitter verifies nothing: the component that sets
    /// it has verified the caller. A name that is not canonical is refused (a pseudonym, an e-mail address and a component name are
    /// not). Never the subject of a record: a workload or a client that a record concerns is a [`Subject`] and a pseudonym. The
    /// verifying issuer goes in the product object, as an optional member the table declares.
    pub verified_caller: String,
    /// Says the record is a receiving gate's refusal of a call before its caller verified (records 0039 and 0042): a token
    /// that did not verify has no canonical name, so the actor of the record is `actor.user.uid`
    /// `unknown` with `actor.user.type_id` 0 (Unknown), as record 0004 says for a record that established no subject. It is
    /// taken only on class 6003 API Activity with [`Status::Failure`], and never with `verified_caller`; any other use is
    /// refused with the reason `schema` and the path `actor.user.uid`. A refusal that comes after the caller verified names
    /// it in `verified_caller` instead (record 0042). The emitter never sets it; `false`, the actor is the emitting component or the
    /// `verified_caller`, as before.
    pub unverified_caller: bool,
    /// The source of an API Activity action (class 6003; OCSF `src_endpoint.name`): the peer the transport named (from the
    /// platform identity of the caller), the node whose request a fact answers, or the component's own name for what it
    /// started itself. `unknown` says the transport could not name the peer. Never an address, and never text a request
    /// carried. Required for API Activity, refused elsewhere.
    pub caller: String,
    /// What an API Activity action did (class 6003; OCSF `api.operation`): the Connect method, the store verb or the route, a
    /// closed word the component chooses and never text a request carried. Required for API Activity, refused elsewhere.
    pub operation: String,
    /// Says the record is worth more than the name of its subject: when the [`Mac`] cannot make the pseudonym, the record
    /// is written as if it had no subject (`user.uid` `unknown` in an Authentication), and one warning says so. It is for a
    /// refusal, which is audited whatever else fails (record 0005); a fact that must name its subject leaves it `false` and
    /// fails when the pseudonym cannot be made. It changes nothing for a ready [`Subject::pseudonym`]: no `Mac` is asked, and
    /// one of the wrong form or month is refused like any other wrong member.
    pub subject_best_effort: bool,
    /// The usage part (records 0006 and 0007): the measurements of the action, built into usage events under the record's
    /// message id, for the outcomes their meters record. `None` for an action that used nothing. Only
    /// [`Emitter::emit_required`] and [`Emitter::emit_blocking`] carry it, and a message with usage events waits until the
    /// transport holds it durably; [`Emitter::emit`] and [`Emitter::emit_blocking_best_effort`] refuse an event that
    /// carries it.
    pub usage: Option<Usage>,
    /// The message id the caller chooses: a UUIDv7 in the canonical lower-case form (RFC 9562), used as `metadata.uid` and as
    /// the prefix of each usage event (record 0034). `None`, the emitter makes a fresh one at the time of the call. A product
    /// that retries an operation passes the id of the first attempt, so that the writer, which stores a message id once,
    /// stores the fact once (record 0006): a fresh id per call would store a retry twice. The id must be made near the time of
    /// the record: its time and the record's may differ by [`MESSAGE_ID_SKEW_MS`] at most, as the writer holds them to. An
    /// id that is not a UUIDv7, or is too far from the clock, is refused with `failed_precondition` (reason `message_id`). A product
    /// that cannot repeat its effect builds the message once, at the time of the action, and sends the stored bytes later with
    /// [`Emitter::send_message`]: the clock is asked then only for the age of the id ([`OCCURRED_AT_MAX_AGE_MS`]).
    pub message_id: Option<String>,
    /// The time at which the action occurred (record 0046), for an event that is built later than its action: the relay of a
    /// product that stored a plain row. It is the record's time and the time of its usage events, in whole milliseconds, and
    /// the month of a pseudonym. `None`, the emitter takes its clock. It is valid only with
    /// [`message_id`](Self::message_id), whose time is then held to it and not to the clock, and it may be
    /// [`OCCURRED_AT_MAX_AGE_MS`] behind the clock and [`OCCURRED_AT_MAX_AHEAD_MS`] ahead of it; anything else is refused
    /// with `failed_precondition` (reason `occurred_at`).
    pub occurred_at: Option<SystemTime>,
    /// Set on a repair only (record 0050): the id of the message whose row was too old to be sent, or whose content a person
    /// had to correct, which this event stands for. That id was made at the action, so its time is the time of use. It is
    /// written as `original_id` of the product object, beside `lost`, and as `data.original_id` of each usage event. It is a
    /// UUIDv7 in the canonical lower-case form whose time is earlier than the message id's; anything else is refused with
    /// `failed_precondition` (reason `original_id`). `None`, the event is not a repair. A gauge sample is not repaired: that
    /// is the product's rule, and the emitter does not hold it.
    pub original_id: Option<String>,
    /// The release of the product that did the action (record 0052): `metadata.product.version`, in the form of
    /// [`Config::release`] and refused as it is (reason `schema` or `bound`, path `release`). Empty, [`Config::release`] is
    /// used; an emitter that has none ([`Emitter::new_without_release`]) refuses an event without one.
    pub release: String,
    /// The caller's own count of lost facts (record 0052). Only the four emit calls and [`Emitter::record`] take it:
    /// [`Emitter::message`] refuses it (`failed_precondition`, reason `call`, path `caller_lost`), because a stored message
    /// is sent later and its count would be an old one.
    pub caller_lost: Option<CallerLost>,
}

/// A caller's own count of the best-effort facts of the record's tenant that it lost (record 0052): before a call (for example
/// one that it could not build, such as without a pseudonym of its own) or without an answer. A call that the serving process
/// answered is that process's to count, in `lost`. The record holds this one as `unmapped.<product>.caller_lost`, beside
/// `lost`. The emitter counts nothing in it and adds nothing to it.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct CallerLost {
    /// 16 lower-case hex digits, random for the life of one process of the caller.
    pub process: String,
    /// The running total of that process, from 1 to 2^53-1.
    pub total: i64,
    /// The time of the first loss not yet reported, in Unix milliseconds, from 0 to 2^53-1.
    pub since: i64,
}

/// One `Mac` of the `pseudonym` purpose: what the emitter asks of the host of atoom's `seal` block
/// (record 0011, "Pseudonyms") to make the pseudonym of a subject.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct MacRequest {
    /// The purpose of the key: always [`PSEUDONYM_PURPOSE`].
    pub purpose: String,
    /// The tenant whose key is used.
    pub tenant: String,
    /// The domain label, [`Pseudonyms::label`], which the host binds into the MAC.
    pub label: String,
    /// The domain-separated input: the scope, the tenant, the kind of identity and its identifier,
    /// each with a 4-byte big-endian length in front.
    pub input: Vec<u8>,
    /// The epoch of the key: the UTC month of the record as `YYYYMM`.
    pub epoch: String,
}

/// A future of the result of a [`Mac`].
pub type MacFuture<'a> = Pin<Box<dyn Future<Output = Result<Vec<u8>>> + Send + 'a>>;

/// The keyed hash a pseudonym is made with: HMAC-SHA384 under the tenant's `pseudonym` key of the
/// epoch (record 0011), served by the host of atoom's `seal` block. The key never leaves the host,
/// and the emitter holds no key. A product implements this over its host's client.
pub trait Mac: Send + Sync {
    /// The MAC of the request, at least 16 bytes. An error stops the emit, unless the event allows
    /// its subject to go unnamed ([`Event::subject_best_effort`]).
    fn mac(&self, request: MacRequest) -> MacFuture<'_>;
}

/// How the emitter makes pseudonyms.
#[derive(Clone)]
pub struct Pseudonyms {
    /// The host's `Mac`.
    pub mac: Arc<dyn Mac>,
    /// The domain label of the pseudonym's input (record 0011). It is the product's (record 0018):
    /// the emitter has no default, and a changed label changes every pseudonym. sluis's is
    /// `sluis-pseudonym-v1`. Not empty.
    pub label: String,
}

impl fmt::Debug for Pseudonyms {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Pseudonyms")
            .field("label", &self.label)
            .finish_non_exhaustive()
    }
}

/// What an [`Emitter`] needs. The names are audit's neutral terms (record 0003); a product maps
/// its own words to them.
#[derive(Clone)]
pub struct Config {
    /// The product: `metadata.product.name`, and the name of the product object
    /// `unmapped.<product>` (record 0003).
    pub product: String,
    /// The release of the product: `metadata.product.version`. An event may name its own ([`Event::release`]). Empty only
    /// with [`Emitter::new_without_release`].
    pub release: String,
    /// The scope the record belongs to: `metadata.log_name`, and the second half of
    /// `actor.user.uid` (`<component>@<scope>`).
    pub scope: String,
    /// The emitting component: `actor.user.uid` (`<component>@<scope>`), and the `application` or
    /// `service` of the classes that require one.
    pub component: String,
    /// The product's action table. The emitter refuses an action that is not a row and a record
    /// that does not validate against the schema of its row.
    pub table: Arc<Table>,
    /// The emit socket of atoom's transport port. It is dialled at the first call, with
    /// `atoom_socket::dial`, unless [`Emitter::with_transport`] gives another client transport.
    pub transport_socket: PathBuf,
    /// How pseudonyms are made; `None` for a component that never names a subject by its identifier, which then cannot send a
    /// [`Subject`] with a `value` (a ready [`Subject::pseudonym`] needs none).
    pub pseudonyms: Option<Pseudonyms>,
    /// The correlation id of the call being served, read when an event gives none; `None` is
    /// `atoom_socket::call::correlation`. A product whose server keeps the call elsewhere gives its
    /// own reader.
    pub correlation: Option<fn() -> Option<String>>,
    /// The clock; `None` is the system clock. A test injects one.
    pub now: Option<fn() -> SystemTime>,
}

impl fmt::Debug for Config {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Config")
            .field("product", &self.product)
            .field("release", &self.release)
            .field("scope", &self.scope)
            .field("component", &self.component)
            .field("transport_socket", &self.transport_socket)
            .field("pseudonyms", &self.pseudonyms)
            .finish_non_exhaustive()
    }
}

/// A future of an emit to the transport.
type EmitFuture<'a> = Pin<Box<dyn Future<Output = Result<()>> + Send + 'a>>;

/// The transport client behind an emitter, whatever its client transport.
trait Sink: Send + Sync {
    fn emit(&self, req: EmitRequest) -> EmitFuture<'_>;
}

impl<T> Sink for TransportServiceClient<T>
where
    T: ClientTransport,
    <T::ResponseBody as connectrpc::http_body::Body>::Error: fmt::Display,
{
    fn emit(&self, req: EmitRequest) -> EmitFuture<'_> {
        Box::pin(async move {
            TransportServiceClient::emit(self, req).await?;
            Ok(())
        })
    }
}

/// Builds audit messages and hands them to the transport. It is cheap to clone and safe to share;
/// the clones share one process name and one set of totals of lost facts.
#[derive(Clone)]
pub struct Emitter {
    product: String,
    component: String,
    scope: String,
    release: String,
    transport: Arc<dyn Sink>,
    pseudonyms: Option<Pseudonyms>,
    correlation: fn() -> Option<String>,
    now: fn() -> SystemTime,
    lost: Arc<Lost>,
    table: Arc<Table>,
}

/// The tenants an emitter keeps a total for at most, so that a caller cannot grow the map with
/// tenants of its choosing. Past the bound a loss for another tenant is counted in the operator's
/// own bucket (key `""`), and one warning says so.
pub(crate) const MAX_LOST_TENANTS: usize = 256;

/// The running total for one tenant since the process started. `since` is the time of the first
/// loss that has not been reported yet; `reported` is the largest total a delivered record has
/// carried.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) struct TenantLoss {
    pub(crate) total: i64,
    pub(crate) since: i64,
    pub(crate) reported: i64,
}

#[derive(Default)]
pub(crate) struct LostState {
    pub(crate) by_tenant: HashMap<String, TenantLoss>,
    overflow: bool,
    /// The time (Unix ms) of the last warning that a record went without its subject, and how many records did since.
    subject_warned: Option<i64>,
    subject_unnamed: i64,
}

/// The least time between two warnings that a subject could not be named: while the host of the `Mac` is down every refusal of a
/// component that names its subject may be such a record, and a warning for each would be the flood the best-effort record is
/// there to avoid.
pub(crate) const SUBJECT_WARN_EVERY_MS: i64 = 60_000;

/// The name of one emitter for the life of its process (16 random hex digits), and its totals.
pub(crate) struct Lost {
    process: String,
    state: Mutex<LostState>,
}

/// What a record carries: the process, its running total for the record's tenant, and the time of
/// the first loss not yet reported. The zero total is none.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub(crate) struct LostNote {
    pub(crate) process: String,
    pub(crate) total: i64,
    pub(crate) since: i64,
}

impl LostState {
    /// The key a loss of the tenant is counted under: the tenant, or the operator's own bucket for a
    /// word that is not a tenant id (no record may name it, so its own total could never be
    /// reported) or when the bound is hit.
    pub(crate) fn bucket(&mut self, tenant: &str, process: &str) -> String {
        if !names::valid_tenant(tenant) {
            return String::new();
        }
        if self.by_tenant.contains_key(tenant) {
            return tenant.to_owned();
        }
        if self.by_tenant.len() >= MAX_LOST_TENANTS {
            if !self.overflow && !tenant.is_empty() {
                self.overflow = true;
                tracing::warn!(
                    process,
                    bound = MAX_LOST_TENANTS,
                    "audit: too many tenants have lost facts; further losses are counted in the operator's own tenant"
                );
            }
            return String::new();
        }
        tenant.to_owned()
    }

    pub(crate) fn record_loss(&mut self, tenant: &str, at: i64, process: &str) {
        let k = self.bucket(tenant, process);
        let l = self.by_tenant.entry(k).or_default();
        if l.total == l.reported {
            l.since = at; // a new run of losses starts
        }
        l.total = l.total.saturating_add(1).min(canonical::MAX_SAFE_INT);
    }
}

impl Lost {
    fn new() -> Self {
        let mut b = [0u8; 8];
        uuid::os_random(&mut b);
        Self {
            process: b.iter().map(|x| format!("{x:02x}")).collect(),
            state: Mutex::default(),
        }
    }

    fn state(&self) -> std::sync::MutexGuard<'_, LostState> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Logs, at most once in [`SUBJECT_WARN_EVERY_MS`], that a record was written without its subject, with how many others
    /// were written without one since the last warning. Tenant-free on purpose: the log of the process is read by the
    /// operator, whoever the tenant is.
    fn warn_subject_unnamed(&self, now_ms: i64, action: &str) {
        let since_last = {
            let mut st = self.state();
            if st
                .subject_warned
                .is_some_and(|at| now_ms.saturating_sub(at) < SUBJECT_WARN_EVERY_MS)
            {
                st.subject_unnamed += 1;
                return;
            }
            st.subject_warned = Some(now_ms);
            std::mem::take(&mut st.subject_unnamed)
        };
        tracing::warn!(
            process = self.process.as_str(),
            action,
            since_last_warning = since_last,
            "audit: a subject could not be named; the record is written without it"
        );
    }

    /// The note a record of the tenant carries: its own total, while a record that carries it has
    /// not been delivered, and never another tenant's.
    fn note_for(&self, tenant: &str) -> LostNote {
        match self.state().by_tenant.get(tenant) {
            Some(l) if l.total > l.reported => LostNote {
                process: self.process.clone(),
                total: l.total,
                since: l.since,
            },
            _ => LostNote::default(),
        }
    }

    /// Records that a record carrying `n` reached the transport, and says so in the log.
    fn reported(&self, tenant: &str, n: &LostNote) {
        if n.total == 0 {
            return;
        }
        {
            let mut st = self.state();
            match st.by_tenant.get_mut(tenant) {
                Some(l) if n.total > l.reported => l.reported = n.total,
                _ => return,
            }
        }
        // Tenant-free on purpose: the log of the process is read by the operator, whoever the tenant is.
        tracing::warn!(
            process = n.process.as_str(),
            total = n.total,
            since = n.since,
            "audit: facts were lost and a record now reports them"
        );
    }
}

/// One emit in flight. A best-effort attempt that does not reach the transport adds one to the
/// total of its tenant when it is dropped, whether it failed or was cut off (a caller's timeout):
/// that is why this is a guard and not a `match` on the result.
struct Attempt<'a> {
    emitter: &'a Emitter,
    tenant: String,
    /// The fact is lost when this attempt fails (best effort).
    counted: bool,
    delivered: bool,
}

impl Drop for Attempt<'_> {
    fn drop(&mut self) {
        if self.delivered || !self.counted {
            return;
        }
        let at = unix_ms((self.emitter.now)());
        let lost = &self.emitter.lost;
        lost.state().record_loss(&self.tenant, at, &lost.process);
    }
}

pub(crate) fn valid_correlation(id: &str) -> bool {
    (1..=64).contains(&id.len())
        && id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
}

fn unix_ms(t: SystemTime) -> i64 {
    t.duration_since(UNIX_EPOCH)
        .ok()
        .and_then(|d| i64::try_from(d.as_millis()).ok())
        .unwrap_or(0)
}

/// `YYYYMM` of a Unix time in milliseconds, in UTC (days to civil date by Howard Hinnant's
/// algorithm).
fn epoch_of(ms: i64) -> String {
    let z = ms.div_euclid(86_400_000) + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z.rem_euclid(146_097);
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let month = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = yoe + era * 400 + i64::from(month <= 2);
    format!("{year:04}{month:02}")
}

impl Emitter {
    /// Returns an emitter. Nothing is dialled until the first call, so a transport that is not up
    /// yet does not fail construction.
    ///
    /// # Errors
    ///
    /// `invalid_argument` when the product, the release, the scope, the component or the label of
    /// the pseudonyms is empty or too long; and for what no writer can accept, with the path naming
    /// the field: a release that is not a semantic version, a product that no project can be named,
    /// a scope that no log can have, and a component and scope whose [`sender_name`] is above 255
    /// bytes.
    pub fn new(cfg: Config) -> Result<Self> {
        Self::build_new(cfg, true)
    }

    /// As [`new`](Self::new), for an emitter that has no release of its own on purpose, so that every event must carry one
    /// ([`Event::release`], record 0052): a process that serves many releases of a product, such as a receiver.
    /// [`Config::release`] must be empty.
    ///
    /// # Errors
    ///
    /// As [`new`](Self::new), and `invalid_argument`, reason `schema`, path `release`, when a release is configured.
    pub fn new_without_release(cfg: Config) -> Result<Self> {
        if !cfg.release.is_empty() {
            return Err(refusal(ErrorCode::InvalidArgument, "schema", "release"));
        }
        Self::build_new(cfg, false)
    }

    fn build_new(cfg: Config, own_release: bool) -> Result<Self> {
        let label = cfg.pseudonyms.as_ref().map_or("-", |p| p.label.as_str());
        for (v, path) in [
            (cfg.product.as_str(), "product"),
            // Without a release of its own there is none to check.
            (
                if own_release {
                    cfg.release.as_str()
                } else {
                    "-"
                },
                "release",
            ),
            (cfg.scope.as_str(), "scope"),
            (cfg.component.as_str(), "component"),
            (label, "pseudonyms.label"),
        ] {
            if v.is_empty() {
                return Err(refusal(ErrorCode::InvalidArgument, "schema", path));
            }
            if v.len() > STRING_MAX {
                return Err(refusal(ErrorCode::InvalidArgument, "bound", path));
            }
        }
        names::check_config_forms(&cfg, own_release)?;
        let t = atoom_socket::dial(&cfg.transport_socket);
        let transport: Arc<dyn Sink> =
            Arc::new(TransportServiceClient::new(t.transport(), t.config()));
        Ok(Self {
            product: cfg.product,
            component: cfg.component,
            scope: cfg.scope,
            release: cfg.release,
            transport,
            pseudonyms: cfg.pseudonyms,
            correlation: cfg.correlation.unwrap_or(atoom_socket::call::correlation),
            now: cfg.now.unwrap_or(SystemTime::now),
            lost: Arc::new(Lost::new()),
            table: cfg.table,
        })
    }

    /// The sender name that the transport driver of this emitter must be told (the function
    /// [`sender_name`]).
    #[must_use]
    pub fn sender_name(&self) -> String {
        sender_name(&self.component, &self.scope)
    }

    /// Uses another client transport for atoom's transport port instead of `atoom_socket::dial` of
    /// [`Config::transport_socket`]: a product whose own client carries its call context, or a
    /// client in process. The emitter's totals of lost facts are kept.
    #[must_use]
    pub fn with_transport<T>(mut self, transport: T, config: ClientConfig) -> Self
    where
        T: ClientTransport,
        <T::ResponseBody as connectrpc::http_body::Body>::Error: fmt::Display,
    {
        self.transport = Arc::new(TransportServiceClient::new(transport, config));
        self
    }

    /// Uses another action table: a product's release has a catalogue of its own (record 0004). The
    /// emitter refuses an action that is not a row of the table and a record that does not validate
    /// against the schema of its row.
    #[must_use]
    pub fn with_table(mut self, table: Arc<Table>) -> Self {
        self.table = table;
        self
    }

    /// Hands the event to the transport and returns once the transport has accepted it
    /// (`EmitRequest.blocking` is false). An error is returned to the caller; the library neither
    /// buffers nor retries.
    ///
    /// This is for a best-effort fact: when it fails the fact is gone, so the emitter counts it for
    /// the event's tenant, and the next record of that tenant carries the total (record 0005, "Loss
    /// is counted while the process lives"). A call that is dropped before it finishes counts as a
    /// failure.
    /// A caller that fails its operation when the emit fails uses
    /// [`emit_required`](Self::emit_required).
    ///
    /// # Errors
    ///
    /// A refusal of the event, the [`Mac`]'s error, or the transport's.
    pub async fn emit(&self, ev: Event) -> Result<()> {
        self.send(ev, false, true).await
    }

    /// As [`emit`](Self::emit), for a caller that fails its operation when the emit fails: the
    /// fact is not lost, because the operation did not happen, so a failure is not counted.
    ///
    /// # Errors
    ///
    /// As [`emit`](Self::emit).
    pub async fn emit_required(&self, ev: Event) -> Result<()> {
        self.send(ev, false, false).await
    }

    /// Returns only when the transport says the message is durable (record 0002, "The transport";
    /// `blocking` is true). The caller decides what a failure means; the library does not retry.
    /// A failure is not counted as a lost fact: the caller fails the operation the fact belongs
    /// to. A caller that carries on when this fails uses
    /// [`emit_blocking_best_effort`](Self::emit_blocking_best_effort).
    ///
    /// # Errors
    ///
    /// As [`emit`](Self::emit).
    pub async fn emit_blocking(&self, ev: Event) -> Result<()> {
        self.send(ev, true, false).await
    }

    /// Waits for durability like [`emit_blocking`](Self::emit_blocking), for a caller that carries
    /// on when it fails (a tightening change, such as a revocation, which a full spool must never
    /// block: record 0005, "Wait, never fail"). The
    /// fact is then lost, so a failure is counted as for [`emit`](Self::emit).
    ///
    /// # Errors
    ///
    /// As [`emit`](Self::emit).
    pub async fn emit_blocking_best_effort(&self, ev: Event) -> Result<()> {
        self.send(ev, true, true).await
    }

    /// Sends a message that was built earlier, by [`message`](Self::message), and keeps its id: the relay of an outbox calls
    /// it with the payload and the id that the product stored in the same transaction as its action (record 0034). It
    /// waits for the transport to hold the message durably (`blocking` is true), like [`emit_blocking`](Self::emit_blocking),
    /// because the relay deletes its row on success; it counts nothing as lost, because the product's row is the copy; and
    /// it sends the bytes unchanged, so that a repeat under the same id is the same message and the writer stores it once.
    ///
    /// The check is of the frame and of the age: the id is a UUIDv7 in the canonical form, its time is at most
    /// [`OCCURRED_AT_MAX_AGE_MS`] (13 days) behind the emitter's clock, the payload is a record or the envelope of a record
    /// and its usage events, the record's `metadata.uid` is the id, the record validates against the schema of its action,
    /// and the time of the id is within [`MESSAGE_ID_SKEW_MS`] of the record's time (the writer's own rule). A message sent
    /// days after it was built is late and not wrong: the writer takes it up to its stale window (14 days, record 0008).
    /// Past 13 days the call refuses it, so that the row stays where a person sees it instead of looking sent and being
    /// quarantined as stale (record 0050). An id ahead of the clock is not refused for it.
    ///
    /// # Errors
    ///
    /// `failed_precondition` with the reason `message_id` (path `message_id`, `metadata.uid` or `message_id.time`) or
    /// `too_old` (path `message_id.time`), the refusal of the envelope or of the schema, or the transport's. None holds the
    /// id or a value.
    pub async fn send_message(&self, id: &str, payload: &[u8]) -> Result<()> {
        self.check_message(id, payload)?;
        let req = EmitRequest {
            message: Message {
                id: id.to_owned(),
                payload: payload.to_vec(),
                ..Message::default()
            }
            .into(),
            blocking: true,
            ..EmitRequest::default()
        };
        self.transport.emit(req).await?;
        Ok(())
    }

    /// The check of [`send_message`](Self::send_message): the age of the id and the frame of a prebuilt message.
    fn check_message(&self, id: &str, payload: &[u8]) -> Result<()> {
        let Some(id_ms) = parse_uuid_v7(id) else {
            return Err(refusal(
                ErrorCode::FailedPrecondition,
                "message_id",
                "message_id",
            ));
        };
        // Record 0050: the age is in the id, so the payload need not be opened for it.
        if id_ms < unix_ms((self.now)()).saturating_sub(OCCURRED_AT_MAX_AGE_MS) {
            return Err(refusal(
                ErrorCode::FailedPrecondition,
                "too_old",
                "message_id.time",
            ));
        }
        let (rec, _) = split_payload(payload)?;
        self.table.validate(rec)?;
        let v: Value = serde_json::from_slice(rec)
            .map_err(|_| refusal(ErrorCode::InvalidArgument, "schema", "record"))?;
        if v["metadata"]["uid"].as_str() != Some(id) {
            return Err(refusal(
                ErrorCode::FailedPrecondition,
                "message_id",
                "metadata.uid",
            ));
        }
        let Some(time_ms) = v["time"].as_i64() else {
            return Err(refusal(ErrorCode::InvalidArgument, "schema", "time"));
        };
        if id_ms.abs_diff(time_ms) > MESSAGE_ID_SKEW_MS.unsigned_abs() {
            return Err(refusal(
                ErrorCode::FailedPrecondition,
                "message_id",
                "message_id.time",
            ));
        }
        Ok(())
    }

    /// The total of best-effort facts this process has failed to deliver, over all tenants, since
    /// it started. It names no tenant; a component can export it as a metric.
    #[must_use]
    pub fn lost(&self) -> i64 {
        self.lost
            .state()
            .by_tenant
            .values()
            .fold(0_i64, |n, l| n.saturating_add(l.total))
            .min(canonical::MAX_SAFE_INT)
    }

    /// Builds the record with the note its tenant owes, and sends it. Nothing is taken or put
    /// back: a total only grows, and a record that carries it and reaches the transport, even if
    /// its caller then times out, is repeated harmlessly by the next record.
    async fn send(&self, ev: Event, blocking: bool, counted: bool) -> Result<()> {
        if ev.usage.is_some() && counted {
            // Record 0006: a usage record is never dropped and never counted as lost, so only a call that fails its
            // operation may carry one. A best-effort call with usage is the caller's mistake: it is refused, not sent
            // without its usage, and not counted as a lost fact.
            return Err(refusal(ErrorCode::FailedPrecondition, "call", "usage"));
        }
        let tenant = ev.tenant.clone();
        let mut attempt = Attempt {
            emitter: self,
            tenant: tenant.clone(),
            counted,
            delivered: false,
        };
        let note = self.lost.note_for(&tenant);
        let (record, uid, carried, events) = self.build(ev, note).await?;
        let payload = encode_payload(&record, &events)?;
        let req = EmitRequest {
            message: Message {
                id: uid,
                payload,
                ..Message::default()
            }
            .into(),
            // REQ-AUDIT-189: a message with usage events is answered only once the transport holds it durably.
            blocking: blocking || !events.is_empty(),
            ..EmitRequest::default()
        };
        self.transport.emit(req).await?;
        attempt.delivered = true;
        self.lost.reported(&tenant, &carried);
        Ok(())
    }

    /// Builds the message of an event without sending it: the record as RFC 8785 bytes, and its
    /// `metadata.uid`. Tests and the command line use it. It carries no note and changes no total.
    ///
    /// # Errors
    ///
    /// A refusal of the event, or the [`Mac`]'s error.
    pub async fn record(&self, ev: Event) -> Result<(Vec<u8>, String)> {
        let (rec, uid, _, _) = self.build(ev, LostNote::default()).await?;
        Ok((rec, uid))
    }

    /// Builds the payload of an event without sending it, as [`emit_required`](Self::emit_required) would send it: the
    /// bare record, or the envelope of the record and its usage events, and the message id. It carries no note and
    /// changes no total. An event with a [`CallerLost`] is refused (`failed_precondition`, reason `call`, path
    /// `caller_lost`): the message is stored and sent later.
    ///
    /// # Errors
    ///
    /// A refusal of the event, or the [`Mac`]'s error.
    pub async fn message(&self, ev: Event) -> Result<(Vec<u8>, String)> {
        if ev.caller_lost.is_some() {
            return Err(refusal(
                ErrorCode::FailedPrecondition,
                "call",
                caller_lost::CALLER_LOST_KEY,
            ));
        }
        let (rec, uid, _, events) = self.build(ev, LostNote::default()).await?;
        Ok((encode_payload(&rec, &events)?, uid))
    }

    /// Makes the record and its usage events. When the note makes the record larger than
    /// `RECORD_MAX`, the record is built without it and the note stays owed: a fact is never lost
    /// to the note, and the note is not lost to a large fact. Returns the note the record carries.
    async fn build(
        &self,
        ev: Event,
        note: LostNote,
    ) -> Result<(Vec<u8>, String, LostNote, Vec<Vec<u8>>)> {
        record::validate_event(&ev, &self.product)?;
        // Only an emitter that was made without a release has none here.
        if ev.release.is_empty() && self.release.is_empty() {
            return Err(refusal(ErrorCode::InvalidArgument, "schema", "release"));
        }
        // REQ-AUDIT-022: an action that is not in the table has no schema to hold its record to.
        self.table.check_action(&ev.action)?;
        let meters: &[Meter] = self.table.row(&ev.action.name).map_or(&[], |r| r.meters);
        if let Some(u) = &ev.usage {
            // Record 0007: a meter the action's row does not declare, or an amount out of bounds, is refused before
            // anything is asked of the Mac.
            usage::validate_usage(u, meters)?;
        }
        // Records 0034 and 0046: a caller's id and time are checked before anything is asked of the Mac, and before a record
        // is built that the writer would quarantine. `time_ms` is the time of the record, which is not the clock when the
        // event carries one.
        let now_ms = unix_ms((self.now)());
        let time_ms = record_time(&ev, now_ms)?;
        // Record 0050: the original id of a repair is older than the id of the message. Without an id of the caller's, the
        // id that is made below is of `time_ms` or later, so a value older than that is older than it.
        if let Some(original) = &ev.original_id {
            let message_ms = ev.message_id.as_deref().and_then(parse_uuid_v7);
            original::check_original_id(original, message_ms.unwrap_or(time_ms))?;
        }
        let pseudonym = match &ev.subject {
            // Record 0054: a ready pseudonym is written as it is (`build_record`), and the Mac is not asked.
            Some(s) if !s.pseudonym.is_empty() => {
                pseudonym::check_pseudonym_month(&s.pseudonym, time_ms, ev.original_id.as_deref())?;
                None
            }
            Some(s) => match self.pseudonym(s, time_ms).await {
                Ok(p) => Some(p),
                Err(_) if ev.subject_best_effort => {
                    self.lost.warn_subject_unnamed(now_ms, &ev.action.name);
                    None
                }
                Err(e) => return Err(e),
            },
            None => None,
        };
        let uid = ev
            .message_id
            .clone()
            .unwrap_or_else(|| new_uuid_v7(time_ms));
        // The event's own id is taken by `build_record`; this is the call's.
        let ambient = (self.correlation)();
        let correlation = ambient.as_deref().filter(|c| valid_correlation(c));
        let input = |lost: LostNote| record::RecordInput {
            product: &self.product,
            component: &self.component,
            scope: &self.scope,
            release: &self.release,
            uid: &uid,
            time_ms,
            correlation,
            pseudonym: pseudonym.as_deref(),
            ev: &ev,
            lost,
        };
        let (rec, carried) = match record::build_record(&input(note.clone())) {
            Ok(rec) => (rec, note),
            Err(_) if note.total > 0 => (
                record::build_record(&input(LostNote::default()))?,
                LostNote::default(),
            ),
            Err(e) => return Err(e),
        };
        // REQ-AUDIT-099: the record, the note of lost facts included, validates against the schema of its action
        // before it leaves the process.
        self.table.validate(&rec)?;
        // REQ-AUDIT-108, REQ-AUDIT-110: the usage events, under the record's message id, at the record's time.
        let events = match &ev.usage {
            Some(u) => build_usage(&UsageInput {
                component: &self.component,
                uid: &uid,
                time_ms,
                tenant: &ev.tenant,
                status: ev.status,
                meters,
                usage: u,
                original_id: ev.original_id.as_deref().unwrap_or(""),
            })?,
            None => Vec::new(),
        };
        Ok((rec, uid.clone(), carried, events))
    }

    /// Asks the [`Mac`] for the keyed hash of the subject under the tenant's `pseudonym` key, with
    /// the epoch of the record's month, and formats it ([`pseudonym_input`], [`format_pseudonym`]).
    async fn pseudonym(&self, s: &Subject, time_ms: i64) -> Result<String> {
        let Some(p) = &self.pseudonyms else {
            // Never fall back to the raw subject.
            return Err(refusal(ErrorCode::FailedPrecondition, "keys", "subject"));
        };
        let epoch = epoch_of(time_ms);
        let mac = p
            .mac
            .mac(MacRequest {
                purpose: PSEUDONYM_PURPOSE.into(),
                tenant: s.tenant.clone(),
                label: p.label.clone(),
                input: pseudonym_input(&self.scope, &s.tenant, &s.kind, &s.value),
                epoch: epoch.clone(),
            })
            .await?;
        format_pseudonym(&epoch, &mac)
    }
}

#[cfg(test)]
mod correlation_tests;
#[cfg(test)]
mod lost_tests;
#[cfg(test)]
mod name_tests;
#[cfg(test)]
mod occurred_tests;
#[cfg(test)]
mod original_tests;
#[cfg(test)]
mod pseudonym_tests;
#[cfg(test)]
mod refusal_kind_tests;
#[cfg(test)]
mod release_tests;
#[cfg(test)]
mod table_tests;
#[cfg(test)]
mod tests;
#[cfg(test)]
mod usage_tests;
