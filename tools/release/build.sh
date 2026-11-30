#!/usr/bin/env bash
# Builds the executables of the programs of tools/release/binaries.tsv for the release, into dist/bin/linux_<arch>/<id> (part of
# `just release-assemble`):
#
#   tools/release/build.sh <version> [<arch>...]
#
# Copied from atoom's tools/release/build.sh, for Go alone: CGO off, -trimpath, no VCS stamp, the version stamped with -X main.version, for
# linux on amd64 and arm64 (the architectures default to both; the Go toolchain cross-compiles, and nothing runs under QEMU). The same
# sources and toolchain give the same bytes. Each executable is checked by the build information that Go writes into it: the target
# system and architecture, and CGO off (a static executable).
#
# It holds no credential: the tokens are taken out of its environment, and the job of candidate.yaml that runs it is given none.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=tools/release/binaries.sh
. "$here/binaries.sh"
root=$(audit_root)
cd "$root"

version=${1:?usage: build.sh <version> [<arch>...]}
shift
arches=("$@")
[ ${#arches[@]} -gt 0 ] || read -r -a arches <<<"$(release_arches)"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "build: '$version' is not a version (X.Y.Z)" >&2; exit 2; }
unset GITHUB_TOKEN GH_TOKEN ACTIONS_ID_TOKEN_REQUEST_TOKEN ACTIONS_ID_TOKEN_REQUEST_URL

# What the executable must be, by the build information Go wrote into it: linux, the architecture, and no cgo.
check_binary() { # file arch
    local f=$1 arch=$2 info
    [ -s "$f" ] || { echo "build: $f is missing or empty" >&2; return 1; }
    info=$(go version -m "$f") || { echo "build: $f has no Go build information" >&2; return 1; }
    grep -qE "^[[:space:]]+build[[:space:]]+GOOS=linux$" <<<"$info" || { echo "build: $f is not built for linux" >&2; return 1; }
    grep -qE "^[[:space:]]+build[[:space:]]+GOARCH=$arch$" <<<"$info" || { echo "build: $f is not built for $arch" >&2; return 1; }
    grep -qE "^[[:space:]]+build[[:space:]]+CGO_ENABLED=0$" <<<"$info" || { echo "build: $f is built with cgo: a release build is static" >&2; return 1; }
}

out_root=$(bin_dir)
built=0
for id in $(binary_ids); do
    read_binary "$id"
    for arch in "${arches[@]}"; do
        case "$arch" in amd64 | arm64) ;; *) echo "build: unsupported architecture '$arch'" >&2; exit 2 ;; esac
        out=$out_root/linux_$arch
        mkdir -p "$out"
        echo "build: $id (linux/$arch)"
        (cd "$dir" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -buildvcs=false \
            -ldflags "-s -w -X main.version=$version" -o "$out/$id" "$target")
        check_binary "$out/$id" "$arch"
        built=$((built + 1))
    done
done
echo "build: $built executables in $out_root"
