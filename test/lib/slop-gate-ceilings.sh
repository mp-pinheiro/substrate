policy_switch() (
    local from="$1" to="$2" backend="$3" mode="$4" base tip settled switch_count forgot=false
    fixture "$T/policy-switch-$to-$backend-$mode" 1.0.0 "$from"
    printf 'printf "first\\n"\n# Driver retries use exponential backoff.\nprintf "second\\n"\n' > y.sh
    jq --arg mode "$from" '.metrics["comments:y.sh"] = (if $mode == "directives" then 1 else 0 end)
        | .direction["comments:y.sh"] = "lo"' substrate-baseline.json > "$T/baseline"
    mv "$T/baseline" substrate-baseline.json
    git add -A
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed policy-switch text'
    base=$(git rev-parse HEAD)
    git update-ref refs/remotes/origin/main "$base"
    if [ "$backend" = jj ]; then jj git init --colocate . > "$T/jj.log" 2>&1; fi
    jq --arg mode "$to" '.comment.policy = $mode' substrate.json > "$T/config"
    mv "$T/config" substrate.json
    switch_count=1
    if [ "$to" = directives ]; then
        expect 1 'Run substrate baseline before committing a configuration change' \
            env SUBSTRATE_METRICS_OUT="$T/switch-metrics" substrate-engine gate
        jq -es 'any(.[]; .name == "comments:y.sh" and .value == 0)' "$T/switch-metrics" >/dev/null \
            || fail 'the switch changed the judging metric to the candidate-own count'
    fi
    if [ "$mode" = recorded ]; then
        expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline
    elif [ "$to" = directives ]; then
        switch_count=0
        forgot=true
    fi
    human_commit() {
        if [ "$backend" = git ]; then
            git add substrate.json substrate-baseline.json
            if "$forgot"; then
                expect 2 'Run substrate baseline before committing a configuration change' substrate-engine hook changed-files-scan --index
                git -c core.hooksPath=/dev/null commit -qm "$1"
            else
                expect 0 '' substrate-engine hook changed-files-scan --index
                git commit -qm "$1"
            fi
            tip=$(git rev-parse HEAD)
        else
            {
                jj describe -m "$1"
                jj new
                jj bookmark set main -r @-
            } >> "$T/jj.log" 2>&1
            tip=$(jj log -r @- --no-graph -T commit_id)
        fi
    }
    human_commit 'chore: adopt the reviewed comment policy'
    git show "$tip:substrate-baseline.json" | jq -e --argjson want "$switch_count" '.metrics["comments:y.sh"] == $want' >/dev/null \
        || fail 'the reviewed policy switch recorded the wrong ceiling'
    push_event "$base" "$tip"
    if "$forgot"; then
        expect 1 'needs substrate baseline --accept-regression --reason <text>' ci push substrate-engine gate
        expect 1 'needs substrate baseline --accept-regression --reason <text>' "$KIT_ROOT/bin/substrate" baseline
        printf 'printf "owned\\n"\n' > target.sh
        expect 1 'comments:y.sh: 1 (best 0)' checkpoint --path target.sh
        git restore target.sh
        expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline \
            --accept-regression=comments:y.sh --reason 'Record the reviewed debt after the policy changed'
        forgot=false
        human_commit 'chore: record the reviewed debt'
        push_event "$base" "$tip"
    fi
    expect 0 'gate: all checks passed' ci push substrate-engine gate
    git update-ref refs/remotes/origin/main "$tip"
    printf 'printf "owned\\n"\n' > target.sh
    printf 'printf "unowned\\n"\n' > imported.sh
    expect 0 'checkpoint complete:' checkpoint --path target.sh
    settled=1
    if [ "$to" = intent ]; then settled=0; fi
    if [ "$backend" = jj ]; then base=$(jj log -r @- --no-graph -T commit_id); else base=$(git rev-parse HEAD); fi
    git show "$base:substrate-baseline.json" | jq -e --argjson want "$settled" '.metrics["comments:y.sh"] == $want' >/dev/null \
        || fail "the next checkpoint did not settle the $to count"
    push_event "$tip" "$base"
    expect 0 'gate: all checks passed' ci push substrate-engine gate
)

unchecked_switch_history() (
    local shape="$1" base bad
    fixture "$T/unchecked-$shape" 1.0.0 intent
    git config core.hooksPath /dev/null
    printf 'printf "first\\n"\nprintf "second\\n"\n' > y.sh
    git add y.sh
    git commit -qm 'feat: add the retry script'
    if [ "$shape" = merge ]; then
        git switch -qc feature
        printf '# Driver retries use exponential backoff.\n' >> y.sh
        git commit -qam 'fix: record the retry constraint'
        git switch -q main
    fi
    jq '.comment.policy = "directives"' substrate.json > "$T/config"
    mv "$T/config" substrate.json
    expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline
    git commit -qam 'chore: switch to directives'
    base=$(git rev-parse HEAD)
    if [ "$shape" = merge ]; then
        git switch -q feature
        git merge -q --no-edit main
        git switch -q main
        git merge -q --ff-only feature
    else
        jq '.comment.policy = "intent"' substrate.json > "$T/config"
        mv "$T/config" substrate.json
        printf '# Driver retries use exponential backoff.\n' >> y.sh
        git commit -qam 'fix: loosen the policy and add prose'
        jq '.comment.policy = "directives"' substrate.json > "$T/config"
        mv "$T/config" substrate.json
        git commit -qam 'chore: restore the comment policy'
    fi
    bad=$(git rev-parse HEAD)
    git update-ref refs/remotes/origin/main "$bad"
    push_event "$base" "$bad"
    expect 1 'comments:y.sh: 1 (best 0)' ci push substrate-engine gate
    printf 'printf "owned\\n"\n' > target.sh
    expect 1 'comments:y.sh: 1 (best 0)' checkpoint --path target.sh
    git diff --quiet -- substrate-baseline.json || fail 'the rejected checkpoint changed the ledger'
    [ "$(git rev-parse HEAD)" = "$bad" ] || fail 'the rejected checkpoint advanced the branch'
    git commit -qam 'fix: bypass the refused checkpoint'
    push_event "$bad" "$(git rev-parse HEAD)"
    expect 1 'comments:y.sh: 1 (best 0)' ci push substrate-engine gate
)

loosening_stack() (
    local mode="$1" scope="$2" ceiling="${3:-1}" base tip path=vendor/helper.sh
    fixture "$T/loosening-$mode-$scope-$ceiling"
    mkdir vendor
    printf 'printf "first\\n"\n# Driver retries use exponential backoff.\nprintf "second\\n"\n' > "$path"
    jq --arg key "comments:$path" --argjson ceiling "$ceiling" '.metrics[$key] = $ceiling | .direction[$key] = "lo"' \
        substrate-baseline.json > "$T/baseline"
    mv "$T/baseline" substrate-baseline.json
    git add -A
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed recorded comment debt'
    base=$(git rev-parse HEAD)
    git update-ref refs/remotes/origin/main "$base"
    case "$mode" in
        scope) jq '.unscanned += ["vendor/**"]' substrate.json > "$T/config" ;;
        policy) jq '.comment.policy = "intent"' substrate.json > "$T/config" ;;
        disabled) jq '.checks.disabled = ["10-comments.sh"]' substrate.json > "$T/config" ;;
    esac
    mv "$T/config" substrate.json
    if [ "$ceiling" = 0 ]; then
        git -c core.hooksPath=/dev/null commit -qam 'chore: bypass the gate on the loosening'
    else
        git commit -qam 'chore: commit the reviewed loosening'
    fi
    printf 'printf "owned\\n"\n' > target.sh
    if [ "$scope" = scoped ]; then printf 'printf "unowned\\n"\n' > imported.sh; fi
    expect 0 'checkpoint complete:' checkpoint --path target.sh
    tip=$(git rev-parse HEAD)
    git show "$tip:substrate-baseline.json" | jq -e --arg key "comments:$path" --argjson want "$ceiling" '.metrics[$key] == $want' >/dev/null \
        || fail 'the tracking floor did not preserve the pre-existing ceiling without raising it'
    push_event "$base" "$tip"
    if [ "$ceiling" = 0 ]; then
        expect 1 "comments:$path: 1 (best 0)" ci push substrate-engine gate
        expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline \
            "--accept-regression=comments:$path" --reason 'Review the old debt that the stacked push still compares'
        git commit -qam 'chore: record the reviewed tracking debt'
        push_event "$base" "$(git rev-parse HEAD)"
        expect 0 'gate: all checks passed' ci push substrate-engine gate
        return
    fi
    expect 0 'gate: all checks passed' ci push substrate-engine gate
    pr_event "$base" "$tip"
    expect 0 'gate: all checks passed' ci pull_request substrate-engine gate
    if [ "$mode" != policy ]; then
        git update-ref refs/remotes/origin/main "$tip"
        expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline
        jq -e --arg key "comments:$path" '.metrics[$key] == 1' substrate-baseline.json >/dev/null \
            || fail 'a path excluded by the committed policy lost its ceiling after publication'
    fi
)

lfs_fixture() {
    fixture "$1"
    export GIT_CONFIG_GLOBAL="$PWD/.git/lfs-test-config"
    git lfs install --skip-repo >/dev/null
    mkdir db
    jq '.unscanned += [".gitattributes"]' substrate.json > "$T/config"
    mv "$T/config" substrate.json
}

lfs_seed_attributes() {
    printf 'db/*.sh filter=lfs diff=lfs merge=lfs -text\n' > .gitattributes
}

lfs_transitions() (
    local base message='db/more.sh: a scanned file cannot become a Git LFS pointer unless its path is already in the committed unscanned list'
    lfs_fixture "$T/lfs-transitions"
    lfs_seed_attributes
    printf '# Seed rows for the demo tenant.\nprintf "seed\\n"\n' > db/seed.sh
    jq '.metrics["comments:db/seed.sh"] = 1 | .direction["comments:db/seed.sh"] = "lo"' substrate-baseline.json > "$T/baseline"
    mv "$T/baseline" substrate-baseline.json
    git add -A
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed an existing LFS script'
    base=$(git rev-parse HEAD)
    git update-ref refs/remotes/origin/main "$base"
    printf 'printf "extra rows\\n"\n' > db/more.sh
    expect 0 'gate: all checks passed' substrate-engine gate
    expect 0 '' /usr/bin/bash .substrate/push-gate.sh
    git add db/more.sh
    expect 2 "$message" substrate-engine hook changed-files-scan --index
    ! grep -Fq 'move the fact into names or structure' "$T/out" || fail 'the staged LFS finding received a comment remedy'
    printf 'printf "unowned\\n"\n' > imported.sh
    expect 1 "$message" checkpoint --path db/more.sh
    [ "$(git rev-parse HEAD)" = "$base" ] || fail 'the LFS gate refusal advanced HEAD'
    git diff --quiet -- substrate-baseline.json || fail 'the LFS gate refusal changed the baseline'
    [ "$(git diff --cached --name-only)" = db/more.sh ] || fail 'the LFS gate refusal changed the staged paths'
    git -c core.hooksPath=/dev/null commit -qm 'feat: add the LFS seed script'
    push_event "$base" "$(git rev-parse HEAD)"
    expect 1 "$message" ci push substrate-engine gate
    ! grep -Fq 'move the fact into names or structure' "$T/out" || fail 'the CI LFS finding received a comment remedy'
    git switch -q -c ordinary "$base"
    : > .gitattributes
    git add .gitattributes
    git add --renormalize db/seed.sh
    expect 0 '' substrate-engine hook changed-files-scan --index
    cp db/seed.sh "$T/seed"
    objects="$(git rev-parse --git-common-dir)/lfs/objects"
    mv "$objects" "$T/lfs-objects"
    expect 0 '' substrate-engine hook changed-files-scan --index
    printf '# Now we copy the rows from the staging tenant.\nprintf "seed\\n"\n' > db/seed.sh
    git add db/seed.sh
    expect 2 'db/seed.sh: its previous version is a Git LFS object that is not available here' substrate-engine hook changed-files-scan --index
    rm -rf "$objects"
    mv "$T/lfs-objects" "$objects"
    expect 2 'db/seed.sh:1:' substrate-engine hook changed-files-scan --index
    cp "$T/seed" db/seed.sh
    git add db/seed.sh
    printf '# Rebuild the fixture after the deploy.\n' >> db/seed.sh
    git add db/seed.sh
    expect 2 'comments:db/seed.sh: 2 (best 1)' substrate-engine hook changed-files-scan --index
    cp "$T/seed" db/seed.sh
    git add db/seed.sh
    git commit -qm 'chore: move the unchanged script out of LFS'
    push_event "$base" "$(git rev-parse HEAD)"
    expect 0 'gate: all checks passed' ci push substrate-engine gate
)

lfs_plain_clone() (
    local base message='db/seed.sh: a scanned file cannot become a Git LFS pointer'
    lfs_fixture "$T/lfs-plain-source"
    printf 'printf "seed\\n"\n' > db/seed.sh
    git add db/seed.sh substrate.json
    git commit -qm 'feat: add the plain seed script'
    lfs_seed_attributes
    git add .gitattributes
    git commit -qm 'chore: track future seed edits in LFS'
    git clone -q "$PWD" "$T/lfs-plain-clone" > "$T/lfs-clone.log" 2>&1 || fail "LFS clone failed: $(<"$T/lfs-clone.log")"
    cd "$T/lfs-plain-clone" || exit
    git config user.name substrate
    git config user.email substrate@localhost
    git config core.hooksPath "$T/clone-hooks"
    install_vcs_hooks > "$T/install" 2>&1 || fail "install hooks: $(<"$T/install")"
    base=$(git rev-parse HEAD)
    printf 'printf "owned\\n"\n' > target.sh
    printf 'printf "unowned\\n"\n' > imported.sh
    expect 0 'gate: all checks passed' substrate-engine gate
    expect 0 '' /usr/bin/bash .substrate/push-gate.sh
    expect 0 'checkpoint complete:' checkpoint --path target.sh
    [ "$(git rev-parse "$base:db/seed.sh")" = "$(git rev-parse HEAD:db/seed.sh)" ] \
        || fail 'an unrelated checkpoint converted the plain seed script'
    push_event "$base" "$(git rev-parse HEAD)"
    expect 0 'gate: all checks passed' ci push substrate-engine gate
    printf 'printf "changed rows\\n"\n' >> db/seed.sh
    expect 1 "$message" substrate-engine gate
    expect 2 "$message" env SUBSTRATE_SLOP_SOURCE_ROOT="$T/not-a-checkout" /usr/bin/bash .substrate/push-gate.sh
    expect 1 "$message" checkpoint --path db/seed.sh
    git add db/seed.sh
    git -c core.hooksPath=/dev/null commit -qm 'chore: bypass the LFS refusal'
    git show HEAD:db/seed.sh | git lfs pointer --check --stdin
    : > .gitattributes
    expect 1 "$message" substrate-engine gate
)

lfs_jj_plain() (
    local base tip
    lfs_fixture "$T/lfs-jj-plain"
    lfs_seed_attributes
    git add .gitattributes substrate.json
    git commit -qm 'chore: track seed scripts in Git LFS'
    base=$(git rev-parse HEAD)
    git update-ref refs/remotes/origin/main "$base"
    jj git init --colocate . > "$T/jj.log" 2>&1
    printf 'printf "more rows\\n"\n' > db/more.sh
    {
        jj describe -m 'feat: add the ordinary seed script'
        jj new
        jj bookmark set main -r @-
    } >> "$T/jj.log" 2>&1
    tip=$(jj log -r @- --no-graph -T commit_id)
    [ "$(git show "$tip:db/more.sh")" = "$(cat db/more.sh)" ] || fail 'jj changed the ordinary seed script'
    expect 0 'gate: all checks passed' substrate-engine gate
    push_event "$base" "$tip"
    expect 0 'gate: all checks passed' ci push substrate-engine gate
    printf 'printf "owned\\n"\n' > target.sh
    printf 'printf "unowned\\n"\n' > imported.sh
    expect 0 'checkpoint complete:' checkpoint --path target.sh
)

lfs_untracked_push() (
    local base
    lfs_fixture "$T/lfs-untracked-push"
    lfs_seed_attributes
    printf 'printf "seed\\n"\n' > db/seed.sh
    git add .gitattributes substrate.json db/seed.sh
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed an existing LFS script'
    base=$(git rev-parse HEAD)
    git update-ref refs/remotes/origin/main "$base"
    printf 'printf "ready\\n"\n' > target.sh
    git commit -qam 'fix: update the unrelated target'
    expect 0 '' /usr/bin/bash .substrate/push-gate.sh
    printf 'printf "scratch\\n"\n' > db/scratch.sh
    expect 0 '' env SUBSTRATE_CHECKPOINT_PATHS=db/scratch.sh /usr/bin/bash .substrate/push-gate.sh
    push_event "$base" "$(git rev-parse HEAD)"
    expect 0 'gate: all checks passed' ci push substrate-engine gate
)

first_committed_baseline() (
    fixture "$T/first-committed-baseline"
    git rm -q substrate-baseline.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed Substrate before recording its baseline'
    expect 0 'baseline tightened' "$KIT_ROOT/bin/substrate" baseline
    jq -e '.metrics["comments:source.sh"] == 1 and .metrics["prose:guide.md"] == 1' substrate-baseline.json >/dev/null \
        || fail 'the first baseline did not record existing slop'
)
