#!/usr/bin/env bash
# The rehearsal of the release flow (docs/release.md, "The rehearsals"): `just release-prepare`, `just release-tag --dry-run`, its refusals,
# a real run with unsigned tags, the module tags that the release workflow makes after the bot's root tag (tools/release/tag-modules.sh), the tag
# verification and the consumption check as a listing, on a throw-away copy of the working tree with
# fixture libraries (fixture and fixture/sub, two Go modules that require each other and the emitter) added. It makes no tag in this
# repository and pushes nothing. It needs the network only when `cargo update` of release-prepare finds no cached copy of a git dependency. Copied from atoom's tools/release/rehearse.sh, with the names of this repository; atoom's
# isolation check of the drivers has no counterpart here.
#
#   tools/release/rehearse.sh
set -euo pipefail
cd "$(dirname "$0")/../.."

# The version that is rehearsed: one that no real release is (a Go major of 0 or 1 is required), so that the rehearsal passes before and
# after a real release. `cur` is the version the tree says.
rv=0.99.99
cur=$(awk '/^\[/ { in_pkg = ($0 == "[workspace.package]") } in_pkg && /^version *=/ { gsub(/[" ]/, "", $3); print $3 }' Cargo.toml)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
repo=$tmp/repo
mkdir "$repo"

fails=0
ok() { echo "rehearsal: ok: $*"; }
no() { echo "rehearsal: FAILED: $*" >&2; fails=$((fails + 1)); }
# expect_fail "what" command...: the command must fail; its output is kept for the next assertion in $out.
expect_fail() {
    local what=$1
    shift
    if out=$("$@" 2>&1); then no "$what: the command succeeded, it had to refuse"; echo "$out" >&2; else ok "$what: refused"; fi
}
expect_ok() {
    local what=$1
    shift
    if out=$("$@" 2>&1); then ok "$what"; else no "$what"; echo "$out" >&2; fi
}
contains() { # what text pattern
    if grep -qF -- "$3" <<<"$2"; then ok "$1"; else no "$1: no '$3' in:"; echo "$2" >&2; fi
}
lacks() {
    if grep -qF -- "$3" <<<"$2"; then no "$1: found '$3' in:"; echo "$2" >&2; else ok "$1"; fi
}

# The copy: every tracked or new file of the working tree, in a repository of its own with one commit, tagged as the last release.
git ls-files -z --cached --others --exclude-standard | tar --null -T - -cf - | tar -xf - -C "$repo"
git_() { git -C "$repo" -c user.name=rehearsal -c user.email=rehearsal@example.invalid -c commit.gpgsign=false -c tag.gpgsign=false "$@"; }
git_ init -q -b master
git_ add -A
git_ commit -q -m "base"
git_ tag v0.18.0

# The fixture libraries, as the real ones are: siblings require each other at the last release and carry replace lines.
mkdir -p "$repo/fixture/sub"
gomod() { # dir requires... (replace lines for every sibling)
    local dir=$1 mod=github.com/truvity/audit/$1
    shift
    {
        printf 'module %s\n\ngo 1.27.0\n\ntoolchain go1.27.5\n\n' "$mod"
        for dep in "$@"; do printf 'require github.com/truvity/audit/%s v0.18.0\n' "$dep"; done
        for dep in "$@"; do
            up=..
            rest=${dir#*/}
            [ "$rest" = "$dir" ] || up=../..
            rel=$up/$dep
            printf 'replace github.com/truvity/audit/%s => %s\n' "$dep" "$rel"
        done
    } >"$repo/$dir/go.mod"
}
gomod fixture emitter
gomod fixture/sub fixture emitter
(cd "$repo" && go work edit -use ./fixture -use ./fixture/sub)
git_ add -A
git_ commit -q -m "fixture libraries"
# fixture/sub changes after the last release; the emitter does not.
echo "// changed" >"$repo/fixture/sub/doc.go"
git_ add -A
git_ commit -q -m "change fixture/sub"

run_in_repo() { (cd "$repo" && "$@"); }

# 1. A tree that is not prepared is refused: the version, the requires, the replaces and the changelog all disagree.
expect_fail "tag dry run on an unprepared tree" run_in_repo tools/release/tag.sh --dry-run --allow-off-master ${rv}
contains "names the Cargo version" "$out" "workspace.package.version is '$cur'"
contains "names the old sibling require" "$out" "requires a sibling at another version"
contains "names the replace" "$out" "replaces an audit module"
contains "names the changelog" "$out" "CHANGELOG.md has no section for ${rv}"

# 2. release-prepare.
expect_fail "prepare refuses a version that is not newer" run_in_repo tools/release/prepare.sh 0.17.5
contains "names the last release" "$out" "is not newer than the last release v0.18.0"
expect_fail "prepare refuses a version below the first" run_in_repo tools/release/prepare.sh 0.16.9
contains "names the first version" "$out" "is below 0.17.0"
expect_fail "prepare refuses a malformed version" run_in_repo tools/release/prepare.sh 1.0
expect_ok "prepare ${rv}" run_in_repo tools/release/prepare.sh ${rv}
contains "prepare prints the exact title the release bot needs" "$out" "  chore: release v${rv}"
contains "the workspace version" "$(cat "$repo/Cargo.toml")" "version = \"${rv}\""
contains "the lock file follows" "$(grep -A1 'name = "audit-emitter"' "$repo/Cargo.lock")" "version = \"${rv}\""
sw=$(cat "$repo/fixture/sub/go.mod")
contains "fixture/sub requires fixture at the new version" "$sw" "github.com/truvity/audit/fixture v${rv}"
contains "fixture/sub requires the emitter at the new version" "$sw" "github.com/truvity/audit/emitter v${rv}"
lacks "fixture/sub has no replace" "$sw" "replace"
lacks "fixture has no replace" "$(cat "$repo/fixture/go.mod")" "replace"
gw=$(cat "$repo/go.work")
contains "go.work replaces fixture at the new version" "$gw" "github.com/truvity/audit/fixture v${rv} => ./fixture"
contains "go.work replaces fixture/sub at the new version" "$gw" "github.com/truvity/audit/fixture/sub v${rv} => ./fixture/sub"
contains "go.work replaces the emitter at the new version" "$gw" "github.com/truvity/audit/emitter v${rv} => ./emitter"
lacks "go.work keeps no replace at the placeholder version" "$gw" "v0.0.0 =>"
# Only the new section: the sections of the real releases above it name libraries too.
cl=$(awk -v h="## v${rv} - " 'index($0, h) == 1 { on = 1; print; next } /^## / { on = 0 } on' "$repo/CHANGELOG.md")
contains "the changelog has the section, with the v the release bot needs" "$cl" "## v${rv} - "
contains "the section is the first heading" "$(awk '/^## / { print; exit }' "$repo/CHANGELOG.md")" "## v${rv} - "
contains "the notes of the version are found" "$(run_in_repo tools/release/notes.sh ${rv})" "One version for the whole repository"
expect_fail "release-prepare refuses a version that has its section already" run_in_repo tools/release/prepare.sh --allow-dirty ${rv}
contains "the changelog names the changed library" "$cl" "- \`fixture/sub\`"
lacks "the changelog leaves the unchanged library out" "$cl" "- \`emitter\`"

# 3. release-tag as a dry run: a dirty tree is refused, a committed one passes and lists every tag.
expect_fail "tag dry run on a dirty tree" run_in_repo tools/release/tag.sh --dry-run --allow-off-master ${rv}
contains "names the dirty tree" "$out" "the working tree is not clean"
git_ add -A
git_ commit -q -m "release ${rv}"
expect_ok "tag dry run on the prepared tree" run_in_repo tools/release/tag.sh --dry-run --allow-off-master ${rv}
for t in v${rv} emitter/v${rv} fixture/v${rv} fixture/sub/v${rv}; do contains "the set has $t" "$out" "  $t"; done
lacks "the tooling is not tagged" "$out" "tools/v${rv}"
# The break-glass path still takes the heading of a release before 0.25.2 (no `v`).
sed -i "s/^## v${rv} - /## ${rv} - /" "$repo/CHANGELOG.md"
git_ commit -q -a -m "the old heading"
expect_ok "tag dry run on a heading without the v" run_in_repo tools/release/tag.sh --dry-run --allow-off-master ${rv}
expect_ok "the notes of a heading without the v" run_in_repo tools/release/notes.sh ${rv}
git_ reset -q --hard HEAD~1
expect_fail "tag dry run off master without the flag" run_in_repo tools/release/tag.sh --dry-run ${rv}
git_ tag fixture/v${rv}
expect_fail "tag dry run with an existing tag" run_in_repo tools/release/tag.sh --dry-run --allow-off-master ${rv}
contains "names the existing tag" "$out" "the tag fixture/v${rv} exists"
git_ tag -d fixture/v${rv} >/dev/null
expect_fail "a real run off master" run_in_repo tools/release/tag.sh ${rv}
if [ -z "$(git_ tag --list "v${rv}" "*/v${rv}")" ]; then ok "no tag was made"; else no "a tag was made"; fi

# 3b. On master (a bare repository of its own plays origin): the real run makes every tag, annotated here because the rehearsal has no
# signing key, and the set verifies; a missing or misplaced tag is refused.
git init -q --bare -b master "$tmp/origin.git"
git_ remote add origin "$tmp/origin.git"
git_ push -q origin master
expect_ok "tag dry run on master" run_in_repo tools/release/tag.sh --dry-run ${rv}
tag_for_real() {
    (cd "$repo" && GIT_COMMITTER_NAME=rehearsal GIT_COMMITTER_EMAIL=rehearsal@example.invalid AUDIT_TAG_SIGN=-a tools/release/tag.sh "$@")
}
expect_ok "tag on master" tag_for_real ${rv}
# The library push lists every library tag followed by a space.
contains "it names the library pushes first" "$out" "refs/tags/emitter/v${rv} "
contains "it names the root push last" "$out" "git push origin refs/tags/v${rv}"
# The root tag and one per Go library of the tree (the fixtures and the libraries that have really moved; the tooling is not one).
want=$(( 1 + $(cd "$repo" && go work edit -json | jq '[.Use[].DiskPath | select(. != "./tools")] | length') ))
if [ "$(git_ tag --list "v${rv}" "*/v${rv}" | wc -l)" -eq "$want" ]; then ok "$want tags were made"; else no "the set is not $want tags"; fi
expect_ok "verify-tags on the set" run_in_repo tools/release/verify-tags.sh v${rv}
git_ tag -d emitter/v${rv} >/dev/null
expect_fail "verify-tags with a missing tag" run_in_repo tools/release/verify-tags.sh v${rv}
contains "names the missing tag" "$out" "the tag emitter/v${rv} is missing"
expect_fail "tag again once a tag exists" run_in_repo tools/release/tag.sh --dry-run ${rv}
git_ tag --list "v${rv}" "*/v${rv}" | while read -r t; do git_ tag -d "$t" >/dev/null; done

# 3c. The module tags that the release workflow makes (tag-modules.sh): the bot cuts the root tag alone, annotated and unsigned, and the job makes
# the tag of every Go library on the same commit and pushes them together. The root tag goes to the bare repository as the bot's does.
git_ -c tag.gpgsign=false tag -a -m "audit ${rv}" v${rv}
git_ push -q origin refs/tags/v${rv}
wantmods=$(( want - 1 ))
tag_modules() { (cd "$repo" && GIT_COMMITTER_NAME=rehearsal GIT_COMMITTER_EMAIL=rehearsal@example.invalid tools/release/tag-modules.sh "$@"); }
expect_ok "tag-modules dry run" tag_modules --dry-run v${rv}
contains "the dry run lists a module tag" "$out" "  emitter/v${rv}"
if [ -z "$(git_ tag --list "*/v${rv}")" ]; then ok "the dry run made no tag"; else no "the dry run made a tag"; fi
expect_fail "tag-modules refuses a version with no root tag" tag_modules v0.98.0
contains "names the missing root tag" "$out" "the root tag v0.98.0 is not in this clone"
expect_ok "tag-modules" tag_modules v${rv}
contains "it says what it pushed" "$out" "pushed ${wantmods} annotated module tags"
if [ "$(git_ tag --list "*/v${rv}" | wc -l)" -eq "$wantmods" ]; then ok "$wantmods module tags were made"; else no "the module tags are not $wantmods"; fi
if [ "$(git_ ls-remote --tags origin "refs/tags/*/v${rv}" | grep -vc '\^{}')" -eq "$wantmods" ]; then ok "origin has the $wantmods module tags"; else no "origin does not have the $wantmods module tags"; fi
head=$(git_ rev-parse HEAD)
for t in emitter/v${rv} fixture/sub/v${rv}; do
    if [ "$(git_ cat-file -t "refs/tags/$t")" = tag ] && [ "$(git_ rev-parse "refs/tags/$t^{commit}")" = "$head" ]; then ok "$t is an annotated tag on the root tag's commit"; else no "$t is not an annotated tag on $head"; fi
    if git_ cat-file -p "refs/tags/$t" | grep -q 'BEGIN PGP\|BEGIN SSH'; then no "$t is signed, it must not be"; else ok "$t is unsigned"; fi
done
expect_ok "verify-tags on the set that the bot and the job made" run_in_repo tools/release/verify-tags.sh v${rv}
expect_ok "tag-modules run again changes nothing" tag_modules v${rv}
contains "it says that they are all there" "$out" "are on origin at $head already"
# A tag of the set that is missing here but present on origin is refused, a tag at another commit is refused, and a tag only here is pushed.
git_ tag -d emitter/v${rv} >/dev/null
expect_fail "tag-modules with a tag on origin that is not in the clone" tag_modules v${rv}
contains "names that tag" "$out" "the tag emitter/v${rv} is on origin but not in this clone"
git_ fetch -q origin "refs/tags/emitter/v${rv}:refs/tags/emitter/v${rv}"
git_ push -q origin ":refs/tags/fixture/sub/v${rv}"
expect_ok "tag-modules pushes a tag that only the clone has" tag_modules v${rv}
contains "it pushed that one" "$out" "pushed 1 annotated module tags"
git_ commit -q --allow-empty -m "a later commit"
git_ push -q origin master
expect_fail "tag-modules on a commit that the root tag does not name" tag_modules v${rv}
contains "names the commit" "$out" "not the checked-out commit"
git_ reset -q --hard HEAD~1
git_ tag -d fixture/sub/v${rv} >/dev/null
git_ tag -a -m other fixture/sub/v${rv} HEAD~1
expect_fail "tag-modules with a module tag at another commit" tag_modules v${rv}
contains "names the misplaced tag" "$out" "the tag fixture/sub/v${rv} names"
git_ tag -d fixture/sub/v${rv} >/dev/null
git_ tag --list "v${rv}" "*/v${rv}" | while read -r t; do git_ tag -d "$t" >/dev/null; done

# 4. The consumption check, as a listing.
expect_ok "consume lists what it fetches" run_in_repo tools/release/consume.sh --list ${rv}
contains "the listing has the Go emitter" "$out" "go get github.com/truvity/audit/emitter@v${rv}"
contains "the listing has the Rust crate" "$out" "audit-emitter = { git = \"https://github.com/truvity/audit\", tag = \"v${rv}\" }"

if [ "$fails" -ne 0 ]; then
    echo "rehearsal: $fails assertion(s) failed" >&2
    exit 1
fi
echo "rehearsal: the release flow behaves as planned"
