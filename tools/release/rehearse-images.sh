#!/usr/bin/env bash
# The push of the images, rehearsed against a throw-away registry on a loopback port (`just release-images-rehearsal`): the tag run pushes to
# ghcr.io for the first time on a real release, so the candidate pushes the same images, with the same script, to a registry that it starts
# and throws away. It checks what the release checks: a multi-architecture manifest with every platform of the release and a provenance
# attestation, every image pullable by digest with no credential, a second push from the same commit that keeps the digests, an SBOM for
# every image, and the refusal of a tag that holds another commit's image. Copied from atoom's tools/release/rehearse-images.sh.
#
#   tools/release/rehearse-images.sh <directory> <version>
#
# Needs docker, syft, and the files of a release directory (the images are made from its tarballs). It pushes nothing outside the container.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=tools/release/binaries.sh
. "$here/binaries.sh"
root=$(audit_root)
cd "$root"
dist=${1:?usage: rehearse-images.sh <directory> <version>}
version=${2:?usage: rehearse-images.sh <directory> <version>}

port=${AUDIT_REHEARSAL_PORT:-5055}
name=audit-rehearsal-registry-$$
registry=localhost:$port/truvity/audit/images
sboms=$(mktemp -d)
docker run --detach --rm --name "$name" --publish "127.0.0.1:$port:5000" \
    'registry:2@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373' >/dev/null
trap 'rm -rf "$sboms"; docker stop "$name" >/dev/null 2>&1 || true; docker buildx rm audit-release >/dev/null 2>&1 || true' EXIT
for _ in $(seq 1 30); do curl --silent --fail "http://localhost:$port/v2/" >/dev/null 2>&1 && break; sleep 1; done

tools/release/images.sh push "$dist" "$version" "$registry"
first=$(cat dist/release-images.txt)
n=$(wc -l <dist/release-images.txt)
[ "$n" -eq "$(binary_ids | wc -l)" ] || { echo "rehearsal: $n images listed, the table has $(binary_ids | wc -l)" >&2; exit 1; }

# Every image is a manifest list with every platform of the release, and carries an attestation.
while IFS= read -r ref; do
    out=$(docker buildx imagetools inspect "$ref")
    for a in $(release_arches); do
        grep -q "Platform:.*linux/$a" <<<"$out" || { echo "rehearsal: $ref has no linux/$a" >&2; exit 1; }
    done
    grep -q 'attestation-manifest' <<<"$out" || { echo "rehearsal: $ref has no provenance attestation" >&2; exit 1; }
done <dist/release-images.txt
echo "rehearsal: every image holds every platform and a provenance attestation"

tools/release/images.sh check-public dist/release-images.txt
tools/release/images.sh push "$dist" "$version" "$registry" >/dev/null
[ "$first" = "$(cat dist/release-images.txt)" ] || { echo "rehearsal: a second push from the same commit changed a digest" >&2; exit 1; }
echo "rehearsal: a second push from the same commit keeps every digest"

AUDIT_SBOM_INSECURE=1 tools/release/images.sh sboms dist/release-images.txt "$sboms"
for id in $(binary_ids); do
    jq -e '.spdxVersion | startswith("SPDX-")' "$sboms/$id.image.sbom.spdx.json" >/dev/null || { echo "rehearsal: no SBOM for $id" >&2; exit 1; }
done
echo "rehearsal: an SPDX SBOM for every image"

# A tag is never moved: a push to a repository whose tag of this version holds an image of another commit is refused (last: the refused
# push empties dist/release-images.txt).
id=$(binary_ids | sed -n 1p)
other=$(mktemp -d)
printf 'FROM scratch\nLABEL org.opencontainers.image.revision=0000000000000000000000000000000000000000\n' >"$other/Dockerfile"
docker buildx build --builder audit-release --quiet --tag "localhost:$port/other/$id:$version" --push "$other" >/dev/null
rm -rf "$other"
if out=$(tools/release/images.sh push "$dist" "$version" "localhost:$port/other" 2>&1); then
    echo "rehearsal: a tag that holds another commit's image was pushed over" >&2; exit 1
fi
grep -q 'a tag is never moved' <<<"$out" || { echo "rehearsal: the push failed for another reason than the tag: $out" >&2; exit 1; }
echo "rehearsal: a tag that holds another commit's image is refused"
echo "rehearsal: the images can be pushed, pulled, kept and described"
