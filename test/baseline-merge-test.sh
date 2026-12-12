#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin baseline-merge-test
export HOME="$T/home" XDG_CONFIG_HOME="$T/config" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_EDITOR=true JJ_USER=substrate JJ_EMAIL=substrate@localhost LC_ALL=C
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST CI
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$T/legacy"
CLI="$KIT_ROOT/bin/substrate"
ENGINE="${SUBSTRATE_ENGINE_BIN:-substrate-engine}"
prior='Topic approved a larger ceiling before landing'
approved='The merged fixture requires the measured larger ceiling'
conflict_driver='git merge-file %A %O %B'

expect_code() {
    local want="$1" rc=0
    shift
    "$@" > "$T/last.out" 2>&1 || rc=$?
    [ "$rc" -eq "$want" ] || fail "$* exited $rc, expected $want: $(cat "$T/last.out")"
}

write_baseline() {
    local cap="$1" reason="${2:-}"
    jq -n --argjson cap "$cap" --arg reason "$reason" '
        {direction: {dup_pct: "lo"}, metrics: {dup_pct: $cap}}
        | if $reason == "" then . else
            .accepted.dup_pct = {from: 1.21, to: $cap, at: "2026-01-01", reason: $reason}
          end' > substrate-baseline.json
}

assert_trunk() {
    cmp -s "$T/trunk.json" substrate-baseline.json || fail "resolution did not preserve the exact trunk baseline in $PWD"
}

guard() {
    jq -nc --arg cwd "$PWD" --arg cmd "$1" '{cwd: $cwd, hook_event_name: "PreToolUse", tool_name: "Bash", tool_input: {command: $cmd}}' \
        | "$ENGINE" hook protect-command
}

ask_for() {
    local result
    result=$(guard "$1") || fail "expected an approval request for $1"
    jq -e '.hookSpecificOutput.permissionDecision == "ask"' <<< "$result" >/dev/null \
        || fail "expected an approval request for $1, got $result"
}

finish_case() {
    local era="$1" measured="$2" ceiling="$3"
    assert_trunk
    if [ "$measured" = 1.23 ]; then
        expect_code 1 "$CLI" gate --tighten
        grep -Eq 'dup_pct: 1\.23 \(best 1\.2(0)?\)' "$T/last.out" || fail "regression was not measured against trunk: $(cat "$T/last.out")"
        assert_trunk
        expect_code 12 "$CLI" baseline --accept-regression=dup_pct
        grep -Fq 'requires --reason' "$T/last.out" || fail 'regression acceptance did not require a reason'
        assert_trunk
        ask_for "substrate baseline --accept-regression=dup_pct --reason '$approved'"
        expect_code 0 "$CLI" baseline --accept-regression=dup_pct --reason "$approved"
        jq -e --arg reason "$approved" '.metrics.dup_pct == 1.23 and (.accepted.dup_pct | .from == 1.20 and .to == 1.23 and .reason == $reason)' \
            substrate-baseline.json >/dev/null || fail 'the approved baseline did not record the actual measured regression'
        expect_code 0 "$CLI" gate
    elif [ "$era" = workspace ]; then
        printf 'proof: checkpoint\n' > checkpoint-proof.yml
        expect_code 0 "$CLI" checkpoint --message 'test: checkpoint after sync' --path checkpoint-proof.yml
        jq -e --argjson cap "$ceiling" '.metrics.dup_pct == $cap and .accepted.dup_pct == null' substrate-baseline.json >/dev/null \
            || fail "the checkpoint wrote the wrong ceiling for $measured"
    else
        expect_code 0 "$CLI" gate --tighten
        jq -e --argjson cap "$ceiling" '.metrics.dup_pct == $cap and .accepted.dup_pct == null' substrate-baseline.json >/dev/null \
            || fail "tightening wrote the wrong ceiling for $measured"
    fi
}

(
    cd "$T/legacy"
    git init -q -b main
    mkdir .substrate
    printf '0.4.7\n' > .substrate/VERSION
    expect_code 0 "$CLI" __maintenance-sync repo-runtime
    if git config --local --get merge.substrate-baseline.driver >/dev/null; then
        fail 'legacy kit installed the merge driver'
    fi
    [ "$(git check-attr merge -- substrate-baseline.json)" = 'substrate-baseline.json: merge: unspecified' ] \
        || fail 'legacy kit installed the merge attribute'
    expect_code 2 "$CLI" baseline resolve
    grep -Fq 'requires a 1.x kit' "$T/last.out" || fail 'legacy kit did not explain why baseline resolve is unavailable'
)

scratch_repo_init "$T/git" base || fail 'fixture init failed'
printf '1.0.0\n' > .substrate/VERSION
checks=$("$ENGINE" gate --list-checks | awk '{print $2}' | jq -Rsc 'split("\n")[:-1]')
jq --argjson checks "$checks" '.checks.disabled = $checks | .ratchet.tolerance.dup_pct = 0.01' substrate.json > "$T/config.json"
mv "$T/config.json" substrate.json
cat > .substrate/checks.d/70-merge-metric.sh <<'SH'
#!/usr/bin/env bash
set -euo pipefail
source "$SUBSTRATE_DIR/gate-lib.sh"
value=1.25
if [ -f "$REPO_ROOT/trunk-ready.txt" ]; then
    value=1.20
    if [ -f "$REPO_ROOT/topic-metric.txt" ]; then
        value=$(<"$REPO_ROOT/topic-metric.txt")
    fi
fi
metric dup_pct "$value"
SH
chmod +x .substrate/checks.d/70-merge-metric.sh
write_baseline 1.21
printf 'common\n' > ordinary.txt
git add -A
git commit -qm 'test: initial baseline' --no-verify
fork=$(git rev-parse HEAD)
write_baseline 1.20
printf 'ready\n' > trunk-ready.txt
printf 'trunk\n' > ordinary.txt
git add -A
git commit -qm 'test: trunk moves its baseline' --no-verify
cp substrate-baseline.json "$T/trunk.json"
common=$(git rev-parse --git-common-dir)
printf 'ordinary.txt text' > "$common/info/attributes"
git worktree add -q --detach "$T/install checkout" main
(
    cd "$T/install checkout"
    expect_code 0 "$CLI" __maintenance-sync repo-runtime
    expect_code 0 "$CLI" __maintenance-sync repo-runtime
    [ "$(git check-attr merge -- substrate-baseline.json)" = 'substrate-baseline.json: merge: substrate-baseline' ] \
        || fail 'linked checkout cannot see the merge driver attribute'
)
[ "$(git config --local --get-all merge.substrate-baseline.driver)" = 'substrate-engine baseline merge %O %A %B %P' ] \
    || fail 'merge driver was not installed once in shared Git config'
[ "$(cat "$common/info/attributes")" = $'ordinary.txt text\nsubstrate-baseline.json merge=substrate-baseline' ] \
    || fail 'the installer discarded an existing attribute or duplicated its rule'

seed_git_topic() {
    local value="$1"
    write_baseline 1.25 "$prior"
    printf '%s\n' "$value" > topic-metric.txt
    if [ "${2:-}" = merge ]; then
        printf 'topic\n' > ordinary.txt
    fi
    git add -A
    git commit -qm 'test: topic moves its baseline' --no-verify
}

for spec in regression:1.23:1.23 improvement:1.19:1.19 tolerance:1.205:1.20; do
    IFS=: read -r name measured limit <<< "$spec"
    for verb in rebase merge; do
        dir="$T/$verb-$name checkout"
        git worktree add -qb "$verb-$name" "$dir" "$fork"
        (
            cd "$dir"
            seed_git_topic "$measured"
            expect_code 0 git "$verb" main
            grep -Fq "$prior" "$T/last.out" || fail "$verb hid the earlier acceptance"
            git show HEAD:substrate-baseline.json | cmp -s "$T/trunk.json" - || fail "$verb committed a non-trunk ceiling"
            finish_case git "$measured" "$limit"
        )
    done
done

for verb in rebase merge; do
    trunk=main
    status=0
    remaining=
    if [ "$verb" = merge ]; then
        git branch -m main master
        trunk=master
        status=1
        remaining=ordinary.txt
    fi
    dir="$T/manual-$verb"
    git worktree add -qb "manual-$verb" "$dir" "$fork"
    (
        cd "$dir"
        seed_git_topic 1.23 "$verb"
        expect_code 1 git -c "merge.substrate-baseline.driver=$conflict_driver" "$verb" "$trunk"
        grep -q '^<<<<<<<' substrate-baseline.json || fail "$verb fixture did not create a baseline conflict"
        out=$(guard 'substrate baseline resolve') || fail 'guard blocked baseline resolution'
        [ -z "$out" ] || fail "baseline resolution asked for approval: $out"
        expect_code 2 guard 'substrate-engine baseline merge base substrate-baseline.json theirs'
        expect_code "$status" "$CLI" baseline resolve
        assert_trunk
        [ "$(git diff --name-only --diff-filter=U)" = "$remaining" ] || fail "$verb changed which non-baseline paths conflict"
        git show :substrate-baseline.json | cmp -s "$T/trunk.json" - || fail "$verb did not stage the exact trunk baseline"
    )
    if [ "$trunk" = master ]; then
        git branch -m master main
    fi
done

git worktree add -qb side-a "$T/side-a" "$fork"
git worktree add -qb side-b "$T/side-b" "$fork"
(
    cd "$T/side-b"
    jq '.direction.dup_pct = "hi"' substrate-baseline.json > "$T/side.json"
    mv "$T/side.json" substrate-baseline.json
    git commit -qam 'test: change direction' --no-verify
)
(
    cd "$T/side-a"
    write_baseline 1.19
    git commit -qam 'test: change ceiling' --no-verify
    expect_code 1 git merge side-b
    grep -q '^<<<<<<<' substrate-baseline.json || fail 'merge without a trunk side did not leave conflict markers'
    cp substrate-baseline.json "$T/untouched.json"
    expect_code 2 "$CLI" baseline resolve
    cmp -s "$T/untouched.json" substrate-baseline.json || fail 'resolve guessed a side without a trunk match'
    expect_code 0 "$CLI" baseline resolve --onto side-a
    git show HEAD:substrate-baseline.json | cmp -s substrate-baseline.json - || fail 'explicit onto revision was not used'
)

seed_jj_chain() {
    local value="$1" ordinary="${2:-}"
    write_baseline 1.22 "$prior first"
    printf '%s\n' "$value" > topic-metric.txt
    if [ -n "$ordinary" ]; then
        printf 'topic\n' > ordinary.txt
    fi
    jj new -m 'test: branch revises the baseline again'
    write_baseline 1.24 "$prior second"
    printf 'second\n' > branch-two.txt
    jj new -m 'test: branch reaches 1.25'
    write_baseline 1.25 "$prior third"
    printf 'third\n' > branch-three.txt
    jj new
}

assert_jj_chain() {
    local revs rev
    revs=$(jj log --no-graph -r 'main..@' -T 'commit_id ++ "\n"')
    for rev in $revs; do
        jj file show -r "$rev" substrate-baseline.json | cmp -s "$T/trunk.json" - || fail "jj revision $rev kept the branch ceiling"
    done
}

git clone -q --single-branch "$T/git" "$T/jj"
cd "$T/jj"
jj git init --colocate
for spec in regression:1.23:1.23 improvement:1.19:1.19 tolerance:1.205:1.20; do
    IFS=: read -r name measured limit <<< "$spec"
    dir=$("$CLI" workspace new "$name" --from "$fork" --json | jq -er .path)
    (
        cd "$dir"
        seed_jj_chain "$measured"
        out=$(guard 'substrate workspace sync') || fail 'guard blocked workspace sync'
        [ -z "$out" ] || fail "workspace sync asked for approval: $out"
        ask_for 'substrate baseline'
        if [ "$name" = regression ]; then
            expect_code 1 "$CLI" workspace sync --json
            grep -Eq 'dup_pct: 1\.23 \(best 1\.2(0)?\)' "$T/last.out" || fail "workspace sync did not report the regression: $(cat "$T/last.out")"
        else
            expect_code 0 "$CLI" workspace sync --json
            jq -e '.status == "green"' "$T/last.out" >/dev/null || fail 'workspace sync did not finish green'
        fi
        grep -Fq "$prior third" "$T/last.out" || fail 'workspace sync missed the latest branch acceptance context'
        [ "$(jj log --count -r 'main..@ & conflicts()')" = 0 ] || fail 'jj sync left a conflicted revision'
        [ "$(jj log --count -r 'main..@ ~ @')" = 3 ] || fail 'jj sync lost branch revisions'
        assert_jj_chain
        finish_case workspace "$measured" "$limit"
    )
done

dir=$("$CLI" workspace new direct --from "$fork" --json | jq -er .path)
cd "$dir"
seed_jj_chain 1.23 ordinary
jj rebase --revisions='main..@' --onto main
[ "$(jj log --count -r 'main..@ & conflicts()')" -ge 3 ] || fail 'jj fixture did not produce a conflicted chain'
expect_code 1 "$CLI" baseline resolve --onto main
assert_jj_chain
conflicts=$(jj resolve --list)
case "$conflicts" in
    *substrate-baseline.json*) fail "jj resolve did not leave just the ordinary conflict: $conflicts" ;;
    ordinary.txt*) ;;
    *) fail "ordinary conflict was lost: $conflicts" ;;
esac
cd "$T/git"
git worktree add -qb branch-only "$T/branch-only" main
(
    cd "$T/branch-only"
    write_baseline 1.25 "$prior"
    git commit -qam 'test: only the topic moves its baseline' --no-verify
)
printf 'later\n' > trunk-later.txt
git add trunk-later.txt
git commit -qm 'test: trunk moves without touching its baseline' --no-verify
(
    cd "$T/branch-only"
    expect_code 0 git rebase main
    jq -e --arg reason "$prior" '.metrics.dup_pct == 1.25 and .accepted.dup_pct.reason == $reason' substrate-baseline.json >/dev/null \
        || fail 'a clean rebase dropped a baseline change made only on the branch'
    cp substrate-baseline.json "$T/branch-only.json"
    expect_code 0 "$CLI" baseline resolve
    cmp -s "$T/branch-only.json" substrate-baseline.json || fail 'resolve rewrote a baseline that had no conflict'
)
cd "$T/jj"
jj bookmark track main --remote=origin
dir=$("$CLI" workspace new branch-sync --from main --json | jq -er .path)
(
    cd "$dir"
    write_baseline 1.25 "$prior"
    printf '1.23\n' > topic-metric.txt
    jj new -m 'test: only the branch moves its baseline'
    expect_code 0 "$CLI" workspace sync --json
    jq -e '.status == "green"' "$T/last.out" >/dev/null || fail "workspace sync did not gate a branch-only baseline against the branch ceiling: $(cat "$T/last.out")"
    [ -f trunk-later.txt ] || fail 'workspace sync did not replay the branch onto the moved trunk'
    jq -e --arg reason "$prior" '.metrics.dup_pct == 1.25 and .accepted.dup_pct.reason == $reason' substrate-baseline.json >/dev/null \
        || fail 'workspace sync dropped a baseline change made only on the branch'
)
printf '%s passed\n' "$SUITE"
