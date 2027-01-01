#!/usr/bin/env bash
# Installs the packages of the release in containers and runs them (part of `just release-smoke`), with no repository and no network: the
# files of the release directory are the only way a package gets in, so a package that needs another one fails here. Copied from
# atoom's tools/release/smoke.sh, with the names of this repository.
#
#   tools/release/smoke-packages.sh <directory> <version> [ubuntu|rocky|al2023]...
#
# For each system (Ubuntu 24.04 with apt, Rocky Linux 10 and Amazon Linux 2023 with dnf; on the architecture of this host, the packages of
# that architecture) it installs EVERY package of tools/release/binaries.tsv at once from the files, then for every program it checks that:
#   - the package puts its executable at /usr/bin/<id> and nothing outside /usr/bin and /usr/share/{doc,licenses}: no unit, no user, no
#     directory of state, no maintainer script;
#   - `<id> --version` runs and prints the version of the release;
# and then it removes the packages and checks that nothing of them is left. The images are smoked by tools/release/images.sh smoke.
# It needs docker, and it leaves no container behind. The images are pinned by the digest of their multi-architecture index (atoom's pins,
# checked 2026-11-20).
# shellcheck disable=SC2016 # the scripts that run in the containers are single-quoted on purpose
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=tools/release/binaries.sh
. "$here/binaries.sh"

dist=${1:?usage: smoke-packages.sh <directory> <version> [ubuntu|rocky|al2023]...}
version=${2:?usage: smoke-packages.sh <directory> <version> [ubuntu|rocky|al2023]...}
shift 2
[ -d "$dist" ] || { echo "smoke-packages: $dist is not a directory: run release-assemble first" >&2; exit 1; }
dist=$(cd "$dist" && pwd)
declare -A image=(
    [ubuntu]='ubuntu:24.04@sha256:73b999393d07f2bf65a40373778a44dc9a6d54ad7718d29247d8ff9413c4d6a8'
    [rocky]='rockylinux/rockylinux:10@sha256:d24beedc58f79b9e0e9289fedaa4fcbcbe692b1438883a86f177fd7c51053ca8'
    [al2023]='amazonlinux:2023@sha256:9cf762f5099b606bcd851391317af7cd75b11363c4816ebcb5e91292dd5736a7'
)
platforms=("$@")
[ ${#platforms[@]} -gt 0 ] || platforms=(ubuntu rocky al2023)
for p in "${platforms[@]}"; do [ -n "${image[$p]:-}" ] || { echo "smoke-packages: unknown system '$p'" >&2; exit 2; }; done

case "$(uname -m)" in
    x86_64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) echo "smoke-packages: unsupported machine $(uname -m)" >&2; exit 1 ;;
esac
ids=$(binary_ids | tr '\n' ' ')
debs=""
rpms=""
for id in $ids; do
    debs="$debs $(deb_name "$id" "$version" "$arch")"
    rpms="$rpms $(rpm_name "$id" "$version" "$arch")"
done

# What runs in a container: the packages are in /pkg (read only), the ids, the files and the version in the environment. Both scripts print
# `ok` lines and exit 1 on the first failure.
common='
set -euo pipefail
ok() { echo "ok   $*"; }
die() { echo "FAIL $*" >&2; exit 1; }
check_installed() { # the executables work and print the version
    local id out
    for id in $SMOKE_IDS; do
        [ -x "/usr/bin/$id" ] || die "the package of $id: no /usr/bin/$id"
        out=$("/usr/bin/$id" --version 2>&1) || die "$id --version failed: $out"
        case "$out" in *"$SMOKE_VERSION"*) ;; *) die "$id --version says \"$out\", not $SMOKE_VERSION" ;; esac
        ok "$id --version: $out"
    done
}
check_gone() {
    local id
    for id in $SMOKE_IDS; do [ ! -e "/usr/bin/$id" ] || die "$id is still there after the removal"; done
    ok "the packages are removed and their executables are gone"
}
'
deb_script="$common"'
export DEBIAN_FRONTEND=noninteractive
files=""
for f in $SMOKE_FILES; do files="$files /pkg/$f"; done
for f in $files; do
    paths=$(dpkg-deb -c "$f" | awk "{ print \$NF }" | grep -v "/\$" | grep -v -e "^./usr/bin/audit-" -e "^./usr/share/doc/" || true)
    [ -z "$paths" ] || die "$f holds files outside /usr/bin and /usr/share/doc: $paths"
    [ -z "$(dpkg-deb -I "$f" | grep -E "^ (preinst|postinst|prerm|postrm)" || true)" ] || die "$f has a maintainer script"
done
ok "no deb holds a file outside /usr/bin and /usr/share/doc, and none has a maintainer script"
apt-get install -y -qq --no-install-recommends $files >/dev/null
ok "apt installed every package"
check_installed
for id in $SMOKE_IDS; do apt-get remove -y -qq "$id" >/dev/null; done
check_gone
'
rpm_script="$common"'
files=""
for f in $SMOKE_FILES; do files="$files /pkg/$f"; done
for f in $files; do
    paths=$(rpm -qpl "$f" | grep -v -e "^/usr/bin/audit-" -e "^/usr/share/doc/" -e "^/usr/share/licenses/" || true)
    [ -z "$paths" ] || die "$f holds files outside /usr/bin, /usr/share/doc and /usr/share/licenses: $paths"
    [ -z "$(rpm -qp --scripts "$f" | grep -v "^$" || true)" ] || die "$f has a scriptlet"
done
ok "no rpm holds a file outside /usr/bin, /usr/share/doc and /usr/share/licenses, and none has a scriptlet"
dnf install -y -q --disablerepo="*" --setopt=install_weak_deps=False $files >/dev/null
ok "dnf installed every package"
check_installed
for id in $SMOKE_IDS; do dnf remove -y -q --disablerepo="*" "$id" >/dev/null; done
check_gone
'

names=()
cleanup() {
    local rc=$?
    for n in "${names[@]}"; do docker rm --force "$n" >/dev/null 2>&1 || true; done
    exit "$rc"
}
trap cleanup EXIT

fails=0
for p in "${platforms[@]}"; do
    case "$p" in ubuntu) script=$deb_script files=$debs ;; *) script=$rpm_script files=$rpms ;; esac
    name=audit-smoke-$p-$$
    names+=("$name")
    echo "smoke-packages: $p ($arch)"
    if docker run --name "$name" --rm --network none \
        --volume "$dist:/pkg:ro" \
        --env "SMOKE_IDS=$ids" --env "SMOKE_FILES=$files" --env "SMOKE_VERSION=$version" \
        "${image[$p]}" bash -c "$script"; then
        echo "smoke-packages: $p: passed"
    else
        echo "smoke-packages: $p: FAILED" >&2
        fails=$((fails + 1))
    fi
done
[ "$fails" -eq 0 ] || { echo "smoke-packages: $fails system(s) failed" >&2; exit 1; }
echo "smoke-packages: the packages install and run on ${platforms[*]}"
