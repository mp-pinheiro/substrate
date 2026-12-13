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
    expect 2 'actions/checkout fetch-depth: 0' ci push substrate-engine gate
    pr_event "$absent" "$candidate"
    expect 2 'actions/checkout fetch-depth: 0' ci pull_request substrate-engine gate

    git update-ref refs/remotes/origin/main "$base"
    git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/main
    push_event "$zeros" "$candidate"
    expect 1 'compared with origin/main at' ci push substrate-engine gate
    push_event "$absent" "$candidate"
    expect 1 'compared with origin/main at' ci push substrate-engine gate
    rewritten=$(git commit-tree "$(git rev-parse "$base^{tree}")" -m 'chore: rewritten tip')
    push_event "$rewritten" "$candidate"
    expect 1 'compared with origin/main at' ci push substrate-engine gate
    expect 1 'compared with origin/HEAD at' substrate-engine gate

    push_event "$candidate" "$candidate"
    expect 0 'green receipt recorded' ci push /usr/bin/bash .substrate/push-gate.sh
    expect 0 'exact-state receipt accepted' ci push /usr/bin/bash .substrate/push-gate.sh
    push_event "$base" "$candidate"
    expect 1 '' ci push substrate-engine receipt matches
    expect 2 "$comment_finding" ci push /usr/bin/bash .substrate/push-gate.sh
    expect 0 'gate: all checks passed' ci push env SUBSTRATE_DEPENDENCY_BASE="$(git rev-parse "$candidate^{tree}")" substrate-engine gate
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

printf 'slop-gate-base-test: checkpoint, merge, CI and receipt cases passed\n'
