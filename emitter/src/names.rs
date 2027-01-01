//! The forms of the names that a writer can ever accept. The emitter holds a configuration, an action table and a call to
//! them, so that a value that no writer takes is refused by the process that has it. They are the forms of the
//! configuration documents (`config/`) and of the writer (`writer/`); `vectors/name-vectors.json` keeps them, and the Go
//! package, in step.

use atoom_common::refusal::new as refusal;
use connectrpc::ConnectError;
use connectrpc::error::ErrorCode;

use crate::{Config, valid_release};

/// The longest sender name, in bytes: the bound of a transport driver.
const SENDER_NAME_MAX: usize = 255;

/// The sender name that a transport driver must be told: `<component>@<scope>`, from the same two values as
/// [`Config::component`] and [`Config::scope`]. It is the actor of the records (`actor.user.uid`), and the writer refuses
/// a record whose actor is not the name the transport gives its sender. A host passes this to its driver and never writes
/// the name by hand.
#[must_use]
pub fn sender_name(component: &str, scope: &str) -> String {
    format!("{component}@{scope}")
}

/// A lower-case letter, a digit, `.`, `_` or `-`.
fn lower_byte(c: u8) -> bool {
    c.is_ascii_lowercase() || c.is_ascii_digit() || matches!(c, b'.' | b'_' | b'-')
}

/// A product is the writer's project: a segment of the documents that is also a name of the writer's addresses, which is
/// in lower case. `^[a-z0-9][a-z0-9._-]{0,63}$`
pub(crate) fn valid_product(s: &str) -> bool {
    valid_scope(s) && s.bytes().all(lower_byte)
}

/// The scope of a log, as the `AuditLog` document has it: `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`
pub(crate) fn valid_scope(s: &str) -> bool {
    let b = s.as_bytes();
    (1..=64).contains(&b.len())
        && b[0].is_ascii_alphanumeric()
        && b.iter()
            .all(|&c| c.is_ascii_alphanumeric() || matches!(c, b'.' | b'_' | b'-'))
}

/// An action name, as the `AuditCatalogue` document has it: two or more words joined by dots, each a lower-case letter
/// and then lower-case letters, digits, `_` and single hyphens between them.
pub(crate) fn valid_action_name(s: &str) -> bool {
    let word = |w: &str| {
        w.starts_with(|c: char| c.is_ascii_lowercase())
            && w.split('-').all(|part| {
                !part.is_empty()
                    && part
                        .bytes()
                        .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == b'_')
            })
    };
    s.contains('.') && s.split('.').all(word)
}

/// Whether a record may name the tenant: empty is the operator's own tenant, which the record leaves out. Else it is a
/// tenant id of the writer, 1 to 128 of `a-z`, `0-9`, `.`, `_` and `-`; `-` stands for no tenant in the writer's
/// addresses and is not an id, and neither are `.` and `..`.
pub(crate) fn valid_tenant(s: &str) -> bool {
    s.is_empty() || (!matches!(s, "-" | "." | "..") && s.len() <= 128 && s.bytes().all(lower_byte))
}

/// The form of a release, of the configuration and of an event.
pub(crate) const RELEASE_FORM: &str =
    "release must be a semantic version MAJOR.MINOR.PATCH, without a v";

/// Refuses a configuration that no writer can accept. The values are present and bounded already.
/// `own_release` is false for an emitter that has none on purpose (`Emitter::new_without_release`).
pub(crate) fn check_config_forms(cfg: &Config, own_release: bool) -> Result<(), ConnectError> {
    if own_release && !valid_release(&cfg.release) {
        return Err(refuse_form("schema", "release", RELEASE_FORM));
    }
    if !valid_product(&cfg.product) {
        return Err(refuse_form(
            "schema",
            "product",
            "product must be 1 to 64 of a-z, 0-9, '.', '_' or '-', starting with a letter or digit, \
             because it is the writer's project",
        ));
    }
    if !valid_scope(&cfg.scope) {
        return Err(refuse_form(
            "schema",
            "scope",
            "scope must be 1 to 64 letters, digits, '.', '_' or '-', starting with a letter or digit",
        ));
    }
    if sender_name(&cfg.component, &cfg.scope).len() > SENDER_NAME_MAX {
        return Err(refuse_form(
            "bound",
            "component",
            "the sender name, the component, '@' and the scope, must be at most 255 bytes",
        ));
    }
    Ok(())
}

/// The refusal of a value of the wrong form: `invalid_argument` with the reason and the path, as every other check of a
/// form, under a message that says the right form. Neither holds the value.
pub(crate) fn refuse_form(reason: &str, path: &str, form: &str) -> ConnectError {
    let mut e = refusal(ErrorCode::InvalidArgument, reason, path);
    e.message = Some(format!("{reason}: {form}"));
    e
}
