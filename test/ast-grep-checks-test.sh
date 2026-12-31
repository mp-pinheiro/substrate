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
mkdir -p "$tree" "$T/exit2" "$T/exit1" "$T/fatal-json" "$T/absent"
cp "$TS/fixtures/clean.ts" "$tree/sample.ts"
cp "$PY/fixtures/clean.py" "$tree/sample.py"
cp "$TS/fixtures/clean--dash.ts" "$tree/-dash.ts"
cp "$PY/fixtures/clean--dash.py" "$tree/-dash.py"
printf '%s\n' sample.ts sample.py -dash.ts -dash.py > "$T/inventory"
printf '{"unscanned": []}\n' > "$T/config.json"
jq -s 'map(. as $p | .claims | with_entries(.value += {profile: $p.name})) | add' \
    "$TS/profile.json" "$PY/profile.json" > "$T/langmap.json" || fail "langmap fixture"

for code in 1 2; do
    for tool in ast-grep bunx; do
        printf '#!/usr/bin/env bash\nexit %s\n' "$code" > "$T/exit$code/$tool"
        chmod +x "$T/exit$code/$tool"
    done
done
printf '#!/usr/bin/env bash\nif [[ $1 == --version ]]; then echo "ast-grep 0.45.0"; else echo "[]"; exit 2; fi\n' > "$T/fatal-json/ast-grep"
chmod +x "$T/fatal-json/ast-grep"
for tool in bash jq cat rm mktemp basename dirname; do
    executable=$(type -P "$tool") && [ -x "$executable" ] || fail "missing prerequisite $tool"
    ln -s "$executable" "$T/absent/$tool" || fail "cannot link $tool"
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
    for broken in exit2 exit1 fatal-json; do
        run_check "$T/$broken:$PATH" "$check"
        rc=$?
        [ "$rc" -eq 3 ] || fail "$name exited $rc with an ast-grep that fails ($broken), want 3: $CHECK_OUT"
    done
    run_check "$T/absent" "$check"
    rc=$?
    [ "$rc" -eq 3 ] || fail "$name exited $rc with neither ast-grep nor bunx on PATH, want 3: $CHECK_OUT"
    grep -q 'ast-grep 0.45.0 is required' <<< "$CHECK_OUT" || fail "$name did not name the missing detector: $CHECK_OUT"
done

mkdir -p "$T/custom/nested"
printf 'eval(text)\n' > "$T/custom/nested/found.py"
out=$(cd "$T/custom" && SUBSTRATE_DIR="$KIT_ROOT/core" bash -c 'source "$SUBSTRATE_DIR/gate-lib.sh"; sg_scan python "eval(\$X)"') \
    || fail "sg_scan without paths found nothing in the current directory: $out"
grep -q 'nested/found.py' <<< "$out" || fail "sg_scan without paths did not name the file: $out"

cp "$TS/fixtures/bad-as-any.ts" "$tree/-any.ts"
cp "$TS/fixtures/bad-inline-sql.ts" "$tree/-query.ts"
cp "$PY/fixtures/bad-constructs.py" "$tree/-constructs.py"
printf '%s\n' -any.ts -query.ts -constructs.py >> "$T/inventory"
for pair in "74-no-as-any.sh:-any.ts" "75-no-inline-sql.sh:-query.ts" "64-constructs.sh:-constructs.py"; do
    name=${pair%%:*}
    bad=${pair#*:}
    for check in "${CHECKS[@]}"; do
        [ "$(basename "$check")" = "$name" ] || continue
        run_check "$PATH" "$check"
        rc=$?
        [ "$rc" -eq 1 ] || fail "$name exited $rc on $bad, want 1: $CHECK_OUT"
        grep -qF -- "$bad:" <<< "$CHECK_OUT" || fail "$name did not name $bad: $CHECK_OUT"
    done
done

printf 'ast-grep-checks-test: clean green, failing or missing ast-grep red, findings named, leading-dash names scanned, sg_scan without paths scans the directory\n'
