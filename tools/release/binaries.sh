#!/usr/bin/env bash
# The table of the programs (tools/release/binaries.tsv) for the scripts that build, package and check the release. Sourced, never run.
# Copied from atoom's tools/release/drivers.sh, with the names of this repository: an id is the name of the executable, the package, the
# tarball and the image alike.
# shellcheck shell=bash

# The root of the repository, whatever the directory the script runs in.
audit_root() { cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd; }

# release_table: the path of the table. AUDIT_RELEASE_TABLE replaces it, for the tests of the scripts on a fixture table
# (tools/release/test-candidate.sh); a release never sets it.
release_table() { echo "${AUDIT_RELEASE_TABLE:-$(audit_root)/tools/release/binaries.tsv}"; }

# The rows of the table, one per line: the comment lines and the empty lines are dropped. The fields are separated by a tab.
binary_rows() {
    grep -v -e '^#' -e '^$' "$(release_table)"
}

# binary_ids: the id of every program, one per line. AUDIT_BINARIES (ids, separated by spaces) narrows it to those, for a trial of the
# scripts on one machine; a release never sets it, and the candidate checks the files against the whole table (tools/release/check-dist.sh).
binary_ids() {
    local all id
    all=$(binary_rows | cut -f1)
    if [ -z "${AUDIT_BINARIES:-}" ]; then echo "$all"; return 0; fi
    for id in $AUDIT_BINARIES; do
        grep -qx -- "$id" <<<"$all" || { echo "binaries: AUDIT_BINARIES names '$id', which is not in the table" >&2; return 1; }
        echo "$id"
    done
}

# read_binary ID: sets the variables of the row of the program ID (id dir target summary), and fails when the table has no such row.
read_binary() {
    local row
    row=$(binary_rows | awk -F'\t' -v id="$1" '$1 == id') || true
    [ -n "$row" ] || { echo "binaries: no program '$1' in $(release_table)" >&2; return 1; }
    # shellcheck disable=SC2034 # the variables are the result: the caller reads them
    IFS=$'\t' read -r id dir target summary <<<"$row"
}

# The names of one program (docs/release.md, "Packages and images").
tarball_name() { echo "$1_$2_linux_$3.tar.gz"; } # id version arch
deb_name() { echo "$1_$2-1_$3.deb"; }             # id version arch
rpm_name() {                                     # id version arch
    case "$3" in amd64) echo "$1-$2-1.x86_64.rpm" ;; arm64) echo "$1-$2-1.aarch64.rpm" ;; *) echo "binaries: no rpm architecture for $3" >&2; return 1 ;; esac
}

# The name of the source archive of a release (tools/release/assemble.sh).
source_archive_name() { echo "audit-$1.tar.gz"; }

# list_files DIR: the names of the files of a directory, one per line, sorted (the files of a release have no newline in their names).
list_files() { find "$1" -mindepth 1 -maxdepth 1 -printf '%f\n' | LC_ALL=C sort; }

# The architectures that are released, by their Go names. AUDIT_ARCHES narrows them, for a trial on one machine, as AUDIT_BINARIES does.
release_arches() { echo "${AUDIT_ARCHES:-amd64 arm64}"; }

# The directory of the build's output: dist/bin/linux_<arch>/<id> (tools/release/build.sh) is read by tools/release/assemble.sh.
# AUDIT_BIN replaces it, for the tests on fixtures; a release never sets it.
bin_dir() { echo "${AUDIT_BIN:-$(audit_root)/dist/bin}"; }
