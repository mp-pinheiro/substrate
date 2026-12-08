#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin ast-grep-checks-test

TS="$KIT_ROOT/profiles/typescript"
PY="$KIT_ROOT/profiles/python"
CHECKS=("$TS/checks.d/74-no-as-any.sh" "$TS/checks.d/75-no-inline-sql.sh" "$PY/checks.d/64-constructs.sh")

tree="$T/tree"
mkdir -p "$tree" "$T/exit2" "$T/exit1" "$T/absent"
cp "$TS/fixtures/clean.ts" "$tree/sample.ts"
cp "$PY/fixtures/clean.py" "$tree/sample.py"
printf 'sample.ts\nsample.py\n' > "$T/inventory"
printf '{"unscanned": []}\n' > "$T/config.json"
jq -s 'map(. as $p | .claims | with_entries(.value += {profile: $p.name})) | add' \
    "$TS/profile.json" "$PY/profile.json" > "$T/langmap.json" || fail "langmap fixture"

for code in 1 2; do
    for tool in ast-grep bunx; do
        printf '#!/usr/bin/env bash\nexit %s\n' "$code" > "$T/exit$code/$tool"
        chmod +x "$T/exit$code/$tool"
    done
done
for tool in bash jq cat rm mktemp basename dirname; do
    ln -s "$(command -v "$tool")" "$T/absent/$tool" || fail "cannot link $tool"
done

run_check() {
    local path_value="$1" check="$2"
    CHECK_OUT=$(cd "$tree" && env PATH="$path_value" REPO_ROOT="$tree" SUBSTRATE_DIR="$KIT_ROOT/core" \
        CONFIG="$T/config.json" LANGMAP="$T/langmap.json" INVENTORY="$T/inventory" METRICS="$T/metrics.jsonl" \
        SUBSTRATE_CHECK_NAME="$(basename "$check")" "$check" 2>&1)
}

for check in "${CHECKS[@]}"; do
    name=$(basename "$check")
    run_check "$PATH" "$check" || fail "$name rejected a clean tree: $CHECK_OUT"
    for broken in exit2 exit1; do
        run_check "$T/$broken:$PATH" "$check"
        rc=$?
        [ "$rc" -eq 3 ] || fail "$name exited $rc with an ast-grep that fails ($broken), want 3: $CHECK_OUT"
    done
    run_check "$T/absent" "$check"
    rc=$?
    [ "$rc" -eq 3 ] || fail "$name exited $rc with neither ast-grep nor bunx on PATH, want 3: $CHECK_OUT"
    grep -q 'ast-grep 0.45.0 is required' <<< "$CHECK_OUT" || fail "$name did not name the missing detector: $CHECK_OUT"
done

cp "$TS/fixtures/bad-inline-sql.ts" "$tree/query.ts"
printf 'query.ts\n' >> "$T/inventory"
run_check "$PATH" "$TS/checks.d/75-no-inline-sql.sh"
rc=$?
[ "$rc" -eq 1 ] || fail "75-no-inline-sql.sh exited $rc on inline SQL, want 1: $CHECK_OUT"
grep -q '^query.ts:[0-9]' <<< "$CHECK_OUT" || fail "75-no-inline-sql.sh did not name query.ts: $CHECK_OUT"

printf 'ast-grep-checks-test: clean green, failing or missing ast-grep red, inline SQL found\n'
