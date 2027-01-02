#!/usr/bin/env bash
# Shared helpers of the release scripts (docs/release.md). Sourced, never run. Copied from atoom's tools/release/common.sh, with the names of
# this repository.
# shellcheck shell=bash

# The version in the form the maintainer types it: X.Y.Z, no leading zeros, no "v".
valid_version() {
    [[ "$1" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
}

# The directories of the Go libraries, one per line: every tracked go.mod below the root, except the tooling (tools/) and the website
# (site/, whose go.mod only keeps the Go tools out). The root of the repository is not a module.
go_libraries() {
    git ls-files -- '*/go.mod' | sed 's#/go.mod$##' | grep -v -E '^(tools|site)(/|$)' | sort || true
}

# The newest root release tag, or nothing.
previous_tag() {
    git tag --list 'v[0-9]*' --sort=-v:refname | head -n 1
}

# The module path of a Go library directory.
module_path() {
    echo "github.com/truvity/audit/$1"
}

# The lowest version this repository releases: the Go tags start at v0.17.0, above the tags of the archived module (record 0016).
first_version=0.17.0

# Is version $1 at least the first version?
at_least_first() {
    [ "$(printf '%s\n%s\n' "$first_version" "$1" | sort -V | head -n 1)" = "$first_version" ]
}

die() {
    echo "release: $*" >&2
    exit 1
}

# Does CHANGELOG.md have the section of version $1 (no "v")? A heading is `## vX.Y.Z - <date>` (record 0036: the release bot reads the version of
# the first heading and needs the `v`); the headings of the releases before 0.25.2 are `## X.Y.Z - <date>`, and a break-glass tag of one of them
# still passes. Only the second word of a heading is compared, so 0.1.0 is not 0.1.01 and the dots are not patterns.
changelog_has_section() {
    awk -v v="$1" '$1 == "##" && ($2 == v || $2 == "v" v) { found = 1 } END { exit !found }' "${2:-CHANGELOG.md}"
}

# The notes of version $1: the lines of its section, up to the next `## ` heading, without the heading.
changelog_section() {
    awk -v v="$1" '$1 == "##" && ($2 == v || $2 == "v" v) { on = 1; next } /^## / { on = 0 } on' "${2:-CHANGELOG.md}"
}

# The problems of the tree as a release of version $1: one line each, nothing when the tree is ready. The Cargo workspace version, the
# requires between sibling Go libraries and the changelog must say $1, and no go.mod may replace an audit module.
tree_problems() {
    local version=$1 got dir json bad rep
    got=$(awk '/^\[/ { in_pkg = ($0 == "[workspace.package]") } in_pkg && /^version *=/ { gsub(/[" ]/, "", $3); print $3 }' Cargo.toml)
    [ "$got" = "$version" ] || echo "Cargo.toml workspace.package.version is '$got', not $version (run release-prepare)"
    for dir in $(go_libraries); do
        json=$(go mod edit -json "$dir/go.mod")
        bad=$(jq -r --arg v "v$version" '.Require[]? | select(.Path | startswith("github.com/truvity/audit/")) | select(.Version != $v) | .Path + " " + .Version' <<<"$json")
        [ -z "$bad" ] || echo "$dir/go.mod requires a sibling at another version than v$version: $(tr '\n' ';' <<<"$bad")"
        rep=$(jq -r '.Replace[]? | select(.Old.Path | startswith("github.com/truvity/audit/")) | .Old.Path' <<<"$json")
        [ -z "$rep" ] || echo "$dir/go.mod replaces an audit module: $(tr '\n' ' ' <<<"$rep")"
    done
    changelog_has_section "$version" || echo "CHANGELOG.md has no section for $version"
}
