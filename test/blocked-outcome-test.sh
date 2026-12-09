#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin blocked-outcome-test
if [ -z "${SUBSTRATE_BLOCKED_TEST_ENGINE:-}" ]; then
    (cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$T/substrate-engine" ./cmd/substrate-engine)
else
    ln -s "$SUBSTRATE_BLOCKED_TEST_ENGINE" "$T/substrate-engine"
fi
export HOME="$T/home"
mkdir -p "$HOME"
export PATH="$T:$PATH"
export SUBSTRATE_ENGINE_BIN="$T/substrate-engine"
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST CI

check=70-inconsistent.sh
decision='Should the test expect the old value or the requested value?'
plan=.pi/plans/value.md
substrate() { "$KIT_ROOT/bin/substrate" "$@"; }

seed() {
    local repo="$1" level="$2"
    mkdir -p "$repo/.substrate/checks.d" "$repo/.substrate/profiles/base" "$repo/.pi/plans"
    cd "$repo"
    git init -q -b main
    git config user.name substrate
    git config user.email substrate@localhost
    git config core.hooksPath /dev/null
    printf '%s.0.0\n' "$level" > .substrate/VERSION
    printf '{"source":"worktree","version":"1.0.0"}\n' > .substrate/vendor.json
    printf '{"version":"1.0.0","binary_sha256":"%064d"}\n' 0 > .substrate/engine.json
    cp "$KIT_ROOT/profiles/base/profile.json" .substrate/profiles/base/
    printf '%s\n' '{"profiles":["base"],"unscanned":[".substrate/**",".pi/**"]}' > substrate.json
    printf '%s\n' '{".txt":{"profile":"base","mode":"exempt"},".json":{"profile":"base","mode":"exempt"}}' > .substrate/langmap.json
    printf '%s\n' '{"metrics":{},"direction":{}}' > substrate-baseline.json
    printf '%s\n' '- [ ] requested value :: grep -Fx "requested value" work.txt' > "$plan"
    printf 'old value\n' > work.txt
    printf 'old bystander value\n' > bystander.txt
    printf '%s\n' '! grep -Fxq "requested value" "$REPO_ROOT/work.txt"' > ".substrate/checks.d/$check"
    printf 'true\n' > .substrate/checks.d/71-passing.sh
    git add -A
    git commit -qm 'test: seed inconsistent check'
}

claude() {
    local event="$1" tool="$2" selector="$3" payload="$4" command
    command=$(jq -er --arg event "$event" --arg tool "$tool" --arg selector "$selector" \
        '.hooks[$event][] | select(.matcher == "*" or (.matcher | split("|") | index($tool)) != null) | .hooks[].command | select(contains($selector))' \
        "$KIT_ROOT/core/claude-hooks-user.json") || fail "missing Claude $event $selector hook for $tool"
    CLAUDE_PROJECT_DIR="$PWD" bash -c "$command" <<< "$payload"
}

start() { claude SessionStart '*' 'agent-lifecycle.sh start' "$(jq -nc --arg session "$1" '{session_id:$session}')"; }
stop() { claude Stop '*' 'agent-lifecycle.sh stop' "$(jq -nc --arg session "$1" '{session_id:$session,stop_hook_active:false}')"; }
end_session() { claude SessionEnd '*' 'agent-lifecycle.sh end' "$(jq -nc --arg session "$1" '{session_id:$session}')"; }

observe() {
    local event="$1" tool="$2" session="$3" id="$4" command="$5" cwd="${6:-$PWD}"
    claude "$event" "$tool" 'agent-lifecycle.sh observe' "$(jq -nc --arg session "$session" --arg event "$event" --arg tool "$tool" --arg id "$id" --arg command "$command" --arg cwd "$cwd" \
        '{session_id:$session,hook_event_name:$event,tool_name:$tool,tool_use_id:$id,cwd:$cwd,tool_input:{command:$command}}')" >/dev/null
}

claude_blocked() {
    local session="$1" name="$2" receipt="$3" need="$4" cwd="${5:-$PWD}" rc=0 command payload
    printf -v command '%q ' substrate blocked --session "$session" --check "$name" --receipt "$receipt" --decision "$need"
    payload=$(jq -nc --arg session "$session" --arg cwd "$cwd" --arg command "$command" \
        '{session_id:$session,hook_event_name:"PreToolUse",tool_name:"Bash",tool_use_id:"block-command",cwd:$cwd,tool_input:{command:$command}}')
    claude PreToolUse Bash protect-command "$payload" >/dev/null || fail 'Claude governance denied the blocked command'
    observe PreToolUse Bash "$session" block-command "$command" "$cwd"
    (cd "$cwd" && bash -c "$command") || rc=$?
    observe PostToolUse Bash "$session" block-command "$command" "$cwd"
    return "$rc"
}

expect_refusal() {
    local reason="$1"
    shift
    if "$@" > "$T/denied.out" 2> "$T/denied.err"; then
        fail "unexpected success: $*"
    fi
    grep -Fq "$reason" "$T/denied.out" "$T/denied.err" || fail "wanted '$reason': $(cat "$T/denied.out" "$T/denied.err")"
}

assert_unchanged() {
    [ "$(git rev-parse HEAD)" = "$1" ] || fail 'blocked outcome advanced HEAD'
    [ ! -e .git/substrate/gate-receipt.json ] || fail 'blocked outcome wrote a green gate receipt'
    git diff --exit-code HEAD -- "$plan" substrate-baseline.json >/dev/null || fail 'blocked outcome mutated plan or baseline'
    if git diff --exit-code HEAD -- work.txt >/dev/null; then fail 'blocked outcome lost pending work'; fi
}

mkdir -p "$HOME/.claude/hooks"
cp "$KIT_ROOT/core/substrate-launch.sh" "$HOME/.claude/hooks/"
ln -s "$KIT_ROOT/bin/substrate" "$T/substrate"
for level in 0 1; do
    seed "$T/claude-$level" "$level"
    before=$(git rev-parse HEAD)
    if [ "$level" = 1 ]; then
        printf 'unowned change\n' >> bystander.txt
        printf '/.pi/plans/nested-git/\n/.pi/plans/nested-jj/\n' >> .git/info/exclude
        git init -q "$PWD/.pi/plans/nested-git"
        mkdir -p "$PWD/.pi/plans/nested-jj/.jj"
    fi
    started=$(start claude-session)
    case "$level" in
        1) grep -Fq 'substrate blocked --session claude-session' <<< "$started" || fail 'Claude blocked operation not discoverable' ;;
        0) ! grep -q 'red receipt' <<< "$started" || fail '0.x advertised blocked outcomes' ;;
    esac
    observe PreToolUse Bash claude-session work 'printf "requested value\n" >> work.txt'
    printf 'requested value\n' >> work.txt
    observe PostToolUse Bash claude-session work 'printf "requested value\n" >> work.txt'
    expect_refusal 'completion blocked' stop claude-session
    if [ "$level" = 1 ]; then expect_refusal 'completion blocked' stop claude-session; fi
    receipt=$(grep -oE 'red receipt [a-f0-9]{32}' "$T/denied.err" | cut -d' ' -f3 || true)
    if [ "$level" = 0 ]; then
        [ -z "$receipt" ] || fail '0.x issued red receipt'
        expect_refusal 'require a 1.x kit' claude_blocked claude-session "$check" 00000000000000000000000000000000 "$decision"
    else
        [ -n "$receipt" ] || fail "no red receipt for the failing check: $(cat "$T/denied.err")"
        expect_refusal 'did not fail' claude_blocked claude-session 71-passing.sh "$receipt" "$decision"
        expect_refusal 'usage' claude_blocked claude-session "$check" "$receipt" ' '
        expect_refusal 'not current' claude_blocked claude-session "$check" 00000000000000000000000000000000 "$decision"
        start foreign-session >/dev/null
        expect_refusal 'not current' claude_blocked foreign-session "$check" "$receipt" "$decision"
        end_session foreign-session >/dev/null
        claude_blocked claude-session "$check" "$receipt" "$decision" | jq -e '.status == "blocked" and has("commit") == false' >/dev/null
        observe PreToolUse Bash claude-session extra 'chmod +x work.txt'
        chmod +x work.txt
        observe PostToolUse Bash claude-session extra 'chmod +x work.txt'
        expect_refusal 'not current' claude_blocked claude-session "$check" "$receipt" "$decision"
        expect_refusal 'completion blocked' stop claude-session
        observe PreToolUse Bash claude-session restore-mode 'chmod -x work.txt'
        chmod -x work.txt
        observe PostToolUse Bash claude-session restore-mode 'chmod -x work.txt'
        observe PreToolUse Bash claude-session scoped-checkpoint 'substrate checkpoint'
        if substrate checkpoint --session claude-session --message 'fix: update value' --json > "$T/red.out" 2> "$T/red.err"; then
            fail 'scoped checkpoint passed an inconsistent check'
        fi
        observe PostToolUse Bash claude-session scoped-checkpoint 'substrate checkpoint'
        fresh=$(jq -er --arg check "$check" 'select(.failedChecks | index($check)) | .redReceipt' "$T/red.out")
        [ "$fresh" != "$receipt" ] || fail 'scoped checkpoint reused old evidence'
        git worktree add -q --detach "$T/sibling" HEAD
        (
            cd "$T/sibling"
            start claude-session >/dev/null
            expect_refusal 'not current' claude_blocked claude-session "$check" "$fresh" "$decision"
            end_session claude-session >/dev/null
        )
        for boundary in nested-git nested-jj; do
            expect_refusal 'require a 1.x kit' claude_blocked claude-session "$check" "$fresh" "$decision" "$PWD/.pi/plans/$boundary"
        done
        claude_blocked claude-session "$check" "$fresh" "$decision" "$PWD/.pi/plans" > "$T/record.json"
        outcome=$(stop claude-session) || fail 'current blocked outcome did not end Claude turn'
        jq -e --arg check "$check" --arg receipt "$fresh" --arg decision "$decision" \
            '.systemMessage | contains("turn blocked") and contains($check) and contains($receipt) and contains($decision)' <<< "$outcome" >/dev/null
        expect_refusal 'not current' claude_blocked claude-session "$check" "$fresh" "$decision"
        expect_refusal 'completion blocked' stop claude-session
        end_session claude-session >/dev/null
        [ -s ".git/substrate/agent-sessions/blocked/$fresh.json" ] || fail 'blocked outcome did not survive SessionEnd'
    fi
    assert_unchanged "$before"
    seed "$T/omp-$level" "$level"
    before=$(git rev-parse HEAD)
    bun "$KIT_ROOT/test/lib/blocked-outcome-probe.ts" "$KIT_ROOT/core/omp/substrate-quality.ts" "$PWD" "$level"
    assert_unchanged "$before"
done
printf '%s\n' 'blocked-outcome-test: red-only escalation, stale and foreign evidence refusal, and unchanged pending work in Claude and OMP on both kit levels'
