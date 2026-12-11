#!/usr/bin/env bash
# The check of a release pull request, and of a merged one (record 0036). A release is declared by a pull request that `just release-prepare`
# makes: it changes the first heading of CHANGELOG.md to `## vX.Y.Z - <date>`, and its title is exactly `chore: release vX.Y.Z`. The release bot
# (the shared auto-release workflow, called by .github/workflows/auto-release.yaml) reads both. Three mistakes make it cut no tag, and two of
# them leave a green run, so this script turns each into a red job with a message that says what to do:
#
#   - the heading has no `v` (`## 0.25.2`): the bot reads the version from the second word of the heading and needs the `v`;
#   - the title is not `chore: release vX.Y.Z` (`release: 0.25.2`, a missing `v`, another version): the bot decides by the title;
#   - the bot is not switched on for this repository (the organisation variables AUTO_RELEASE and ACCESS_ROSTER_ISSUER do not reach it): a merge
#     would tag nothing. This is the owner's choice that the repository fails loudly here, where atoom's caller skips silently.
#
#   tools/release/check-release-pr.sh --pr <base commit> <head commit> "<pull request title>"
#   tools/release/check-release-pr.sh --push <commit before the push> <commit after the push>
#
# --pr is the job on a pull request: heading, title and arming. AUTO_RELEASE and ACCESS_ROSTER_ISSUER are the values of the organisation variables
# as the workflow sees them (empty when unset). --push is the job on master after the merge: only the heading (the shared workflow checks the
# arming itself, by name, and the bot read the title). Neither fails for a change that is no release: it asks candidate-scope.sh first.
#
# Run in a clone with the history and the tags (it works in the current directory, as candidate-scope.sh does).
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

mode=${1:-}
case "$mode" in
    --pr) [ "$#" -eq 4 ] || { echo "usage: check-release-pr.sh --pr <base> <head> <title>" >&2; exit 2; } ;;
    --push) [ "$#" -eq 3 ] || { echo "usage: check-release-pr.sh --push <before> <after>" >&2; exit 2; } ;;
    *) echo "usage: check-release-pr.sh --pr <base> <head> <title> | --push <before> <after>" >&2; exit 2 ;;
esac
before=$2
after=$3
title=${4:-}

scope=$("$here/candidate-scope.sh" "$before" "$after")
if [ "$(sed -n 's/^run=//p' <<<"$scope")" != true ]; then
    echo "check-release-pr: not a release ($(sed -n 's/^reason=//p' <<<"$scope"))"
    exit 0
fi
version=$(sed -n 's/^version=//p' <<<"$scope")

problems=0
refuse() {
    problems=$((problems + 1))
    if [ -n "${GITHUB_ACTIONS:-}" ]; then
        echo "::error title=release pull request::$*"
    else
        echo "check-release-pr: refused: $*" >&2
    fi
}

# The version with its dots escaped: they are not patterns.
v=${version//./\\.}
heading=$(git show "$after:CHANGELOG.md" | awk '/^## / { print; exit }')
re_heading="^## v$v( .*)?\$"
if ! [[ "$heading" =~ $re_heading ]]; then
    refuse "the first heading of CHANGELOG.md is '$heading': the release bot needs the v, '## v$version - <date>' (run: just release-prepare $version)"
fi

if [ "$mode" = --pr ]; then
    # The bot's own pattern for a declared release: `chore: release vX.Y.Z`, with an optional scope.
    re_title="^chore(\\([^)]*\\))?: release v$v\$"
    if ! [[ "$title" =~ $re_title ]]; then
        refuse "the title of this pull request is '$title': the release bot reads it and must find 'chore: release v$version', or it cuts no tag and the run is green"
    fi
    if [ "${AUTO_RELEASE:-}" != true ] || [ -z "${ACCESS_ROSTER_ISSUER:-}" ]; then
        refuse "the release bot is not switched on for this repository (AUTO_RELEASE is '${AUTO_RELEASE:-}', ACCESS_ROSTER_ISSUER is '${ACCESS_ROSTER_ISSUER:-}'): a merge of this pull request would tag nothing. Ask the owner to switch it on (docs/release.md, \"Before the first release\"), or, as the break-glass way, an owner tags by hand (just release-tag $version)"
    fi
fi

[ "$problems" -eq 0 ] || exit 1
if [ "$mode" = --pr ]; then
    echo "check-release-pr: v$version: the heading, the title and the arming are as the release bot needs"
else
    echo "check-release-pr: v$version: the heading is as the release bot needs"
fi
