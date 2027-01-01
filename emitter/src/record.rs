//! The checks on an event and the layout of the record (record 0004, "The record format").

use serde_json::{Map, Value, json};

use crate::caller_lost::CALLER_LOST_KEY;
use crate::canonical::{MAX_DEPTH, MAX_SAFE_INT, canonical, invalid};
use crate::names::{RELEASE_FORM, refuse_form, sender_name, valid_tenant};
use crate::original::ORIGINAL_ID_KEY;
use crate::pseudonym::{refuse_pseudonym, valid_pseudonym};
use crate::{Decision, Event, LostNote, OCSF_VERSION, RECORD_MAX, Result, STRING_MAX};

/// The member of the product object, `unmapped.<product>`, that carries the loss note:
/// `{"process": id, "total": n, "since": ms}` (record 0005, "Loss is counted while the process lives").
pub(crate) const LOST_KEY: &str = "lost";

/// `actor.user.type_id` 3: "System" in the OCSF 1.9.0 user type enum (0 Unknown, 1 User, 2 Admin,
/// 3 System, 99 Other) and "component of a product" in record 0004. The two agree.
const USER_TYPE_SYSTEM: i64 = 3;
/// `actor.user.type_id` 4: a workload that a gate or a seal host verified (record 0038, "How a record names a verified
/// caller"). An extension beyond the user types of OCSF 1.9.0 (0, 1, 2, 3 and 99), which record 0004 defines as "workload or
/// client".
pub const USER_TYPE_WORKLOAD: i64 = 4;
/// The longest canonical workload name, in bytes: the bound of the type `ident` of the table.
pub const WORKLOAD_NAME_MAX: usize = 256;
/// OCSF `severity_id` 1, Informational.
const SEVERITY_INFORMATIONAL: i64 = 1;
/// OCSF class 6002, Application Lifecycle, and class 3002, Authentication: the classes whose required
/// attributes the record fills from what the emitter knows (record 0004, "The attributes a class requires").
const CLASS_APPLICATION_LIFECYCLE: u32 = 6002;
const CLASS_AUTHENTICATION: u32 = 3002;
const CLASS_API_ACTIVITY: u32 = 6003;
/// The `user.uid` of an Authentication record whose subject is not known: OCSF requires the user, and a refusal
/// before anyone is identified has none to name. It cannot be a pseudonym (those begin `p1.`). It is also the `actor.user.uid`
/// of a gate's refusal of a caller it could not verify, with type [`USER_TYPE_UNKNOWN`] (`Event::unverified_caller`).
const USER_UNKNOWN: &str = "unknown";
/// `user.type_id` of the subject (OCSF 1.9.0: 0 Unknown, 1 User, 2 Admin, 3 System, 99 Other): a person is a User, a client
/// or a workload is a System (a service identity), any other kind of identity is Other, and no subject is Unknown.
const USER_TYPE_UNKNOWN: i64 = 0;
const USER_TYPE_USER: i64 = 1;
const USER_TYPE_SYSTEM_SUBJECT: i64 = 3;
const USER_TYPE_OTHER: i64 = 99;

/// Whether `s` is the canonical name of a workload (record 0038):
/// `spiffe://<trust-domain>/k8s/<cluster>/ns/<namespace>/sa/<sa>`.
///
/// It is a name only: no port, user, query or fragment, and no wildcard. The trust domain is dot-separated DNS labels, the
/// cluster and the namespace are one DNS label each, and the service account is one or more dot-separated DNS labels (a
/// DNS-1123 subdomain, as Kubernetes names it). A label is 1 to 63 lower-case letters, digits and hyphens that begins and ends
/// with a letter or a digit. The whole name is at most [`WORKLOAD_NAME_MAX`] bytes. A pseudonym (it begins `p1.`), an e-mail
/// address and a component name (`key@dev`) are not canonical names.
#[must_use]
pub fn is_canonical_workload_name(s: &str) -> bool {
    let Some(rest) = s.strip_prefix("spiffe://") else {
        return false;
    };
    if s.len() > WORKLOAD_NAME_MAX {
        return false;
    }
    let parts: Vec<&str> = rest.split('/').collect();
    parts.len() == 7
        && parts[1] == "k8s"
        && parts[3] == "ns"
        && parts[5] == "sa"
        && dns_name(parts[0])
        && dns_label(parts[2])
        && dns_label(parts[4])
        && dns_name(parts[6])
}

/// Whether `s` is one or more dot-separated DNS labels.
fn dns_name(s: &str) -> bool {
    s.split('.').all(dns_label)
}

/// Whether `s` is a DNS label of the canonical name: 1 to 63 of `a-z`, `0-9` and `-`, with a letter or a digit at both ends.
fn dns_label(s: &str) -> bool {
    let b = s.as_bytes();
    !b.is_empty()
        && b.len() <= 63
        && b[0] != b'-'
        && b[b.len() - 1] != b'-'
        && b.iter()
            .all(|&c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == b'-')
}

/// `actor.user`: the emitting component (type 3, `<component>@<scope>`), or, when a gate or a seal host verified the caller,
/// the caller's canonical workload name in clear (type 4, record 0038), or, on a gate's refusal of a caller it could not
/// verify, `unknown` (type 0, record 0039).
fn actor_user(inp: &RecordInput<'_>) -> Value {
    if inp.ev.unverified_caller {
        json!({"type_id": USER_TYPE_UNKNOWN, "uid": USER_UNKNOWN})
    } else if inp.ev.verified_caller.is_empty() {
        json!({"type_id": USER_TYPE_SYSTEM, "uid": sender_name(inp.component, inp.scope)})
    } else {
        json!({"type_id": USER_TYPE_WORKLOAD, "uid": inp.ev.verified_caller})
    }
}

/// `resources[].type` of the subject of an API Activity record, by its kind of identity (record 0011, "Pseudonyms").
fn resource_type(s: Option<&crate::Subject>) -> &'static str {
    match s.map(|s| s.kind.as_str()) {
        Some("person") => "person",
        Some("client") => "client",
        Some("workload") => "workload",
        _ => "other",
    }
}

/// `user.type_id` by the kind of identity (record 0011, "Pseudonyms"), so that a pseudonym of a client does not pass for one of a
/// person.
fn subject_type(s: Option<&crate::Subject>) -> i64 {
    match s.map(|s| s.kind.as_str()) {
        Some("person") => USER_TYPE_USER,
        Some("client" | "workload") => USER_TYPE_SYSTEM_SUBJECT,
        _ => USER_TYPE_OTHER,
    }
}
/// `entity.type_id` 99, Other: the type of an entity is the row's own word.
const ENTITY_TYPE_OTHER: i64 = 99;

/// Whether `s` has an e-mail shape: the pattern `[^@\s]+@[^@\s]+\.[^@\s]+` found anywhere in it
/// (record 0004: a record never carries an e-mail address). `\s` is the ASCII white space of RE2, as in
/// the Go crate, and the shared vectors keep the two in step.
pub(crate) fn email_shaped(s: &str) -> bool {
    let ws = |c: char| matches!(c, '\t' | '\n' | '\x0c' | '\r' | ' ');
    let chars: Vec<char> = s.chars().collect();
    for (i, &c) in chars.iter().enumerate() {
        if c != '@' || i == 0 {
            continue;
        }
        let before = chars[i - 1];
        if before == '@' || ws(before) {
            continue;
        }
        // The run after the '@' that holds no '@' and no white space must have a '.' with a
        // character on each side of it.
        let run: Vec<char> = chars[i + 1..]
            .iter()
            .copied()
            .take_while(|&x| x != '@' && !ws(x))
            .collect();
        if run.len() >= 3 && run[1..run.len() - 1].contains(&'.') {
            return true;
        }
    }
    false
}

/// Whether `s` is a name that `src_endpoint.name` may hold, the form of the type `source` of the table: a letter or an
/// underscore, then letters, digits and `. _ -`, at most 64 bytes. An IP address (numeric forms included), a host and a port, a
/// path and an address with a user have none of that shape; a host name cannot be told from a name the transport gave and passes.
fn source_name(s: &str) -> bool {
    let b = s.as_bytes();
    !b.is_empty()
        && b.len() <= 64
        && b.iter().enumerate().all(|(i, &c)| {
            c.is_ascii_alphabetic()
                || c == b'_'
                || (i > 0 && (c.is_ascii_digit() || c == b'.' || c == b'-'))
        })
}

fn bound(s: &str, path: &str) -> Result<()> {
    if s.len() > STRING_MAX {
        return Err(invalid("bound", path));
    }
    Ok(())
}

fn check_text(s: &str, path: &str) -> Result<()> {
    bound(s, path)?;
    if email_shaped(s) {
        return Err(invalid("schema", path));
    }
    Ok(())
}

/// Checks what the library can know before it asks for a pseudonym. `product` is the name of the product object, for the
/// paths of its members.
pub(crate) fn validate_event(ev: &Event, product: &str) -> Result<()> {
    let a = &ev.action;
    if a.name.is_empty() || !(1000..=99999).contains(&a.class_uid) || a.activity_id > 99 {
        return Err(invalid("schema", "action"));
    }
    if ev.subject_best_effort && ev.status != crate::Status::Failure {
        // A subject is optional only on a refusal (record 0005). A success that went without the name of its subject would be a
        // fact that says less than it should, and nobody would be told.
        return Err(invalid("schema", "subject_best_effort"));
    }
    if a.activity_id == 99 && a.activity_name.is_empty() {
        // Record 0004: activity 99 (Other) is described by activity_name.
        return Err(invalid("schema", "action.activity_name"));
    }
    for (v, path) in [
        (a.name.as_str(), "action.name"),
        (a.activity_name.as_str(), "action.activity_name"),
        (ev.status_code.as_str(), "status_code"),
        (ev.tenant.as_str(), "tenant"),
    ] {
        check_text(v, path)?;
    }
    if !ev.release.is_empty() {
        // The form and the refusals of `Config::release`.
        bound(&ev.release, "release")?;
        if !crate::valid_release(&ev.release) {
            return Err(refuse_form("schema", "release", RELEASE_FORM));
        }
    }
    if let Some(c) = ev.correlation_id.as_deref()
        && !c.is_empty()
        && !crate::valid_correlation(c)
    {
        return Err(invalid("schema", "correlation_id"));
    }
    if let Some(c) = &ev.caller_lost {
        crate::caller_lost::check_caller_lost(&c.process, c.total, c.since)?;
    }
    if !valid_tenant(&ev.tenant) {
        // The writer quarantines a record whose tenant_uid is not a tenant id.
        return Err(refuse_form(
            "schema",
            "tenant",
            "tenant must be empty or a tenant id: 1 to 128 of a-z, 0-9, '.', '_' or '-', and not '.', '..' or '-'",
        ));
    }
    if let Some(s) = &ev.subject {
        // Record 0054: the identifier or a ready pseudonym, never both and never none.
        if s.value.is_empty() == s.pseudonym.is_empty() {
            return Err(invalid("schema", "subject"));
        }
        // The subject is hashed and never sent, so an e-mail address is a fine subject.
        if s.kind.is_empty() {
            return Err(invalid("schema", "subject.kind"));
        }
        bound(&s.value, "subject.value")?;
        bound(&s.tenant, "subject.tenant")?;
        bound(&s.kind, "subject.kind")?;
        bound(&s.pseudonym, "subject.pseudonym")?;
        if !valid_tenant(&s.tenant) {
            // The Mac makes a key for the tenant at its first use.
            return Err(refuse_form(
                "schema",
                "subject.tenant",
                "tenant must be empty or a tenant id: 1 to 128 of a-z, 0-9, '.', '_' or '-', and not '.', '..' or '-'",
            ));
        }
        if !s.pseudonym.is_empty() && !valid_pseudonym(&s.pseudonym) {
            return Err(refuse_pseudonym());
        }
    }
    if let Some(p) = &ev.policy {
        // OCSF's Policy object needs one of name, type or uid, and the record gives it a uid: the
        // decision id. A digest or a list of policies with no decision id has nothing to hang on.
        if p.decision_id.is_empty() {
            return Err(invalid("schema", "policy.decision_id"));
        }
        check_text(&p.decision_id, "policy.decision_id")?;
        check_text(&p.digest, "policy.digest")?;
        for (i, id) in p.policy_ids.iter().enumerate() {
            check_text(id, &format!("policy.policy_ids[{i}]"))?;
        }
        if p.results.len() > crate::RESULTS_MAX {
            return Err(invalid("bound", "policy.results"));
        }
        for (i, r) in p.results.iter().enumerate() {
            check_text(&r.policy_id, &format!("policy.results[{i}].policy_id"))?;
        }
    }
    if a.class_uid == CLASS_API_ACTIVITY {
        // OCSF's API Activity needs the operation and the source, and the library never invents either.
        if ev.operation.is_empty() {
            return Err(invalid("schema", "api.operation"));
        }
        if ev.caller.is_empty() {
            return Err(invalid("schema", "src_endpoint.name"));
        }
    } else if !ev.operation.is_empty() || !ev.caller.is_empty() {
        // Said for a class that has no place for them, they would be dropped without a word.
        return Err(invalid("schema", "api"));
    }
    check_text(&ev.operation, "api.operation")?;
    check_text(&ev.caller, "src_endpoint.name")?;
    if !ev.verified_caller.is_empty() && !is_canonical_workload_name(&ev.verified_caller) {
        // The path names the member and never the value.
        return Err(invalid("schema", "actor.user.uid"));
    }
    if ev.unverified_caller
        && (!ev.verified_caller.is_empty()
            || a.class_uid != CLASS_API_ACTIVITY
            || ev.status != crate::Status::Failure)
    {
        // The actor `unknown` is a gate's refusal of a call (record 0039): API Activity, a failure, and no verified caller
        // beside it. The writer takes it on nothing else.
        return Err(invalid("schema", "actor.user.uid"));
    }
    if !ev.caller.is_empty() && !source_name(&ev.caller) {
        // The source is a name the transport gave, never an address (record 0004): an IP address of a caller is
        // personal data of the person behind it, and the library would not know it for a name. The form is the schema's.
        return Err(invalid("schema", "src_endpoint.name"));
    }
    if let Some(e) = &ev.entity {
        if e.kind.is_empty() || (e.name.is_empty() && e.uid.is_empty()) {
            // OCSF's managed entity needs one of name and uid, and the record gives it a type.
            return Err(invalid("schema", "entity"));
        }
        for (v, path) in [
            (&e.kind, "entity.type"),
            (&e.name, "entity.name"),
            (&e.uid, "entity.uid"),
            (&e.version, "entity.version"),
        ] {
            check_text(v, path)?;
        }
    }
    // unmapped.<product>.lost is the emitter's own (record 0004, "The emitter's own field"); a caller cannot write it.
    let root = format!("unmapped.{product}");
    if ev.product_object.contains_key(LOST_KEY) {
        return Err(invalid("schema", &format!("{root}.{LOST_KEY}")));
    }
    // `caller_lost` is the emitter's own too (record 0052): it comes from `Event::caller_lost`.
    if ev.product_object.contains_key(CALLER_LOST_KEY) {
        return Err(invalid("schema", &format!("{root}.{CALLER_LOST_KEY}")));
    }
    // `original_id` is the emitter's own too (record 0050): it comes from `Event::original_id`.
    if ev.product_object.contains_key(ORIGINAL_ID_KEY) {
        return Err(invalid("schema", &format!("{root}.{ORIGINAL_ID_KEY}")));
    }
    // A member name of the product object is the caller's own, so no refusal shows one: the path ends at `*`.
    check_object(&ev.product_object, &format!("{root}.*"), 0)
}

/// Admits only the types of `Event::product_object`: strings, booleans, integers within +-(2^53-1),
/// lists of strings and nested objects; bounded, with no e-mail shape in any string. `path` is the one that every
/// refusal has, whichever member and however deep.
fn check_object(m: &Map<String, Value>, path: &str, depth: usize) -> Result<()> {
    if depth > MAX_DEPTH {
        return Err(invalid("bound", path));
    }
    for (k, v) in m {
        bound(k, path)?;
        match v {
            Value::String(s) => check_text(s, path)?,
            Value::Bool(_) => {}
            Value::Number(n) => match n.as_i64() {
                Some(i) if (-MAX_SAFE_INT..=MAX_SAFE_INT).contains(&i) => {}
                Some(_) => return Err(invalid("bound", path)),
                // Above i64::MAX is above the bound; anything else is a float.
                None if n.is_u64() => return Err(invalid("bound", path)),
                None => return Err(invalid("schema", path)),
            },
            Value::Array(items) => {
                for e in items {
                    match e {
                        Value::String(s) => check_text(s, path)?,
                        _ => return Err(invalid("schema", path)),
                    }
                }
            }
            Value::Object(o) => check_object(o, path, depth + 1)?,
            Value::Null => return Err(invalid("schema", path)),
        }
    }
    Ok(())
}

/// Everything the record depends on, resolved: tests feed it fixed values.
pub(crate) struct RecordInput<'a> {
    pub product: &'a str,
    pub component: &'a str,
    pub scope: &'a str,
    pub release: &'a str,
    pub uid: &'a str,
    pub time_ms: i64,
    pub correlation: Option<&'a str>,
    pub pseudonym: Option<&'a str>,
    pub ev: &'a Event,
    /// The running total of facts lost for the record's tenant; none when the total is 0.
    pub lost: LostNote,
}

/// Lays out the record and returns its RFC 8785 bytes. The members are OCSF 1.9.0 base event
/// attributes: `activity_id`, `category_uid`, `class_uid`, `severity_id`, `status_id`,
/// `status_code`, `time` and `type_uid`; the `metadata` object; `actor.user`; `user`; and, from the
/// `security_control` profile, `policy` and `authorizations`.
pub(crate) fn build_record(inp: &RecordInput<'_>) -> Result<Vec<u8>> {
    let ev = inp.ev;
    let a = &ev.action;
    let class = i64::from(a.class_uid);
    let activity = i64::from(a.activity_id);
    // The release that did the action (record 0052).
    let release = if ev.release.is_empty() {
        inp.release
    } else {
        ev.release.as_str()
    };
    let mut md = json!({
        "event_code": a.name,
        "log_name": inp.scope,
        "product": {"name": inp.product, "version": release},
        "uid": inp.uid,
        "version": OCSF_VERSION,
    });
    // REQ-AUDIT-120: the record declares the profiles whose attributes it uses. The security_control profile holds
    // policy, action_id and authorizations; Application Lifecycle takes `actor` from the host profile.
    let mut profiles = Vec::new();
    if a.class_uid == CLASS_APPLICATION_LIFECYCLE {
        profiles.push("host");
    }
    if ev.policy.is_some() {
        profiles.push("security_control");
    }
    if !profiles.is_empty() {
        md["profiles"] = json!(profiles);
    }
    // The product's own id wins over the call's.
    let own = ev.correlation_id.as_deref().filter(|c| !c.is_empty());
    if let Some(c) = own.or(inp.correlation).filter(|c| !c.is_empty()) {
        md["correlation_uid"] = json!(c);
    }
    if !ev.tenant.is_empty() {
        md["tenant_uid"] = json!(ev.tenant);
    }
    let mut rec = json!({
        "activity_id": activity,
        "category_uid": class / 1000,
        "class_uid": class,
        "metadata": md,
        "actor": {"user": actor_user(inp)},
        "severity_id": SEVERITY_INFORMATIONAL,
        "status_id": ev.status as i64,
        "time": inp.time_ms,
        "type_uid": class * 100 + activity,
    });
    if !a.activity_name.is_empty() {
        rec["activity_name"] = json!(a.activity_name);
    }
    if !ev.status_code.is_empty() {
        rec["status_code"] = json!(ev.status_code);
    }
    // A ready pseudonym of the caller's own, checked already, is written as it is (record 0054).
    let own = ev.subject.as_ref().map(|s| s.pseudonym.as_str());
    if let Some(p) = own
        .filter(|p| !p.is_empty())
        .or(inp.pseudonym)
        .filter(|p| !p.is_empty())
    {
        if a.class_uid == CLASS_API_ACTIVITY {
            // OCSF gives API Activity no user: the person or client a call concerns is the resource of the call, with the kind
            // of identity as its type.
            rec["resources"] = json!([{"type": resource_type(ev.subject.as_ref()), "uid": p}]);
        } else {
            rec["user"] = json!({"uid": p, "type_id": subject_type(ev.subject.as_ref())});
        }
    } else if a.class_uid == CLASS_AUTHENTICATION {
        // OCSF requires the subject of an authentication; none is known, and the record says so.
        rec["user"] = json!({"uid": USER_UNKNOWN, "type_id": USER_TYPE_UNKNOWN});
    }
    if let Some(e) = &ev.entity {
        // OCSF's managed entity: type_id 99 (Other) is required beside a type of the sender's own.
        let mut ent = json!({"type": e.kind, "type_id": ENTITY_TYPE_OTHER});
        for (k, v) in [("name", &e.name), ("uid", &e.uid), ("version", &e.version)] {
            if !v.is_empty() {
                ent[k] = json!(v);
            }
        }
        rec["entity"] = ent;
    }
    // The attributes a class requires that the emitter's own name fills: the application that started or reloaded,
    // the service that authenticated. Both are the emitting component.
    match a.class_uid {
        CLASS_API_ACTIVITY => {
            // The call and where it came from, both chosen by the component from what the transport told it.
            if !ev.operation.is_empty() {
                rec["api"] = json!({"operation": ev.operation});
            }
            if !ev.caller.is_empty() {
                rec["src_endpoint"] = json!({"name": ev.caller});
            }
        }
        CLASS_APPLICATION_LIFECYCLE => rec["application"] = json!({"name": inp.component}),
        CLASS_AUTHENTICATION => rec["service"] = json!({"name": inp.component}),
        _ => {}
    }
    let with_own;
    let object = if inp.lost.total > 0 || ev.caller_lost.is_some() || ev.original_id.is_some() {
        let mut m = ev.product_object.clone();
        if inp.lost.total > 0 {
            m.insert(
                LOST_KEY.into(),
                json!({"process": inp.lost.process, "total": inp.lost.total, "since": inp.lost.since}),
            );
        }
        if let Some(c) = &ev.caller_lost {
            m.insert(
                CALLER_LOST_KEY.into(),
                json!({"process": c.process, "total": c.total, "since": c.since}),
            );
        }
        if let Some(original) = &ev.original_id {
            m.insert(ORIGINAL_ID_KEY.into(), original.clone().into());
        }
        with_own = m;
        &with_own
    } else {
        &ev.product_object
    };
    if !object.is_empty() {
        let mut unmapped = Map::new();
        unmapped.insert(inp.product.to_owned(), Value::Object(object.clone()));
        rec["unmapped"] = Value::Object(unmapped);
    }
    if let Some(p) = &ev.policy {
        // security_control profile: the policy object names the decision (uid) and the policy
        // bundle (version, the digest); action_id is the outcome; each policy that took part is an
        // authorization_result with its policy.uid and the same decision.
        let mut pol = Map::new();
        pol.insert("uid".into(), json!(p.decision_id));
        if !p.digest.is_empty() {
            pol.insert("version".into(), json!(p.digest));
        }
        rec["policy"] = Value::Object(pol);
        if let Some(d) = p.decision {
            rec["action_id"] = json!(d as i64);
        }
        // The policies that took part, each with the verdict, as ever; or, when the caller gives the results of
        // several decisions, one entry for each of them, in its order.
        let entry = |id: &str, decision: Option<Decision>| {
            let mut au = if id.is_empty() {
                json!({})
            } else {
                json!({"policy": {"uid": id}})
            };
            if let Some(d) = decision {
                au["decision"] = json!(d.caption());
            }
            au
        };
        let auths: Vec<Value> = if p.results.is_empty() {
            p.policy_ids
                .iter()
                .map(|id| entry(id, p.decision))
                .collect()
        } else {
            p.results
                .iter()
                .map(|r| entry(&r.policy_id, r.decision))
                .collect()
        };
        if !auths.is_empty() {
            rec["authorizations"] = Value::Array(auths);
        }
    }
    let out = canonical(&rec)?;
    if out.len() > RECORD_MAX {
        return Err(invalid("bound", "record"));
    }
    Ok(out)
}

#[cfg(test)]
mod decisions {
    use super::*;
    use crate::{Action, Decided, PolicyRef, RESULTS_MAX, Status};

    fn event(p: PolicyRef) -> Event {
        Event {
            caller: "entry".into(),
            operation: "Search".into(),
            action: Action {
                name: "reader.search".into(),
                class_uid: 6003,
                activity_id: 2,
                activity_name: String::new(),
            },
            status: Status::Failure,
            policy: Some(p),
            ..Event::default()
        }
    }

    fn record(ev: &Event) -> Value {
        let bytes = build_record(&RecordInput {
            product: "example",
            component: "reader",
            scope: "dev",
            release: "r",
            uid: "u",
            time_ms: 0,
            correlation: None,
            pseudonym: None,
            ev,
            lost: LostNote::default(),
        })
        .unwrap();
        serde_json::from_slice(&bytes).unwrap()
    }

    fn pol(id: &str, d: Decision, results: Vec<Decided>) -> PolicyRef {
        PolicyRef {
            decision_id: id.into(),
            digest: "sha384:x".into(),
            policy_ids: vec!["ignored-when-results".into()],
            decision: Some(d),
            results,
        }
    }

    fn res(id: &str, d: Decision) -> Decided {
        Decided {
            policy_id: id.into(),
            decision: Some(d),
        }
    }

    /// verifies: REQ-AUDIT-074
    #[test]
    fn the_results_of_several_decisions_are_the_authorizations_in_their_order() {
        // A read of two tenants where the second was denied by default: `policy` names the denying decision and the
        // authorizations list both, in the order they were made, the denial with its verdict alone.
        let ev = event(pol(
            "d-deny",
            Decision::Denied,
            vec![res("bind-a", Decision::Allowed), res("", Decision::Denied)],
        ));
        let r = record(&ev);
        assert_eq!(r["policy"]["uid"], "d-deny");
        assert_eq!(r["action_id"], 2);
        assert_eq!(
            r["authorizations"],
            serde_json::json!([
                {"policy": {"uid": "bind-a"}, "decision": "Allowed"},
                {"decision": "Denied"},
            ])
        );
    }

    /// verifies: REQ-AUDIT-074
    #[test]
    fn a_record_without_results_is_as_it_was_and_the_results_are_bounded_and_checked() {
        // The policies of one decision, each with its verdict, and nothing for a denial no policy determined.
        let mut one = pol("d-1", Decision::Allowed, vec![]);
        one.policy_ids = vec!["p-1".into(), "p-2".into()];
        let r = record(&event(one));
        assert_eq!(r["authorizations"].as_array().unwrap().len(), 2);
        let mut none = pol("d-1", Decision::Denied, vec![]);
        none.policy_ids.clear();
        let r = record(&event(none));
        assert!(r.get("authorizations").is_none(), "{r}");
        assert_eq!(r["action_id"], 2);

        let many = |n: usize| {
            event(pol(
                "d-1",
                Decision::Denied,
                (0..n).map(|_| res("p", Decision::Allowed)).collect(),
            ))
        };
        assert!(validate_event(&many(RESULTS_MAX), "example").is_ok());
        assert!(validate_event(&many(RESULTS_MAX + 1), "example").is_err());
        let mail = event(pol(
            "d-1",
            Decision::Denied,
            vec![res("a@b.example", Decision::Allowed)],
        ));
        assert!(
            validate_event(&mail, "example").is_err(),
            "a policy id holds an e-mail address"
        );
    }
}
