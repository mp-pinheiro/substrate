#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
fail() { printf 'profile-workspace-test FAIL: %s\n' "$1" >&2; exit 1; }

T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
repo="$T/repo"
mkdir -p "$repo/backend" "$T/bin"
mkdir -p "$repo/backend/cmd/probe"
printf 'package main\nfunc main() {}\n' > "$repo/backend/cmd/probe/main.go"
printf 'module example.com/backend\n\ngo 1.22\n' > "$repo/backend/go.mod"
printf 'package backend\n\nfunc Probe() {}\n' > "$repo/backend/probe.go"
printf 'run:\n  timeout: 3m\n' > "$repo/.golangci.yml"
printf '%s\n' '#!/usr/bin/env bash' 'printf "%s %s\n" "$PWD" "$*" > "$GOLANGCI_LOG"' > "$T/bin/golangci-lint"
chmod +x "$T/bin/golangci-lint"
printf 'backend/go.mod\nbackend/probe.go\n' > "$T/inventory"
printf '{"checks":{"config":{"75-go-build.sh":{"directory":"backend"},"76-golangci.sh":{"directory":"backend"}}}}\n' > "$repo/substrate.json"
printf '{}\n' > "$T/langmap.json"
printf '{}\n' > "$T/metrics.jsonl"
printf '{}\n' > "$T/baseline.json"

run_check() {
    local name="$1"
    REPO_ROOT="$repo" SUBSTRATE_DIR="$KIT_ROOT/core" CONFIG="$repo/substrate.json" \
        LANGMAP="$T/langmap.json" INVENTORY="$T/inventory" METRICS="$T/metrics.jsonl" \
        BASELINE="$T/baseline.json" GOLANGCI_LOG="$T/golangci.log" \
        SUBSTRATE_CHECK_NAME="$name" PATH="$T/bin:$PATH" \
        bash "$KIT_ROOT/profiles/${2:-go}/checks.d/$name"
}

run_check 75-go-build.sh || fail "nested go build/vet failed"
run_check 76-golangci.sh || fail "nested golangci-lint failed"
grep -q "^$repo/backend run" "$T/golangci.log" \
    || fail "golangci-lint did not run from the configured module"
grep -q -- "--config $repo/.golangci.yml" "$T/golangci.log" \
    || fail "golangci-lint did not resolve config from repository root"
grep -q -- "--timeout 3m " "$T/golangci.log" || fail "golangci-lint default timeout is not 3m"
jq '.checks.config["76-golangci.sh"].timeout = "12m"' "$repo/substrate.json" > "$repo/substrate.json.tmp" \
    && mv "$repo/substrate.json.tmp" "$repo/substrate.json"
run_check 76-golangci.sh || fail "golangci-lint failed with a configured timeout"
grep -q -- "--timeout 12m " "$T/golangci.log" || fail "golangci-lint ignored the configured timeout"
jq '.checks.config["76-golangci.sh"].timeout = "1m30s"' "$repo/substrate.json" > "$repo/substrate.json.tmp" \
    && mv "$repo/substrate.json.tmp" "$repo/substrate.json"
run_check 76-golangci.sh || fail "golangci-lint failed with a compound timeout"
grep -q -- "--timeout 1m30s " "$T/golangci.log" || fail "golangci-lint ignored a compound timeout"
for bad in '0m' '10' '5 m' '1d' '$(true)'; do
    jq --arg t "$bad" '.checks.config["76-golangci.sh"].timeout = $t' "$repo/substrate.json" > "$repo/substrate.json.tmp" \
        && mv "$repo/substrate.json.tmp" "$repo/substrate.json"
    if run_check 76-golangci.sh > "$T/failure.out" 2>&1; then
        fail "76-golangci.sh accepted invalid timeout $bad"
    fi
    grep -q 'timeout must be' "$T/failure.out" || fail "76-golangci.sh did not name invalid timeout $bad"
done
jq 'del(.checks.config["76-golangci.sh"].timeout)' "$repo/substrate.json" > "$repo/substrate.json.tmp" \
    && mv "$repo/substrate.json.tmp" "$repo/substrate.json"

for bad in '/backend' '../backend' 'missing' 'empty'; do
    if [ "$bad" = empty ]; then
        mkdir -p "$repo/empty"
    fi
    jq --arg d "$bad" '.checks.config["75-go-build.sh"].directory = $d | .checks.config["76-golangci.sh"].directory = $d' \
        "$repo/substrate.json" > "$repo/substrate.json.tmp" && mv "$repo/substrate.json.tmp" "$repo/substrate.json"
    for name in 75-go-build.sh 76-golangci.sh; do
        if run_check "$name" > "$T/failure.out" 2>&1; then
            fail "$name accepted invalid directory $bad"
        fi
        grep -q "$name" "$T/failure.out" || fail "$name did not name invalid directory $bad"
    done
done

printf '{}\n' > "$repo/tsconfig.json"
printf '{"checks":{"config":{"71-tsc.sh":{"command":"true"}}}}\n' > "$repo/substrate.json"
if (cd "$repo" && run_check 71-tsc.sh typescript) > "$T/failure.out" 2>&1; then
    fail "71-tsc.sh ran its command without node_modules"
fi
grep -q 'node_modules absent' "$T/failure.out" || fail "71-tsc.sh did not report missing node_modules"
mkdir "$T/node_modules"
ln -s "$T/node_modules" "$repo/node_modules"
(cd "$repo" && run_check 71-tsc.sh typescript) || fail "71-tsc.sh did not accept a linked node_modules"

printf 'profile-workspace-test: nested module execution and path validation green\n'
