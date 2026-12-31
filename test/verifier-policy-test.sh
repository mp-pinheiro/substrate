#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin verifier-policy-test
export HOME="$T/home" SUBSTRATE_ENGINE_BIN="$T/substrate-engine"
mkdir -p "$HOME"
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST CI
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$SUBSTRATE_ENGINE_BIN" ./cmd/substrate-engine)
export PATH="$T:$PATH"

mkdir -p "$T/repo/.substrate/checks.d"
cd "$T/repo"
REPO="$PWD"
git init -q -b main
git config user.name substrate
git config user.email substrate@localhost
mkdir -p .substrate/profiles/{base,python,typescript,go,kit-ts}
for profile in base python typescript go; do
    cp "$KIT_ROOT/profiles/$profile/profile.json" ".substrate/profiles/$profile/"
done
cp "$KIT_ROOT/substrate-profiles/kit-ts/profile.json" .substrate/profiles/kit-ts/
printf '%s\n' '{"source":"worktree","version":"1.0.0"}' > .substrate/vendor.json
printf '{"version":"1.0.0","binary_sha256":"%064d"}\n' 0 > .substrate/engine.json
printf '%s\n' '{".py":{"profile":"python","mode":"exempt"},".go":{"profile":"go","mode":"exempt"},".ts":{"profile":"typescript","mode":"exempt"},".json":{"profile":"base","mode":"exempt"},".yml":{"profile":"base","mode":"exempt"}}' > .substrate/langmap.json
printf 'true\n' > .substrate/checks.d/70-fixture.sh
printf '{"metrics":{},"direction":{}}\n' > substrate-baseline.json

version() { printf '%s\n' "$1.0.0" > .substrate/VERSION; }
profiles() { jq -nc '$ARGS.positional as $profiles | {profiles:$profiles,unscanned:[".substrate/**","pytest.ini","pyproject.toml"]}' --args base "$@" > substrate.json; }

gate() {
    local expected="$1" found="$2" rc=0
    shift 2
    substrate-engine gate "$@" > "$T/gate.log" 2>&1 || rc=$?
    if [ "$rc" != "$expected" ] || { [ -n "$found" ] && ! grep -Fq -- "$found" "$T/gate.log"; }; then
        cat "$T/gate.log" >&2
        fail "gate $*: wanted exit $expected and '${found}', got exit $rc"
    fi
}

profile_fixture() {
    local profile="$1" origin="$2" src="$3" file="$4" first="$5" needle
    shift 5
    profiles "$profile"
    printf '%s\n' "$first" > "$file"
    git add -A
    version 1
    gate 0 ''
    cp "$KIT_ROOT/$origin/$profile/fixtures/$src" "$file"
    version 0
    gate 0 ''
    version 1
    for needle in "$@"; do
        gate 1 "$file:$needle"
    done
    rm "$file"
    git add -A
}

profile_fixture python profiles skipped-test.py.txt test_verifier.py 'def test_example(): assert True' '3: pytest.mark.skip' '4: pytest.mark.xfail'
profile_fixture typescript profiles skipped-test.ts.txt example.test.ts 'it("runs", () => {});' '1: it.only' '2: describe.only' '3: it.skip'
profile_fixture go profiles skipped-test.go.txt example_test.go 'package example' '6: t.Skip'
profile_fixture kit-ts substrate-profiles skipped-test.ts.txt example.spec.ts 'test("runs", () => {});' '1: test.fails' '2: fit'

profiles python typescript go
cp "$KIT_ROOT/test/lib/verifier-scope.test.ts.txt" scope.test.ts
printf 'import pytest\n\n@pytest.mark.skip  # gate:allow-skip\ndef test_example(): assert True\n' > test_verifier.py
printf 'package example\nimport "testing"\nfunc TestExample(t *testing.T) { t.Skip("reviewed") } // gate:allow-skip\n' > example_test.go
git add -A
gate 1 'scope.test.ts:2: describe.only'
grep -Fq 'scope.test.ts:3: it.skip' "$T/gate.log" || fail 'skip-other hid a marker'
! grep -Eq 'scope.test.ts:(1|[4-9]):|example_test.go:|test_verifier.py:' "$T/gate.log" || fail 'scanner counted strings, comments, or suppressed calls'
rm substrate-baseline.json
gate 1 'scope.test.ts:2: describe.only'
printf '%s\n' scope.test.ts > "$T/scoped-inventory"
SUBSTRATE_FILE_LIST="$T/scoped-inventory" gate 1 'scope.test.ts:2: describe.only' --update-baseline
gate 0 '' --update-baseline
gate 0 ''
jq -e '.metrics["skipped-tests:scope.test.ts"] == 2' substrate-baseline.json >/dev/null || fail 'existing debt was not adopted'
head -n 1 scope.test.ts > "$T/suppressed.ts"
cp "$T/suppressed.ts" scope.test.ts
gate 0 ''
gate 0 '' --tighten
jq -e '.metrics["skipped-tests:scope.test.ts"] == 0' substrate-baseline.json >/dev/null || fail 'last removed skip did not tighten to zero'
jq -e '.metrics["skipped-tests:adopted"] == 1' substrate-baseline.json >/dev/null || fail 'adoption was not recorded'
printf 'it.only("new focus", () => {});\n' >> scope.test.ts
gate 1 'scope.test.ts:2: it.only (skipped-test markers: 1, ceiling 0)'
gate 1 'scope.test.ts:2: it.only' --update-baseline
gate 1 'scope.test.ts:2: it.only' --accept-regression '--reason=Reviewed legacy metric debt only'
rm scope.test.ts test_verifier.py example_test.go

version 0
cat > .substrate/checks.d/12-skipped-tests.sh <<'SH'
printf '%s\n' '{"name":"skipped-tests:custom","value":1,"dir":"lo"}' > "$METRICS"
SH
gate 0 '[bash] 12-skipped-tests.sh' --list-checks
gate 1 'skipped-tests:custom: 1 (best 0)'
mv .substrate/checks.d/{12-skipped-tests.sh,71-custom-metric.sh}
version 1
gate 0 '[native] 12-skipped-tests.sh' --list-checks
gate 1 'skipped-tests:custom: 1 (best 0)'
jq '.checks.disabled = ["12-skipped-tests.sh"]' substrate.json > "$T/disabled.json"
mv "$T/disabled.json" substrate.json
gate 1 'skipped-tests:custom: 1 (best 0)'
rm .substrate/checks.d/71-custom-metric.sh
profiles python typescript go

mkdir -p .github/{workflows,ISSUE_TEMPLATE} .forgejo/workflows nested
printf '# substrate-managed\nname: test\n' > .github/workflows/ci.yml
cp .github/workflows/ci.yml .forgejo/workflows/ci.yml
printf 'name: plain\n' > .github/workflows/plain.yml
printf 'name: ordinary\n' > .github/ISSUE_TEMPLATE/ordinary.yml
printf '[pytest]\n' > pytest.ini
printf '[build-system]\n' > pyproject.toml
printf '{}\n' > package.json
printf '[test]\n' > bunfig.toml
printf '\n' > nested/conftest.py
printf 'export default {};\n' > jest.config.ts
cp jest.config.ts vitest.config.ts
version 0
git add -A
git commit -qm 'test: seed verifier paths' --no-verify

claude() {
    local event="$1" tool="$2" payload="$3" selector="$4" command
    command=$(jq -er --arg event "$event" --arg tool "$tool" --arg selector "$selector" \
        '.hooks[$event][] | select((.matcher | split("|") | index($tool)) != null or .matcher == "*") | .hooks[].command | select(contains($selector))' \
        "$KIT_ROOT/core/claude-hooks.json") || fail "missing Claude $event $selector hook for $tool"
    bash -c "$command" <<< "$payload"
}

for level in 0 1; do
    version "$level"
    git add .substrate/VERSION
    git -c core.hooksPath=/dev/null commit -qm 'test: switch fixture kit level' --allow-empty
    session="claude-$level"
    jq -nc --arg session "$session" '{session_id:$session}' > "$T/session.json"
    claude SessionStart '*' "$(cat "$T/session.json")" ' agent-lifecycle start' >/dev/null
    for path in .github/workflows/ci.yml .github/workflows/plain.yml .forgejo/workflows/ci.yml pytest.ini nested/conftest.py jest.config.ts vitest.config.ts package.json pyproject.toml bunfig.toml .github/ISSUE_TEMPLATE/ordinary.yml; do
        expect="$level"
        case "$path" in package.json|pyproject.toml|bunfig.toml|.github/ISSUE_TEMPLATE/*) expect=0 ;; esac
        for tool in Write Edit MultiEdit NotebookEdit Bash; do
            selector=protect-paths
            [ "$tool" != Bash ] || selector=protect-command
            payload=$(jq -nc --arg tool "$tool" --arg repo "$REPO" --arg path "$path" \
                '{hook_event_name:"PreToolUse",tool_name:$tool,cwd:$repo,tool_input:{(if $tool == "NotebookEdit" then "notebook_path" else "file_path" end):($repo+"/"+$path),command:("echo value >> "+$path)}}')
            answer=$(claude PreToolUse "$tool" "$payload" "$selector") || fail "Claude blocked $tool $path instead of asking or allowing"
            if [ "$expect" = 1 ]; then
                jq -e --arg path "$path" '.hookSpecificOutput | .permissionDecision == "ask" and (.permissionDecisionReason | contains($path))' <<< "$answer" >/dev/null \
                    || fail "Claude did not ask for $tool $path: $answer"
            else
                [ -z "$answer" ] || fail "Claude changed level-$level behavior for $tool $path: $answer"
            fi
        done
    done

    path=.github/workflows/ci.yml
    workflow=$(jq -nc --arg session "$session" --arg cwd "$REPO" --arg path "$path" \
        '{session_id:$session,hook_event_name:"PostToolUse",tool_name:"Write",cwd:$cwd,tool_use_id:"approved-write",tool_input:{file_path:($cwd+"/"+$path)}}')
    pre=$(jq -c '.hook_event_name = "PreToolUse"' <<< "$workflow")
    claude PreToolUse Write "$pre" 'agent-lifecycle observe' >/dev/null
    printf '\nname: Claude%s\n' "$level" >> "$path"
    claude PostToolUse Write "$workflow" 'agent-lifecycle observe' >/dev/null
    claude PostToolUse Write "$workflow" changed-files-scan >/dev/null || fail 'Claude flagged an approved change'
    opaque=$(jq -c '.tool_name = "Bash" | .tool_input = {command:"echo unrelated > ordinary.yml"}' <<< "$workflow")
    printf '\n' >> "$path"
    rc=0
    claude PostToolUse Bash "$opaque" changed-files-scan > "$T/scan.out" 2> "$T/scan.err" || rc=$?
    [ "$rc" -eq "$((level * 2))" ] || fail "Claude governed scan at level $level: $(cat "$T/scan.err")"
    if [ "$level" = 1 ]; then
        grep -Fq "$path changed, and no approval was recorded." "$T/scan.err" || fail 'missing Claude governed finding'
        stopped=$(claude Stop '*' "$(jq -c '.stop_hook_active = true' "$T/session.json")" 'agent-lifecycle stop')
        jq -e --arg path "$path" '.systemMessage | contains("hand to user") and contains($path)' <<< "$stopped" >/dev/null || fail "missing Claude checkpoint handoff: $stopped"
    fi
    rc=0
    jq -nc --arg path "$path" '{tool_input:{file_path:$path}}' | substrate-engine hook check-hard > "$T/hard.out" 2> "$T/hard.err" || rc=$?
    [ "$rc" -eq "$((level * 2))" ] || fail "wrong level-$level checkpoint disposition"
    claude SessionEnd '*' "$(cat "$T/session.json")" 'agent-lifecycle end' >/dev/null
    git restore -- "$path"
    bun "$KIT_ROOT/test/lib/verifier-policy-probe.ts" "$KIT_ROOT/core/omp/substrate-quality.ts" "$REPO" "$level" || fail "omp level-$level probe failed"
    git restore -- "$path"
done

profiles shell
for tool in Write Bash; do
    selector=protect-paths
    [ "$tool" != Bash ] || selector=protect-command
    payload=$(jq -nc --arg tool "$tool" --arg cwd "$REPO" \
        '{hook_event_name:"PreToolUse",tool_name:$tool,cwd:$cwd,tool_input:{file_path:($cwd+"/notes.txt"),command:"ls"}}')
    rc=0
    answer=$(claude PreToolUse "$tool" "$payload" "$selector" 2>&1) || rc=$?
    [[ "$rc" -eq 2 && "$answer" == *'profile "shell" is listed in substrate.json but is not installed. The user must run substrate bootstrap.'* ]] \
        || fail "missing profile diagnostic for $tool: $answer"
done
profiles python typescript go

(cd "$KIT_ROOT" && go test ./internal/maintenance -run '^TestVerifierPolicyCandidateAdoption$' -count=1)
printf '%s\n' 'verifier-policy-test: four red profile fixtures, line exemptions, safe adoption, and both harnesses at kit levels 0 and 1'
