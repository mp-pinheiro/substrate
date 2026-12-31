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
    jq -cn --arg tool "$tool" --arg session "$session" --arg command "$command" --arg file "$file" --arg cwd "${SCAN_CWD:-$REPO}" --argjson failed "${SCAN_FAILED:-false}" \
        '{hook_event_name: "PostToolUse", session_id: $session, tool_name: $tool, cwd: $cwd, tool_failed: $failed,
          tool_input: ({command: $command} + (if $file == "" then {} else {file_path: $file} end))}' \
        | substrate-engine hook changed-files-scan 2>&1
}

claude_failure() {
    local wiring="$1" project="$2" command payload
    command=$(jq -er '.hooks.PostToolUseFailure[] | select(.matcher | split("|") | index("Bash")) | .hooks[].command' \
        "$KIT_ROOT/core/claude-hooks${wiring}.json") || fail "missing Claude failure registration ($wiring)"
    payload=$(jq -cn --arg cwd "$T" '{hook_event_name:"PostToolUseFailure", session_id:"failure", tool_name:"Bash",
        cwd:$cwd, tool_input:{command:"false"}, tool_use_id:"failed-tool", error:"Exit code 1"}')
    HOME="$T/claude-home" CLAUDE_PROJECT_DIR="$project" bash -c "$command" <<< "$payload"
}

expect_scan() {
    local want="$1" label="$2" needle="$3" rc=0 out
    shift 3
    out=$(scan "$@") || rc=$?
    [ "$rc" -eq "$want" ] || fail "$label: scan exit $rc, want $want: $out"
    [[ "$out" == *"$needle"* ]] || fail "$label: report lacks '$needle': $out"
}

start_session() {
    jq -cn --arg session "$1" '{session_id: $session}' | substrate-engine hook agent-lifecycle start >/dev/null 2>&1 \
        || fail "session $1 did not start"
}

guard() {
    jq -cn --arg command "$1" --arg cwd "${SCAN_CWD:-$REPO}" '{hook_event_name: "PreToolUse", tool_input: {command: $command}, cwd: $cwd}' \
        | substrate-engine hook protect-command
}

guard_exit() {
    local rc=0
    guard "$1" >/dev/null 2>&1 || rc=$?
    printf '%s' "$rc"
}

catalog='catalog[1].txt'
part='generated/nested/part one.txt'
mkdir -p generated/nested
printf 'first revision\n' > model.txt
printf 'previous schema\n' > schema.txt
cp schema.txt other.txt
cp model.txt generated/legacy.txt
cat > render.sh <<'SH'
#!/usr/bin/env sh
set -e
cp model.txt 'catalog[1].txt'
cp model.txt 'generated/nested/part one.txt'
if [ -f retire.txt ]; then rm -f generated/legacy.txt; fi
SH
sh render.sh || fail 'seed contract outputs'
mkdir -p secrets
printf 'key\n' > secrets/key.txt
printf 'Guide\n' > AGENTS.md
jq --arg file "$catalog" '.protected_paths = ["secrets/*"] | .contracts = [
    {name:"catalog", regen:"sh render.sh", paths:[$file,"generated"]},
    {name:"schema", regen:"cp schema.txt other.txt ", paths:["other.txt"]}
]' substrate.json > "$T/config.json" || fail "config edit failed"
cat "$T/config.json" > substrate.json
git add -A
env -u CI substrate-engine gate --update-baseline > "$T/baseline.out" 2>&1 || fail "baseline not green: $(cat "$T/baseline.out")"
git add -A
git commit -qm 'feat: seed' --no-verify || fail "seed commit failed"
BASELINE_CHANGE="governed path changed outside the Substrate workflow: substrate-baseline.json. Ask the user to restore it."

mkdir -p "$T/claude-home/.claude/hooks" "$REPO/subdir"
cp "$KIT_ROOT/core/substrate-launch.sh" "$T/claude-home/.claude/hooks/substrate-launch.sh"
kit_version 0.4.7
start_session zero
sed -i 's/{/{ /' substrate-baseline.json
rm secrets/key.txt
expect_scan 0 "0.x kit ignores a baseline edit and a protected deletion" "" Bash zero "sed -i 's/{/{ /' substrate-baseline.json"
claude_failure "" "$REPO" || fail '0.x project hook reported a failed tool'
claude_failure "-user" "$REPO/subdir" || fail '0.x user hook reported a failed tool'
git checkout -q -- substrate-baseline.json secrets/key.txt
printf 'manual\n' >> "$catalog"
rm -- "$part"
expect_scan 0 "0.x leaves contract edits and deletions to the drift check" "" Bash zero "ls"
git --literal-pathspecs restore -- "$catalog" "$part"

kit_version 1.0.0
start_session one
expect_scan 0 "clean tree" "" Bash one "ls"

mv substrate-baseline.json "$T/saved-baseline.json"
start_session missing-baseline
for event in PreToolUse PostToolUse; do
    jq -cn --arg event "$event" --arg cwd "$REPO" \
        '{session_id:"missing-baseline",hook_event_name:$event,tool_name:"Write",tool_use_id:"owned-note",cwd:$cwd,tool_input:{file_path:($cwd+"/notes.txt")}}' \
        | substrate-engine hook agent-lifecycle observe >/dev/null || fail "could not observe a write without a baseline"
    if [ "$event" = PreToolUse ]; then printf 'pending note\n' > notes.txt; fi
done
rc=0
out=$(printf '{"session_id":"missing-baseline","stop_hook_active":false}\n' | substrate-engine hook agent-lifecycle stop 2>&1) || rc=$?
[[ "$rc" -eq 2 && "$out" == *'establish initial debt explicitly with: substrate baseline'* && "$out" == *'hand this raw output to the user'* ]] \
    || fail "missing baseline did not lead to a handoff: $out"
[[ "$out" != *'substrate checkpoint --session'* ]] || fail "missing baseline gave contradictory checkpoint instructions: $out"
mv "$T/saved-baseline.json" substrate-baseline.json
rm notes.txt

contract_cases() (
    local vcs="$1" path out write_payload rc=0
    git clone -q "$REPO" "$T/contracts-$vcs" || fail "clone for $vcs"
    cd "$T/contracts-$vcs" || exit 1
    REPO=$PWD
    if [ "$vcs" = jj ]; then jj git init --colocate >/dev/null 2>&1 || fail 'initialize jj'; fi
    printf 'present before session\n' >> "$part"
    start_session contracts
    expect_scan 0 "$vcs: preexisting generated output" "" Bash contracts "ls"
    for path in "$catalog" "$part"; do
        printf 'manual edit\n' >> "$path"
        expect_scan 2 "$vcs: edited output" "contract output changed outside its declared regeneration: $path" Write contracts "" "$REPO/$path"
        rm -- "$path"
        expect_scan 2 "$vcs: deleted output" "contract output deleted outside its declared regeneration: $path" Bash contracts "ls"
        git --literal-pathspecs restore -- "$path"
        expect_scan 0 "$vcs: restored output" "" Bash contracts "ls"
    done
    printf 'sibling\n' > catalog1.txt
    printf 'sibling\n' > generated-copy.txt
    expect_scan 0 "$vcs: literal output and directory boundary" "" Bash contracts "ls"
    printf 'new output\n' > generated/new.txt
    expect_scan 2 "$vcs: new output without a session ID" 'contract output changed outside its declared regeneration: generated/new.txt' bash "" "ls"
    rm generated/new.txt
    printf 'next revision\n' > model.txt
    touch retire.txt
    printf 'wrong schema\n' >> other.txt
    sh render.sh || fail 'run declared generator'
    out=$(scan Bash contracts 'sh render.sh') || rc=$?
    [ "$rc" -eq 2 ] && [[ "$out" == *'outside its declared regeneration: other.txt'* ]] || fail "$vcs: cross-contract change: $out"
    git restore -- other.txt
    expect_scan 0 "$vcs: regenerated outputs and generator deletion stay accepted" "" Bash contracts "ls"
    printf 'wrong working directory\n' >> "$part"
    SCAN_CWD="$REPO/generated" expect_scan 2 "$vcs: generator outside repo root" "outside its declared regeneration: $part" Bash contracts 'sh render.sh'
    printf 'partial output\n' >> "$part"
    SCAN_FAILED=true expect_scan 2 "$vcs: failed generator" "outside its declared regeneration: $part" bash contracts 'sh render.sh'
    expect_scan 2 "$vcs: failed generator output stays flagged" "outside its declared regeneration: $part" Bash contracts 'ls'
    git --literal-pathspecs restore -- "$part" || fail "$vcs: user could not restore the partial output"
    local regen='cp schema.txt other.txt'
    printf 'next schema\n' > schema.txt
    cp schema.txt other.txt
    expect_scan 2 "$vcs: report gives the exact command" $'Run this command from the repository root:\n'"$regen" Bash contracts 'ls'
    write_payload=$(jq -cn --arg path "$REPO/other.txt" '{hook_event_name:"PreToolUse",tool_name:"Write",tool_input:{file_path:$path}}')
    rc=0
    out=$(substrate-engine hook protect-paths <<< "$write_payload" 2>&1) || rc=$?
    [[ "$rc" -eq 2 && "$out" == *$'Run this command from the repository root:\n'"$regen" ]] \
        || fail "$vcs: Write did not name the declared generator: $out"
    [ "$(guard_exit "$regen && true")" -eq 2 ] || fail "$vcs: extra command authorized a contract write"
    [ "$(SCAN_CWD="$REPO/generated" guard_exit "$regen")" -eq 2 ] || fail "$vcs: command outside the root authorized a contract write"
    local command
    for command in "cd '$REPO' && $regen" "cd .. && $regen"; do
        printf '%s\n' "$command" > schema.txt
        cp schema.txt other.txt
        expect_scan 2 "$vcs: direct edits cannot approve the new contract output" "outside its declared regeneration: other.txt" Bash contracts 'ls'
        [ "$(SCAN_CWD="$REPO/generated" guard_exit "$command")" -eq 0 ] || fail "$vcs: declared regeneration refused after cd"
        (cd generated && bash -c "$command") || fail "$vcs: declared regeneration failed"
        SCAN_CWD="$REPO/generated" expect_scan 0 "$vcs: cd to the root accepts the exact regeneration" "" Bash contracts "$command"
        expect_scan 0 "$vcs: generated copy stays accepted" "" Bash contracts 'ls'
    done
    printf 'another schema\n' > schema.txt
    cp schema.txt other.txt
    expect_scan 2 "$vcs: updated output without the generator is refused" "outside its declared regeneration: other.txt" Bash contracts 'ls'
    [ "$(guard_exit "  $regen  ")" -eq 0 ] || fail "$vcs: declared regeneration refused with surrounding whitespace"
    bash -c "  $regen  " || fail "$vcs: declared copy failed"
    expect_scan 0 "$vcs: regeneration accepts the same flagged content with whitespace" "" Bash contracts "  $regen  "
    printf 'third revision\n' > model.txt
    sh render.sh || fail 'repair generated output'
    expect_scan 0 "$vcs: regenerated state replaces flagged state" "" bash contracts 'sh render.sh'
    if [ "$vcs" = git ]; then
        git --literal-pathspecs mv -- "$catalog" moved.txt || fail 'stage output rename'
    else
        mv -- "$catalog" moved.txt
    fi
    expect_scan 2 "$vcs: output moved outside its contract" "contract output deleted outside its declared regeneration: $catalog" Bash contracts "ls"
)
for vcs in git jj; do contract_cases "$vcs" || fail "contract scans for $vcs"; done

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

printf 'user revision\n' >> secrets/key.txt
cp secrets/key.txt "$T/user-key.txt"
start_session inherited
expect_scan 0 "user's pending protected change is accepted" "" Bash inherited "ls"
expect_scan 0 "user's pending protected change stays accepted" "" Bash inherited "ls"
printf "printf 'script revision\\\\n' >> secrets/key.txt\n" > "$T/change-key.sh"
script="sh '$T/change-key.sh'"
[ "$(guard_exit "$script")" -eq 0 ] || fail "unrelated script name was blocked"
bash -c "$script" || fail "script did not change protected file"
protected_report='Protected path secrets/key.txt changed. If you made the change, ask the user to undo it. Otherwise leave it alone and tell the user.'
expect_scan 2 "protected file modified during the session" "$protected_report" Bash inherited "$script"
expect_scan 2 "sanctioned command does not approve a configured protected path" "$protected_report" Bash inherited 'substrate baseline'
[ "$(guard_exit 'git restore -- secrets/key.txt')" -eq 2 ] || fail "agent could restore protected path"
cp "$T/user-key.txt" secrets/key.txt
expect_scan 0 "user restored the initially accepted file" "" Bash inherited "ls"
rm secrets/key.txt
expect_scan 2 "protected file deleted" "Protected path secrets/key.txt was deleted." Bash inherited "ls"
git checkout -q -- secrets/key.txt
expect_scan 0 "user restored the deleted file" "" Bash inherited "ls"
printf 'reviewed user change\n' >> secrets/key.txt
git add secrets/key.txt
if out=$(git commit -qm 'chore: edit protected path' 2>&1); then
    fail 'Git pre-commit accepted a staged protected path'
fi
[[ "$out" == *'Staged path secrets/key.txt is in protected_paths. Agents may not commit it. After reviewing it, the user can commit it with git commit --no-verify.'* ]] \
    || fail "Git pre-commit did not explain the staged path or how the user can commit: $out"
git commit --no-verify -qm 'chore: edit protected path' || fail "user could not commit the reviewed change"
expect_scan 0 "user's protected change committed" "" Bash inherited "ls"

rc=0
rm .substrate/VERSION
out=$(claude_failure "" "$REPO" 2>&1) || rc=$?
[[ "$rc" == 2 && "$out" == *'governed path changed outside the Substrate workflow: .substrate/VERSION'* ]] \
    || fail "project failure hook missed the protected deletion from its checkout: $out"
rc=0
out=$(claude_failure "-user" "$REPO/subdir" 2>&1) || rc=$?
[[ "$rc" == 2 && "$out" == *'governed path changed outside the Substrate workflow: .substrate/VERSION'* ]] \
    || fail "user failure hook missed the protected deletion from its checkout: $out"
claude_failure "-user" "$REPO" || fail 'user failure hook duplicated the project registration'
git checkout -q -- .substrate/VERSION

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
expect_scan 2 "ask path changed by an unrelated command" "AGENTS.md changed, and no approval was recorded." Bash one "ls"
expect_scan 0 "ask path changed by a command the guard asked about" "" Bash one "printf 'second line' >> AGENTS.md"
failed_ask="printf 'approved before failure\\n' >> AGENTS.md; false"
guard "$failed_ask" | jq -e '.hookSpecificOutput.permissionDecision == "ask"' >/dev/null || fail 'failed command did not ask before writing'
rc=0
bash -c "$failed_ask" || rc=$?
[ "$rc" -eq 1 ] || fail "approved Bash command did not exit nonzero"
SCAN_FAILED=true expect_scan 0 "failed Bash command keeps its approval" "" Bash one "$failed_ask"
expect_scan 0 "failed command's approved change remains accepted" "" Bash one "ls"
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
expect_scan 2 "later change to the same file" "AGENTS.md changed, and no approval was recorded." Bash two "ls"
git checkout -q -- AGENTS.md

cat > "$T/omp-scan.ts" <<'TS'
import { readFileSync, unlinkSync, writeFileSync } from "node:fs";

const [extensionPath, probePath, repo, ...commands] = process.argv.slice(2);
const { bootProbe } = await import(probePath);
const probe = await bootProbe(extensionPath);
const ctx = probe.context(repo);
await probe.callAll("session_start", {}, ctx);
const generated = `${repo}/catalog[1].txt`;
const original = readFileSync(generated);
try {
	const failed = { toolName: "bash", toolCallId: "partial-render", input: { command: "sh render.sh" }, content: [], isError: true };
	const edited = await probe.runTool(failed, ctx, () => writeFileSync(generated, "partial output\n"));
	if (!JSON.stringify(edited).includes("contract output changed outside its declared regeneration: catalog[1].txt")) throw new Error("omp missed a partial generator write");
	const deleted = await probe.runTool(probe.writeEvent("side-effect", "notes.txt"), ctx, () => unlinkSync(generated));
	if (!JSON.stringify(deleted).includes("contract output deleted outside its declared regeneration: catalog[1].txt")) throw new Error("omp missed a deleted contract output");
} finally {
	writeFileSync(generated, original);
}
const versionFile = `${repo}/.substrate/VERSION`;
const version = readFileSync(versionFile);
try {
	const failed = { toolName: "bash", toolCallId: "failed-with-deletion", input: { command: "false" }, content: [], isError: true };
	const result = await probe.runTool(failed, ctx, () => unlinkSync(versionFile));
	if (!JSON.stringify(result).includes("governed path changed outside the Substrate workflow: .substrate/VERSION")) {
		throw new Error("omp lost the checkout that produced a failed tool result");
	}
} finally {
	writeFileSync(versionFile, version);
}
const results = [];
for (const [index, command] of commands.entries()) {
	const event = { toolName: "bash", toolCallId: `write-${index}`, input: { command }, content: [{ type: "text", text: "done" }], isError: false };
	const edit = () => writeFileSync(`${repo}/substrate-baseline.json`, JSON.stringify({ edit: index }));
	results.push((await probe.runTool(event, ctx, edit)) ?? {});
}
console.log(JSON.stringify(results));
TS
if command -v bun >/dev/null 2>&1; then
    omp=$(HOME="$T/claude-home" bun "$T/omp-scan.ts" "$KIT_ROOT/core/omp/substrate-quality.ts" "$KIT_ROOT/test/lib/pi-probe.ts" "$REPO" \
        "sed -i 's/{/{ /' substrate-baseline.json" "$RUNTIME_BUILT") || fail "omp probe failed"
    jq -e --arg needle "$BASELINE_CHANGE" 'length == 2 and all(.[]; any(.content[]?; (.text // "") | contains($needle)))' <<< "$omp" >/dev/null \
        || fail "omp tool results do not carry the baseline report: $omp"
    harnesses="Claude and omp payloads"
else
    harnesses="Claude payloads (bun missing, omp probe skipped)"
fi

printf 'governed-scan-test: 0.x compatibility, 1.x protected paths, contract changes and scoped regeneration passed (%s)\n' "$harnesses"
