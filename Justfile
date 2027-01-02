# Recipes for audit: what CI and people run. Run them inside the devbox shell (`devbox shell`, or `devbox run -- just <recipe>`).

set shell := ["bash", "-euo", "pipefail", "-c"]

default:
    @just --list

# Everything CI runs, in one go: the documentation check, format and lint, build and test, licences and advisories, and the rehearsals of
# the release flow.
check: docs lint test check-licenses check-advisories release-rehearsal release-check-table release-candidate-test

# Every YAML file parses, every relative markdown link and its anchor resolves, and the requirement rows are well formed.
# It needs a Python 3 with PyYAML; the CI job installs PyYAML into a virtual environment of its own.
docs:
    python3 .github/scripts/check.py

# The pictures of docs/how-it-works.md, written again from tools/diagrams/generate.py.
diagrams:
    python3 tools/diagrams/generate.py

# Format and lint: the proto files and their generated code, Go, Rust, the shell scripts and the workflows.
lint: proto-lint gen-check go-lint rust-lint shell-lint workflow-lint

# Lint the proto files of every library (buf.yaml).
proto-lint:
    buf lint

# Generate the code of every library with a contract: each <library>/buf.gen.yaml makes <library>/gen from <library>/proto.
gen:
    #!/usr/bin/env bash
    set -euo pipefail
    for t in $(git ls-files -- '*/buf.gen.yaml' | sort); do
        lib=${t%/buf.gen.yaml}
        echo "buf generate: $lib"
        buf generate "$lib/proto" --template "$t"
    done

# The generated code is what `just gen` makes from the proto files.
gen-check: gen
    git diff --exit-code -- ':(glob)*/gen/**' ':(glob)*/proto/**' || { echo "gen-check: the generated code is not current: run just gen" >&2; exit 1; }
    test -z "$(git ls-files --others --exclude-standard -- ':(glob)*/gen/**')" || { echo "gen-check: generated files are not committed" >&2; exit 1; }

# Build every library.
build: go-build rust-build

# Test every library.
test: go-test rust-test

# The Go modules of the workspace (go.work), one directory per line.
[private]
go-modules:
    @go work edit -json | jq -r '.Use[].DiskPath'

# Build every Go module.
go-build:
    #!/usr/bin/env bash
    set -euo pipefail
    for d in $(just go-modules); do
        echo "go build: $d"
        (cd "$d" && go build -o /dev/null ./... && go vet ./...)
    done

# Test every Go module with the race detector, uncached. The lines of passing tests are dropped, and the exit status is that of
# go test.
go-test:
    #!/usr/bin/env bash
    set -euo pipefail
    for d in $(just go-modules); do
        echo "go test: $d"
        (cd "$d" && go test -race -count=1 -v ./... 2>&1 \
          | awk '!/^=== (RUN|PAUSE|CONT|NAME)/ && !/^[[:space:]]*--- PASS/ && !/^PASS$/ && !/^no test files$/' ; test "${PIPESTATUS[0]}" -eq 0)
    done

# Lint every Go module with the one configuration of the root.
go-lint:
    #!/usr/bin/env bash
    set -euo pipefail
    root=$PWD
    for d in $(just go-modules); do
        echo "golangci-lint: $d"
        (cd "$d" && golangci-lint run --config "$root/.golangci.yaml" ./...)
    done

rust-build: rust-toolchain
    cargo build --workspace --locked

rust-test: rust-toolchain
    cargo test --workspace --locked

rust-lint: rust-toolchain
    cargo fmt --all --check
    cargo clippy --workspace --all-targets --locked -- -D warnings
    RUSTDOCFLAGS="-D warnings" cargo doc --workspace --no-deps --locked

# The licence rule for Rust: `cargo deny check licenses` over Cargo.lock, with the allow list of deny.toml. No network.
check-licenses: rust-toolchain
    cargo deny --locked check licenses

# The advisory gate: govulncheck over every Go module and cargo audit over Cargo.lock. Needs the network (vuln.go.dev, the
# RustSec database).
check-advisories: rust-toolchain
    #!/usr/bin/env bash
    set -euo pipefail
    for d in $(just go-modules); do
        echo "govulncheck: $d"
        (cd "$d" && govulncheck ./...)
    done
    cargo audit --deny warnings

# shellcheck over every tracked shell script.
shell-lint:
    git ls-files -z -- '*.sh' | xargs -0 --no-run-if-empty shellcheck -x

# actionlint over the workflows.
workflow-lint:
    actionlint

# The website from docs/ into dist/site (site/family/README.md): the scripts' tests, the build, the checks of the built pages.
site:
    cd site && npm ci --ignore-scripts --no-audit --no-fund
    cd site && npm test
    cd site && ASTRO_TELEMETRY_DISABLED=1 npm run build

# The built pages in a real browser (Chrome: CHROME_PATH, else /usr/bin/google-chrome). Run `just site` first.
site-browser-check:
    cd site && node family/scripts/check-browser.mjs

# The release (docs/release.md, record 0036). The maintainer chooses X.Y.Z, runs `release-prepare` on a branch, commits it and opens the PR, titled
# exactly `chore: release vX.Y.Z` (release-prepare prints that title). After the rebase merge the release bot cuts the tag
# (.github/workflows/auto-release.yaml) once the checks of the merge commit, the candidate (.github/workflows/candidate.yaml) among them, are green,
# and the release workflow makes the library tags. Nothing here pushes.
# `just release-prepare X.Y.Z`: the Cargo workspace version and Cargo.lock, the sibling Go requires, the CHANGELOG.md section (`## vX.Y.Z`), and
# the title of the pull request.
release-prepare version *flags: rust-toolchain
    tools/release/prepare.sh {{ flags }} {{ version }}

# Break-glass: the tags of one release, vX.Y.Z and <dir>/vX.Y.Z for every Go library (emitter/vX.Y.Z), all or none, signed by hand (the release bot
# makes them otherwise, record 0036). An owner runs it when the bot cannot cut the tag.
# `just release-tag X.Y.Z --dry-run` runs every check and makes none.
release-tag version *flags:
    tools/release/tag.sh {{ flags }} {{ version }}

# The rehearsal of the release flow on a throw-away copy of the repository with fixture libraries: release-prepare, release-tag as a
# dry run and for real with unsigned tags in the copy, the module tags that the release workflow makes (tag-modules.sh, pushed to a bare
# repository of its own), the check of a release pull request, the tag verification and the consumption listing. No tag here, nothing pushed.
release-rehearsal: rust-toolchain
    tools/release/rehearse.sh

# The files of a release in dist/release, checked: the source archive of HEAD, and for every program of tools/release/binaries.tsv
# (audit-seal, audit-writer) the executables of both architectures (into dist/bin), their tarballs, SBOMs and .deb and .rpm packages, and
# the sums. The version defaults to 0.0.0, which no release is; the candidate workflow runs the same scripts.
release-assemble version="0.0.0":
    tools/release/build.sh {{ version }}
    tools/release/assemble.sh {{ version }}
    tools/release/check-dist.sh dist/release {{ version }}

# The smoke of the candidate on this machine, for its architecture: the source archive of dist/release unpacked in a clean directory, built
# and tested, Go and Rust; the packages installed on Ubuntu 24.04, Rocky Linux 10 and Amazon Linux 2023 and run; every image built and run.
# Needs docker. Run `release-assemble` first.
release-smoke version="0.0.0": rust-toolchain
    tools/release/smoke.sh dist/release {{ version }}
    just release-smoke-packages {{ version }}

# The packages and the images of dist/release, smoked on this machine (needs docker): the second half of `release-smoke`, and what the
# candidate runs on each architecture besides the source archive.
release-smoke-packages version="0.0.0":
    tools/release/smoke-packages.sh dist/release {{ version }}
    tools/release/images.sh smoke dist/release {{ version }}

# Pushes every image of dist/release to a throw-away registry on a loopback port and pulls, keeps, describes and refuses as the tag run
# will do at ghcr.io (needs docker and syft; run `release-assemble` first).
release-images-rehearsal version="0.0.0":
    tools/release/rehearse-images.sh dist/release {{ version }}

# The table of the programs (tools/release/binaries.tsv) against the tree: every main of a cmd/ directory is a row.
release-check-table:
    tools/release/check-table.sh

# Tests of the candidate scripts on fixtures: the scope of a push, the build, the assembly and check-dist on a fixture program, the context
# of the images, the table, the evidence gate and its mutants, and the publication against a stand-in for `gh`. Needs no docker.
release-candidate-test:
    tools/release/test-candidate.sh

# Install and check the pinned Rust toolchain (`devbox run -- just rust-toolchain`). It is safe to run at any time and in parallel: a
# complete toolchain is a check of a fraction of a second; an incomplete one is installed under a lock, by one process at a time. The
# recipes that run cargo depend on it.
[private]
rust-toolchain:
    #!/usr/bin/env bash
    set -euo pipefail
    home=${RUSTUP_HOME:?RUSTUP_HOME is not set (run it as: devbox run -- just rust-toolchain)}
    channel=$(sed -n 's/^channel *= *"\(.*\)"/\1/p' rust-toolchain.toml)
    [ -n "$channel" ] || { echo "::error::rust-toolchain.toml names no channel" >&2; exit 1; }
    # The emitter is a library: the toolchain names no extra target.
    targets=$(grep -o '[a-z0-9_]*-[a-z0-9_]*-[a-z0-9_-]*' <<<"$(sed -n 's/^targets *= *//p' rust-toolchain.toml)" || true)
    export RUSTUP_AUTO_INSTALL=0
    # What a complete toolchain lacks, on one line; nothing when it is complete.
    missing() {
        local m="" installed t
        cargo --version >/dev/null 2>&1 || m="$m cargo"
        rustc --version >/dev/null 2>&1 || m="$m rustc"
        cargo clippy --version >/dev/null 2>&1 || m="$m clippy"
        cargo fmt --version >/dev/null 2>&1 || m="$m rustfmt"
        installed=$(rustup target list --installed 2>/dev/null || true)
        for t in $targets; do grep -qx "$t" <<<"$installed" || m="$m target:$t"; done
        echo "${m# }"
    }
    done_line() { echo "rust-toolchain: $(rustc --version)"; }
    if [ -z "$(missing)" ]; then done_line; exit 0; fi
    # One installer at a time (mkdir is atomic and portable); a lock whose process is gone is stale.
    mkdir -p "$home"
    lock="$home/.install.lock"
    waited=0
    until mkdir "$lock" 2>/dev/null; do
        holder=$(cat "$lock/pid" 2>/dev/null || true)
        if [ -n "$holder" ] && ! kill -0 "$holder" 2>/dev/null; then rm -rf "$lock"; continue; fi
        [ "$waited" -lt 600 ] || { echo "::error::rust-toolchain: $lock has been held by pid ${holder:-?} for ten minutes; if no rust-toolchain runs, remove it" >&2; exit 1; }
        [ "$waited" -ne 0 ] || echo "rust-toolchain: waiting for the install that pid ${holder:-?} runs" >&2
        sleep 1
        waited=$((waited + 1))
    done
    echo $$ >"$lock/pid"
    trap 'rm -rf "$lock"' EXIT
    # The install we waited for may have finished the job.
    if [ -z "$(missing)" ]; then done_line; exit 0; fi
    for attempt in 1 2 3; do
        if ls -d "$home/toolchains/$channel"-* >/dev/null 2>&1; then
            echo "::warning::rust-toolchain: the toolchain $channel in $home is not complete (missing: $(missing)); a killed or interrupted install leaves it so. Removing it and installing again." >&2
            rm -rf "$home/toolchains/$channel"-* "$home/downloads" "$home/tmp" "$home/update-hashes"
        fi
        if rustup toolchain install && [ -z "$(missing)" ]; then
            done_line
            exit 0
        fi
        echo "::warning::rust-toolchain: attempt $attempt failed; the rustup, cargo and rustc processes now:" >&2
        ps -eo pid,etimes,args | grep -E '[r]ustup|[c]argo|[r]ustc' >&2 || echo "(none)" >&2
        sleep $((attempt * 3))
    done
    echo "::error::rust-toolchain: the toolchain $channel could not be installed in three attempts (still missing: $(missing)); remove $home and run it again" >&2
    exit 1
