#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin claude-checkouts-test

export HOME="$T/home" XDG_CONFIG_HOME="$T/config" GIT_CONFIG_GLOBAL=/dev/null
unset REPO_ROOT SUBSTRATE_DIR GIT_DIR GIT_WORK_TREE JJ_CONFIG CI
mkdir -p "$HOME/.claude/hooks" "$XDG_CONFIG_HOME" "$T/outside"
cp "$KIT_ROOT/core/substrate-launch.sh" "$HOME/.claude/hooks/"
jj config set --user user.name Substrate
jj config set --user user.email substrate@localhost
jj git init --colocate "$T/outside" >/dev/null 2>&1
engine=$(command -v substrate-engine)
engine_version=$("$engine" version)
engine_sha=$(sha256sum -- "$engine")
engine_sha=${engine_sha%% *}

claude() {
    local wire="$1" event="$2" tool="$3" hook="$4" cwd="$5" command="${6:-}" file="${7:-}"
    local settings="$main/.claude/settings.json" shell_command payload
    if [ "$wire" = user ]; then settings="$KIT_ROOT/core/claude-hooks-user.json"; fi
    shell_command=$(jq -er --arg event "$event" --arg tool "$tool" --arg hook "$hook" '
        .hooks[$event][] | select(.matcher == "*" or (.matcher | split("|") | index($tool)) != null)
        | .hooks[].command | select(contains($hook))' "$settings") || fail "missing $wire $event hook $hook"
    payload=$(jq -cn --arg event "$event" --arg tool "$tool" --arg session "$session" --arg cwd "$cwd" \
        --arg command "$command" --arg file "$file" --arg id "tool-$command" '
        {session_id:$session, hook_event_name:$event, tool_name:$tool, tool_use_id:$id, cwd:$cwd,
         stop_hook_active:false, tool_input:({command:$command} + (if $file == "" then {} else {file_path:$file} end))}')
    (cd "$main" && CLAUDE_PROJECT_DIR="$main" /usr/bin/bash -c "$shell_command" <<< "$payload")
}

expect() {
    local status="$1" text="$2" rc=0
    shift 2
    output=$("$@" 2>&1) || rc=$?
    [ "$rc" -eq "$status" ] || fail "$mode $kind $version: wanted exit $status from $*, got $rc: $output"
    [[ "$output" = *"$text"* ]] || fail "$mode $kind $version: missing '$text' from $*: $output"
}

seed() {
    cd "$main"
    git init -q -b main
    git config user.name Substrate
    git config user.email substrate@localhost
    git config core.hooksPath /dev/null
    printf '/.workspaces/\n' >> .git/info/exclude
    mkdir -p .substrate/checks.d .substrate/profiles/base .workspaces
    cp "$KIT_ROOT/profiles/base/profile.json" .substrate/profiles/base/
    printf '%s\n' "$version" > .substrate/VERSION
    jq -cn --arg version "$engine_version" '{source:"worktree",version:$version}' > .substrate/vendor.json
    jq -cn --arg version "$engine_version" --arg sha "$engine_sha" '{version:$version,binary_sha256:$sha}' > .substrate/engine.json
    printf '%s\n' '{"profiles":["base"],"unscanned":[".substrate/**"]}' > substrate.json
    printf '%s\n' '{".txt":{"profile":"base","mode":"exempt"},".json":{"profile":"base","mode":"exempt"}}' > .substrate/langmap.json
    printf '%s\n' '{"metrics":{},"direction":{}}' > substrate-baseline.json
    printf '%s\n' 'test ! -e "$REPO_ROOT/red.txt"' > .substrate/checks.d/70-no-red.sh
    printf '%s\n' '#!/usr/bin/env sh' 'test "${PWD##*/}" != green' > .substrate/push-gate.sh
    chmod +x .substrate/push-gate.sh
    if [ "$mode" = project ]; then
        mkdir -p .claude
        cp "$KIT_ROOT/core/claude-hooks.json" .claude/settings.json
    fi
    git add -A
    git commit -qm 'test: seed main checkout'
    git switch -qc workspace-base
    printf '%s\n' '{"profiles":["base"],"unscanned":[".substrate/**"],"protected_paths":["workspace-only.txt"]}' > substrate.json
    if [ "$mode" = user ]; then
        mkdir -p .claude
        cp "$KIT_ROOT/core/claude-hooks.json" .claude/settings.json
    fi
    git add -A
    git commit -qm 'test: seed workspace policy'
    git switch -q main
    if [ "$kind" = jj ]; then jj git init --colocate >/dev/null 2>&1; fi
    for name in green red; do
        if [ "$version" = 1.0.0 ]; then
            "$KIT_ROOT/bin/substrate" workspace new "$name" --from workspace-base > "$T/create.log" 2>&1 \
                || fail "create $kind $name workspace: $(cat "$T/create.log")"
        elif [ "$kind" = jj ]; then
            jj workspace add --name "$name" -r workspace-base -- "$main/.workspaces/$name" > "$T/create.log" 2>&1 \
                || fail "create 0.x jj workspace: $(cat "$T/create.log")"
        else
            git worktree add -q -b "$name" "$main/.workspaces/$name" workspace-base
        fi
    done
}

lifecycle_at() {
    local root="$1"
    shift
    (cd "$root" && substrate-engine hook agent-lifecycle "$@")
}

write_owned() {
    local root="$1" file="$2" command
    printf -v command 'printf "%%s\\n" owned > %q' "$file"
    expect 0 '' claude "$mode" PreToolUse Bash protect-command "$root" "$command"
    expect 0 '' claude "$mode" PreToolUse Bash 'agent-lifecycle' "$root" "$command"
    printf '%s\n' owned > "$root/$file"
    expect 0 '' claude "$mode" PostToolUse Bash 'agent-lifecycle' "$root" "$command"
}

main_revision() {
    if [ "$kind" = jj ]; then
        jj -R "$main" --ignore-working-copy log --no-graph -r 'main | @' -T 'commit_id ++ "\n"'
    else
        git -C "$main" rev-parse HEAD main
    fi
}

for mode in user project; do
    for kind in git jj; do
        for version in 0.4.7 1.0.0; do
            main="$T/$mode-$kind-$version checkout"
            green="$main/.workspaces/green"
            red="$main/.workspaces/red"
            session=claude-checkout
            mkdir -p "$main"
            seed
            before=$(main_revision)
            expect 0 'Substrate lifecycle active' claude "$mode" SessionStart '*' agent-lifecycle "$main"
            printf -v outside_commit 'cd %q && jj commit -m %q' "$T/outside" 'fix: outside'
            printf -v inside_commit 'cd .workspaces/green && %s commit -m %q' "$kind" 'fix: inside'
            expect 2 'checkpoint' claude "$mode" PreToolUse Bash protect-command "$main" "$inside_commit"
            if [ "$version" = 0.4.7 ]; then
                expect 2 'commits must use the Substrate checkpoint' claude "$mode" PreToolUse Bash protect-command "$main" "$outside_commit"
                expect 0 '' claude "$mode" PreToolUse Bash protect-command "$green" 'rm workspace-only.txt'
                expect 0 '' claude "$mode" PreToolUse Bash gate-before-push "$green" 'git push origin green'
                expect 0 '' claude "$mode" PreToolUse Write protect-paths "$green" '' workspace-only.txt
                write_owned "$green" owned.txt
                expect 2 'no ownership state' lifecycle_at "$green" status "$session"
                expect 2 '(cd <repo> && ./bin/substrate checkpoint --message <msg> --path <path>)' lifecycle_at "$main" verify "$session"
                expect 0 '' claude "$mode" Stop '*' agent-lifecycle "$main"
                [ -f "$green/owned.txt" ] && [ "$(main_revision)" = "$before" ] || fail '0.x Stop touched the workspace or trunk'
                continue
            fi

            expect 0 '' claude "$mode" PreToolUse Bash enforce-conventional-commits "$main" "cd '$T/outside' && jj commit"
            expect 0 '' claude "$mode" PreToolUse Bash protect-command "$main" "$outside_commit"
            expect 2 'workspace-only.txt' claude "$mode" PreToolUse Bash protect-command "$green" 'rm workspace-only.txt'
            expect 2 'workspace-only.txt' claude "$mode" PreToolUse Write protect-paths "$green" '' workspace-only.txt
            if [ "$kind" = jj ]; then
                expect 2 'push blocked' claude "$mode" PreToolUse Bash gate-before-push "$green" 'jj git push --bookmark green'
            else
                expect 2 'push blocked' claude "$mode" PreToolUse Bash gate-before-push "$green" 'git push origin green'
            fi
            if [ "$mode" = project ]; then
                expect 0 '' claude user PreToolUse Bash protect-command "$green" 'rm workspace-only.txt'
                [ -z "$output" ] || fail 'user launcher did not yield to the active project hook'
            fi

            write_owned "$green" owned.txt
            expect 0 'owned.txt' lifecycle_at "$green" status "$session"
            jq -e '.pendingOwned == ["owned.txt"]' <<< "$output" >/dev/null || fail 'workspace write was not owned'
            printf '%s\n' unauthorized > "$green/workspace-only.txt"
            expect 2 'workspace-only.txt' claude "$mode" PostToolUse Bash changed-files-scan "$green" 'touch workspace-only.txt'
            expect 2 'workspace-only.txt' claude "$mode" PostToolUseFailure Bash changed-files-scan "$green" 'touch workspace-only.txt; false'
            rm "$green/workspace-only.txt"
            mv "$green/.substrate/VERSION" "$T/kit-version"
            expect 2 '.substrate/VERSION' claude "$mode" PostToolUseFailure Bash changed-files-scan "$green" 'rm .substrate/VERSION; false'
            mv "$T/kit-version" "$green/.substrate/VERSION"

            if [ "$kind" = jj ]; then
                expect 2 "owned work in $green" claude "$mode" PreToolUse Bash protect-command "$main" 'jj new'
                [[ "$output" = *"substrate checkpoint --session $session --message"* ]] || fail "rail did not suggest a session checkpoint: $output"
                git -C "$main" worktree add -q -b plain-probe "$main/.workspaces/plain" workspace-base
                expect 2 "jj would change checkout $main" claude "$mode" PreToolUse Bash protect-command "$main/.workspaces/plain" 'jj new'
                printf -v override 'jj --repository=%q operation restore latest' "$main"
                expect 2 "owned work in $green" claude "$mode" PreToolUse Bash protect-command "$green" "$override"
                expect 2 "owned work in $green" claude "$mode" PreToolUse Bash protect-command "$main" 'jj workspace update-stale'
                expect 0 '' claude "$mode" PreToolUse Bash protect-command "$main" 'jj bookmark list'
                expect 0 '' claude "$mode" PreToolUse Bash protect-command "$green" 'jj new'
                printf -v override 'jj new -R %q' "$main"
                expect 2 "owned work in $green" claude "$mode" PreToolUse Bash protect-command "$green" "$override"
            fi

            write_owned "$red" red.txt
            if [ "$kind" = jj ]; then
                expect 0 '' claude "$mode" PreToolUse Bash protect-command "$green" 'jj rebase -d main'
            fi
            expect 2 "(cd '$green' && substrate checkpoint --session $session --message" lifecycle_at "$main" verify "$session"
            [[ "$output" = *"(cd '$red' && substrate checkpoint --session $session --message"* ]] || fail "refusal missed red checkout: $output"
            [[ "$output" != *'./bin/substrate'* ]] || fail "consumer checkpoint suggested the kit's bin path: $output"
            if [ "$mode" = user ] && [ "$kind" = git ]; then
                printf '0.4.7\n' > "$main/.substrate/VERSION"
            fi
            expect 2 'completion blocked' claude "$mode" Stop '*' agent-lifecycle "$main"
            if [ "$mode" = user ] && [ "$kind" = git ]; then
                printf '%s\n' "$version" > "$main/.substrate/VERSION"
            fi
            jq -e --arg red "$red" --arg green "$green" '
                .decision == "block" and (.reason | contains($red) and contains("red.txt") and contains("70-no-red.sh") and contains($green) and contains("auto-checkpoint"))' \
                <<< "$output" >/dev/null || fail "Stop missed a checkout or gate result: $output"
            if [ "$kind" = jj ]; then
                committed=$(cd "$green" && jj file show -r green -- owned.txt)
            else
                committed=$(git -C "$green" show HEAD:owned.txt)
            fi
            [ "$committed" = owned ] && [ -f "$red/red.txt" ] && [ "$(main_revision)" = "$before" ] \
                || fail 'Stop did not commit green independently of the red workspace and trunk'
            expect 0 'pendingOwned' lifecycle_at "$red" status "$session"
            jq -e '.pendingOwned == ["red.txt"]' <<< "$output" >/dev/null || fail 'failed Stop lost the red workspace ownership'
            if [ "$kind" = jj ]; then
                bookmark_before=$(cd "$green" && jj --ignore-working-copy log -r green --no-graph -T commit_id)
                (cd "$green" && jj new 'parents(green)' > "$T/jj.log" 2>&1)
                session=claude-bookmark-warning
                expect 0 'Substrate lifecycle active' claude "$mode" SessionStart '*' agent-lifecycle "$main"
                write_owned "$green" sideways.txt
                expect 0 'auto-checkpoint' claude "$mode" Stop '*' agent-lifecycle "$main"
                checkpoint_commit=$(cd "$green" && jj --ignore-working-copy log -r @- --no-graph -T commit_id)
                [ "$(cd "$green" && jj --ignore-working-copy log -r green --no-graph -T commit_id)" = "$bookmark_before" ] ||
                    fail 'Claude Stop moved the sideways bookmark'
                publication="checkpoint left publication bookmark \"green\" at $bookmark_before; run jj bookmark set green -r $checkpoint_commit --allow-backwards to publish this checkpoint"
                jq -e --arg warning "$publication" '.systemMessage | split("\n") | index($warning) != null' <<< "$output" > /dev/null ||
                    fail "Claude Stop omitted the bookmark warning: $output"
                [ "$(cd "$green" && jj file show -r @- -- sideways.txt)" = owned ] || fail 'Claude Stop lost sideways owned work'
            fi
        done
    done
done
printf '%s\n' 'claude-checkouts-test: Claude hook routing, workspace ownership, Stop, and 0.x compatibility'
