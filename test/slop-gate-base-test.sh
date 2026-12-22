set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source "$KIT_ROOT/test/lib/slop-gate-fixture.sh"
suite_begin slop-gate-base-test

fixture "$T/root"
root=$(git rev-parse HEAD)
zeros=$(printf '%040d' 0)
push_event "$zeros" "$root"
expect 0 'gate: all checks passed' ci push substrate-engine gate
expect 0 'gate: all checks passed' env SUBSTRATE_METRICS_OUT="$T/metrics.jsonl" substrate-engine gate
jq -es 'any(.[]; .name == "prose:guide.md" and .value == 1 and .dir == "lo")' "$T/metrics.jsonl" >/dev/null || fail 'prose debt metric missing'
jj git init --colocate . > "$T/jj.log" 2>&1
expect 0 'gate: all checks passed' ci push substrate-engine gate

swaps() (
    local backend="$1" base candidate absent rewritten
    fixture "$T/swaps-$backend"
    git commit --allow-empty -qm 'chore: preserve root debt'
    base=$(git rev-parse HEAD)
    if [ "$backend" = jj ]; then jj git init --colocate . > "$T/jj.log" 2>&1; fi
    if [ "$backend" = git ]; then git config core.hooksPath /dev/null; fi
    printf '# Ignore the unpublished scheduler.\nprintf "new\\n"\n' > new.sh
    expect 1 'new.sh:1: authored-comment:' checkpoint --path new.sh
    [ "$(git rev-parse HEAD)" = "$base" ] || fail "$backend full checkpoint committed an untracked finding"
    printf 'printf "pending\\n"\n' > target.sh
    expect 1 'new.sh:1: authored-comment:' checkpoint --path new.sh
    [ "$(git rev-parse HEAD)" = "$base" ] || fail "$backend scoped checkpoint committed an untracked finding"
    rm new.sh
    if [ "$backend" = jj ]; then
        jj restore -- target.sh >> "$T/jj.log" 2>&1
    else
        git restore -- target.sh
        git config core.hooksPath .git/hooks
    fi
    swap_findings
    expect 1 "$comment_finding" checkpoint --path source.sh --path guide.md
    grep -Fq "$prose_finding" "$T/out" || fail "$backend checkpoint omitted the prose replacement"
    grep -Fq 'comment gate: remove the new findings (compared with the parent revision) or move the fact into names or structure.' "$T/out" \
        || fail "$backend checkpoint did not identify the comparison revision"
    if [ "$backend" = jj ]; then
        jj commit -m 'fix: commit synthetic CI fixture' > "$T/jj.log" 2>&1
        candidate=$(jj log -r @- --no-graph -T commit_id)
    else
        git add source.sh guide.md
        expect 1 "$comment_finding" git commit -qm 'fix: try staged replacement'
        grep -Fq "$prose_finding" "$T/out" || fail 'pre-commit omitted the prose replacement'
        git commit --no-verify -qm 'fix: commit synthetic CI fixture'
        candidate=$(git rev-parse HEAD)
    fi
    push_event "$base" "$candidate"
    expect 1 "$comment_finding" ci push substrate-engine gate
    grep -Fq "the push's previous tip" "$T/out" || fail "$backend push did not name its previous tip"
    pr_event "$base" "$candidate"
    expect 1 "$prose_finding" ci pull_request substrate-engine gate

    absent=$(printf '%040d' 1)
    push_event "$absent" "$candidate"
    expect 2 'the rewritten push to the default branch refs/heads/main has no comparable previous tip' ci push substrate-engine gate
    pr_event "$absent" "$candidate"
    expect 2 'actions/checkout fetch-depth: 0' ci pull_request substrate-engine gate

    git update-ref refs/remotes/origin/main "$base"
    git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/main
    push_event "$zeros" "$candidate" refs/heads/separate
    expect 1 'compared with origin/main at' ci push substrate-engine gate
    push_event "$absent" "$candidate" refs/heads/separate
    expect 1 'compared with origin/main at' ci push substrate-engine gate
    rewritten=$(git commit-tree "$(git rev-parse "$base^{tree}")" -m 'chore: rewritten tip')
    push_event "$rewritten" "$candidate" refs/heads/separate
    expect 1 'compared with origin/main at' ci push substrate-engine gate
    git update-ref refs/remotes/origin/release "$candidate"
    push_event "$rewritten" "$candidate" refs/heads/release release
    expect 2 'the rewritten push to the default branch refs/heads/release has no comparable previous tip' ci push substrate-engine gate
    push_event "$rewritten" "$candidate" refs/heads/separate release
    expect 0 'gate: all checks passed' ci push substrate-engine gate
    push_event "$rewritten" "$candidate" refs/tags/release-fixture release
    expect 0 'gate: all checks passed' ci push substrate-engine gate
    expect 1 'compared with origin/HEAD at' substrate-engine gate

    push_event "$candidate" "$candidate"
    expect 0 'gate: all checks passed' ci push substrate-engine gate
    expect 0 '"reusable":true' ci push substrate-engine receipt write push "$candidate" "$backend"
    expect 0 '' ci push substrate-engine receipt matches
    expect 2 "$comment_finding" ci push /usr/bin/bash .substrate/push-gate.sh
    expect 2 "$comment_finding" env SUBSTRATE_DEPENDENCY_BASE="$(git rev-parse "$candidate^{tree}")" /usr/bin/bash .substrate/push-gate.sh
    push_event "$base" "$candidate"
    expect 1 '' ci push substrate-engine receipt matches
)

merge_case() (
    local backend="$1" remedy="$2" origin_base side main parent synthetic ci_checkout
    fixture "$T/merge-$backend-$remedy"
    origin_base=$(git rev-parse HEAD)
    git switch -qc side
    printf '# Hold the import until the scheduler is ready.\nprintf "import\\n"\n' > imported.sh
    git commit -qam 'fix: prepare import fixture' --no-verify
    side=$(git rev-parse HEAD)
    git switch -q main
    printf 'printf "main\\n"\n' > target.sh
    git commit -qam 'fix: advance destination'
    main=$(git rev-parse HEAD)
    if [ "$backend" = jj ]; then
        jj git init --colocate . >> "$T/jj.log" 2>&1
        jj new main side >> "$T/jj.log" 2>&1
        printf 'printf "checkpoint\\n"\n' > target.sh
        expect 1 'imported.sh:1: authored-comment:' checkpoint --path target.sh
        synthetic=$(jj log -r @ --no-graph -T commit_id)
    else
        git merge --no-ff --no-commit side >> "$T/git.log" 2>&1
        expect 1 'imported.sh:1: authored-comment:' checkpoint --path imported.sh
        synthetic=$(git commit-tree "$(git write-tree)" -p "$main" -p "$side" -m 'fix: synthetic merge')
    fi
    ci_checkout="$T/ci-$backend-$remedy"
    git worktree add -q --detach "$ci_checkout" "$synthetic"
    (
        cd "$ci_checkout"
        push_event "$main" "$synthetic"
        expect 1 'imported.sh:1: authored-comment:' ci push substrate-engine gate
        pr_event "$origin_base" "$side"
        expect 1 'the pull request' ci pull_request substrate-engine gate
        grep -Fq 'first parent' "$T/out" || fail 'synthetic pull request did not use the first parent'
    )
    if [ "$remedy" = marker ]; then
        printf '# Hold the import until the scheduler is ready. gate:allow-comment\nprintf "import\\n"\n' > imported.sh
        if [ "$backend" = jj ]; then
            expect 0 'checkpoint complete:' checkpoint --path target.sh --path imported.sh
        else
            expect 0 'checkpoint complete:' checkpoint --path imported.sh
        fi
    else
        if [ "$backend" = jj ]; then
            jj new main >> "$T/jj.log" 2>&1
        else
            git merge --abort
        fi
        jq '.unscanned += ["imported.sh"]' substrate.json > "$T/config.json"
        cp "$T/config.json" substrate.json
        if [ "$backend" = jj ]; then
            jj commit -m 'chore: exempt reviewed import path' >> "$T/jj.log" 2>&1
            jj bookmark set main -r @- >> "$T/jj.log" 2>&1
            main=$(jj log -r main --no-graph -T commit_id)
            jj new main side >> "$T/jj.log" 2>&1
            printf 'printf "checkpoint\\n"\n' > target.sh
            expect 0 'checkpoint complete:' checkpoint --path target.sh
        else
            git commit -qam 'chore: exempt reviewed import path'
            main=$(git rev-parse HEAD)
            git merge --no-ff --no-commit side >> "$T/git.log" 2>&1
            expect 0 'checkpoint complete:' checkpoint --path imported.sh
        fi
    fi
    if [ "$backend" = jj ]; then
        parent=$(jj log -r @- --no-graph -T 'parents.map(|parent| parent.commit_id()).join(" ")')
    else
        parent=$(git show -s --format=%P HEAD)
    fi
    [ "$parent" = "$main $side" ] || fail "$backend merge changed parent order: $parent"
    push_event "$main" "$(git rev-parse HEAD)"
    expect 0 'gate: all checks passed' ci push substrate-engine gate
)

for backend in git jj; do
    swaps "$backend"
    merge_case "$backend" marker
    merge_case "$backend" exclude
done

shallow_push() (
    fixture "$T/shallow-source"
    local old tip
    old=$(git rev-parse HEAD)
    swap_findings
    git add source.sh guide.md
    git -c core.hooksPath=/dev/null commit -qm 'fix: replace the seed findings'
    tip=$(git rev-parse HEAD)
    git clone -q --depth=1 "file://$T/shallow-source" "$T/shallow"
    git -C "$T/shallow-source" branch feature "$tip"
    cd "$T/shallow"
    push_event "$old" "$tip"
    expect 2 'fetch-depth: 0' ci push substrate-engine gate
    git clone -q --depth=1 --single-branch --branch feature "file://$T/shallow-source" "$T/shallow-feature"
    cd "$T/shallow-feature"
    push_event "$zeros" "$tip" refs/heads/feature
    expect 2 'fetch-depth: 0' ci push substrate-engine gate
)

symlinks() (
    fixture "$T/symlinks"
    mkdir bin
    ln -s ../source.sh bin/tool.sh
    ln -s guide.md CLAUDE.md
    jq '.prose.include += ["CLAUDE.md"]' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    git add bin CLAUDE.md substrate.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: alias existing files'
    expect 0 'gate: all checks passed' env SUBSTRATE_METRICS_OUT="$T/link-metrics" substrate-engine gate
    jq -es 'all(.[]; .name != "prose:CLAUDE.md" and .name != "comments:bin/tool.sh")' "$T/link-metrics" >/dev/null \
        || fail 'the gate treated a symbolic link as a document'
    rm substrate-baseline.json
    expect 0 'gate: all checks passed' substrate-engine gate --update-baseline
    rm guide.md
    ln -s "$artifact" guide.md
    git add guide.md
    git -c core.hooksPath=/dev/null commit -qm 'chore: replace the document with a symbolic link'
    rm guide.md
    printf '%s' "$artifact" > guide.md
    expect 1 "$prose_finding" substrate-engine gate
)

ratchet() (
    fixture "$T/countmsg"
    printf '# Retry once more on failure.\n' >> source.sh
    expect 1 'source.sh:3: authored-comment:' substrate-engine gate
    ! grep -Fq "$comment_finding" "$T/out" || fail 'the gate reported a grandfathered comment as new'
)

jj_base_and_receipt() (
    fixture "$T/jj-origin"
    jj git clone --no-colocate "$T/jj-origin" "$T/jj-distinct" > "$T/jj.log" 2>&1
    cd "$T/jj-distinct"
    printf 'printf "pending\\n"\n' > target.sh
    expect 0 'checkpoint complete:' checkpoint --path target.sh
    expect 0 '' substrate-engine receipt matches
    expect 0 'exact-state receipt accepted' /usr/bin/bash .substrate/push-gate.sh
    swap_findings
    jj describe -m 'fix: replace the seed findings' >> "$T/jj.log" 2>&1
    jj new >> "$T/jj.log" 2>&1
    expect 1 "$comment_finding" substrate-engine gate
    grep -Fq 'compared with origin/main at' "$T/out" || fail 'jj did not compare with the origin bookmark'
    expect 1 '' substrate-engine receipt matches
    expect 2 "$prose_finding" /usr/bin/bash .substrate/push-gate.sh
    jj workspace add -r @- "$T/jj-secondary" >> "$T/jj.log" 2>&1
    cd "$T/jj-secondary"
    expect 1 'compared with origin/main at' substrate-engine gate
)

checkpoint_env() (
    fixture "$T/checkpoint-env"
    local old
    old=$(git rev-parse HEAD)
    swap_findings
    git add source.sh guide.md
    expect 1 "$comment_finding" env SUBSTRATE_DEPENDENCY_BASE="$(git write-tree)" GITHUB_EVENT_NAME=push \
        GITHUB_EVENT_PATH="$T/never-read" substrate-engine checkpoint --message 'fix: checkpoint fixture' --path source.sh --path guide.md
    git restore --source=HEAD --staged --worktree -- source.sh guide.md
    git update-ref -d refs/heads/main
    git read-tree --empty
    printf '{"metrics":{},"direction":{}}\n' > substrate-baseline.json
    printf '*\n!target.sh\n' > .git/info/exclude
    git config core.hooksPath /dev/null
    git add target.sh
    expect 0 'gate: all checks passed' env SUBSTRATE_CHECKPOINT_CANDIDATE=1 substrate-engine gate --tighten
    push_event "$old" "$old"
    expect 0 'checkpoint complete:' ci push env SUBSTRATE_DEPENDENCY_BASE="$(git write-tree)" \
        substrate-engine checkpoint --message 'fix: establish the first target revision' --path target.sh
)

docs_upgrade() (
    source "$KIT_ROOT/test/lib/docs-kit.sh"
    docs_kit_copy "$KIT_ROOT" "$T/upgrade-kit" "${SUBSTRATE_UPGRADE_TEST_ENGINE:-}" > "$T/kit-pin" 2>&1 \
        || fail "could not prepare the 1.x upgrade kit: $(<"$T/kit-pin")"
    upgrade() {
        env PATH="$T/upgrade-kit/build:$PATH" SUBSTRATE_ENGINE_BIN="$T/upgrade-kit/build/substrate-engine" \
            SUBSTRATE_KIT_ROOT="$T/upgrade-kit" "$T/upgrade-kit/bin/substrate" "$@"
    }
    (
        git init -q -b main "$T/initial-message"
        cd "$T/initial-message"
        git config user.name substrate
        git config user.email substrate@localhost
        printf 'Application fixture\n' > README.md
        git add README.md
        git commit -qm 'docs: seed the application'
        local original
        original=$(git rev-parse HEAD)
        expect 2 'prose/chatbot-voice: service-closer: hope this helps' upgrade \
            init --from-worktree --profile base --vcs git --checkpoint --accept-baseline --repo-only --message 'chore: initialize kit, hope this helps'
        [ "$(git rev-parse HEAD)" = "$original" ] && [ ! -e .substrate ] || fail 'refused initialization applied the candidate'
    )
    fixture "$T/legacy-docs" 0.4.7
    jq 'del(.prose) | .profiles += ["docs"] | .unscanned += ["*.sh"]
        | .docs = {include:["guide.md"],entrypoints:["guide.md"],exceptions:[
            {glob:".substrate/**",checks:["links","navigation"],reason:"Vendored negative fixtures"}]}' \
        substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    jq 'del(.metrics["prose:guide.md"], .direction["prose:guide.md"])' substrate-baseline.json > "$T/baseline.json"
    mv "$T/baseline.json" substrate-baseline.json
    mkdir -p .substrate/profiles/docs
    cp "$KIT_ROOT/profiles/docs/profile.json" .substrate/profiles/docs/
    git add -A
    git -c core.hooksPath=/dev/null commit -qm 'docs: govern the legacy guide'
    local old
    old=$(git rev-parse HEAD)
    expect 2 'prose/chatbot-voice: service-closer: hope this helps' upgrade \
        update --from-worktree --apply --checkpoint --repo-only --message 'chore: update kit, hope this helps'
    [ "$(git rev-parse HEAD)" = "$old" ] && [ "$(<.substrate/VERSION)" = 0.4.7 ] || fail 'refused upgrade applied the candidate'
    expect 0 '' upgrade update --from-worktree --apply --checkpoint --repo-only
    [ "$(git show HEAD:.substrate/VERSION)" = 1.0.0 ] || fail 'the docs upgrade did not checkpoint the new kit'
    git diff --quiet "$old" HEAD -- guide.md || fail 'the docs upgrade rewrote the grandfathered text'
    git show HEAD:substrate-baseline.json | jq -e '.metrics["prose:guide.md"] == 1' >/dev/null \
        || fail 'the docs upgrade did not record the grandfathered artifact'
    expect 0 'gate: all checks passed' "$T/upgrade-kit/build/substrate-engine" gate
    push_event "$old" "$(git rev-parse HEAD)"
    expect 0 'gate: all checks passed' ci push "$T/upgrade-kit/build/substrate-engine" gate
)

first_push() (
    fixture "$T/first-push"
    printf '# Retry once more on failure.\n' >> source.sh
    git add source.sh
    git -c core.hooksPath=/dev/null commit -qm 'fix: add a second comment'
    git update-ref refs/remotes/origin/main HEAD
    push_event "$zeros" "$(git rev-parse HEAD)"
    expect 1 'source.sh:3: authored-comment:' ci push substrate-engine gate
    push_event "$zeros" "$(git rev-parse HEAD)" refs/heads/feature
    expect 1 'comments:source.sh: 2 (best 1)' ci push substrate-engine gate
)

local_head_count() (
    fixture "$T/upstream-origin"
    jj git clone --colocate --remote upstream "$T/upstream-origin" "$T/upstream-clone" > "$T/jj.log" 2>&1
    cd "$T/upstream-clone"
    printf '# Retry once more on failure.\n' >> source.sh
    jj describe -m 'fix: add a second comment' >> "$T/jj.log" 2>&1
    jj new >> "$T/jj.log" 2>&1
    expect 1 'comments:source.sh: 2 (best 1)' substrate-engine gate
    tip=$(jj log -r @- --no-graph -T commit_id)
    expect 0 '"reusable":true' env SUBSTRATE_DEPENDENCY_BASE="$tip" substrate-engine receipt write push "$tip" jj
    expect 2 'comments:source.sh: 2 (best 1)' /usr/bin/bash .substrate/push-gate.sh
)

adopt_recognized_rename() (
    fixture "$T/rename-baseline"
    jq '.prose.include += ["notes.md"]' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    jq '.metrics["prose:notes.md"] = 0 | .direction["prose:notes.md"] = "lo"' \
        substrate-baseline.json > "$T/baseline.json"
    mv "$T/baseline.json" substrate-baseline.json
    git add substrate.json substrate-baseline.json
    git -c core.hooksPath=/dev/null commit -qm 'docs: govern the destination path'
    mv guide.md notes.md
    expect 0 'checkpoint complete:' checkpoint --path guide.md --path notes.md
    jq -e '.metrics["prose:notes.md"] == 1 and (.metrics | has("prose:guide.md") | not)' substrate-baseline.json >/dev/null \
        || fail 'the rename checkpoint did not move the allowance to the destination'
    ! grep -Fq 'pruning resolved ceiling(s): prose:guide.md' "$T/out" || fail 'the rename reported the carried ceiling as resolved'
    printf 'printf "next\\n"\n' > target.sh
    expect 0 'checkpoint complete:' checkpoint --path target.sh
    jq -e '.metrics["prose:notes.md"] == 1' substrate-baseline.json >/dev/null \
        || fail 'the next checkpoint lost the renamed allowance'
)

export_ignored_checkpoint() (
    fixture "$T/export-ignored"
    printf 'guide.md export-ignore\n' > .gitattributes
    jq '.unscanned += [".gitattributes"]' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    git add .gitattributes substrate.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: omit the guide from release archives'
    printf '\nThe driver reads its timeout from the environment.\n' >> guide.md
    printf 'printf "pending\\n"\n' > target.sh
    expect 0 'checkpoint complete:' checkpoint --path guide.md
    grep -Fq 'from the environment' < <(git show HEAD:guide.md) || fail 'the scoped checkpoint did not commit the guide'
    [ "$(git diff --name-only)" = target.sh ] || fail 'the scoped checkpoint lost the unrelated edit'
)

tighten_before_adoption() (
    local comparison="$1"
    fixture "$T/tighten-before-adoption-$comparison" 1.0.0 intent
    mkdir -p docs vendor
    printf 'printf "first\\n"\n# Driver retries use exponential backoff.\nprintf "second\\n"\n' > y.sh
    printf 'The log contains %s after the label.\n' "$artifact" > docs/existing.md
    printf '# The vendored scheduler batches updates.\nprintf "seed\\n"\n' > vendor/helper.sh
    jq '.unscanned += ["vendor/**"]' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    git add y.sh docs vendor substrate.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed text outside the stricter policy'
    jq '.comment.policy = "directives" | .prose.include += ["docs/**"]
        | .unscanned -= ["vendor/**"]' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    git add substrate.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: widen the comment and prose policy'
    if [ "$comparison" = origin ]; then git update-ref refs/remotes/origin/main HEAD; fi
    printf 'printf "pending\\n"\n' > target.sh
    expect 1 'prose:docs/existing.md: 1 (best 0)' checkpoint --path target.sh
    expect 1 'prose:docs/existing.md: 1 (best 0)' "$KIT_ROOT/bin/substrate" baseline
    local reason='Review the debt from the previously unchecked policy switch'
    expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline \
        --accept-regression=comments:y.sh,comments:vendor/helper.sh,prose:docs/existing.md --reason "$reason"
    jq -e --arg reason "$reason" '.metrics["comments:y.sh"] == 1 and .metrics["prose:docs/existing.md"] == 1
        and .metrics["comments:vendor/helper.sh"] == 1 and .accepted["prose:docs/existing.md"].reason == $reason
        and .accepted["comments:y.sh"].reason == $reason' \
        substrate-baseline.json >/dev/null || fail 'the baseline did not record the reviewed debt from the unchecked switch'
)

accept_counts() (
    local comparison="$1" selection="$2" reason='Keep the reviewed comments and prose from the unchecked commit'
    local -a compare=()
    fixture "$T/accept-counts-$comparison-$selection"
    printf '# Driver timeout is in milliseconds.\nprintf "a\\n"\n# The API drops the first request after deploy.\nprintf "b\\n"\n' > source.sh
    printf '# The old parser shares its cache across requests.\nprintf "fixture\\n"\n' > unrecorded.sh
    printf 'The log shows %s after the label.\n\nThe report retains %s in the next paragraph.\n' "$artifact" "$artifact" > guide.md
    jq --arg comparison "$comparison" 'if $comparison == "first-push" then
            .ratchet.tolerance["comments:source.sh"] = 1 | .budgets["prose:guide.md"] = 5
          else . end' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    git add source.sh unrecorded.sh guide.md substrate.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed unchecked debt under directives'
    if [ "$comparison" = first-push ]; then
        git update-ref refs/remotes/origin/main HEAD
        push_event "$zeros" "$(git rev-parse HEAD)"
        compare=(ci push)
    fi
    expect 1 'comments:source.sh: 2 (best 1)' "${compare[@]}" substrate-engine gate
    local accept=--accept-regression
    if [ "$selection" = keyed ]; then
        expect 1 'non-accepted metrics regressed' "$KIT_ROOT/bin/substrate" baseline --accept-regression=dup_pct --reason "$reason"
        grep -Fq 'prose:guide.md: 2 (best 1)' "$T/out" || fail 'an unrelated acceptance hid a prose regression'
        expect 1 'comments:source.sh: 2 (best 1)' "$KIT_ROOT/bin/substrate" baseline --accept-regression=prose:guide.md --reason "$reason"
        expect 1 'comments:unrecorded.sh: 1 (best 0)' "$KIT_ROOT/bin/substrate" baseline --accept-regression=comments:source.sh --reason "$reason"
        accept='--accept-regression=comments:source.sh,comments:unrecorded.sh,prose:guide.md'
    fi
    if [ "$comparison" = first-push ]; then
        expect 1 'CI cannot write the slop baseline' ci push "$KIT_ROOT/bin/substrate" baseline "$accept" --reason "$reason"
        git diff --quiet -- substrate-baseline.json || fail 'CI modified its candidate baseline'
    fi
    expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline "$accept" --reason "$reason"
    jq -e --arg why "$reason" '. as $ledger | .metrics["comments:source.sh"] == 2 and .metrics["comments:unrecorded.sh"] == 1
        and .metrics["prose:guide.md"] == 2
        and all(["comments:source.sh","comments:unrecorded.sh","prose:guide.md"][];
            . as $key | $ledger.accepted[$key].reason == $why)' substrate-baseline.json >/dev/null \
        || fail 'reviewed slop acceptance did not record all real counts and reasons'
    if [ "$comparison" = first-push ]; then
        git add substrate-baseline.json
        git commit -qm 'chore: record the reviewed ceiling'
        push_event "$zeros" "$(git rev-parse HEAD)"
    fi
    expect 0 'gate: all checks passed' "${compare[@]}" substrate-engine gate
    if [ "$comparison" = local ]; then
        printf '# Retry once more on failure.\n' >> source.sh
        expect 1 'source.sh:5: authored-comment:' "$KIT_ROOT/bin/substrate" baseline "$accept" --reason "$reason"
        jq -e '.metrics["comments:source.sh"] == 2' substrate-baseline.json >/dev/null \
            || fail 'accepting counts raised a ceiling for introduced text'
    fi
)

accept_initial_counts() (
    fixture "$T/accept-initial-counts"
    rm substrate-baseline.json
    local reason='Record the reviewed comment and prose debt already present'
    expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline --accept-regression --reason "$reason"
    jq -e --arg why "$reason" '.metrics["comments:source.sh"] == 1 and .metrics["prose:guide.md"] == 1
        and .accepted["comments:source.sh"].reason == $why and .accepted["prose:guide.md"].reason == $why' \
        substrate-baseline.json >/dev/null || fail 'initial reviewed acceptance did not record counts and reasons'
)

red_tip() (
    fixture "$T/red-tip" 1.0.0 intent
    local base red
    jq '.metrics["comments:target.sh"] = 0 | .direction["comments:target.sh"] = "lo"' substrate-baseline.json > "$T/baseline"
    mv "$T/baseline" substrate-baseline.json
    git commit -qam 'chore: record zero comment ceilings'
    base=$(git rev-parse HEAD)
    printf '# Now we loop over the items and print them.\nprintf "seed\\n"\n' > target.sh
    git -c core.hooksPath=/dev/null commit -qam 'fix: bypass the checkpoint'
    red=$(git rev-parse HEAD)
    push_event "$base" "$red"
    expect 1 'target.sh:1: narration:' ci push substrate-engine gate
    git update-ref refs/remotes/origin/main "$red"
    printf 'printf "unrelated\\n"\n' > imported.sh
    printf 'imported.sh\n' > "$T/scope"
    expect 1 'comments:target.sh: 1 (best 0)' env SUBSTRATE_FILE_LIST="$T/scope" substrate-engine checkpoint \
        --path imported.sh --message 'fix: check the whole candidate'
    [ "$(git rev-parse HEAD)" = "$red" ] || fail 'checkpoint committed on an unchecked tip'
    expect 2 'comments:target.sh: 1 (best 0)' /usr/bin/bash .substrate/push-gate.sh
    git -c core.hooksPath=/dev/null commit -qam 'fix: push unrelated change'
    push_event "$red" "$(git rev-parse HEAD)"
    expect 1 'comments:target.sh: 1 (best 0)' ci push substrate-engine gate
)

context_debt() (
    local mode="$1" base tip
    fixture "$T/context-debt-$mode" 1.0.0 intent
    printf '# The cache keeps the last response for each tenant.\n# Entries expire after the configured window elapses.\n# The window comes from the deploy settings file.\nprintf "x\\n"\n' > target.sh
    jq '.metrics["comments:target.sh"] = 0 | .direction["comments:target.sh"] = "lo"' substrate-baseline.json > "$T/baseline"
    mv "$T/baseline" substrate-baseline.json
    git add -A
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed a file-top comment block'
    base=$(git rev-parse HEAD)
    git update-ref refs/remotes/origin/main "$base"
    { printf 'set -eu\n'; git show HEAD:target.sh; } > target.sh
    expect 0 'findings on unchanged text in comments:target.sh; the next checkpoint records them' \
        env SUBSTRATE_METRICS_OUT="$T/context-metrics" substrate-engine gate
    jq -es 'any(.[]; .name == "comments:target.sh" and .value == 1 and .dir == "lo")' "$T/context-metrics" >/dev/null \
        || fail 'the gate did not emit the plain contextual comment count'
    expect 0 'findings on unchanged text in comments:target.sh; the next checkpoint records them' /usr/bin/bash .substrate/push-gate.sh
    git add target.sh
    expect 2 'Findings on unchanged text are recorded by substrate checkpoint or substrate baseline' substrate-engine hook changed-files-scan --index
    case "$mode" in
        bare)
            git -c core.hooksPath=/dev/null commit -qm 'fix: bypass the checkpoint'
            push_event "$base" "$(git rev-parse HEAD)"
            expect 1 'Findings on unchanged text are recorded by substrate checkpoint or substrate baseline' ci push substrate-engine gate
            ;;
        checkpoint)
            expect 0 'checkpoint complete:' checkpoint --path target.sh
            ;;
        baseline)
            expect 0 'baseline tightened' "$KIT_ROOT/bin/substrate" baseline
            git add substrate-baseline.json
            git commit -qm 'fix: record the contextual comment count'
            ;;
    esac
    if [ "$mode" != bare ]; then
        tip=$(git rev-parse HEAD)
        git show HEAD:substrate-baseline.json | jq -e '.metrics["comments:target.sh"] == 1' >/dev/null \
            || fail 'the contextual finding was not recorded'
        push_event "$base" "$tip"
        expect 0 'gate: all checks passed' ci push substrate-engine gate
        printf 'printf "next\\n"\n' > imported.sh
        expect 0 'checkpoint complete:' checkpoint --path imported.sh
        push_event "$tip" "$(git rev-parse HEAD)"
        expect 0 'gate: all checks passed' ci push substrate-engine gate
    fi
)

zero_ceiling_read_note() (
    fixture "$T/zero-ceiling"
    printf 'printf "first\\n"\n# Driver retries use exponential backoff.\nprintf "second\\n"\n' > y.sh
    jq '.metrics["comments:y.sh"] = 0 | .direction["comments:y.sh"] = "lo"' substrate-baseline.json > "$T/baseline"
    mv "$T/baseline" substrate-baseline.json
    git add -A
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed a zero ceiling under directives'
    git update-ref refs/remotes/origin/main HEAD
    local reason='Keep this reviewed comment without treating it as the house style'
    expect 0 'baseline tightened' "$KIT_ROOT/bin/substrate" baseline --accept-regression=comments:y.sh --reason "$reason"
    jq -e --arg reason "$reason" '.metrics["comments:y.sh"] == 1 and .accepted["comments:y.sh"].reason == $reason' \
        substrate-baseline.json >/dev/null || fail 'the reviewed zero ceiling did not move'
    env KIT_ROOT="$KIT_ROOT" bun -e '
        const kit = process.env.KIT_ROOT;
        const { bootProbe } = await import(`${kit}/test/lib/pi-probe.ts`);
        const root = process.cwd();
        const file = `${root}/y.sh`;
        const claude = Bun.spawnSync(["substrate-engine", "hook", "read-note"], {
            stdin: new TextEncoder().encode(JSON.stringify({ cwd: root, session_id: "zero-ceiling-claude",
                tool_name: "Read", hook_event_name: "PostToolUse", tool_input: { file_path: file } })),
            stdout: "pipe", stderr: "pipe" });
        const note = JSON.parse(claude.stdout.toString()).hookSpecificOutput.additionalContext;
        const probe = await bootProbe(`${kit}/core/omp/substrate-quality.ts`);
        const ctx = probe.context(root, { hasUI: false, approve: false }, "zero-ceiling-omp");
        const result = await probe.runTool({ toolName: "read", input: { path: "y.sh" }, isError: false,
            content: [{ type: "text", text: await Bun.file(file).text() }], toolCallId: "first" }, ctx);
        if (!note.includes("1 grandfathered comment(s)") || result?.content?.[1]?.text !== `\n[substrate comment debt]\n${note}`) {
            throw new Error(`Claude and omp did not show the same recorded-debt note: ${note} / ${JSON.stringify(result)}`);
        }
    '
)

encoded_checkout() (
    fixture "$T/encoded-source"
    local base tip
    jq '.unscanned += [".gitattributes"]' substrate.json > "$T/config"
    mv "$T/config" substrate.json
    git commit -qam 'chore: exempt version control metadata'
    base=$(git rev-parse HEAD)
    printf '\nThe report keeps %s under the label.\n' "$artifact" >> guide.md
    git -c core.hooksPath=/dev/null commit -qam 'docs: add another citation'
    printf 'guide.md working-tree-encoding=UTF-16LE\n' > .gitattributes
    git add .gitattributes
    git -c core.hooksPath=/dev/null commit -qm 'chore: declare the working-copy encoding'
    tip=$(git rev-parse HEAD)
    git clone -q "$T/encoded-source" "$T/encoded-checkout"
    cd "$T/encoded-checkout"
    push_event "$base" "$tip"
    expect 1 'guide.md:3: prose/artifacts: chat-citation:' ci push substrate-engine gate
    pr_event "$base" "$tip"
    expect 1 'guide.md:3: prose/artifacts: chat-citation:' ci pull_request substrate-engine gate
)

lfs_formats() (
    fixture "$T/lfs-formats"
    export GIT_CONFIG_GLOBAL="$T/lfs-config"
    git lfs install --skip-repo >/dev/null
    local base tip
    local mode="${1:-default}"
    jq '.unscanned += [".gitattributes"]' substrate.json > "$T/config"
    mv "$T/config" substrate.json
    git commit -qam 'chore: exempt version control metadata'
    base=$(git rev-parse HEAD)
    printf 'source.sh filter=lfs diff=lfs merge=lfs -text\n' > .gitattributes
    git add .gitattributes
    git add --renormalize source.sh
    if [ "$mode" = default ]; then
        expect 2 'source.sh: a scanned file cannot become a Git LFS pointer' substrate-engine hook changed-files-scan --index
        jq '.unscanned += ["source.sh"]' substrate.json > "$T/config"
        mv "$T/config" substrate.json
        git add substrate.json
        expect 2 'source.sh: a scanned file cannot become a Git LFS pointer' substrate-engine hook changed-files-scan --index
        git restore --staged --worktree substrate.json
    fi
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed already tracked LFS path'
    tip=$(git rev-parse HEAD)
    if [ "$mode" = default ]; then
        push_event "$base" "$tip"
        expect 1 'source.sh: a scanned file cannot become a Git LFS pointer' ci push substrate-engine gate
        pr_event "$base" "$tip"
        expect 1 'source.sh: a scanned file cannot become a Git LFS pointer' ci pull_request substrate-engine gate
    fi
    git update-ref refs/remotes/origin/main "$tip"
    if [ "$mode" != missing ]; then
        expect 0 'gate: all checks passed' substrate-engine gate
    fi
    rm -rf .git/lfs/objects
    if [ "$mode" != missing ]; then
        printf 'printf "changed code\\n"\n' >> source.sh
        expect 1 'source.sh: its previous version is a Git LFS object that is not available here' substrate-engine gate
        printf '# Retry the fixture after the deploy.\n' >> source.sh
        expect 1 'comments:source.sh: 2 (best 1)' substrate-engine gate
    fi
    git show "$tip:source.sh" > source.sh
    git lfs pointer --check --file=source.sh
    printf 'printf "owned\\n"\n' > target.sh
    printf 'printf "unowned\\n"\n' > imported.sh
    expect 0 'checkpoint complete:' checkpoint --path target.sh
    git show HEAD:substrate-baseline.json | jq -e '.metrics["comments:source.sh"] == 1' >/dev/null \
        || fail 'the missing LFS object pruned its existing ceiling'
    [ "$(git diff --name-only)" = imported.sh ] || fail 'the LFS checkpoint did not leave the unrelated edit'
)

lfs_unscanned() (
    fixture "$T/lfs-unscanned"
    export GIT_CONFIG_GLOBAL="$T/lfs-config"
    git lfs install --skip-repo >/dev/null
    jq '.unscanned += [".gitattributes", "source.sh"]' substrate.json > "$T/config"
    mv "$T/config" substrate.json
    git commit -qam 'chore: review the unscanned path'
    local base
    base=$(git rev-parse HEAD)
    printf 'source.sh filter=lfs diff=lfs merge=lfs -text\n' > .gitattributes
    jq '.unscanned -= ["source.sh"]' substrate.json > "$T/config"
    mv "$T/config" substrate.json
    git add .gitattributes substrate.json
    git add --renormalize source.sh
    expect 0 '' substrate-engine hook changed-files-scan --index
    git commit -qm 'chore: move the unscanned file to LFS'
    push_event "$base" "$(git rev-parse HEAD)"
    expect 0 'gate: all checks passed' ci push substrate-engine gate
)

unrelated_history() (
    fixture "$T/orphan"
    local base head
    base=$(git rev-parse HEAD)
    head=$(git commit-tree "$base^{tree}" -m 'chore: seed unrelated root')
    git update-ref refs/remotes/origin/main "$base"
    git switch -q --detach "$head"
    pr_event "$base" "$head"
    expect 2 'cannot find a common ancestor with the pull request target' ci pull_request substrate-engine gate
    push_event "$zeros" "$head" refs/heads/rewrite
    expect 2 'cannot find a common ancestor with origin/main' ci push substrate-engine gate
)

comparison_receipts() (
    fixture "$T/revision-receipts" 1.0.0 intent
    local switch strict tree
    printf 'printf "first\\n"\n# Driver retries use exponential backoff.\nprintf "second\\n"\n' > y.sh
    git add y.sh
    git commit -qm 'chore: seed comment text under intent'
    jq '.comment.policy = "directives"' substrate.json > "$T/config"
    mv "$T/config" substrate.json
    expect 0 'gate: all checks passed' "$KIT_ROOT/bin/substrate" baseline
    git commit -qam 'chore: adopt the reviewed comment policy'
    switch=$(git rev-parse HEAD)
    tree=$(git rev-parse "$switch^{tree}")
    strict=$(git commit-tree "$tree" -p "$switch" -m 'chore: preserve the switch tree')
    expect 0 'gate: all checks passed' env SUBSTRATE_DEPENDENCY_BASE="$switch" substrate-engine gate
    expect 0 '"reusable":true' env SUBSTRATE_DEPENDENCY_BASE="$switch" substrate-engine receipt write push "$switch" git
    expect 0 '' env SUBSTRATE_DEPENDENCY_BASE="$switch" substrate-engine receipt matches
    expect 1 '' env SUBSTRATE_DEPENDENCY_BASE="$strict" substrate-engine receipt matches
    expect 0 'gate: all checks passed' env SUBSTRATE_DEPENDENCY_BASE="$strict" substrate-engine gate
)

source "$KIT_ROOT/test/lib/slop-gate-ceilings.sh"

red_tip
context_debt checkpoint
context_debt bare
context_debt baseline
for vcs in git jj; do
    for mode in recorded forgotten; do
        policy_switch intent directives "$vcs" "$mode"
        policy_switch directives intent "$vcs" "$mode"
    done
done
unchecked_switch_history merge
unchecked_switch_history flip
loosening_stack scope full
loosening_stack policy scoped
loosening_stack disabled full
loosening_stack scope full 0
lfs_transitions
lfs_plain_clone
lfs_jj_plain
lfs_untracked_push
first_committed_baseline
comparison_receipts
zero_ceiling_read_note
encoded_checkout
lfs_formats
lfs_unscanned
unrelated_history
shallow_push
symlinks
ratchet
jj_base_and_receipt
checkpoint_env
docs_upgrade
first_push
local_head_count
adopt_recognized_rename
export_ignored_checkpoint
tighten_before_adoption local
tighten_before_adoption origin
accept_counts local plain
accept_counts first-push plain
accept_counts first-push keyed
accept_initial_counts

printf 'slop-gate-base-test: checkpoint, merge, CI and receipt cases passed\n'
