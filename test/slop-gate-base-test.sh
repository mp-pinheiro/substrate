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

    fixture "$T/unchanged" 1.0.0 intent
    printf '# Explain the first part of the flow here.\n# Explain the second part of the flow here.\n# Explain the third part of the flow here.\nprintf "x\\n"\n' > x.sh
    git add x.sh
    git -c core.hooksPath=/dev/null commit -qm 'feat: establish the comment run'
    git update-ref refs/remotes/origin/main HEAD
    { printf 'set -eu\n'; git show HEAD:x.sh; } > x.sh
    expect 0 'gate: all checks passed' env SUBSTRATE_METRICS_OUT="$T/unchanged-metrics" substrate-engine gate
    jq -es 'any(.[]; .name == "comments:x.sh" and .value == 0 and .dir == "lo")' "$T/unchanged-metrics" >/dev/null \
        || fail 'a code-only edit raised the comment ceiling'
    expect 0 'gate: all checks passed' substrate-engine gate --update-baseline

    fixture "$T/policy-switch" 1.0.0 intent
    printf 'printf "first\\n"\n# Driver retries use exponential backoff.\nprintf "second\\n"\n' > y.sh
    git add y.sh
    git -c core.hooksPath=/dev/null commit -qm 'feat: establish intent-policy text'
    jq '.comment.policy = "directives"' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    expect 0 'gate: all checks passed' substrate-engine gate --update-baseline
    git add substrate.json substrate-baseline.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: switch to directives'
    git update-ref refs/remotes/origin/main HEAD
    expect 0 'gate: all checks passed' env SUBSTRATE_METRICS_OUT="$T/policy-metrics" substrate-engine gate
    jq -es 'any(.[]; .name == "comments:y.sh" and .value == 0)' "$T/policy-metrics" >/dev/null \
        || fail 'a policy switch granted a new comment ceiling'
    printf '# Retry once more on failure.\n' >> y.sh
    expect 1 'y.sh:4: authored-comment:' substrate-engine gate
    ! grep -Fq 'y.sh:2: authored-comment:' "$T/out" || fail 'the switched policy reported unchanged text as new'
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
    expect 0 '' env PATH="$T/upgrade-kit/build:$PATH" \
        SUBSTRATE_ENGINE_BIN="$T/upgrade-kit/build/substrate-engine" SUBSTRATE_KIT_ROOT="$T/upgrade-kit" \
        "$T/upgrade-kit/bin/substrate" update --from-worktree --apply --checkpoint --accept-baseline --repo-only
    [ "$(git show HEAD:.substrate/VERSION)" = 1.0.0 ] || fail 'the docs upgrade did not checkpoint the new kit'
    git diff --quiet "$old" HEAD -- guide.md || fail 'the docs upgrade rewrote the grandfathered text'
    git show HEAD:substrate-baseline.json | jq -e '.metrics["prose:guide.md"] == 1' >/dev/null \
        || fail 'the docs upgrade did not record the grandfathered artifact'
    expect 0 'gate: all checks passed' "$T/upgrade-kit/build/substrate-engine" gate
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
    expect 0 'gate: all checks passed' ci push substrate-engine gate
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
    git show HEAD:guide.md | grep -Fq 'from the environment' || fail 'the scoped checkpoint did not commit the guide'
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
    expect 0 'checkpoint complete:' checkpoint --path target.sh
    jq -e '.metrics | (has("comments:y.sh") or has("prose:docs/existing.md") or has("comments:vendor/helper.sh")) | not' \
        substrate-baseline.json >/dev/null || fail 'tightening froze a missing slop key before adoption'
    expect 0 'gate: all checks passed' substrate-engine gate --update-baseline
    jq -e '.metrics["comments:y.sh"] == 1 and .metrics["prose:docs/existing.md"] == 1
        and .metrics["comments:vendor/helper.sh"] == 1' substrate-baseline.json >/dev/null \
        || fail 'adoption did not record the newly governed debt'
)

accept_counts() (
    local comparison="$1" selection="$2" reason='Keep the reviewed comments and prose after enabling directives'
    local -a compare=()
    fixture "$T/accept-counts-$comparison-$selection" 1.0.0 intent
    printf '# Driver timeout is in milliseconds.\nprintf "a\\n"\n# The API drops the first request after deploy.\nprintf "b\\n"\n' > source.sh
    printf '# The old parser shares its cache across requests.\nprintf "fixture\\n"\n' > unrecorded.sh
    printf 'The log shows %s after the label.\n\nThe report retains %s in the next paragraph.\n' "$artifact" "$artifact" > guide.md
    jq --arg comparison "$comparison" '.comment.policy = "directives"
        | if $comparison == "first-push" then
            .ratchet.tolerance["comments:source.sh"] = 1 | .budgets["prose:guide.md"] = 5
          else . end' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
    git add source.sh unrecorded.sh guide.md substrate.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: commit the stricter policy with existing debt'
    if [ "$comparison" = first-push ]; then
        git update-ref refs/remotes/origin/main HEAD
        push_event "$zeros" "$(git rev-parse HEAD)"
        compare=(ci push)
    fi
    expect 1 'comments:source.sh: 2 (best 1)' "${compare[@]}" substrate-engine gate
    local accept=--accept-regression
    if [ "$selection" = keyed ]; then
        expect 1 'source.sh:3: authored-comment:' "${compare[@]}" substrate-engine gate --accept-regression=dup_pct "--reason=$reason"
        grep -Fq 'guide.md:3: prose/artifacts:' "$T/out" || fail 'an unrelated acceptance hid a prose finding'
        grep -Fq 'FAIL 11-prose.sh' "$T/out" || fail 'an unrelated acceptance marked the prose check green'
        expect 1 'source.sh:3: authored-comment:' "${compare[@]}" substrate-engine gate --accept-regression=prose:guide.md "--reason=$reason"
        grep -Fq 'FAIL 10-comments.sh' "$T/out" || fail 'a prose-only acceptance marked the comment check green'
        expect 1 'unrecorded.sh:1: authored-comment:' "${compare[@]}" substrate-engine gate --accept-regression=comments:source.sh "--reason=$reason"
        ! grep -Fq 'source.sh:3: authored-comment:' "$T/out" || fail 'the accepted comment key still reported findings'
        accept='--accept-regression=comments:source.sh,comments:unrecorded.sh,prose:guide.md'
    fi
    expect 0 'gate: all checks passed' "${compare[@]}" "$KIT_ROOT/bin/substrate" baseline "$accept" --reason "$reason"
    jq -e --arg why "$reason" '. as $ledger | .metrics["comments:source.sh"] == 2 and .metrics["comments:unrecorded.sh"] == 1
        and .metrics["prose:guide.md"] == 2
        and all(["comments:source.sh","comments:unrecorded.sh","prose:guide.md"][];
            . as $key | $ledger.accepted[$key].reason == $why)' substrate-baseline.json >/dev/null \
        || fail 'reviewed slop acceptance did not record all real counts and reasons'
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
