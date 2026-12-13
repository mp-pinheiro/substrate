set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source "$KIT_ROOT/test/lib/slop-gate-fixture.sh"
suite_begin slop-gate-hooks-test

post_scan() {
    jq -cn --arg cwd "$PWD" '{hook_event_name:"PostToolUse", tool_name:"Bash", cwd:$cwd, tool_input:{command:"sh render"}}' \
        | substrate-engine hook changed-files-scan
}

commit_guard() {
    jq -cn --arg cmd "$1" --arg cwd "$PWD" '{hook_event_name:"PreToolUse", tool_name:"Bash", cwd:$cwd, tool_input:{command:$cmd}}' \
        | substrate-engine hook enforce-conventional-commits
}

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
git show HEAD:guide.md | grep -Fxq 'A useful alternate description.' || fail 'the indexed wording did not land'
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
expect 0 'new gate:allow-comment at source.sh:1' post_scan
grep -Fq 'new gate:allow-prose at guide.md:1' "$T/out" || fail 'post-tool marker warning omitted the Markdown line'
expect 0 'gate: all checks passed' substrate-engine gate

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

fixture "$T/messages"
printf 'printf "checkpoint\\n"\n' > target.sh
msg="fix: remove $artifact"
expect 2 'prose/artifacts: chat-citation:' substrate-engine checkpoint --message "$msg" --path target.sh
expect 2 'Rewrite the commit message' env SUBSTRATE_KIT_ROOT="$KIT_ROOT" substrate-engine maintenance init --profile base --checkpoint --message "$msg"
expect 0 'checkpoint complete:' env CI=true substrate-engine checkpoint --message "$msg" --path target.sh
jj git init --colocate . > "$T/jj.log" 2>&1
expect 2 'prose/artifacts: chat-citation:' commit_guard "jj commit -m '$msg'"
expect 2 'prose/artifacts: chat-citation:' commit_guard "jj describe --message=\"$msg\""
expect 0 '' commit_guard 'jj describe --message "fix: $subject"'
expect 0 '' commit_guard "echo 'mention $artifact'; jj commit -m 'fix: quiet subject'"
CI=true expect 0 '' commit_guard "jj squash --message '$msg'"
change=$(jj log -r @- --no-graph -T change_id)
expect 2 'prose/artifacts: chat-citation:' substrate-engine restructure --op describe --revision "$change" --allow-change "$change" --message "$msg"
expect 2 'prose/artifacts: chat-citation:' substrate-engine restructure --op split --revision "$change" --allow-change "$change" \
    --message 'fix: split old fixture' --message2 "$msg" --path target.sh

fixture "$T/legacy" 0.4.7
grep -Fxq 'exec substrate-engine hook changed-files-scan' .git/hooks/pre-commit || fail '0.x hook line changed'
expect 0 '' substrate-engine gate --list-checks
! grep -Fq '11-prose.sh' "$T/out" || fail '0.x scheduled the prose check'
swap_findings
expect 0 '' post_scan
expect 0 'gate: all checks passed' substrate-engine gate

printf 'slop-gate-hooks-test: staged input, post-tool findings and message cases passed\n'
