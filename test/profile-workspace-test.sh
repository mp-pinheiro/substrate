#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
fail() { printf 'profile-workspace-test FAIL: %s\n' "$1" >&2; exit 1; }

T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
repo="$T/repo"
mkdir -p "$repo/backend" "$T/bin" "$T/runtime"
ln -s "$KIT_ROOT/core/gate-lib.sh" "$KIT_ROOT/core/status.sh" "$KIT_ROOT/profiles" "$T/runtime"
printf 'module example.com/backend\n\ngo 1.22\n' > "$repo/backend/go.mod"
printf 'package backend\n\nfunc Probe() {}\n' > "$repo/backend/probe.go"
printf 'run:\n  timeout: 3m\n' > "$repo/.golangci.yml"
printf '%s\n' '#!/usr/bin/env bash' 'printf "%s %s\n" "$PWD" "$*" > "$GOLANGCI_LOG"' \
    'printf "golangci-lint has version %s built with go\n" "${GOLANGCI_VERSION:-2.12.2}"' > "$T/bin/golangci-lint"
chmod +x "$T/bin/golangci-lint"
printf 'backend/go.mod\nbackend/probe.go\n' > "$T/inventory"
printf '{"checks":{"config":{"75-go-build.sh":{"directory":"backend"},"76-golangci.sh":{"directory":"backend"}}}}\n' > "$repo/substrate.json"
printf '{}\n' > "$T/langmap.json"
printf '{}\n' > "$T/metrics.jsonl"
printf '{}\n' > "$T/baseline.json"

run_check() {
    local name="$1"
    REPO_ROOT="$repo" SUBSTRATE_DIR="$T/runtime" CONFIG="$repo/substrate.json" \
        LANGMAP="$T/langmap.json" INVENTORY="$T/inventory" METRICS="$T/metrics.jsonl" \
        BASELINE="$T/baseline.json" GOLANGCI_LOG="$T/golangci.log" \
        SUBSTRATE_CHECK_NAME="$name" PATH="${CHECK_PATH:-$T/bin:$PATH}" \
        bash "$KIT_ROOT/profiles/${2:-go}/checks.d/$name"
}

expect_check() {
    local wanted="$1" check="$2" profile="$3" message="${4:-}" out rc
    out=$(cd "$repo" && run_check "$check" "$profile" 2>&1)
    rc=$?
    [ "$rc" -eq "$wanted" ] && [[ "$out" == *"$message"* ]] \
        || fail "$check exited $rc, wanted $wanted with '$message': $out"
}

expect_check 0 75-go-build.sh go
printf 'package backend\nimport "fmt"\nfunc Probe() { fmt.Printf("%%d", "wrong") }\n' > "$repo/backend/probe.go"
expect_check 1 75-go-build.sh go 'wrong type string'
printf 'package backend\n\nfunc Probe() {}\n' > "$repo/backend/probe.go"
run_check 76-golangci.sh || fail "nested golangci-lint failed"
grep -q "^$repo/backend run" "$T/golangci.log" \
    || fail "golangci-lint did not run from the configured module"
grep -q -- "--config $repo/.golangci.yml" "$T/golangci.log" \
    || fail "golangci-lint did not resolve config from repository root"
grep -q -- "--timeout 3m " "$T/golangci.log" || fail "golangci-lint default timeout is not 3m"
for version in 1.64.8 v1.55.2 2.12.2; do
    GOLANGCI_VERSION=$version run_check 76-golangci.sh >/dev/null || fail "golangci-lint $version failed"
    want=$([[ "$version" == 2.* ]] && printf 1 || printf 0)
    [ "$(grep -c -- '--output' "$T/golangci.log")" = "$want" ] \
        || fail "golangci-lint $version got the wrong output flags: $(cat "$T/golangci.log")"
done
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

rm "$repo/.golangci.yml"
for ext in yml yaml toml json; do
    config="$repo/.golangci.$ext"
    case "$ext" in
        toml) printf 'version = "2"\n[run]\nissues-exit-code = 0\n[linters]\ndefault = "none"\nenable = ["errcheck"]\n' > "$config" ;;
        *) printf '{"version":"2","run":{"issues-exit-code":0},"linters":{"default":"none","enable":["errcheck"]},"output":{"formats":{"text":{"path":"lint-report.txt"},"json":{"path":"lint-report.json"}}}}\n' > "$config" ;;
    esac
    CHECK_PATH=$PATH expect_check 0 76-golangci.sh go
    printf 'package backend\nimport "os"\nfunc Probe() { os.Remove("gone") }\n' > "$repo/backend/probe.go"
    CHECK_PATH=$PATH expect_check 1 76-golangci.sh go 'errcheck'
    printf 'package backend\n\nfunc Probe() {}\n' > "$repo/backend/probe.go"
    [ ! -e "$repo/backend/lint-report.txt" ] && [ ! -e "$repo/backend/lint-report.json" ] \
        || fail "golangci-lint wrote a configured report to the module"
    rm "$config"
done

ln -s absent "$repo/.golangci.yml"
CHECK_PATH=$PATH expect_check 3 76-golangci.sh go 'must be a readable regular file'
rm "$repo/.golangci.yml"
mv "$repo/backend/go.mod" "$T/go.mod"
mkdir "$repo/backend/go.mod"
expect_check 3 75-go-build.sh go 'must be a readable regular file'
rmdir "$repo/backend/go.mod"
mv "$T/go.mod" "$repo/backend/go.mod"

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

printf '{}\n' > "$repo/substrate.json"
mkdir -p "$repo/solutions/app" "$repo/solutions/lib"
printf '{\n  "files": [],\n  "references": [{"path":"./solutions/app"}],\n}\n' > "$repo/tsconfig.json"
printf '{"compilerOptions":{"composite":true,"outDir":"dist","types":[]},"references":[{"path":"../lib/library.json"}]}\n' > "$repo/solutions/app/tsconfig.json"
printf '{"compilerOptions":{"composite":true,"outDir":"dist","types":[]}}\n' > "$repo/solutions/lib/library.json"
printf 'export const value = 1;\n' > "$repo/solutions/lib/value.ts"
printf 'import { value } from "../lib/value";\nexport const count: number = value;\n' > "$repo/solutions/app/count.ts"
expect_check 0 71-tsc.sh typescript
printf 'export const value: number = "bad";\n' > "$repo/solutions/lib/value.ts"
expect_check 1 71-tsc.sh typescript 'error TS2322'
[ ! -d "$repo/solutions/lib/dist" ] && [ ! -d "$repo/solutions/app/dist" ] \
    || fail "the TypeScript check wrote project outputs"
mv "$repo/solutions/lib/library.json" "$T/library.json"
expect_check 3 71-tsc.sh typescript 'library.json'

mkdir -p "$repo/models"
printf 'name: project\nprofile: substrate\nversion: "1.0.0"\nconfig-version: 2\nmodel-paths: ["models"]\n' > "$repo/dbt_project.yml"
printf '{{ config(materialized="incremental", unique_key="id") }}\nSELECT 1 AS id\n' > "$repo/models/records.sql"
expect_check 0 65-dbt-parse.sh dbt
expect_check 0 66-dbt-manifest.sh dbt
printf '{{ config(materialized="incremental") }}\nSELECT 1 AS id\n' > "$repo/models/records.sql"
expect_check 1 66-dbt-manifest.sh dbt 'incremental models must declare unique_key'
[ ! -e "$repo/target" ] && [ ! -e "$repo/logs" ] || fail "dbt checks wrote artifacts to the project"
mkdir "$repo/target"
sed 's/^profile: .*/profile: warehouse/' "$repo/dbt_project.yml" > "$T/dbt_project.yml"
mv "$T/dbt_project.yml" "$repo/dbt_project.yml"
printf '{"checks":{"disabled":["checks.d/65-dbt-parse.sh"]}}\n' > "$repo/substrate.json"
expect_check 0 66-dbt-manifest.sh dbt 'manifest discipline inactive'
cp "$KIT_ROOT/profiles/dbt/fixtures/bad-manifest/manifest.json" "$repo/target"
expect_check 1 66-dbt-manifest.sh dbt 'incremental models must declare unique_key'
rm "$repo/target/manifest.json"
printf '{}\n' > "$repo/substrate.json"
ln -s absent "$repo/target/manifest.json"
expect_check 3 66-dbt-manifest.sh dbt 'manifest.json must be a readable regular file'
rm "$repo/target/manifest.json" "$repo/dbt_project.yml"
mkdir "$repo/dbt_project.yml"
expect_check 3 65-dbt-parse.sh dbt 'dbt_project.yml must be a readable regular file'
expect_check 3 66-dbt-manifest.sh dbt 'dbt_project.yml must be a readable regular file'
rmdir "$repo/dbt_project.yml"
printf 'not: valid: yaml\n' > "$repo/dbt_project.yml"
expect_check 3 65-dbt-parse.sh dbt 'Syntax error near line 1'

printf 'profile-workspace-test: Go libraries, TypeScript references, dbt manifests, and config paths passed\n'
