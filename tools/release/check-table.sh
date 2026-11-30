#!/usr/bin/env bash
# Holds tools/release/binaries.tsv to the tree (`just release-check-table`, part of `just check`): every row names a real main package of a
# Go module with a README, its id is the name of the main's directory and starts with audit-, and every main of a cmd/ directory of the tree
# is a row, so that a new program cannot be left out of the release by forgetting the table. A Rust crate with a binary is refused until the
# release builds Rust programs. Copied from atoom's tools/release/check-table.sh. AUDIT_RELEASE_TABLE checks another table against the
# tree, for the tests (tools/release/test-candidate.sh).
#
#   tools/release/check-table.sh
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=tools/release/binaries.sh
. "$here/binaries.sh"
cd "$(audit_root)"

fail=0
bad() { echo "check-table: $*" >&2; fail=1; }

seen=""
mains=""
for id in $(AUDIT_BINARIES='' binary_ids); do
    read_binary "$id"
    case " $seen " in *" $id "*) bad "$id: twice in the table" ;; esac
    seen="$seen $id"
    [[ "$id" =~ ^audit-[a-z][a-z0-9-]*$ ]] || bad "$id: an id is audit-<name>, in lower case"
    [ -n "$summary" ] || bad "$id: no summary"
    case "$dir" in /* | *..*) bad "$id: the directory $dir is not a path in the repository" ;; esac
    [ -f "$dir/go.mod" ] || bad "$id: $dir/go.mod does not exist"
    [ -f "$dir/README.md" ] || bad "$id: $dir/README.md does not exist (the package and the tarball carry it)"
    [ "$target" = "./cmd/$id" ] || bad "$id: the main package is $target, not ./cmd/$id"
    [ -f "$dir/$target/main.go" ] || bad "$id: the main package $dir/$target has no main.go"
    mains="$mains ${dir}/cmd/$id/main.go"
done

# Every main of the tree: a main.go in a cmd/<name> directory, and every Rust crate with a binary.
while IFS= read -r m; do
    case "$m" in tools/*) continue ;; esac
    case " $mains " in *" $m "*) ;; *) bad "$m is a main that is not a row of the table: add the program to tools/release/binaries.tsv" ;; esac
done < <(git ls-files -- '*/cmd/*/main.go' | sort)
while IFS= read -r c; do
    case "$c" in tools/*) continue ;; esac
    if grep -q '^\[\[bin\]\]' "$c" || [ -f "$(dirname "$c")/src/main.rs" ]; then
        bad "$c has a binary: the release builds Go programs only; extend tools/release/build.sh and the table first"
    fi
done < <(git ls-files -- '*Cargo.toml' | sort)

[ "$fail" -eq 0 ] || exit 1
echo "check-table: $(wc -w <<<"$seen") programs, every main of the tree is accounted for"
