#!/usr/bin/env bash
# Tests of the candidate scripts on fixtures, with no build and no network (`just release-candidate-test`, part of `just check`):
# candidate-scope.sh on a throw-away repository (the heading of CHANGELOG.md decides), build.sh, assemble.sh, check-dist.sh and the
# context of the images on a fixture program and the archive of HEAD, check-table.sh on the tree, the evidence gate with candidate-mutants.sh
# on a directory of made-up files, publish.sh against a stand-in for gh, and image-subjects.sh on made-up lists of images. The real
# candidate runs the same mutants on its own bytes.
# Copied from atoom's tools/release/test-candidate.sh, with the files of this repository.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fails=0
ok() { echo "test-candidate: ok: $*"; }
no() { echo "test-candidate: FAILED: $*" >&2; fails=$((fails + 1)); }
expect() { # what want got
    if [ "$2" = "$3" ]; then ok "$1"; else no "$1: wanted '$2', got '$3'"; fi
}

# candidate-scope.sh
repo=$tmp/repo
mkdir "$repo"
g() { git -C "$repo" -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false -c tag.gpgsign=false "$@"; }
g init -q -b master
# heading TEXT NOTE: a commit whose CHANGELOG.md starts with the section TEXT (NOTE makes two commits differ when their headings do not).
heading() { printf '# Changelog\n\n%s\n\nnotes %s\n' "$1" "$2" >"$repo/CHANGELOG.md"; g add -A; g commit -q -m "$1 $2"; g rev-parse HEAD; }
scope() { (cd "$repo" && "$here/candidate-scope.sh" "$1" "$2" | tr '\n' ' '); }
a=$(heading "## Unreleased" 1)
b=$(heading "## Unreleased" 2)
c=$(heading "## 0.2.0 - 2026-11-20" 3)
d=$(heading "## 0.2.0 - 2026-11-21" 4)
expect "an unchanged heading is no candidate" "run=false reason=the head of CHANGELOG.md did not change (## Unreleased) " "$(scope "$a" "$b")"
expect "a version heading is a candidate" "run=true version=0.2.0 " "$(scope "$b" "$c")"
expect "the first push has nothing to compare" "run=false reason=the push has no commit before it to compare with " "$(scope 0000000000000000000000000000000000000000 "$c")"
# The commit before the push has no CHANGELOG.md at all (the first one adds it): a git error there is no reason to fail.
repo2=$tmp/repo2
mkdir "$repo2"
g2() { git -C "$repo2" -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false "$@"; }
g2 init -q -b master
echo x >"$repo2/README.md"
g2 add -A
g2 commit -q -m readme
nochangelog=$(g2 rev-parse HEAD)
printf '# Changelog\n\n## Unreleased\n' >"$repo2/CHANGELOG.md"
g2 add -A
g2 commit -q -m changelog
withchangelog=$(g2 rev-parse HEAD)
expect "a commit before it with no CHANGELOG.md is no candidate" \
    "run=false reason=the head of CHANGELOG.md is '## Unreleased': 'Unreleased' is not a release version (X.Y.Z) " \
    "$(cd "$repo2" && "$here/candidate-scope.sh" "$nochangelog" "$withchangelog" | tr '\n' ' ')"
g tag v0.2.0 "$c"
expect "a tagged version is no candidate" "run=false reason=v0.2.0 is already tagged " "$(scope "$b" "$d")"
e=$(heading "## Unreleased" 5)
expect "going back to Unreleased is no candidate" "run=false reason=the head of CHANGELOG.md is '## Unreleased': 'Unreleased' is not a release version (X.Y.Z) " "$(scope "$d" "$e")"
f=$(heading "## 0.3.0-rc.1" 6)
expect "a pre-release version is no candidate" "run=false reason=the head of CHANGELOG.md is '## 0.3.0-rc.1': '0.3.0-rc.1' is not a release version (X.Y.Z) " "$(scope "$e" "$f")"
# The heading that release-prepare writes and the release bot reads: with the v (record 0036).
g1=$(heading "## v0.4.0 - 2026-11-22" 7)
expect "a heading with the v is a candidate" "run=true version=0.4.0 " "$(scope "$f" "$g1")"

# check-release-pr.sh: a release pull request, as the release bot reads it (the heading, the title, the arming), and a merged one (the heading).
# crp prints the exit status and the output on one line; AUTO_RELEASE and ACCESS_ROSTER_ISSUER are the organisation variables as the workflow sees them.
crp() {
    local out rc=0
    out=$(cd "$repo" && "$here/check-release-pr.sh" "$@" 2>&1) || rc=$?
    echo "rc=$rc $(tr '\n' ' ' <<<"$out")"
}
armed() { AUTO_RELEASE=true ACCESS_ROSTER_ISSUER=https://issuer.example.invalid crp "$@"; }
has() { # what pattern text
    case "$3" in *"$2"*) ok "$1" ;; *) no "$1: no '$2' in '$3'" ;; esac
}
r=$(armed --pr "$f" "$g1" "chore: release v0.4.0")
has "a release pull request that the bot reads passes" "rc=0 " "$r"
has "and says so" "the heading, the title and the arming are as the release bot needs" "$r"
has "a scope in the title passes" "rc=0 " "$(armed --pr "$f" "$g1" "chore(release): release v0.4.0")"
r=$(armed --pr "$f" "$g1" "release: 0.4.0")
has "a title that the bot does not read is refused" "rc=1 " "$r"
has "and the title it needs is named" "'release: 0.4.0': the release bot reads it and must find 'chore: release v0.4.0'" "$r"
has "the title of another version is refused" "rc=1 " "$(armed --pr "$f" "$g1" "chore: release v0.4.1")"
has "a title with text after the version is refused" "rc=1 " "$(armed --pr "$f" "$g1" "chore: release v0.4.0 and more")"
r=$(ACCESS_ROSTER_ISSUER=https://issuer.example.invalid crp --pr "$f" "$g1" "chore: release v0.4.0")
has "a release pull request fails loudly when AUTO_RELEASE is not set" "rc=1 " "$r"
has "and says that the bot is not switched on" "the release bot is not switched on for this repository (AUTO_RELEASE is ''" "$r"
has "AUTO_RELEASE false is the same" "rc=1 " "$(AUTO_RELEASE=false ACCESS_ROSTER_ISSUER=https://issuer.example.invalid crp --pr "$f" "$g1" "chore: release v0.4.0")"
has "an empty issuer is the same" "rc=1 " "$(AUTO_RELEASE=true crp --pr "$f" "$g1" "chore: release v0.4.0")"
h1=$(heading "## 0.5.0 - 2026-11-23" 8)
r=$(armed --pr "$g1" "$h1" "chore: release v0.5.0")
has "a heading without the v is refused" "rc=1 " "$r"
has "and the heading it needs is named" "the release bot needs the v, '## v0.5.0 - <date>'" "$r"
i1=$(heading "## Unreleased" 9)
r=$(crp --pr "$h1" "$i1" "docs: a change")
has "a pull request that is no release passes, armed or not" "rc=0 check-release-pr: not a release" "$r"
has "a merged release with the v passes, armed or not" "rc=0 " "$(crp --push "$f" "$g1")"
has "a merged release without the v is refused" "rc=1 " "$(crp --push "$g1" "$h1")"
has "a wrong mode is refused" "rc=2 " "$(crp --other "$f" "$g1")"

# publish.sh against a stand-in for gh: the order (draft, check, publish, immutability) and the refusals
bin=$tmp/bin
mkdir "$bin" "$tmp/assets" "$tmp/dup"
cat >"$bin/gh" <<'STUB'
#!/usr/bin/env bash
# A stand-in for gh: it logs every call and answers what publish.sh asks. FAKE_IMMUTABLE and FAKE_DROP shape the answers.
echo "$*" >>"$FAKE_LOG"
case "$1 $2" in
    "release create")
        shift 2; tag=$1; shift
        : >"$FAKE_STATE"
        while [ "$#" -gt 0 ]; do
            case "$1" in --title | --notes-file) shift 2 ;; --draft | --verify-tag) shift ;; *) basename "$1" >>"$FAKE_STATE"; shift ;; esac
        done
        ;;
    "release view")
        case "$*" in
            *isDraft*) echo "true $3" ;;
            *assets*) if [ -n "${FAKE_DROP:-}" ]; then grep -v "$FAKE_DROP" "$FAKE_STATE" || true; else cat "$FAKE_STATE"; fi ;;
        esac
        ;;
    "release edit") ;;
    "api repos/"*) echo "${FAKE_IMMUTABLE:-true}" ;;
    *) echo "gh stub: unexpected $*" >&2; exit 1 ;;
esac
STUB
chmod +x "$bin/gh"
echo notes >"$tmp/notes.md"
echo a >"$tmp/assets/a"; echo b >"$tmp/assets/b"; echo c >"$tmp/dup/a"
pub() { PATH="$bin:$PATH" GITHUB_REPOSITORY=o/r FAKE_LOG="$tmp/gh.log" FAKE_STATE="$tmp/gh.state" "$@" "$here/publish.sh" v0.2.0 "$tmp/notes.md" "$tmp/assets/a" "$tmp/assets/b"; }
: >"$tmp/gh.log"
if out=$(pub env 2>&1); then ok "publish: a draft with every asset is published"; else no "publish: a good release is refused"; echo "$out" >&2; fi
create=$(grep -n '^release create' "$tmp/gh.log" | head -1 | cut -d: -f1); edit=$(grep -n '^release edit' "$tmp/gh.log" | head -1 | cut -d: -f1)
if [ -n "$create" ] && [ -n "$edit" ] && [ "$create" -lt "$edit" ] && grep -q -- '--draft' "$tmp/gh.log"; then ok "publish: the draft is created before it is published"; else no "publish: the order is not draft then publish"; fi
if out=$(pub env FAKE_IMMUTABLE=false 2>&1); then no "publish: a release that is not immutable passed"; else ok "publish: a release that is not immutable fails the job"; fi
if out=$(pub env FAKE_DROP=b 2>&1); then no "publish: a draft that lacks an asset passed"; else ok "publish: a draft that lacks an asset is refused"; fi
if out=$(PATH="$bin:$PATH" GITHUB_REPOSITORY=o/r FAKE_LOG="$tmp/gh.log" FAKE_STATE="$tmp/gh.state" "$here/publish.sh" v0.2.0 "$tmp/notes.md" "$tmp/assets/a" "$tmp/dup/a" 2>&1); then no "publish: two assets of one name passed"; else ok "publish: two assets of one name are refused"; fi
if out=$(PATH="$bin:$PATH" GITHUB_REPOSITORY=o/r FAKE_LOG="$tmp/gh.log" FAKE_STATE="$tmp/gh.state" "$here/publish.sh" 0.2.0 "$tmp/notes.md" "$tmp/assets/a" 2>&1); then no "publish: a tag without v passed"; else ok "publish: a tag that is not vX.Y.Z is refused"; fi

# image-subjects.sh, on the two files that a published release holds, made as the release job makes them: only a list with the right sum and
# exactly one image of every program of the table gives subjects to attest.
im=$tmp/published
sub=$tmp/subjects.txt
hx() { printf "$1%.0s" $(seq 64); }
reg=ghcr.io/truvity/audit/images
l_config="$reg/audit-config:0.2.0@sha256:$(hx a)"
l_seal="$reg/audit-seal:0.2.0@sha256:$(hx b)"
l_writer="$reg/audit-writer:0.2.0@sha256:$(hx c)"
sums_of_list() { (cd "$im" && echo sbom >x.image.sbom.spdx.json && sha256sum -- release-images.txt x.image.sbom.spdx.json >SHA256SUMS.images); }
# published LINE...: the directory with these lines in release-images.txt and their true sum.
published() { rm -rf "$im"; mkdir "$im"; printf '%s\n' "$@" >"$im/release-images.txt"; sums_of_list; }
subjects() { "$here/image-subjects.sh" "$im" "${1:-0.2.0}" "$sub" 2>&1; }
# refused WHAT MESSAGE [VERSION]: refused for that reason, and no subjects file left.
refused() {
    local out rc=0
    out=$(subjects "${3:-0.2.0}") || rc=$?
    if [ "$rc" = 1 ] && [ ! -e "$sub" ] && grep -q -- "$2" <<<"$out"; then ok "image-subjects: $1 is refused"
    else no "image-subjects: $1 is not refused for '$2' (rc=$rc): $out"; fi
}
published "$l_writer" "$l_config" "$l_seal"
if out=$(subjects); then ok "image-subjects: the list of a release passes"; else no "image-subjects: the list of a release is refused: $out"; fi
expect "image-subjects: one subject for each program, the name without a tag" \
    "$(hx a)  $reg/audit-config|$(hx b)  $reg/audit-seal|$(hx c)  $reg/audit-writer|" "$(tr '\n' '|' <"$sub")"
published "$l_config" "$l_seal" "$l_writer"
sed -i "s/$(hx c)/$(hx d)/" "$im/release-images.txt"
refused "a list that was changed after its sum" "does not have the sum"
published "$l_config" "$l_seal" "$l_writer"
sed -i '/release-images.txt/d' "$im/SHA256SUMS.images"
refused "a sums file that does not name the list" "exactly once"
published "$l_config" "$l_seal" "$l_writer"
rm "$im/SHA256SUMS.images"
refused "a missing sums file" "SHA256SUMS.images is missing"
published "$l_config" "$l_seal"
refused "a list that lacks a program" "no image of audit-writer"
published "$l_config" "$l_seal" "$l_writer" "$l_writer"
refused "a program twice" "a second time"
published "$l_config" "$l_seal" "$l_writer" "$reg/audit-other:0.2.0@sha256:$(hx d)"
refused "a program that the release does not have" "names no program"
published "$l_config" "$l_seal" "${l_writer/ghcr.io\/truvity/ghcr.io\/other}"
refused "an image of another registry" "is not $reg/"
published "$l_config" "$l_seal" "${l_writer/audit\/images\//audit\/images\/deeper\/}"
refused "a name with one more path element" "is not $reg/"
published "$l_config" "$l_seal" "${l_writer/:0.2.0/:0.1.0}"
refused "an image of another version" "is not of version 0.2.0"
published "$l_config" "$l_seal" "${l_writer/:0.2.0/}"
refused "an image without a tag" "is not $reg/"
published "$l_config" "$l_seal" "${l_writer%c}"
refused "a short digest" "is not $reg/"
published "$l_config" "$l_seal" "${l_writer/sha256:/sha512:}"
refused "a digest that is not sha256" "is not $reg/"
published "$l_config" "$l_seal" "$l_writer extra"
refused "text after a digest" "is not $reg/"
published "$l_config" "$l_seal" "$l_writer" ""
refused "an empty line" "is not $reg/"
published "$l_config" "$l_seal" "$l_writer"$'\r'
refused "a carriage return" "not printable ASCII"
published "$l_config" "$l_seal" "$l_writer"
printf '%s' "$l_writer" >>"$im/release-images.txt"
sums_of_list
refused "a last line without a newline" "does not end with a newline"
published "$l_config" "$l_seal" "$l_writer"
refused "a version that is not X.Y.Z" "the version is not X.Y.Z" "v0.2.0"

# build.sh, assemble.sh, check-dist.sh and images.sh context on a fixture program: the source archive of HEAD and the archives and packages
# of the program are exactly the release; the same sources give the same bytes; a file added, a false sum, a missing file, another version
# and a tarball that holds another file are refused; the images' build contexts hold the executables of the tarballs.
fx=$tmp/fixture
mkdir -p "$fx/cmd/audit-fixture"
printf 'module example.com/fixture\n\ngo 1.27\n' >"$fx/go.mod"
printf '# fixture\n' >"$fx/README.md"
cat >"$fx/cmd/audit-fixture/main.go" <<'GO'
package main

import "fmt"

var version = ""

func main() { fmt.Println(version) }
GO
printf 'audit-fixture\t%s\t./cmd/audit-fixture\tA fixture program of the tests of the release scripts\n' "$fx" >"$tmp/binaries.tsv"
fixture() { AUDIT_RELEASE_TABLE=$tmp/binaries.tsv AUDIT_BIN=$tmp/bin AUDIT_IMAGES=$tmp/images "$@"; }
dist=$tmp/dist
if out=$(fixture "$here/build.sh" 0.0.0 2>&1) && out=$(fixture "$here/assemble.sh" 0.0.0 "$dist" 2>&1) && out=$(fixture "$here/check-dist.sh" "$dist" 0.0.0 2>&1); then
    ok "check-dist: the assembled release of a fixture program is the release"
else
    no "check-dist: the assembled release is refused"; echo "$out" >&2
fi
expect "the files of the release" "SHA256SUMS audit-0.0.0.tar.gz audit-0.0.0.tar.gz.sha256 audit-fixture-0.0.0-1.aarch64.rpm audit-fixture-0.0.0-1.aarch64.rpm.sha256 audit-fixture-0.0.0-1.x86_64.rpm audit-fixture-0.0.0-1.x86_64.rpm.sha256 audit-fixture_0.0.0-1_amd64.deb audit-fixture_0.0.0-1_amd64.deb.sha256 audit-fixture_0.0.0-1_arm64.deb audit-fixture_0.0.0-1_arm64.deb.sha256 audit-fixture_0.0.0_linux_amd64.tar.gz audit-fixture_0.0.0_linux_amd64.tar.gz.sbom.spdx.json audit-fixture_0.0.0_linux_amd64.tar.gz.sha256 audit-fixture_0.0.0_linux_arm64.tar.gz audit-fixture_0.0.0_linux_arm64.tar.gz.sbom.spdx.json audit-fixture_0.0.0_linux_arm64.tar.gz.sha256 metadata.json " "$(find "$dist" -mindepth 1 -printf '%f\n' | LC_ALL=C sort | tr '\n' ' ')"
if [ -s "$dist/SHA256SUMS" ] && fixture "$here/build.sh" 0.0.0 >/dev/null 2>&1 && fixture "$here/assemble.sh" 0.0.0 "$tmp/dist-again" >/dev/null 2>&1; then
    same=$(cd "$dist" && grep -E '\.(tar\.gz|deb|rpm)$' SHA256SUMS | LC_ALL=C sort)
    again=$(cd "$tmp/dist-again" && grep -E '\.(tar\.gz|deb|rpm)$' SHA256SUMS | LC_ALL=C sort)
    if [ -n "$same" ] && [ "$same" = "$again" ]; then ok "a second build and assembly give the same archives and packages"; else no "a second build and assembly give other bytes: $(diff <(echo "$same") <(echo "$again") | tr '\n' ' ')"; fi
else
    no "the second build and assembly failed"
fi
if out=$(fixture "$here/check-dist.sh" "$dist" 0.0.1 2>&1); then no "check-dist: another version passed"; else ok "check-dist: another version is refused"; fi
cp -r "$dist" "$tmp/dist-extra"; echo x >"$tmp/dist-extra/extra"
if out=$(fixture "$here/check-dist.sh" "$tmp/dist-extra" 0.0.0 2>&1); then no "check-dist: an extra file passed"; else ok "check-dist: an extra file is refused"; fi
cp -r "$dist" "$tmp/dist-sum"; printf 'x' >>"$tmp/dist-sum/audit-0.0.0.tar.gz"
if out=$(fixture "$here/check-dist.sh" "$tmp/dist-sum" 0.0.0 2>&1); then no "check-dist: a changed archive passed"; else ok "check-dist: a changed archive (a false sum) is refused"; fi
cp -r "$dist" "$tmp/dist-gone"; rm "$tmp/dist-gone/SHA256SUMS"
if out=$(fixture "$here/check-dist.sh" "$tmp/dist-gone" 0.0.0 2>&1); then no "check-dist: a missing SHA256SUMS passed"; else ok "check-dist: a missing SHA256SUMS is refused"; fi
cp -r "$dist" "$tmp/dist-nodeb"; rm "$tmp/dist-nodeb/audit-fixture_0.0.0-1_arm64.deb"
if out=$(fixture "$here/check-dist.sh" "$tmp/dist-nodeb" 0.0.0 2>&1); then no "check-dist: a missing package passed"; else ok "check-dist: a missing package is refused"; fi
# A tarball that holds one more file, with every sum made true again: only the check of its contents can refuse it.
cp -r "$dist" "$tmp/dist-more"
t=audit-fixture_0.0.0_linux_amd64.tar.gz
mkdir "$tmp/more"; tar -xzf "$dist/$t" -C "$tmp/more"; echo x >"$tmp/more/extra"
(cd "$tmp/more" && tar -cf - ./*) | gzip -n >"$tmp/dist-more/$t"
(cd "$tmp/dist-more" && printf '%s  %s\n' "$(sha256sum "$t" | cut -d' ' -f1)" "$t" >"$t.sha256" && list_files() { find . -mindepth 1 -maxdepth 1 -printf '%f\n' | LC_ALL=C sort; } && list_files | grep -v -e '\.sha256$' -e '^SHA256SUMS$' | xargs sha256sum -- >SHA256SUMS)
if out=$(fixture "$here/check-dist.sh" "$tmp/dist-more" 0.0.0 2>&1); then no "check-dist: a tarball with another file passed"
elif grep -q "$t does not hold exactly" <<<"$out"; then ok "check-dist: a tarball with another file is refused"
else no "check-dist: a tarball with another file is refused for another reason: $out"; fi
if out=$(fixture "$here/images.sh" context "$dist" 0.0.0 2>&1); then
    ctx=$tmp/images/audit-fixture
    if [ -x "$ctx/linux/amd64/audit-fixture" ] && [ -x "$ctx/linux/arm64/audit-fixture" ] &&
        cmp -s "$ctx/linux/amd64/audit-fixture" "$tmp/bin/linux_amd64/audit-fixture" &&
        grep -qx 'USER 65532:65532' "$ctx/Dockerfile" && grep -qx 'ENTRYPOINT \["/usr/bin/audit-fixture"\]' "$ctx/Dockerfile" &&
        grep -q '^FROM gcr.io/distroless/static-debian12:nonroot@sha256:[0-9a-f]\{64\}$' "$ctx/Dockerfile" &&
        ! grep -q '@[A-Z]*@' "$ctx/Dockerfile"; then
        ok "images: the build context holds the executables of the tarballs and a distroless, non-root Dockerfile"
    else
        no "images: the build context is not what it should be"
    fi
else
    no "images: the build context failed"; echo "$out" >&2
fi

# check-table.sh: the table of the tree passes; a main left out and a row of another name are refused
if out=$("$here/check-table.sh" 2>&1); then ok "check-table: the table of the tree passes"; else no "check-table: the table of the tree fails"; echo "$out" >&2; fi
grep -v '^audit-seal	' "$here/binaries.tsv" >"$tmp/t-no-seal.tsv"
if out=$(AUDIT_RELEASE_TABLE=$tmp/t-no-seal.tsv "$here/check-table.sh" 2>&1); then no "check-table: a main left out of the table passed"
elif grep -q 'seal/cmd/audit-seal/main.go is a main that is not a row' <<<"$out"; then ok "check-table: a main left out of the table is refused"
else no "check-table: a main left out is refused for another reason: $out"; fi
sed 's/^audit-seal	/audit-sealer	/' "$here/binaries.tsv" >"$tmp/t-name.tsv"
if out=$(AUDIT_RELEASE_TABLE=$tmp/t-name.tsv "$here/check-table.sh" 2>&1); then no "check-table: a row whose id is not its main passed"
elif grep -q 'audit-sealer: the main package is ./cmd/audit-seal, not ./cmd/audit-sealer' <<<"$out"; then ok "check-table: a row's id is the name of its main"
else no "check-table: a row of another name is refused for another reason: $out"; fi

# the evidence gate, on a directory of made-up files
files=$tmp/files
mkdir "$files"
for n in one two three; do echo "$n" >"$files/$n"; done
commit=$(printf 'a%.0s' $(seq 40))
for arch in amd64 arm64; do
    "$here/evidence.sh" record "$arch" 0.2.0 "$commit" "$tmp/rec-$arch.json"
done
"$here/evidence.sh" merge "$files" 0.2.0 "$commit" true "$tmp/rec-amd64.json" "$tmp/rec-arm64.json" >"$tmp/evidence.json"
if out=$("$here/candidate-mutants.sh" "$files" "$tmp/evidence.json" 0.2.0 "$commit" 2>&1); then ok "every mutant of the evidence is refused"; else no "the mutants of the evidence"; echo "$out" >&2; fi

[ "$fails" -eq 0 ] || exit 1
echo "test-candidate: all passed"
