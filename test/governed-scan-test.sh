#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"

scratch_suite governed-scan-test
REPO="$PWD"
RUNTIME_BUILT='b=$(printf "substrate-%s.json" baseline); printf "{}" > "$b"'

kit_version() {
    printf '%s\n' "$1" > .substrate/VERSION
    git commit -qam "chore: kit $1" --no-verify --allow-empty || fail "kit version commit failed"
}

scan() {
    local tool="$1" session="$2" command="$3" file="${4:-}"
    jq -cn --arg tool "$tool" --arg session "$session" --arg command "$command" --arg file "$file" --arg cwd "$REPO" \
        '{hook_event_name: "PostToolUse", session_id: $session, tool_name: $tool, cwd: $cwd,
          tool_input: ({command: $command} + (if $file == "" then {} else {file_path: $file} end))}' \
        | substrate-engine hook changed-files-scan 2>&1
}

expect_scan() {
    local want="$1" label="$2" needle="$3" rc=0 out
    shift 3
    out=$(scan "$@") || rc=$?
    [ "$rc" -eq "$want" ] || fail "$label: scan exit $rc, want $want: $out"
    [ -z "$needle" ] || grep -qF -- "$needle" <<< "$out" || fail "$label: report lacks '$needle': $out"
}

start_session() {
    jq -cn --arg session "$1" '{session_id: $session}' | substrate-engine hook agent-lifecycle start >/dev/null 2>&1 \
        || fail "session $1 did not start"
}

guard_exit() {
    local rc=0
    jq -cn --arg command "$1" --arg cwd "$REPO" '{hook_event_name: "PreToolUse", tool_input: {command: $command}, cwd: $cwd}' \
        | substrate-engine hook protect-command >/dev/null 2>&1 || rc=$?
    printf '%s' "$rc"
}

mkdir -p secrets
printf 'key\n' > secrets/key.txt
printf 'Guide\n' > AGENTS.md
jq '.protected_paths = ["secrets/*"]' substrate.json > "$T/config.json" || fail "config edit failed"
cat "$T/config.json" > substrate.json
git add -A
env -u CI substrate-engine gate --update-baseline >/dev/null 2>&1 || fail "baseline not green"
git add -A
git commit -qm 'feat: seed' --no-verify || fail "seed commit failed"
BASELINE_CHANGE="governed path changed outside the Substrate workflow: substrate-baseline.json"

kit_version 0.4.7
start_session zero
sed -i 's/{/{ /' substrate-baseline.json
rm secrets/key.txt
expect_scan 0 "0.x kit ignores a baseline edit and a protected deletion" "" Bash zero "sed -i 's/{/{ /' substrate-baseline.json"
git checkout -q -- substrate-baseline.json secrets/key.txt

kit_version 1.0.0
start_session one
expect_scan 0 "clean tree" "" Bash one "ls"

sed -i 's/{/{ /' substrate-baseline.json
expect_scan 2 "sed -i on the baseline" "$BASELINE_CHANGE" Bash one "sed -i 's/{/{ /' substrate-baseline.json"
expect_scan 2 "unrestored baseline is reported again" "$BASELINE_CHANGE" Bash one "ls"
expect_scan 2 "lower-case tool name from omp" "$BASELINE_CHANGE" bash one "ls"
rc=0
substrate-engine hook changed-files-scan </dev/null >/dev/null 2>&1 || rc=$?
[ "$rc" -eq 0 ] || fail "a scan without a tool call (pre-commit) reported the baseline: exit $rc"
git checkout -q -- substrate-baseline.json
expect_scan 0 "restored baseline" "" Bash one "ls"

[ "$(guard_exit "$RUNTIME_BUILT")" -eq 0 ] || fail "the guard is expected to pass a name built at runtime"
bash -c "$RUNTIME_BUILT"
expect_scan 2 "baseline written under a runtime-built name" "$BASELINE_CHANGE" Bash one "$RUNTIME_BUILT"
git checkout -q -- substrate-baseline.json

rm secrets/key.txt
expect_scan 2 "protected file deleted" "protected path deleted outside the write hook: secrets/key.txt" Bash one "rm secrets/key.txt"
git checkout -q -- secrets/key.txt

printf '\n' >> .substrate/gate-lib.sh
expect_scan 2 "vendored kit edited" "governed path changed outside the Substrate workflow: .substrate/gate-lib.sh" Bash one "ls"
git checkout -q -- .substrate/gate-lib.sh

printf '0.4.7\n' > .substrate/VERSION
expect_scan 2 "kit version lowered in the working copy" "governed path changed outside the Substrate workflow: .substrate/VERSION" Bash one "ls"
git checkout -q -- .substrate/VERSION

printf 'approved line\n' >> AGENTS.md
expect_scan 0 "ask path edited through the write tool" "" Write one "" "$REPO/AGENTS.md"
expect_scan 0 "approved ask path stays quiet" "" Bash one "ls"
printf 'second line\n' >> AGENTS.md
expect_scan 2 "ask path changed by an unrelated command" "AGENTS.md needs the user's approval and changed without it" Bash one "ls"
expect_scan 0 "ask path changed by a command the guard asked about" "" Bash one "printf 'second line' >> AGENTS.md"
git checkout -q -- AGENTS.md

sed -i 's/{/{ /' substrate-baseline.json
expect_scan 0 "baseline moved by a standalone engine command" "" Bash one "substrate-engine gate --tighten 2>&1 | tail -3"
git checkout -q -- substrate-baseline.json
sed -i 's/{/{  /' substrate-baseline.json
expect_scan 2 "engine command chained with another program" "$BASELINE_CHANGE" Bash one "substrate-engine gate --tighten; python3 fix.py"
git checkout -q -- substrate-baseline.json
expect_scan 0 "tree clean again" "" Bash one "ls"

printf 'left by the user\n' >> AGENTS.md
start_session two
expect_scan 0 "change that predates the session" "" Bash two "ls"
printf 'added later\n' >> AGENTS.md
expect_scan 2 "later change to the same file" "AGENTS.md needs the user's approval" Bash two "ls"
git checkout -q -- AGENTS.md

cat > "$T/omp-scan.ts" <<'TS'
import { writeFileSync } from "node:fs";

const [extensionPath, probePath, repo, ...commands] = process.argv.slice(2);
const { bootProbe } = await import(probePath);
const probe = await bootProbe(extensionPath);
const ctx = probe.context(repo);
await probe.callAll("session_start", {}, ctx);
const results = [];
for (const [index, command] of commands.entries()) {
	const event = { toolName: "bash", toolCallId: `write-${index}`, input: { command }, content: [{ type: "text", text: "done" }], isError: false };
	const edit = () => writeFileSync(`${repo}/substrate-baseline.json`, JSON.stringify({ edit: index }));
	results.push((await probe.runTool(event, ctx, edit)) ?? {});
}
console.log(JSON.stringify(results));
TS
if command -v bun >/dev/null 2>&1; then
    omp=$(bun "$T/omp-scan.ts" "$KIT_ROOT/core/omp/substrate-quality.ts" "$KIT_ROOT/test/lib/pi-probe.ts" "$REPO" \
        "sed -i 's/{/{ /' substrate-baseline.json" "$RUNTIME_BUILT") || fail "omp probe failed"
    jq -e --arg needle "$BASELINE_CHANGE" 'length == 2 and all(.[]; any(.content[]?; (.text // "") | contains($needle)))' <<< "$omp" >/dev/null \
        || fail "omp tool results do not carry the baseline report: $omp"
    harnesses="Claude and omp payloads"
else
    harnesses="Claude payloads (bun missing, omp probe skipped)"
fi

printf 'governed-scan-test: baseline, kit, protected deletion and ask paths reported on a 1.x kit and silent on 0.x (%s)\n' "$harnesses"
