//! What a product with stored rows does after an error of a call (record 0052). The list, reason by reason, is
//! `vectors/refusal-kind-vectors.json`, which the Go package passes too.

use connectrpc::ConnectError;
use connectrpc::error::ErrorCode;

/// The kind of a refusal.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum RefusalKind {
    /// `row_wrong`: mark the row as refused, raise an alert, go on with the others.
    RowWrong,
    /// `row_waits`: keep the row unsent, raise an alert, go on, try this one again later.
    RowWaits,
    /// `all_rows_wait`: stop sending, raise an alert, try one row again later.
    AllRowsWait,
    /// `no_answer`: it is not known what happened. The same row again, soon.
    NoAnswer,
}

impl RefusalKind {
    /// The word of the list, such as `row_wrong`.
    #[must_use]
    pub fn as_str(self) -> &'static str {
        match self {
            Self::RowWrong => "row_wrong",
            Self::RowWaits => "row_waits",
            Self::AllRowsWait => "all_rows_wait",
            Self::NoAnswer => "no_answer",
        }
    }
}

/// The kind of `err`, the error of a call of the emitter or of a service that serves it. A reason that it does not know means
/// that the row waits: waiting loses nothing. Without a reason, `unavailable`, `deadline_exceeded`, `unknown` and `canceled`
/// (a connection that was reset can give it) are no answer, and any other code makes all rows wait. `unknown` may also be a
/// wrong address, so a row that goes on being unanswered raises an alert. A client reads its token again and repeats once
/// after `unauthenticated` before it acts on the kind.
#[must_use]
pub fn refusal_kind(err: &ConnectError) -> RefusalKind {
    let detail = atoom_common::refusal::detail(err);
    let (reason, path) = detail
        .as_ref()
        .map_or(("", ""), |d| (d.reason.as_str(), d.field_path.as_str()));
    match reason {
        "" => match err.code {
            ErrorCode::Unavailable
            | ErrorCode::DeadlineExceeded
            | ErrorCode::Unknown
            | ErrorCode::Canceled
            | ErrorCode::Internal => RefusalKind::NoAnswer,
            _ => RefusalKind::AllRowsWait,
        },
        "bound" | "envelope" | "message_id" | "too_old" | "original_id" | "erased" => {
            RefusalKind::RowWrong
        }
        "schema" if err.code == ErrorCode::Internal => RefusalKind::NoAnswer,
        "schema" if path == "action" || path == "release" => RefusalKind::RowWaits,
        "schema" => RefusalKind::RowWrong,
        "occurred_at" if path == "occurred_at.past" => RefusalKind::RowWrong,
        "keys" if err.code == ErrorCode::Unavailable => RefusalKind::AllRowsWait,
        // importing: the seal host of the pseudonym key has an unfinished import, so no row can be sent until it ends.
        "token" | "caller" | "importing" => RefusalKind::AllRowsWait,
        "upstream" | "deadline" | "canceled" | "internal" => RefusalKind::NoAnswer,
        // unknown_field, meter, call, rule, any other occurred_at or keys, and every reason of a newer version.
        _ => RefusalKind::RowWaits,
    }
}
