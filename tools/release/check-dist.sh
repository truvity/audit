#!/usr/bin/env bash
# Holds the directory of a release (dist/release) to what a release is (docs/release.md, "What the release holds") and to the table of the
# programs (tools/release/binaries.tsv); the candidate and the tag run both run it:
#
#   tools/release/check-dist.sh <directory> <version>
#
# EXACTLY these files, no more and no fewer: the source archive audit-X.Y.Z.tar.gz; for every program and architecture a tarball with its
# SPDX SBOM, a .deb and an .rpm; a .sha256 beside every archive and package; metadata.json and SHA256SUMS. Every sum is true, and
# SHA256SUMS names every other file once. Every path of the source archive is below audit-X.Y.Z/, and it holds the files that a consumer
# and the smoke need. Every tarball holds the executable, LICENSE and README.md and nothing else; every .deb names itself, its version and
# its architecture, holds its executable alone in /usr/bin, and has no maintainer script, no unit, no configuration and no state.
# Copied from atoom's tools/release/check-dist.sh, with the source archive of this repository. AUDIT_BINARIES and AUDIT_ARCHES narrow the
# table for a trial on one machine, and nothing else does.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=tools/release/binaries.sh
. "$here/binaries.sh"

dir_=${1:?usage: check-dist.sh <directory> <version>}
version=${2:?usage: check-dist.sh <directory> <version>}
[ -d "$dir_" ] || { echo "check-dist: $dir_ is not a directory" >&2; exit 1; }
dir_=$(cd "$dir_" && pwd)

fail=0
bad() { echo "check-dist: $*" >&2; fail=1; }

src=$(source_archive_name "$version")
expected=$(mktemp)
trap 'rm -f "$expected"' EXIT
{
    echo metadata.json
    echo SHA256SUMS
    echo "$src"
    echo "$src.sha256"
    for id in $(binary_ids); do
        for arch in $(release_arches); do
            t=$(tarball_name "$id" "$version" "$arch")
            printf '%s\n' "$t" "$t.sha256" "$t.sbom.spdx.json"
            d=$(deb_name "$id" "$version" "$arch")
            r=$(rpm_name "$id" "$version" "$arch")
            printf '%s\n' "$d" "$d.sha256" "$r" "$r.sha256"
        done
    done
} | LC_ALL=C sort >"$expected"
actual=$(list_files "$dir_")
extra=$(LC_ALL=C comm -13 "$expected" <(echo "$actual"))
missing=$(LC_ALL=C comm -23 "$expected" <(echo "$actual"))
[ -z "$extra" ] || bad "files that a release of $version does not hold: $(tr '\n' ' ' <<<"$extra")"
[ -z "$missing" ] || bad "files that a release of $version holds and are not there: $(tr '\n' ' ' <<<"$missing")"
[ "$fail" -eq 0 ] || exit 1

# The sums are true, and SHA256SUMS names every file but the sums, once.
(cd "$dir_" && sha256sum --quiet --strict -c SHA256SUMS) >/dev/null 2>&1 || bad "a sum of SHA256SUMS is not true"
for s in "$dir_"/*.sha256; do
    (cd "$dir_" && sha256sum --quiet --strict -c "$(basename "$s")") >/dev/null 2>&1 || bad "$(basename "$s") does not match its file"
done
listed=$(awk '{ print $2 }' "$dir_/SHA256SUMS" | LC_ALL=C sort)
[ "$listed" = "$(list_files "$dir_" | grep -v -e '\.sha256$' -e '^SHA256SUMS$')" ] || bad "SHA256SUMS does not name every file but the sums files exactly once"
[ "$(jq -r .version "$dir_/metadata.json" 2>/dev/null)" = "$version" ] || bad "metadata.json is not of the version $version"

# The source archive.
if entries=$(tar -tzf "$dir_/$src" 2>/dev/null); then
    outside=$(grep -v -E "^audit-$version/" <<<"$entries" || true)
    [ -z "$outside" ] || bad "the source archive has paths outside audit-$version/: $(head -n 3 <<<"$outside" | tr '\n' ' ')"
    for f in Cargo.toml Cargo.lock rust-toolchain.toml go.work LICENSE CHANGELOG.md emitter/Cargo.toml emitter/go.mod emitter/go.sum; do
        grep -qxF "audit-$version/$f" <<<"$entries" || bad "the source archive has no $f"
    done
else
    bad "$src is not a gzip tar archive"
fi

# The archives and the packages of the programs.
for id in $(binary_ids); do
    for arch in $(release_arches); do
        t=$dir_/$(tarball_name "$id" "$version" "$arch")
        [ "$(tar -tzf "$t" 2>/dev/null | LC_ALL=C sort | tr '\n' ' ')" = "LICENSE README.md $id " ] || bad "$(basename "$t") does not hold exactly $id, LICENSE and README.md"
        jq -e '.spdxVersion | startswith("SPDX-")' "$t.sbom.spdx.json" >/dev/null 2>&1 || bad "$(basename "$t").sbom.spdx.json is not an SPDX document"
        deb=$dir_/$(deb_name "$id" "$version" "$arch")
        got=$(dpkg-deb -f "$deb" Package Version Architecture 2>/dev/null | tr '\n' ' ' || true)
        [ "$got" = "Package: $id Version: $version-1 Architecture: $arch " ] || bad "$(basename "$deb") says '$got'"
        [ "$(dpkg-deb -c "$deb" 2>/dev/null | awk '$NF ~ /\/usr\/bin\/./ { print $NF }')" = "./usr/bin/$id" ] || bad "$(basename "$deb") does not hold /usr/bin/$id alone in /usr/bin"
        if dpkg-deb -I "$deb" 2>/dev/null | grep -qE '^ (preinst|postinst|prerm|postrm)'; then bad "$(basename "$deb") has a maintainer script"; fi
        if dpkg-deb -c "$deb" 2>/dev/null | awk '{ print $NF }' | grep -q -e '/etc/' -e '/lib/systemd' -e '/var/'; then bad "$(basename "$deb") ships a unit, a configuration or state: the installation owns them"; fi
    done
done
[ "$fail" -eq 0 ] || exit 1
echo "check-dist: $dir_ is exactly the release of $version: $(wc -l <"$expected") files, every sum true"
