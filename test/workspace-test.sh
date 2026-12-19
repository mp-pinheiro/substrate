#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin workspace-test
source "$KIT_ROOT/core/status.sh"
source "$KIT_ROOT/core/install-lib.sh"
export HOME="$T/home" XDG_CONFIG_HOME="$T/home/config" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export JJ_USER=substrate JJ_EMAIL=substrate@localhost
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST GIT_DIR GIT_WORK_TREE JJ_CONFIG
mkdir -p "$XDG_CONFIG_HOME"
engine="${SUBSTRATE_ENGINE_BIN:?workspace-test requires a candidate engine}"
engine_version=$("$engine" version)
engine_sha=$(sha256sum "$engine" | cut -d ' ' -f 1)
substrate() { /usr/bin/bash "$KIT_ROOT/bin/substrate" "$@"; }

seed() {
    local dir="$1" backend="$2" kit="$3" root="$4" branch="${5:-main}"
    mkdir -p "$dir/.substrate/checks.d" "$dir/.substrate/profiles/base" "$dir/src"
    cd "$dir"
    git init -qb "$branch"
    git config user.name substrate
    git config user.email substrate@localhost
    git config core.hooksPath /dev/null
    printf '%s\n' "$kit" > .substrate/VERSION
    jq -n --arg v "$engine_version" '{source:"worktree",version:$v}' > .substrate/vendor.json
    jq -n --arg v "$engine_version" --arg sha "$engine_sha" '{version:$v,binary_sha256:$sha}' > .substrate/engine.json
    printf '{}\n' > .substrate/langmap.json
    if [ "$backend" = jj ] && [ "$kit" = 1.0.0 ]; then
        cp "$KIT_ROOT"/core/{engine-shim,gated-push,push-gate,receipt-lib,status}.sh .substrate/
    fi
    cp "$KIT_ROOT/profiles/base/profile.json" .substrate/profiles/base/
    printf '%s\n' 'printf "%s\n" '\''{"name":"probe","value":1,"dir":"lo"}'\'' > "$METRICS"' > .substrate/checks.d/80-workspace.sh
    jq -n --arg root "$root" '{profiles:["base"],unscanned:["*","**/*"]} + (if $root == "" then {} else {workspaces:{root:$root}} end)' > substrate.json
    printf 'seeded content\n' > src/seed.txt
    install_hooks_config > "$T/install.log"
    git add -A
    git commit -qm 'test: seed workspace fixture'
    "$engine" gate --update-baseline > "$T/gate.log" 2>&1 || fail "seed gate: $(cat "$T/gate.log")"
    git add substrate-baseline.json
    git commit -qm 'test: establish fixture baseline'
    if [ "$backend" = jj ]; then
        jj git init --colocate > "$T/jj.log" 2>&1 || fail "jj init: $(cat "$T/jj.log")"
        jj config set --repo experimental-advance-branches.enabled-branches "[\"$branch\"]"
    fi
}

expect() {
    local want="$1" text="$2" rc=0
    shift 2
    "$@" > "$T/out" 2> "$T/err" || rc=$?
    [ "$rc" = "$want" ] && grep -Fq -- "$text" "$T/out" "$T/err" \
        || fail "expected exit $want and $text, got $rc: $(cat "$T/out" "$T/err")"
}

version_tool() {
    local bin="$1" version="$2" dir="$T/$1-version"
    mkdir -p "$dir"
    printf '#!/usr/bin/bash\nif [ "$#" = 1 ] && [ "$1" = --version ]; then\n    printf "%%s\\n" %q\n    exit 0\nfi\nexec %q "$@"\n' \
        "$version" "$(command -v "$bin")" > "$dir/$bin"
    chmod +x "$dir/$bin"
}

checkpoint() {
    "$engine" checkpoint --message 'fix: checkpoint workspace edits' --json "$@" > "$T/receipt.log" 2>&1 \
        || fail "checkpoint: $(cat "$T/receipt.log")"
}

assert_publication() {
    jq -eRn --arg bookmark "$1" '[inputs|fromjson?|objects|select(.source=="checkpoint")]|last|(.publicationBookmark // "")==$bookmark' \
        < "$T/receipt.log" > /dev/null || fail "wrong receipt publication: $(cat "$T/receipt.log")"
}

branch_tip() {
    if [ "$1" = jj ]; then jj --ignore-working-copy log -r "bookmarks(exact:\"$2\")" --no-graph -T commit_id; else git rev-parse "refs/heads/$2"; fi
}

has_branch() {
    if [ "$1" = jj ]; then
        [ -n "$(jj --ignore-working-copy bookmark list -T 'if(!remote && present, name ++ "\n")' "exact:$2" 2> /dev/null)" ]
    else
        git show-ref --verify --quiet "refs/heads/$2"
    fi
}

trunk() {
    branch_tip "$1" main
}

tip() {
    if [ "$1" = jj ]; then jj --ignore-working-copy log -r @- --no-graph -T commit_id; else git rev-parse HEAD; fi
}

push_lane() {
    if [ "$1" = jj ]; then
        jj git push --bookmark "$2" > "$T/push.log" 2>&1 || fail "jj push: $(cat "$T/push.log")"
    else
        git push -qu origin "$2" > "$T/push.log" 2>&1 || fail "git push: $(cat "$T/push.log")"
    fi
}

observe() {
    jq -nc --arg session "$1" --arg event "$2" --arg cwd "$PWD" \
        '{session_id:$session,hook_event_name:$event,tool_name:"Bash",tool_use_id:"fixture-write",cwd:$cwd,tool_input:{command:"printf owned > src/lane.txt"}}' \
        | "$engine" hook agent-lifecycle observe > "$T/observe.log" 2>&1 || fail "observe: $(cat "$T/observe.log")"
}

hook() {
    local command
    command=$(jq -er --arg event "$1" '.hooks[$event][].hooks[].command | select(startswith("substrate-engine workspace "))' "$2")
    (cd "$T" && /usr/bin/bash -c "$command" <<< "$3")
}

without_jj="$T/without-jj"
jj_needed='jj workspaces require jj 0.47.1 or later on PATH'
mkdir -p "$without_jj"
for tool in cat git grep jq; do
    ln -s "$(command -v "$tool")" "$without_jj/$tool"
done
ln -s "$engine" "$without_jj/substrate-engine"

for backend in jj git; do
    repo="$T/$backend-v1"
    root=.workspaces
    [ "$backend" != git ] || root='dev/lanes [local]'
    configured="${root/#.workspaces/}"
    seed "$repo" "$backend" 1.0.0 "$configured"
    start=$(trunk "$backend")
    origin="$T/$backend-upstream.git"
    git init -q --bare -b main "$origin"
    git remote add origin "$origin"
    git push -qu origin main
    if [ "$backend" = jj ]; then
        jj git fetch > "$T/jj.log" 2>&1
        jj bookmark track main@origin > "$T/jj.log" 2>&1
        main_wc=$(jj --ignore-working-copy log -r @ --no-graph -T commit_id)
        version_tool jj 'jj 0.46.0'
        version_tool git 'git version 2.41.0'
        PATH="$T/jj-version:$PATH" expect 1 'jj workspaces require jj 0.47.1 or later; found "jj 0.46.0"' substrate workspace new old-jj
        PATH="$T/git-version:$PATH" expect 1 'colocated jj workspaces require git 2.42.0 or later; found "git version 2.41.0"' substrate workspace new old-git
        PATH="$without_jj" expect 1 "$jj_needed" "$engine" workspace new without-jj
        no_jj_event=$(jq -nc --arg cwd "$repo/src" '{hook_event_name:"WorktreeCreate",cwd:$cwd,name:"without-jj-hook"}')
        PATH="$without_jj" expect 1 "$jj_needed" hook WorktreeCreate "$repo/.claude/settings.json" "$no_jj_event"
        git worktree add -q --detach "$T/git-only-child" main
        (cd "$T/git-only-child" && PATH="$without_jj" expect 1 "$jj_needed" "$engine" workspace new without-jj-primary)
        git worktree remove "$T/git-only-child"
        [ ! -e .workspaces ] || fail 'version refusal created the workspace directory'
        jj config set --repo git.colocate false
        git worktree add -q --detach "$T/git-child" main
        (
            cd "$T/git-child"
            child=$(substrate workspace new from-git-child --from main)
            [ "$child" = "$repo/.workspaces/from-git-child" ] && [ -f "$child/.jj/repo" ] && [ -f "$child/.git" ] \
                || fail 'Git worktree did not use its primary jj repository for creation'
            ! git show-ref --verify --quiet refs/heads/from-git-child || fail 'jj workspace creation made a Git branch'
            substrate workspace 'done' from-git-child > /dev/null
        )
        git worktree remove "$T/git-child"
        plain=$(substrate workspace new plain --from main)
        [ "$plain" = "$repo/.workspaces/plain" ] || fail 'wrong default workspace root'
        (cd "$plain" && printf 'plain edit\n' > src/plain.txt && jj commit -m 'fix: plain workspace commit' > "$T/jj.log" 2>&1)
        [ "$(trunk jj)" = "$start" ] || fail 'plain jj commit advanced main'
        [ "$(jj --ignore-working-copy log -r @ --no-graph -T commit_id)" = "$main_wc" ] || fail 'plain jj commit moved primary @'
        [ "$(git -C "$plain" rev-parse --git-common-dir)" = "$repo/.git" ] || fail 'jj workspace is not a colocated worktree with git.colocate=false'
        (cd "$plain" && PATH="$without_jj" expect 1 "$jj_needed" "$engine" workspace bookmark without-jj-bookmark)
        ! git show-ref --verify --quiet refs/heads/without-jj-bookmark || fail 'missing jj created a Git publication branch'
        (cd "$plain" && jj bookmark set plain -r @- > "$T/jj.log" 2>&1 && push_lane jj plain)
        substrate workspace 'done' plain > /dev/null
    fi

    (cd src && substrate workspace new lane --from main --json) > "$T/new.json"
    path="$repo/$root/lane"
    jq -e --arg path "$path" --arg base "$start" '.=={path:$path,name:"lane",bookmark:"lane",base:$base}' "$T/new.json" > /dev/null || fail 'workspace did not report the created path and base'
    key=$(printf '%s' "$path" | sha256sum | cut -c1-16)
    state="$repo/.git/substrate/checkouts/$key"
    ledger="$repo/.git/substrate/agent-sessions/$key"
    jq -e --arg path "$path" '.path==$path and .bookmark=="lane" and .trunk==false and (.createdAt|endswith("Z"))' "$state/checkout.json" > /dev/null || fail 'missing workspace registration'
    git check-ignore -q -- "$root/lane" || fail 'workspace root is not excluded'
    git check-ignore -q -- "${root}/literal-probe" || fail 'configured workspace root glob characters were not escaped'
    if [ "$backend" = jj ]; then
        ! (cd "$path" && jj --ignore-working-copy log -r lane -n1 -T commit_id > "$T/jj.log" 2>&1) || fail 'jj bookmark was created before checkpoint'
    fi

    cd "$path"
    session="owned-$backend"
    jq -nc --arg session "$session" --arg cwd "$path" '{session_id:$session,cwd:$cwd}' | "$engine" hook agent-lifecycle start > /dev/null
    observe "$session" PreToolUse
    printf 'owned\n' > src/lane.txt
    observe "$session" PostToolUse
    substrate workspace list --json | jq -e --arg session "$session" '[.[]|select(.name=="lane")]|first|.sessions==[$session] and .ahead==0 and .behind==0 and .stale==false' > /dev/null \
        || fail 'list missed pending workspace ownership'
    expect 1 'pending owned work' substrate workspace 'done' lane
    [ -f src/lane.txt ] || fail 'done deleted a pending owned file'
    checkpoint --session "$session"
    assert_publication lane
    lane_tip=$(tip "$backend")
    if [ "$backend" = jj ]; then
        [ "$(jj --ignore-working-copy log -r lane --no-graph -T commit_id)" = "$lane_tip" ] || fail 'checkpoint did not create the lane bookmark at its commit'
        [ "$(cd "$repo" && jj --ignore-working-copy log -r @ --no-graph -T commit_id)" = "$main_wc" ] || fail 'checkpoint moved primary @'
    fi
    [ "$(trunk "$backend")" = "$start" ] || fail 'workspace checkpoint moved main'
    [ -f "$state/gate-receipt.json" ] && [ -f "$ledger/$session.json" ] || fail 'checkpoint state is not isolated to the workspace'
    expect 1 'unpushed commits (1)' substrate workspace 'done' lane

    cd "$repo"
    printf 'new trunk content\n' > src/trunk.txt
    checkpoint --path src/trunk.txt
    if [ "$backend" = jj ]; then assert_publication main; fi
    new_trunk=$(trunk "$backend")
    [ "$start" != "$new_trunk" ] || fail 'checkpoint in primary checkout did not advance main'
    push_lane "$backend" main
    git --git-dir="$origin" update-ref refs/heads/fetched-by-sync "$new_trunk"
    substrate workspace list --json | jq -e '[.[]|select(.name=="lane")]|first|.ahead==1 and .behind==1 and .unpushed==1 and .sessions==[]' > /dev/null \
        || fail 'list reported the wrong divergence'
    (cd "$path" && substrate workspace sync --json) > "$T/sync.json" 2> "$T/sync.err" || fail "sync: $(cat "$T/sync.json" "$T/sync.err")"
    jq -e '.status=="green" and .onto=="main" and (.output|contains("substrate gate"))' "$T/sync.json" > /dev/null || fail 'sync did not report a passing gate'
    [ -f "$path/src/trunk.txt" ] && [ -f "$path/src/lane.txt" ] || fail 'rebased lane lost files'
    if [ "$backend" = jj ]; then
        [ "$(jj --ignore-working-copy log -r fetched-by-sync@origin --no-graph -T commit_id)" = "$new_trunk" ] || fail 'jj sync skipped remote fetch'
        [ "$(cd "$path" && jj --ignore-working-copy log -r @-- --no-graph -T commit_id)" = "$new_trunk" ] || fail 'jj sync used the wrong parent'
    else
        [ "$(git rev-parse refs/remotes/origin/fetched-by-sync)" = "$new_trunk" ] || fail 'git sync skipped remote fetch'
        [ "$(git -C "$path" rev-parse HEAD^)" = "$new_trunk" ] || fail 'git sync used the wrong parent'
    fi
    (cd "$path" && substrate workspace sync --onto "$start" --json) > "$T/sync.json" 2> "$T/sync.err" || fail "sync --onto: $(cat "$T/sync.json" "$T/sync.err")"
    jq -e --arg rev "$start" '.status=="green" and .onto==$rev' "$T/sync.json" > /dev/null || fail 'sync did not report --onto'
    [ -f "$path/src/lane.txt" ] && [ ! -e "$path/src/trunk.txt" ] || fail 'sync did not rebase onto the requested revision'
    (cd "$path" && substrate workspace sync > "$T/sync.log" 2>&1) || fail "restore sync: $(cat "$T/sync.log")"
    (cd "$path" && push_lane "$backend" lane)
    substrate workspace 'done' lane --json | jq -e --arg path "$path" '.path==$path' > /dev/null
    [ ! -e "$path" ] && [ ! -e "$state" ] && [ ! -e "$ledger" ] || fail 'done retained workspace state'
    [ -f "$repo/.git/substrate/gate-receipt.json" ] || fail 'done deleted the primary receipt'

    manual="$T/$backend-manual"
    if [ "$backend" = jj ]; then
        jj workspace add --no-colocate --name handmade -r main "$manual" > "$T/jj.log" 2>&1
    else
        git worktree add -b handmade "$manual" main > "$T/git.log" 2>&1
    fi
    cd "$manual"
    if [ "$backend" = jj ]; then
        PATH="$T/jj-version:$PATH" expect 1 'jj workspaces require jj 0.47.1 or later; found "jj 0.46.0"' substrate workspace bookmark stacked/lane
        PATH="$T/git-version:$PATH" expect 1 'colocated jj workspaces require git 2.42.0 or later; found "git version 2.41.0"' substrate workspace list
        [ ! -e .git ] || fail 'outside workspace fixture is colocated'
        outside_child=$(substrate workspace new from-outside --from main)
        [ "$outside_child" = "$repo/.workspaces/from-outside" ] && [ -f "$outside_child/.git" ] \
            || fail 'outside jj workspace did not create a colocated workspace in the primary checkout'
        substrate workspace list --json | jq -e --arg path "$outside_child" 'any(.[]; .path == $path)' > /dev/null \
            || fail 'outside workspace did not see the primary registry'
        substrate workspace 'done' from-outside > /dev/null
        [ ! -e "$outside_child" ] || fail 'new workspace was not registered in the primary checkout'
    fi
    printf 'pending manual edit\n' > src/manual.txt
    expect 2 'substrate workspace bookmark <name>' "$engine" checkpoint --message 'fix: manual checkout' --path src/manual.txt --json
    [ "$(trunk "$backend")" = "$new_trunk" ] || fail 'unregistered secondary checkout moved main'
    if [ "$backend" = jj ]; then
        substrate workspace bookmark stacked/lane > /dev/null
        [ "$(substrate workspace publication-bookmark)" = stacked/lane ] || fail 'outside workspace could not read its publication bookmark'
        manual_key=$(printf '%s' "$manual" | sha256sum | cut -c1-16)
        outside_state="$repo/.jj/substrate/checkouts/$manual_key"
        mkdir -p "$outside_state"
        mv "$repo/.git/substrate/checkouts/$manual_key/checkout.json" "$outside_state/checkout.json"
        (
            cd "$repo"
            expect 1 "stacked/lane is already the publication bookmark for $manual" substrate workspace new duplicate --bookmark stacked/lane --from main
            substrate workspace list --json | jq -e --arg path "$manual" 'any(.[]; .path == $path and .bookmark == "stacked/lane")' > /dev/null \
                || fail 'primary did not list the adopted outside workspace'
        )
        [ ! -e "$outside_state/checkout.json" ] || fail 'legacy outside registry record was retained'
    else
        (cd "$repo" && substrate workspace bookmark stacked/lane --checkout "$manual") > /dev/null
    fi
    checkpoint --path src/manual.txt
    assert_publication stacked/lane
    if [ "$backend" = jj ]; then
        jq 'del(.publicationBookmark)' "$outside_state/gate-receipt.json" > "$T/push-receipt"
        mv "$T/push-receipt" "$outside_state/gate-receipt.json"
        /usr/bin/bash .substrate/gated-push.sh > "$T/push.log" 2>&1 || fail "outside guarded push: $(cat "$T/push.log")"
        [ "$(git --git-dir="$origin" rev-parse refs/heads/stacked/lane)" = "$(tip jj)" ] \
            || fail 'guarded push did not publish the bookmark in the primary registry'
    fi
    substrate workspace bookmark stacked/next > /dev/null
    printf 'next stack edit\n' > src/next.txt
    checkpoint --path src/next.txt
    assert_publication stacked/next
    [ "$(trunk "$backend")" = "$new_trunk" ] || fail 'stacked publication moved main'
    if [ "$backend" = jj ]; then
        ! jj --ignore-working-copy file show -r stacked/lane src/next.txt > "$T/err" 2>&1 || fail 'starting a new stacked PR moved its previous bookmark'
    else
        ! git show refs/heads/stacked/lane:src/next.txt > "$T/err" 2>&1 || fail 'starting a new stacked PR moved its previous branch'
    fi

    cd "$repo"
    seed "$T/$backend-v0" "$backend" 0.4.7 ''
    jq -e '.hooks|has("WorktreeCreate") or has("WorktreeRemove")|not' .claude/settings.json > /dev/null || fail '0.x project installed workspace hooks'
    expect 2 'workspace commands require a 1.x kit' substrate workspace new lane
    expect 2 'workspace commands require a 1.x kit' substrate workspace list
    if [ "$backend" = jj ]; then
        PATH="$without_jj" expect 2 'workspace commands require a 1.x kit' "$engine" workspace new lane
    fi
    start=$(trunk "$backend")
    manual="$T/$backend-v0-manual"
    if [ "$backend" = jj ]; then
        jj workspace add -r main "$manual" > "$T/jj.log" 2>&1
        (cd "$manual" && jj config set --workspace experimental-advance-branches.enabled-branches '[]')
    else
        git worktree add -b old "$manual" main > "$T/git.log" 2>&1
    fi
    cd "$manual"
    printf 'legacy workspace edit\n' > src/legacy.txt
    checkpoint --path src/legacy.txt
    if [ "$backend" = jj ]; then
        assert_publication main
        [ "$(trunk jj)" != "$start" ] || fail '0.x jj workspace publication changed'
    else
        assert_publication ''
        [ "$(trunk git)" = "$start" ] || fail '0.x git publication changed'
    fi
done

lane_commit() {
    printf 'lane commit\n' > src/lane-commit.txt
    if [ "$1" = jj ]; then
        jj commit -m 'test: lane commit' > "$T/jj.log" 2>&1 || fail "jj commit: $(cat "$T/jj.log")"
        jj bookmark set "$2" -r @- > "$T/jj.log" 2>&1 || fail "jj bookmark set: $(cat "$T/jj.log")"
    else
        git add src/lane-commit.txt
        git commit -qm 'test: lane commit'
    fi
}

default_branch_case() {
    local backend="$1" start wip new_trunk path repo origin
    repo="$T/$backend-work"
    origin="$T/$backend-work-upstream.git"
    seed "$repo" "$backend" 1.0.0 '' work
    git init -q --bare -b work "$origin"
    git remote add origin "$origin"
    git push -qu origin work
    git remote set-head origin work
    [ "$(git symbolic-ref refs/remotes/origin/HEAD)" = refs/remotes/origin/work ] || fail 'fixture did not record origin/HEAD'
    if [ "$backend" = jj ]; then
        jj git fetch > "$T/jj.log" 2>&1
        jj bookmark track work@origin > "$T/jj.log" 2>&1
    fi
    start=$(branch_tip "$backend" work)
    ! has_branch "$backend" main && ! has_branch "$backend" master || fail 'fixture has a conventional trunk'

    if [ "$backend" = jj ]; then
        jj --config experimental-advance-branches.enabled-branches='[]' commit -m 'test: distinct tip' > "$T/jj.log" 2>&1
        wip=$(tip jj)
    else
        git switch -qc wip
        printf 'wip\n' > src/wip.txt
        git add src/wip.txt
        git commit -qm 'test: distinct tip'
        wip=$(git rev-parse HEAD)
    fi
    [ "$wip" != "$start" ] || fail 'fixture tip did not diverge from the default branch'
    (cd src && substrate workspace new from-head --from HEAD --json) > "$T/new.json" || fail "new --from HEAD: $(cat "$T/new.json")"
    jq -e --arg base "$wip" '.base==$base and .bookmark=="from-head"' "$T/new.json" > /dev/null || fail 'explicit --from HEAD did not use the checkout tip'
    substrate workspace 'done' from-head > /dev/null
    if [ "$backend" = jj ]; then
        jj abandon @- > "$T/jj.log" 2>&1 || fail "jj abandon: $(cat "$T/jj.log")"
    else
        git switch -q work
        git branch -qD wip
    fi
    ! has_branch "$backend" main && ! has_branch "$backend" master || fail 'workspace creation made a conventional trunk'

    path=$(substrate workspace new topic --json | jq -er .path)
    for hijack in main master work; do
        expect 1 'cannot be a workspace publication bookmark' substrate workspace new "claim-$hijack" --bookmark "$hijack"
    done
    expect 1 'cannot be a workspace publication bookmark' substrate workspace new main
    (cd "$path" && expect 1 'cannot be a workspace publication bookmark' substrate workspace bookmark main)
    (cd "$path" && expect 1 'cannot be a workspace publication bookmark' substrate workspace bookmark work)
    [ "$("$engine" workspace default-branch)" = work ] && ! has_branch "$backend" main && ! has_branch "$backend" master \
        || fail 'a refused lane changed the default branch'
    jq -e --arg base "$start" '.base==$base' <<< "$(substrate workspace list --json | jq -c '.[]|select(.name=="topic")')" > /dev/null || fail 'omitted base did not use the default branch'
    printf 'default branch content\n' > src/trunk.txt
    checkpoint --path src/trunk.txt
    if [ "$backend" = jj ]; then assert_publication work; fi
    new_trunk=$(branch_tip "$backend" work)
    [ "$new_trunk" != "$start" ] || fail 'checkpoint did not advance the default branch'
    push_lane "$backend" work
    ! has_branch "$backend" main && ! has_branch "$backend" master || fail 'checkpoint made a conventional trunk'
    substrate workspace list --json | jq -e '[.[]|select(.name=="topic")]|first|.ahead==0 and .behind==1 and .unpushed==0' > /dev/null \
        || fail 'list did not measure the lane against the default branch'
    (cd "$path" && substrate workspace sync --json) > "$T/sync.json" 2> "$T/sync.err" || fail "sync: $(cat "$T/sync.json" "$T/sync.err")"
    jq -e '.status=="green" and .onto=="work"' "$T/sync.json" > /dev/null || fail 'default sync did not report the default branch'
    [ "$(cd "$path" && tip "$backend")" = "$new_trunk" ] || fail 'default sync did not rebase onto the default branch'
    (cd "$path" && substrate workspace sync --onto "$start" --json) > "$T/sync.json" 2> "$T/sync.err" || fail "sync --onto: $(cat "$T/sync.json" "$T/sync.err")"
    jq -e --arg rev "$start" '.status=="green" and .onto==$rev' "$T/sync.json" > /dev/null || fail 'explicit sync target was not reported'
    [ "$(cd "$path" && tip "$backend")" = "$start" ] || fail 'explicit sync target was ignored'
    [ "$(branch_tip "$backend" work)" = "$new_trunk" ] || fail 'sync moved the default branch'

    (cd "$path" && lane_commit "$backend" topic)
    substrate workspace list --json | jq -e '[.[]|select(.name=="topic")]|first|.unpushed==1' > /dev/null || fail 'list missed an unpushed lane commit'
    expect 1 'unpushed commits (1)' substrate workspace 'done' topic
    printf 'draft\n' > "$path/src/draft.txt"
    expect 1 'uncommitted changes' substrate workspace 'done' topic
    rm "$path/src/draft.txt"
    (cd "$path" && push_lane "$backend" topic)
    substrate workspace 'done' topic > /dev/null
    [ ! -e "$path" ] || fail 'done kept a published lane'

    if [ "$backend" = git ]; then
        git switch -q --detach
        path=$(substrate workspace new holder --json | jq -er .path)
        git branch -q main "$start"
        (cd "$path" && substrate workspace bookmark work > /dev/null)
        jq -e '.trunk==false' "$repo/.git/substrate/checkouts/$(printf '%s' "$path" | sha256sum | cut -c1-16)/checkout.json" > /dev/null \
            || fail 'lane recorded the default branch as its trunk while main existed'
        git branch -qD main
        [ "$(git -C "$path" branch --show-current)" = work ] || fail 'lane did not adopt the default branch'
        git -C "$path" -c user.name=substrate -c user.email=substrate@localhost commit -q --allow-empty -m 'test: unpublished default-branch commit'
        unpublished=$(git -C "$path" rev-parse HEAD)
        (cd "$path" && expect 1 'default branch' substrate workspace sync --onto origin/work)
        [ "$(git rev-parse refs/heads/work)" = "$unpublished" ] && [ "$(git -C "$path" rev-parse HEAD)" = "$unpublished" ] \
            || fail 'sync reset the checked-out default branch and lost an unpublished commit'
        expect 1 'unpushed commits (1)' substrate workspace 'done' holder
        (cd "$path" && git push -q origin work)
        substrate workspace 'done' holder > /dev/null
        git switch -q work
        new_trunk=$unpublished
    fi

    if [ "$backend" = jj ]; then jj bookmark create main -r "$start" > "$T/jj.log" 2>&1; else git branch -q main "$start"; fi
    path=$(substrate workspace new compete --json | jq -er .path)
    jq -e --arg base "$start" '.base==$base' <<< "$(substrate workspace list --json | jq -c '.[]|select(.name=="compete")')" > /dev/null || fail 'local main did not take precedence'
    substrate workspace 'done' compete > /dev/null
    substrate workspace new master-lane --bookmark master > /dev/null || fail 'master was refused as a lane bookmark beside a local main'
    substrate workspace 'done' master-lane > /dev/null
    if [ "$backend" = jj ]; then jj bookmark forget master > "$T/jj.log" 2>&1 || true; else git branch -qD master; fi
    ! has_branch "$backend" master || fail 'fixture kept the master lane bookmark'
    if [ "$backend" = jj ]; then jj bookmark forget main > "$T/jj.log" 2>&1; else git branch -qD main; fi
    ! has_branch "$backend" main || fail 'fixture kept the competing main'

    git symbolic-ref --delete refs/remotes/origin/HEAD
    expect 1 'no local main or master to use as trunk' substrate workspace new unresolved
    path=$(substrate workspace new unresolved --from HEAD --json | jq -er .path)
    expect 1 'no local main or master to use as trunk' substrate workspace 'done' unresolved
    [ -d "$path" ] || fail 'done removed a workspace without a trunk'
    git remote set-head origin work
    substrate workspace 'done' unresolved > /dev/null
    ! has_branch "$backend" main && ! has_branch "$backend" master || fail 'absent-default handling made a conventional trunk'

    if [ "$backend" = jj ]; then
        jj bookmark delete work > "$T/jj.log" 2>&1
    else
        git switch -q --detach
        git branch -qD work
    fi
    expect 1 'no local main or master to use as trunk' substrate workspace new remote-only
    path=$(substrate workspace new remote-only --from HEAD --json | jq -er .path)
    [ -d "$path" ] || fail 'explicit base was refused for a remote-only default'
    ! has_branch "$backend" main && ! has_branch "$backend" master && ! has_branch "$backend" work || fail 'remote-only default was materialized'
}

master_trunk_case() {
    local backend="$1"
    seed "$T/$backend-master" "$backend" 1.0.0 '' master
    expect 1 'it would become the repository trunk' substrate workspace new main
    expect 1 'it would become the repository trunk' substrate workspace new claim-main --bookmark main
    [ "$("$engine" workspace default-branch)" = master ] && ! has_branch "$backend" main \
        || fail 'a refused main lane changed the master default branch'
}

for backend in jj git; do
    (default_branch_case "$backend")
    (master_trunk_case "$backend")
done

noncolocated="$T/jj-noncolocated-v1"
mkdir -p "$noncolocated/.substrate"
(
    cd "$noncolocated"
    jj git init --no-colocate > "$T/jj.log" 2>&1
    printf '1.0.0\n' > .substrate/VERSION
    jj describe -m 'test: seed non-colocated version gate' > "$T/jj.log" 2>&1
    jj bookmark create main -r @ > "$T/jj.log" 2>&1
    jj new > "$T/jj.log" 2>&1
    version_tool jj 'jj 0.45.0'
    PATH="$T/jj-version:$PATH" expect 1 'jj workspaces require jj 0.47.1 or later; found "jj 0.45.0"' substrate workspace new old-jj
    [ ! -e .workspaces ] || fail 'non-colocated version refusal created the workspace directory'
    path=$(PATH="$T/git-version:$PATH" substrate workspace new compatible-git)
    [ "$path" = "$noncolocated/.workspaces/compatible-git" ] && [ -d "$path/.jj" ] && [ ! -e "$path/.git" ] \
        || fail 'non-colocated workspace unexpectedly required Git 2.42'
)

cd "$T/jj-v1"
version_tool jj 'jj 0.47.0'
PATH="$T/jj-version:$PATH" expect 1 'jj workspaces require jj 0.47.1 or later; found "jj 0.47.0"' substrate workspace list
settings="$PWD/.claude/settings.json"
create=$(jq -nc --arg cwd "$PWD/src" '{session_id:"claude-lane",hook_event_name:"WorktreeCreate",cwd:$cwd,name:"claude-lane"}')
created=$(hook WorktreeCreate "$settings" "$create")
[ "$created" = "$PWD/.workspaces/claude-lane" ] && [ -d "$created/.jj" ] && [ -f "$created/.git" ] || fail 'Claude hook did not create a jj worktree with an absolute path'
remove=$(jq -nc --arg path "$created" '{hook_event_name:"WorktreeRemove",worktree_path:$path}')
printf 'pending\n' > "$created/src/pending.txt"
expect 1 'uncommitted changes' hook WorktreeRemove "$settings" "$remove"
[ -f "$created/src/pending.txt" ] || fail 'Claude cleanup removed pending files'
rm "$created/src/pending.txt"
hook WorktreeRemove "$settings" "$remove"
[ ! -e "$created" ] || fail 'Claude did not remove the clean workspace'
stale=$(substrate workspace new stale)
jj describe -r stale@ -m 'test: rewrite workspace working copy' > "$T/jj.log" 2>&1
substrate workspace list --json | jq -e '.[]|select(.name=="stale")|.stale' > /dev/null || fail 'list did not show a stale jj workspace'
(cd "$stale" && jj status > "$T/jj.log" 2>&1) || fail "workspace did not update stale state: $(cat "$T/jj.log")"
substrate workspace list --json | jq -e '.[]|select(.name=="stale")|.stale|not' > /dev/null || fail 'working copy stayed stale after jj status'
substrate workspace 'done' stale > /dev/null
[ "$(grep -Fxc '/.workspaces/' .git/info/exclude)" = 1 ] || fail 'workspace exclude registration was not idempotent'

jq '.hooks.WorktreeCreate += [{hooks:[{type:"command",command:"other-workspace-hook"}]}]' "$settings" > "$T/extra-settings"
cp "$T/extra-settings" "$settings"
install_hooks_config > "$T/install.log"
jq -e '[.hooks.WorktreeCreate[].hooks[].command]|sort==["other-workspace-hook","substrate-engine workspace hook-create"]' "$settings" > /dev/null \
    || fail 'reinstall duplicated or erased a WorktreeCreate registration'
cp "$KIT_ROOT/core/claude-hooks-user.json" "$T/user-settings"
merge_hook_groups "$T/user-settings" "$KIT_ROOT/core/claude-hooks-user.json" \
    | jq -e '.hooks|has("WorktreeCreate") or has("WorktreeRemove")|not' > /dev/null || fail 'worktree hooks leaked into user settings'

bare_case() {
    local src="$1" bare="$2" worktree="$3"
    seed "$src" git 1.0.0 ''
    git init -q --bare "$bare"
    git push -q "$bare" main
    git -C "$bare" config user.name substrate
    git -C "$bare" config user.email substrate@localhost
    git -C "$bare" config core.hooksPath /dev/null
    git -C "$bare" worktree add -q "$worktree" main
    cd "$worktree"
    expect 0 'publishes to lane' substrate workspace bookmark lane
    printf 'bare\n' > src/bare.txt
    checkpoint --path src/bare.txt
    assert_publication lane
}
(bare_case "$T/bare-src" "$T/bare.git" "$T/bare-wt")
(
    mkdir -p "$T/proj"
    git -C "$T/proj" init -qb main
    bare_case "$T/proj-src" "$T/proj/repo.git" "$T/proj-wt"
)
(
    seed "$T/sub-src" git 1.0.0 ''
    mkdir -p "$T/super"
    cd "$T/super"
    git init -qb main
    git config user.name substrate
    git config user.email substrate@localhost
    git config core.hooksPath /dev/null
    git -c protocol.file.allow=always submodule add -q "$T/sub-src" kit > "$T/submodule.log" 2>&1 \
        || fail "submodule add: $(cat "$T/submodule.log")"
    git commit -qm 'test: add kit submodule'
    cd kit
    git config user.name substrate
    git config user.email substrate@localhost
    git config core.hooksPath /dev/null
    expect 0 'publishes to lane' substrate workspace bookmark lane
    printf 'submodule\n' > src/submodule.txt
    checkpoint --path src/submodule.txt
    assert_publication lane
)

printf 'workspace-test PASS\n'
