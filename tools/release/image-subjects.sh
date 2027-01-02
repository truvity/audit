#!/usr/bin/env bash
# The subjects of the provenance attestations of the images of a release (docs/release.md, "Verify an image"), from the two files that the
# published release holds: release-images.txt (the digest of every image) and SHA256SUMS.images (its sum). It is the check of the job
# `attest-images` of .github/workflows/release.yaml: nothing is signed that it has not passed.
#
#   tools/release/image-subjects.sh <directory> <version> <subjects-file>
#
# <directory> holds release-images.txt and SHA256SUMS.images. It refuses a release-images.txt that does not have the sum that
# SHA256SUMS.images names for it, and one that is not exactly one line `ghcr.io/truvity/audit/images/<program>:<version>@sha256:<digest>`
# for every program of tools/release/binaries.tsv: no line more, none less, none twice, nothing else. Only then it writes <subjects-file>
# in the checksums format that actions/attest-build-provenance reads (`subject-checksums`): `<hex of the digest>  <name without a tag>`,
# one line for each image. The lines of the file are never printed: a line of a log can be a command of the runner.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=tools/release/common.sh
. "$here/common.sh"
# shellcheck source=tools/release/binaries.sh
. "$here/binaries.sh"

usage='usage: image-subjects.sh <directory> <version> <subjects-file>'
dir=${1:?$usage}
version=${2:?$usage}
out=${3:?$usage}
# Fixed here: a release pushes to no other registry (AUDIT_REGISTRY of images.sh is for the rehearsal).
registry=ghcr.io/truvity/audit/images
list=$dir/release-images.txt
sums=$dir/SHA256SUMS.images

refuse() {
    echo "image-subjects: refused: $*" >&2
    exit 1
}

# No subjects of an earlier run are left for a refused one.
rm -f -- "$out"
valid_version "$version" || refuse "the version is not X.Y.Z"
[ -f "$list" ] && [ -s "$list" ] || refuse "release-images.txt is missing or empty"
[ -f "$sums" ] && [ -s "$sums" ] || refuse "SHA256SUMS.images is missing or empty"

# The sum: exactly one line of SHA256SUMS.images names release-images.txt. The other lines are of the SBOMs, which are not read here.
want=$(awk '$2 == "release-images.txt" { print $1 }' "$sums")
[[ "$want" =~ ^[0-9a-f]{64}$ ]] || refuse "SHA256SUMS.images does not name release-images.txt exactly once with a sha256 sum"
got=$(sha256sum <"$list")
[ "${got%% *}" = "$want" ] || refuse "release-images.txt does not have the sum that SHA256SUMS.images names"

# The form: printable ASCII only, and a newline at the end of the last line.
! LC_ALL=C grep -q '[^ -~]' "$list" || refuse "release-images.txt holds a byte that is not printable ASCII"
[ -z "$(tail -c 1 "$list")" ] || refuse "release-images.txt does not end with a newline"

programs=$(binary_ids)
[ -n "$programs" ] || refuse "the table of the programs is empty"
declare -A digest_of=()
n=0
while IFS= read -r line; do
    n=$((n + 1))
    [[ "$line" =~ ^"$registry"/([a-z0-9-]+):([0-9.]+)@sha256:([0-9a-f]{64})$ ]] ||
        refuse "line $n of release-images.txt is not $registry/<program>:<version>@sha256:<digest>"
    id=${BASH_REMATCH[1]}
    [ "${BASH_REMATCH[2]}" = "$version" ] || refuse "line $n of release-images.txt is not of version $version"
    digest=${BASH_REMATCH[3]}
    grep -qx -- "$id" <<<"$programs" || refuse "line $n of release-images.txt names no program of the release"
    [ -z "${digest_of[$id]:-}" ] || refuse "line $n of release-images.txt names $id a second time"
    digest_of[$id]=$digest
done <"$list"

subjects=
for id in $programs; do
    [ -n "${digest_of[$id]:-}" ] || refuse "release-images.txt has no image of $id"
    subjects+="${digest_of[$id]}  $registry/$id"$'\n'
done
mkdir -p "$(dirname "$out")"
printf '%s' "$subjects" >"$out"
echo "image-subjects: $n images of $version to attest"
printf '%s' "$subjects"
