set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source "$KIT_ROOT/test/lib/slop-gate-fixture.sh"
suite_begin slop-gate-hooks-test

post_scan() {
    jq -cn --arg cwd "$PWD" --arg tool "${1:-Bash}" '{hook_event_name:"PostToolUse",tool_name:$tool,cwd:$cwd,
        tool_input:(if $tool == "Write" then {file_path:($cwd+"/source.sh")} else {command:"sh render"} end)}' \
        | substrate-engine hook changed-files-scan
}

commit_guard() {
    jq -cn --arg cmd "$1" --arg cwd "$PWD" '{hook_event_name:"PreToolUse", tool_name:"Bash", cwd:$cwd, tool_input:{command:$cmd}}' \
        | substrate-engine hook protect-command
}

omp_probe() {
    mkdir -p "$T/omp-home"
    HOME="$T/omp-home" bun - "$KIT_ROOT" "$PWD" "$@" <<'TS'
import { readFileSync } from "node:fs";
const [kit, root, operation, option, candidate] = process.argv.slice(2);
const { bootProbe } = await import(kit + "/test/lib/pi-probe.ts");
const probe = await bootProbe(kit + "/core/omp/substrate-quality.ts");
const initialize = operation !== "prewrite" && Boolean(option);
const ctx = probe.context(root, undefined, initialize ? "lowered-kit-parity" : undefined);
const event = {
    toolName: operation === "prewrite" || operation === "write" ? "write" : operation === "read" ? "read" : "bash",
    toolCallId: operation + "-parity",
    input: operation === "read" ? { path: "guide.md" } :
        operation === "prewrite" ? { path: option, content: readFileSync(candidate, "utf8") } :
            operation === "write" ? { path: "source.sh" } : { command: operation === "push" ? "git push" : "sh render" },
    content: [{ type: "text", text: "render complete" }], isError: false,
};
if (operation === "push" || operation === "prewrite") {
    console.log(JSON.stringify(await probe.callAll("tool_call", event, ctx)));
} else {
    if (initialize) {
        await probe.callAll("before_agent_start", { systemPrompt: [] }, ctx);
        await probe.callAll("tool_call", event, ctx);
    }
    const result = await probe.resultAll(event, ctx);
    console.log(JSON.stringify(result?.content?.slice(1).map(({ text }) => text) ?? []));
}
TS
}

post_parity() {
    local want="$1" needle="$2" tool="${3:-Bash}" operation=scan rc=0 report rendered
    if [ "$tool" = Write ]; then operation='write'; fi
    mkdir -p "$T/parity/claude" "$T/parity/omp"
    TMPDIR="$T/parity/claude" post_scan "$tool" > "$T/claude-out" 2> "$T/claude-err" || rc=$?
    [ "$rc" -eq "$want" ] || fail "Claude scan exited $rc, want $want: $(<"$T/claude-err")"
    if [ "$rc" -eq 2 ]; then
        report=$(<"$T/claude-err")
        rendered=$(jq -cn --arg msg "$report" '["\n[substrate — fix before proceeding]\n" + $msg]')
    else
        report=$(jq -r '.hookSpecificOutput.additionalContext' "$T/claude-out")
        rendered=$(jq -cn --arg msg "$report" 'if $msg == "" then [] else ["\n[substrate — non-blocking warning]\n" + $msg] end')
    fi
    if [ -n "$needle" ]; then
        [[ "$report" == *"$needle"* ]] || fail "post-tool scan omitted '$needle': $report"
    elif [ -n "$report" ]; then
        fail "post-tool scan should have been silent: $report"
    fi
    local observed
    observed=$(TMPDIR="$T/parity/omp" omp_probe "$operation" "${4:-}") || fail 'omp post-tool scan did not run'
    [ "$observed" = "$rendered" ] || fail "omp post-tool output $observed did not match Claude: $rendered"
}

write_parity() {
    local want="$1" needle="$2" target="$3" candidate="$4" rc=0 report='' rendered='[]' observed
    jq -cn --arg cwd "$PWD" --arg path "$PWD/$target" --rawfile content "$candidate" \
        '{hook_event_name:"PreToolUse",tool_name:"Write",cwd:$cwd,tool_input:{file_path:$path,content:$content}}' \
        | substrate-engine hook protect-paths > "$T/claude-write-out" 2> "$T/claude-write-err" || rc=$?
    [ "$rc" -eq "$want" ] || fail "Claude Write $target exited $rc, want $want: $(<"$T/claude-write-err")"
    if [ "$rc" -eq 2 ]; then
        report=$(<"$T/claude-write-err")
        rendered=$(jq -cn --arg reason "$report" '[{block:true,reason:$reason}]')
    elif [ -s "$T/claude-write-out" ]; then
        report=$(jq -r '.hookSpecificOutput.additionalContext' "$T/claude-write-out")
        rendered=$(jq -cn --arg context "$report" '[{additionalContext:$context}]')
    fi
    if [ -n "$needle" ]; then
        [[ "$report" == *"$needle"* ]] || fail "Claude Write omitted '$needle': $report"
    elif [ -n "${report:-}" ]; then
        fail "Claude Write should have been silent: $report"
    fi
    observed=$(omp_probe prewrite "$target" "$candidate") || fail 'omp pre-tool write check did not run'
    [ "$observed" = "$rendered" ] || fail "omp Write for $target: $observed did not match Claude: $rendered"
}

fixture "$T/generated-header"
printf '%s\n' '# @generated' 'printf "generated\n"' '# Retry the export once after a deploy.' > source.sh
post_parity 0 '' Write
post_parity 0 ''
printf '%s\n' '# @generated' 'printf "generated\n"' '# Retry the export once after a deploy.' > target.sh
post_parity 0 'Warning: new generated-file header at target.sh:1: # @generated'
post_parity 0 ''
git add source.sh target.sh
git -c core.hooksPath=/dev/null commit -qm 'chore: record generated fixtures'
printf '%s\n' '#!/usr/bin/env bash' '# @generated' 'printf "regenerated\n"' > target.sh
post_parity 0 ''

fixture "$T/regenerated-marker"
existing_marker='# The generated client retries once. gate:allow-comment'
new_marker='# The generated client uses monotonic time. gate:allow-comment'
printf '%s\n' '# @generated' "$existing_marker" 'printf "before\n"' > target.sh
git add target.sh
git -c core.hooksPath=/dev/null commit -qm 'chore: seed generated file with approved marker'
printf '%s\n' '# @generated' "$existing_marker" 'printf "after\n"' > target.sh
post_parity 0 ''
printf '%s\n' "$new_marker" >> target.sh
post_parity 0 "Warning: new gate:allow-comment at target.sh:4: $new_marker"
! grep -Fq "$existing_marker" "$T/claude-out" || fail 'a regenerated file reported its existing marker'

set_disabled_slop() {
    jq --argjson disabled "$1" '.checks.disabled = $disabled' substrate.json > "$T/disabled-config"
    mv "$T/disabled-config" substrate.json
}
disabled_slop='["10-comments.sh","11-prose.sh"]'
printf '%s\n' '# Retry the export once after a deploy.' 'printf "new\n"' > "$T/comment-candidate"
printf '%s\n' 'The report contains turn0search88 after the label.' > "$T/prose-candidate"
fixture "$T/disabled-slop"
set_disabled_slop "$disabled_slop"
git add substrate.json
git -c core.hooksPath=/dev/null commit -qm 'chore: disable slop checks'
write_parity 0 '' target.sh "$T/comment-candidate"
write_parity 0 '' guide.md "$T/prose-candidate"
cp "$T/comment-candidate" target.sh
cp "$T/prose-candidate" guide.md
post_parity 0 ''

fixture "$T/disabled-comments-only"
set_disabled_slop '["10-comments.sh"]'
git add substrate.json
git -c core.hooksPath=/dev/null commit -qm 'chore: disable only comment checks'
write_parity 0 '' target.sh "$T/comment-candidate"
write_parity 2 'guide.md:1: prose/artifacts:' guide.md "$T/prose-candidate"
cp "$T/comment-candidate" target.sh
cp "$T/prose-candidate" guide.md
post_parity 2 'guide.md:1: prose/artifacts:'
! grep -Fq 'target.sh:' "$T/claude-err" || fail 'the post-tool scan ran the disabled comment check'

fixture "$T/disable-slop-candidate-only"
set_disabled_slop "$disabled_slop"
write_parity 2 'target.sh:1: authored-comment:' target.sh "$T/comment-candidate"
write_parity 2 'guide.md:1: prose/artifacts:' guide.md "$T/prose-candidate"
cp "$T/comment-candidate" target.sh
cp "$T/prose-candidate" guide.md
post_parity 2 'target.sh:1: authored-comment:'
grep -Fq 'guide.md:1: prose/artifacts:' "$T/claude-err" || fail 'a candidate-only disable hid the prose finding'

fixture "$T/disable-slop-with-repaired-policy"
jq '.comment.policy = "directive"' substrate.json > "$T/broken-config"
cp substrate.json "$T/repaired-config"
cp "$T/broken-config" substrate.json
git add substrate.json
git -c core.hooksPath=/dev/null commit -qm 'chore: seed invalid policy'
cp "$T/repaired-config" substrate.json
set_disabled_slop "$disabled_slop"
write_parity 0 'committed substrate.json is invalid' target.sh "$T/comment-candidate"
cp "$T/comment-candidate" target.sh
post_parity 0 'committed substrate.json is invalid'

fixture "$T/shebang-base-claim"
jq '.__shebang__ = [{match:["bash","sh"],entry:{mode:"line",ast_lang:"bash",markers:["#"],profile:"base"}}]' \
    .substrate/langmap.json > "$T/shebang-langmap"
mv "$T/shebang-langmap" .substrate/langmap.json
printf '%s\n' '#!/usr/bin/env bash' 'printf "seed\n"' > tool
git add tool .substrate/langmap.json
git -c core.hooksPath=/dev/null commit -qm 'chore: seed a claimed extensionless script'
for shebang in '#!/usr/bin/env -S bash' '#!/usr/bin/env unclaimed'; do
    printf '%s\n' "$shebang" 'printf "before\n"' > tool
    printf '%s\n' "$shebang" '# Retry the export once after a deploy.' 'printf "after\n"' > "$T/shebang-candidate"
    write_parity 2 'tool:2: authored-comment:' tool "$T/shebang-candidate"
    cp "$T/shebang-candidate" tool
    post_parity 2 'tool:2: authored-comment:'
done

fixture "$T/index"
grep -Fxq 'exec substrate-engine hook changed-files-scan --index' .git/hooks/pre-commit || fail '1.x hook does not select index mode'
swap_findings
git add source.sh guide.md
git restore --source=HEAD --worktree -- source.sh guide.md
printf '{}\n' > .substrate/langmap.json
expect 1 "$comment_finding" git commit -qm 'fix: staged text is still flagged'
grep -Fq "$prose_finding" "$T/out" || fail 'the hook missed the staged Markdown replacement'
git restore -- .substrate/langmap.json
git restore --staged -- source.sh guide.md

printf 'A useful alternate description.\n' > guide.md
git add guide.md
swap_findings
jq '.prose.preset = "strict"' substrate.json > "$T/config.json"
cp "$T/config.json" substrate.json
expect 0 '' git commit -qm 'fix: commit only staged wording'
grep -Fxq 'A useful alternate description.' < <(git show HEAD:guide.md) || fail 'the indexed wording did not land'
git restore -- source.sh guide.md substrate.json

fixture "$T/config-exemptions"
swap_findings
jq '.comment = {policy:"intent"} | .prose.include = [] | .unscanned += ["source.sh","guide.md"]' substrate.json > "$T/config.json"
cp "$T/config.json" substrate.json
git add source.sh guide.md substrate.json
expect 1 "$prose_finding" substrate-engine gate
grep -Fq "$comment_finding" "$T/out" || fail 'same-change configuration hid the comment replacement'
expect 1 "$comment_finding" git commit -qm 'fix: cannot exempt this change'
grep -Fq "$prose_finding" "$T/out" || fail 'same-change index configuration hid the prose replacement'
expect 2 "$prose_finding" post_scan
grep -Fq "$comment_finding" "$T/out" || fail 'same-change configuration hid a post-tool finding'
git restore --source=HEAD --staged --worktree -- source.sh guide.md substrate.json

printf '# Driver timeout is in milliseconds.\nprintf "renamed\\n"\n' > source.sh
printf 'The source shows %s in the log.\n\nThe driver also reads a second value %s its unit is milliseconds.\n' "$artifact" $'\u2014' > guide.md
expect 0 '' post_scan
expect 0 'gate: all checks passed' substrate-engine gate
printf '# Use the alternate timeout during export. gate:allow-comment\nprintf "seed\\n"\n' > source.sh
printf 'The output contains %s after the label. <!-- gate:allow-prose -->\n' "$artifact" > guide.md
post_parity 0 'new gate:allow-comment at source.sh:1'
grep -Fq 'new gate:allow-prose at guide.md:1' "$T/claude-out" || fail 'post-tool marker warning omitted the Markdown line'
post_parity 0 ''
printf 'printf "unrelated\\n"\n' > target.sh
post_parity 0 '' Write
expect 0 'gate: all checks passed' substrate-engine gate
printf '# Retry once more on failure.\nprintf "retry\\n" # gate:allow-comment\n' >> source.sh
post_parity 2 'new gate:allow-comment at source.sh:4'
grep -Fq 'source.sh:3: authored-comment:' "$T/claude-err" || fail 'post-tool scan omitted the blocker beside the marker warning'
! grep -Fq 'new gate:allow-comment at source.sh:1' "$T/claude-err" || fail 'the marker warning repeated after editing the same file'

fixture "$T/nested-repo-scan"
git init -q -b main --template= tools/linter
printf '# This comment belongs to a different repository.\nprintf "lint\\n"\n' > tools/linter/run.sh
git -C tools/linter add run.sh
tree=$(git -C tools/linter write-tree)
tip=$(printf 'chore: seed nested linter\n' | git -C tools/linter -c user.name=substrate -c user.email=substrate@localhost commit-tree "$tree")
git -C tools/linter update-ref refs/heads/main "$tip"
post_parity 0 ''
swap_findings
post_parity 2 "$comment_finding"

fixture "$T/allow-tag" 1.0.0 intent
jq '.comment.allow_tags = ["Note:"]' substrate.json > "$T/config.json"
mv "$T/config.json" substrate.json
printf '%s\n' '# Note: The driver emits the trace before closing.' '# Note: Operators consume the trace in timestamp order.' \
    '# Note: Older clients cannot parse merged entries.' >> source.sh
git add source.sh substrate.json
tag_finding='source.sh:3: prose-block: 3+ consecutive comment lines starting here'
expect 1 "$tag_finding" substrate-engine gate
expect 1 "$tag_finding" git commit -qm 'fix: cannot exempt this comment run'
expect 2 "$tag_finding" post_scan
git restore --staged -- source.sh
git commit -qm 'chore: permit the Note tag'
git add source.sh
expect 0 'gate: all checks passed' substrate-engine gate

fixture "$T/task-format" 1.0.0 intent
jq '.comment.task_format = "^TODO\\(#[0-9]+\\)"' substrate.json > "$T/config.json"
mv "$T/config.json" substrate.json
printf '%s\n' '# TODO(#42) retire the proxy' >> source.sh
git add source.sh substrate.json
task_finding='source.sh:3: todo-chatter: # TODO(#42) retire the proxy'
expect 1 "$task_finding" substrate-engine gate
expect 1 "$task_finding" git commit -qm 'fix: cannot exempt this task'
expect 2 "$task_finding" post_scan
git restore --staged -- source.sh
git commit -qm 'chore: accept issue-linked tasks'
git add source.sh
expect 0 'gate: all checks passed' substrate-engine gate

fixture "$T/rename"
mv source.sh 'renamed file.sh'
post_parity 0 ''
mv 'renamed file.sh' source.sh
git mv source.sh 'renamed file.sh'
expect 2 'Findings on unchanged text are recorded by substrate checkpoint or substrate baseline.' substrate-engine hook changed-files-scan --index
expect 0 '' post_scan
expect 0 'gate: all checks passed' env SUBSTRATE_METRICS_OUT="$T/rename-metrics" substrate-engine gate
jq -es 'any(.[]; .name == "comments:renamed file.sh" and .value == 1)' "$T/rename-metrics" >/dev/null \
    || fail "a rename did not use the source path's grandfathered allowance"
printf '# Retry once more on failure.\n' >> 'renamed file.sh'
git add 'renamed file.sh'
expect 2 'renamed file.sh:3: authored-comment:' substrate-engine hook changed-files-scan --index
! grep -Fq 'renamed file.sh:1: authored-comment:' "$T/out" || fail 'a renamed comment was reported as new'
post_parity 2 'renamed file.sh:3: authored-comment:'

fixture "$T/unscanned-rename"
jq '.prose.include += ["docs/**"] | .unscanned += ["vendor/**"]' substrate.json > "$T/config.json"
mv "$T/config.json" substrate.json
jq '.[".txt"] = {mode:"exempt",profile:"base"}' .substrate/langmap.json > "$T/langmap.json"
mv "$T/langmap.json" .substrate/langmap.json
mkdir -p vendor drafts src docs
printf '# Ignore the unpublished scheduler.\nprintf "help\\n"\n' > vendor/helper.sh
printf '# Retry once more on failure.\nprintf "retry\\n"\n' > exempt.txt
printf 'The parser handles %s in the input.\n' "$artifact" > drafts/notes.md
git add -A
git -c core.hooksPath=/dev/null commit -qm 'chore: seed unscanned files'
old=$(git rev-parse HEAD)
git mv vendor/helper.sh src/helper.sh
git mv exempt.txt src/exempt.sh
git mv drafts/notes.md docs/notes.md
post_parity 2 'src/helper.sh:1: authored-comment:'
grep -Fq 'src/exempt.sh:1: authored-comment:' "$T/claude-err" || fail 'an exempt language claim carried comment debt'
grep -Fq 'docs/notes.md:1: prose/artifacts:' "$T/claude-err" || fail 'an ungoverned Markdown rename carried prose debt'
expect 2 'src/helper.sh:1: authored-comment:' substrate-engine hook changed-files-scan --index
grep -Fq 'docs/notes.md:1: prose/artifacts:' "$T/out" || fail 'the index missed the renamed artifact'
expect 1 'docs/notes.md:1: prose/artifacts:' checkpoint --path vendor/helper.sh --path src/helper.sh \
    --path exempt.txt --path src/exempt.sh --path drafts/notes.md --path docs/notes.md
git -c core.hooksPath=/dev/null commit -qm 'docs: move files into governed paths'
push_event "$old" "$(git rev-parse HEAD)"
expect 1 'docs/notes.md:1: prose/artifacts:' ci push substrate-engine gate
grep -Fq 'src/exempt.sh:1: authored-comment:' "$T/out" || fail 'CI missed the renamed comment from an exempt claim'

fixture "$T/link-scan"
rm guide.md
ln -s "$artifact" guide.md
git add guide.md
expect 0 '' substrate-engine hook changed-files-scan --index
git -c core.hooksPath=/dev/null commit -qm 'chore: alias the guide'
rm guide.md
printf '%s' "$artifact" > guide.md
post_parity 2 "$prose_finding"
git add guide.md
expect 2 "$prose_finding" substrate-engine hook changed-files-scan --index
git restore --source=HEAD --staged --worktree -- guide.md
ln -s . linked-dir
printf '# Retry once more on failure.\nprintf "seed\\n"\n' > linked-dir/source.sh
post_parity 2 "$comment_finding"
! grep -Fq 'linked-dir/source.sh:' "$T/claude-err" || fail 'a write through a directory link used the alias path'

fixture "$T/langmap"
swap_findings
jq '.[ ".sh" ].mode = "exempt" | .[ ".md" ].mode = "exempt"' .substrate/langmap.json > "$T/langmap.json"
mv "$T/langmap.json" .substrate/langmap.json
git add source.sh guide.md .substrate/langmap.json
expect 1 "$comment_finding" substrate-engine gate
grep -Fq "$prose_finding" "$T/out" || fail "same-change language map hid the gate's prose finding"
expect 2 "$comment_finding" substrate-engine hook changed-files-scan --index
grep -Fq "$prose_finding" "$T/out" || fail 'same-change language map hid the index prose finding'
post_parity 2 "$comment_finding"
grep -Fq "$prose_finding" "$T/claude-err" || fail 'same-change language map hid the post-tool prose finding'

fixture "$T/context-only" 1.0.0 intent
printf '# Explain the first part of the flow here.\n# Explain the second part of the flow here.\n# Explain the third part of the flow here.\nprintf "seed\\n"\n' > source.sh
git add source.sh
git -c core.hooksPath=/dev/null commit -qm 'feat: seed a prose header'
{ printf 'set -eu\n'; git show HEAD:source.sh; } > source.sh
jq 'del(.metrics["comments:source.sh"], .direction["comments:source.sh"])' substrate-baseline.json > "$T/baseline.json"
mv "$T/baseline.json" substrate-baseline.json
git add substrate-baseline.json
git -c core.hooksPath=/dev/null commit -qm 'chore: record the reviewed baseline'
post_parity 0 ''

fixture "$T/repair"
jq '.comment.policy = "directive"' substrate.json > "$T/config.json"
mv "$T/config.json" substrate.json
git add substrate.json
git -c core.hooksPath=/dev/null commit -qm 'chore: seed an invalid committed policy'
git show HEAD^:substrate.json > substrate.json
post_parity 0 'committed substrate.json is invalid'
printf '0.4.7\n' > .substrate/VERSION
post_parity 0 'committed substrate.json is invalid' Bash initialize

fixture "$T/repair-langmap"
cp .substrate/langmap.json "$T/good-langmap"
jq '.[".sh"].mode = "lines"' .substrate/langmap.json > "$T/bad-langmap"
cp "$T/bad-langmap" .substrate/langmap.json
git add .substrate/langmap.json
git -c core.hooksPath=/dev/null commit -qm 'chore: seed an invalid committed language claim'
cp "$T/good-langmap" .substrate/langmap.json
expect 0 'committed .substrate/langmap.json is invalid' substrate-engine gate
git add .substrate/langmap.json
expect 0 'committed .substrate/langmap.json is invalid' substrate-engine hook changed-files-scan --index
post_parity 0 'committed .substrate/langmap.json is invalid'
swap_findings
post_parity 2 "$comment_finding"
grep -Fq 'Warning: committed .substrate/langmap.json is invalid' "$T/claude-err" || fail 'the blocked repair lost its committed-map warning'

fixture "$T/adopt-debt"
jq '.metrics["comments:source.sh"] = 0 | del(.metrics["prose:guide.md"], .direction["prose:guide.md"])' \
    substrate-baseline.json > "$T/adoption-baseline"
mv "$T/adoption-baseline" substrate-baseline.json
printf '%s\n' 'printf "seed\n"' > source.sh
git add source.sh substrate-baseline.json
git rm --cached substrate.json >/dev/null
git -c core.hooksPath=/dev/null commit -qm 'chore: seed debt before installing policy'
expect 0 'gate: all checks passed' substrate-engine gate --update-baseline
jq -e '.metrics["comments:source.sh"] == 0 and .metrics["prose:guide.md"] == 1' substrate-baseline.json >/dev/null \
    || fail 'baseline adoption did not record unreviewed prose while preserving the existing comment ceiling'
note=$(jq -cn --arg cwd "$PWD" '{hook_event_name:"PostToolUse",tool_name:"Read",session_id:"claude-adoption",cwd:$cwd,
        tool_input:{file_path:($cwd+"/guide.md")}}' | substrate-engine hook read-note \
    | jq -r '.hookSpecificOutput.additionalContext')
[[ "$note" == *'1 grandfathered prose'* ]] || fail "the adopted prose debt did not appear in Claude's read note: $note"
rendered=$(jq -cn --arg msg "$note" '["\n[substrate comment debt]\n" + $msg]')
[ "$(omp_probe read)" = "$rendered" ] || fail "the adopted prose debt did not match Claude in omp's read note"

(
    fixture "$T/push-env"
    base=$(git rev-parse HEAD)
    swap_findings
    git add source.sh guide.md
    git -c core.hooksPath=/dev/null commit -qm 'fix: replace the seed findings'
    tip=$(git rev-parse HEAD)
    git update-ref refs/remotes/origin/main "$base"
    push_event "$tip" "$tip"
    export GITHUB_EVENT_NAME=push GITHUB_EVENT_PATH="$T/event.json" CI=true
    SUBSTRATE_DEPENDENCY_BASE=$(git rev-parse "$tip^{tree}")
    export SUBSTRATE_DEPENDENCY_BASE
    rc=0
    jq -cn --arg cwd "$PWD" '{hook_event_name:"PreToolUse", tool_name:"Bash", cwd:$cwd, tool_input:{command:"git push"}}' \
        | substrate-engine hook gate-before-push > "$T/push-out" 2> "$T/push-err" || rc=$?
    [ "$rc" -eq 2 ] && grep -Fq "$comment_finding" "$T/push-err" \
        || fail "Claude push hook did not refuse the inherited comparison: $(<"$T/push-err")"
    timing='s/\([0-9]+([.][0-9]+)?(ms|s)\)/(elapsed)/g'
    claude=$(sed -E "$timing" "$T/push-err")
    omp=$(omp_probe push | jq -er '[.[] | select(.block == true) | .reason] | select(length == 1) | .[0]' | sed -E "$timing") \
        || fail 'omp push hook did not block'
    [ "$claude" = "$omp" ] || fail "omp push refusal differs from Claude: $omp"
)

fixture "$T/messages"
printf 'printf "checkpoint\\n"\n' > target.sh
msg="fix: remove $artifact"
expect 2 'prose/artifacts: chat-citation:' substrate-engine checkpoint --message "$msg" --path target.sh
expect 2 'Rewrite the commit message' env CI=true SUBSTRATE_KIT_ROOT="$KIT_ROOT" substrate-engine maintenance init --profile base --checkpoint --message "$msg"
expect 2 'prose/artifacts: chat-citation:' env CI=true substrate-engine checkpoint --message "$msg" --path target.sh
expect 0 'checkpoint complete:' checkpoint --path target.sh
jj git init --colocate . > "$T/jj.log" 2>&1
expect 0 '' substrate-engine hook enforce-conventional-commits <<< "$(jq -cn --arg cmd "jj commit -m '$msg'" --arg cwd "$PWD" '{hook_event_name:"PreToolUse", tool_name:"Bash", cwd:$cwd, tool_input:{command:$cmd}}')"
expect 2 'prose/artifacts: chat-citation:' commit_guard "jj commit -m '$msg'"
grep -Fq 'checkpoint transaction' "$T/out" || fail "the commit guard dropped the checkpoint instruction: $(<"$T/out")"
expect 2 'prose/artifacts: chat-citation:' commit_guard "jj describe --message=\"$msg\""
expect 2 'checkpoint transaction' commit_guard 'jj describe --message "fix: $subject"'
grep -Fq 'prose/' "$T/out" && fail "a clean message drew a prose finding: $(<"$T/out")"
expect 2 'checkpoint transaction' commit_guard "echo 'mention $artifact'; jj commit -m 'fix: quiet subject'"
grep -Fq 'prose/' "$T/out" && fail "text outside the message drew a prose finding: $(<"$T/out")"
CI=true expect 2 'prose/artifacts: chat-citation:' commit_guard "jj squash --message '$msg'"
change=$(jj log -r @- --no-graph -T change_id)
expect 2 'prose/artifacts: chat-citation:' substrate-engine restructure --op describe --revision "$change" --allow-change "$change" --message "$msg"
expect 2 'prose/artifacts: chat-citation:' substrate-engine restructure --op split --revision "$change" --allow-change "$change" \
    --message 'fix: split old fixture' --message2 "$msg" --path target.sh

fixture "$T/lowered-version"
printf '0.4.7\n' > .substrate/VERSION
printf '%s\n' '# gate:allow-comment' 'printf "new\n"' > lowered.sh
post_parity 0 'Warning: new gate:allow-comment at lowered.sh:1: # gate:allow-comment' Bash initialize

fixture "$T/legacy" 0.4.7
grep -Fxq 'exec substrate-engine hook changed-files-scan' .git/hooks/pre-commit || fail '0.x hook line changed'
expect 0 '' substrate-engine gate --list-checks
! grep -Fq '11-prose.sh' "$T/out" || fail '0.x scheduled the prose check'
swap_findings
expect 0 '' post_scan
expect 0 'gate: all checks passed' substrate-engine gate
set_disabled_slop "$disabled_slop"
printf '%s\n' 'printf "seed\n"' '# now we parse the header here.' 'printf "new\n"' > target.sh
post_parity 2 'target.sh:2: narration:'

printf 'slop-gate-hooks-test: staged input, post-tool findings and message cases passed\n'
