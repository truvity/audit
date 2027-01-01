#![allow(clippy::unwrap_used, clippy::expect_used)] // a failed unwrap in a test is the failure
//! The shared lines of `vectors/refusal-kind-vectors.json` (record 0052), which the Go package passes too.

use std::collections::BTreeSet;

use connectrpc::ConnectError;
use connectrpc::error::ErrorCode;

use crate::tests::{arr, parse, text};
use crate::{RefusalKind, refusal_kind};

const KINDS: &str = include_str!("../vectors/refusal-kind-vectors.json");
const PROTO: &str = include_str!("../proto/audit/emitter/v1alpha1/emitter.proto");

fn code_of(word: &str) -> ErrorCode {
    match word {
        "canceled" => ErrorCode::Canceled,
        "unknown" => ErrorCode::Unknown,
        "invalid_argument" => ErrorCode::InvalidArgument,
        "deadline_exceeded" => ErrorCode::DeadlineExceeded,
        "not_found" => ErrorCode::NotFound,
        "permission_denied" => ErrorCode::PermissionDenied,
        "resource_exhausted" => ErrorCode::ResourceExhausted,
        "failed_precondition" => ErrorCode::FailedPrecondition,
        "unimplemented" => ErrorCode::Unimplemented,
        "internal" => ErrorCode::Internal,
        "unavailable" => ErrorCode::Unavailable,
        "unauthenticated" => ErrorCode::Unauthenticated,
        other => panic!("the code {other}"),
    }
}

#[test]
fn the_refusal_kind_vectors() {
    let f = parse(KINDS);
    assert!(!arr(&f, "lines").is_empty());
    for l in arr(&f, "lines") {
        let code = code_of(text(l, "code"));
        let reason = text(l, "reason");
        let path = l["path"].as_str().unwrap_or("");
        let err = if reason.is_empty() {
            ConnectError::new(code, "x")
        } else {
            atoom_common::refusal::new(code, reason, path)
        };
        assert_eq!(refusal_kind(&err).as_str(), text(l, "kind"), "{l}");
    }
    assert_eq!(RefusalKind::NoAnswer.as_str(), "no_answer");
}

/// The reasons of the table in the header of the contract are the reasons of the file: a new one without a kind fails here.
#[test]
fn every_reason_of_the_contract_has_a_kind() {
    let word = |s: &str| !s.is_empty() && s.bytes().all(|c| c.is_ascii_lowercase() || c == b'_');
    let contract: BTreeSet<&str> = PROTO
        .lines()
        .filter_map(|line| line.strip_prefix("//   "))
        .filter_map(|row| {
            let rest = row.strip_prefix("(the code of the cause)").or_else(|| {
                row.split_once(' ')
                    .filter(|(code, _)| word(code))
                    .map(|(_, rest)| rest)
            })?;
            rest.split_whitespace().next().filter(|r| word(r))
        })
        .collect();
    let f = parse(KINDS);
    let file: BTreeSet<&str> = arr(&f, "lines")
        .iter()
        .filter(|l| l["unknown"] != true)
        .map(|l| text(l, "reason"))
        .filter(|r| !r.is_empty())
        .collect();
    assert!(contract.len() >= 10);
    assert_eq!(file, contract);
}
