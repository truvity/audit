#!/usr/bin/env bash
# The files of a release (docs/release.md, "What the release holds"), from the commit and from the executables that
# tools/release/build.sh made in dist/bin:
#
#   tools/release/assemble.sh <version> [<directory>]      (the directory defaults to dist/release)
#
#   audit-X.Y.Z.tar.gz                               the source of the commit (`git archive` of HEAD, every path under audit-X.Y.Z/)
#   <id>_X.Y.Z_linux_<arch>.tar.gz                   for every program of tools/release/binaries.tsv: the executable, LICENSE and README.md
#   <id>_X.Y.Z_linux_<arch>.tar.gz.sbom.spdx.json    its SPDX SBOM (syft, from the build information of the executable)
#   <id>_X.Y.Z-1_<arch>.deb, <id>-X.Y.Z-1.<x86_64|aarch64>.rpm    the packages, with nfpm
#   a .sha256 beside every archive and package, metadata.json (the version, the commit, the files), and SHA256SUMS over every file
#
# Copied from atoom's tools/release/package.sh, with the source archive of this repository. No package has a maintainer script, makes a user
# or a directory, or ships a systemd unit: how a program runs is its installation's (docs/release.md, "Packages and images"). The times
# of the files are the time of the commit, so the same sources give the same archives. The source archive is of the commit, not of the
# working tree: an uncommitted change is not in it. It holds no credential.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=tools/release/common.sh
. "$here/common.sh"
# shellcheck source=tools/release/binaries.sh
. "$here/binaries.sh"
root=$(audit_root)
cd "$root"
export PATH="$here:$PATH"

version=${1:-}
valid_version "$version" || die "usage: assemble.sh <version> [<directory>]"
out=${2:-dist/release}
unset GITHUB_TOKEN GH_TOKEN ACTIONS_ID_TOKEN_REQUEST_TOKEN ACTIONS_ID_TOKEN_REQUEST_URL
commit=$(git rev-parse HEAD)
SOURCE_DATE_EPOCH=$(git log -1 --format=%ct)
export SOURCE_DATE_EPOCH
bin=$(bin_dir)

rm -rf "$out"
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

git archive --format=tar --prefix="audit-$version/" HEAD | gzip -n -9 >"$out/$(source_archive_name "$version")"

nfpm_config() { # id arch -> stdout
    local id=$1 arch=$2 doc=/usr/share/doc/$1
    cat <<YAML
name: $id
arch: $arch
platform: linux
version: $version
release: "1"
section: admin
priority: optional
maintainer: Truvity B.V.
vendor: Truvity B.V.
homepage: https://github.com/truvity/audit
license: MIT
description: |
  $summary.
   The program $id of audit. Its settings are its flags; how it is run is the
   business of its installation, so the package ships no unit, makes no user
   and keeps no state. See $doc/README.md.
contents:
  - src: $bin/linux_$arch/$id
    dst: /usr/bin/$id
    file_info:
      mode: 0755
  - src: $dir/README.md
    dst: $doc/README.md
    file_info:
      mode: 0644
  - src: LICENSE
    dst: $doc/copyright
    packager: deb
    file_info:
      mode: 0644
  - src: LICENSE
    dst: /usr/share/licenses/$id/LICENSE
    type: license
    packager: rpm
    file_info:
      mode: 0644
YAML
}

tarball() { # id arch
    local id=$1 arch=$2 stage
    stage=$work/stage-$id-$arch
    mkdir -p "$stage"
    cp "$bin/linux_$arch/$id" "$stage/$id"
    cp LICENSE "$dir/README.md" "$stage/"
    chmod 0755 "$stage/$id"
    chmod 0644 "$stage/LICENSE" "$stage/README.md"
    # Sorted, owned by root, the time of the commit, and no name or time in the gzip header: the same bytes for the same sources.
    (cd "$stage" && tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$SOURCE_DATE_EPOCH" -cf - "$id" LICENSE README.md) |
        gzip -n -9 >"$out/$(tarball_name "$id" "$version" "$arch")"
}

count=0
for id in $(binary_ids); do
    read_binary "$id"
    for arch in $(release_arches); do
        [ -f "$bin/linux_$arch/$id" ] || die "assemble: no executable $bin/linux_$arch/$id: run tools/release/build.sh first"
        tarball "$id" "$arch"
        cfg=$work/$id-$arch.yaml
        nfpm_config "$id" "$arch" >"$cfg"
        for fmt in deb rpm; do
            nfpm package --config "$cfg" --packager "$fmt" --target "$out/" >/dev/null
        done
        count=$((count + 3))
    done
done

# The SBOM of every tarball of a program: syft reads the Go modules from the build information of the executable. Made before the sums,
# so that the sums cover it.
for id in $(binary_ids); do
    for arch in $(release_arches); do
        t=$out/$(tarball_name "$id" "$version" "$arch")
        sbom-archive.sh "$t" "$t.sbom.spdx.json"
    done
done
# What the release holds, then the sums: a .sha256 beside every archive and package, and one SHA256SUMS over every file but the sums files.
printf '{"version":"%s","commit":"%s","files":%s}\n' "$version" "$commit" \
    "$(list_files "$out" | jq -R . | jq -s .)" >"$out/metadata.json"
(
    cd "$out"
    for f in *.tar.gz *.deb *.rpm; do
        [ -e "$f" ] || continue
        printf '%s  %s\n' "$(sha256sum "$f" | cut -d' ' -f1)" "$f" >"$f.sha256"
    done
    list_files . | grep -v -e '\.sha256$' -e '^SHA256SUMS$' | xargs sha256sum -- >SHA256SUMS
)
echo "assemble: $out holds the release $version of $commit: the source archive and $count archives and packages of $(binary_ids | wc -l) programs, $(list_files "$out" | wc -l) files"
