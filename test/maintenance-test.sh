#!/usr/bin/env bash
# End-to-end maintenance transactions across Git, Jujutsu, recovery, and external phases.
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
T=$(mktemp -d)
ORIGINAL_HOME=$HOME
trap 'export HOME="$ORIGINAL_HOME"; rm -rf "$T"' EXIT

fail() { printf 'maintenance-test FAIL: %s\n' "$1" >&2; exit 1; }
configure_git() {
    git config user.email substrate@localhost
    git config user.name substrate
}
assert_exact_commit() {
    local receipt="$1" commit actual expected
    commit=$(jq -r '.repository.commit' "$receipt")
    actual=$(mktemp)
    expected=$(mktemp)
    git diff-tree --root --name-only -r --no-commit-id "$commit" -- | LC_ALL=C sort > "$actual" \
        || { rm -f "$actual" "$expected"; return 1; }
    jq -r '.repository.changedPaths[]' "$receipt" | LC_ALL=C sort > "$expected" \
        || { rm -f "$actual" "$expected"; return 1; }
    cmp -s "$actual" "$expected"
    local rc=$?
    rm -f "$actual" "$expected"
    return "$rc"
}

mkdir -p "$T/git-home" "$T/git-repo" "$T/remote.git"
export HOME="$T/git-home"
export SUBSTRATE_NO_USER_HARNESS=1
git init -q --bare "$T/remote.git"
cd "$T/git-repo" || exit 9
git init -q --initial-branch=main
configure_git
printf '#!/usr/bin/env bash\nprintf "clean\\n"\n' > app.sh
chmod +x app.sh
git add app.sh
git commit -qm 'chore: seed app'
git remote add origin "$T/remote.git"
. "$KIT_ROOT/test/lib/legacy-kit.sh"
LEGACY_KIT="$T/kit-legacy"
legacy_kit_copy "$KIT_ROOT" "$LEGACY_KIT" || fail "prepare the 0.x kit fixture"
export SUBSTRATE_ENGINE_BIN="$LEGACY_KIT/build/substrate-engine" PATH="$LEGACY_KIT/build:$PATH" SUBSTRATE_VENDOR_FROM_WORKTREE=1

"$LEGACY_KIT/bin/substrate" bootstrap --profile shell --checkpoint --accept-baseline --repo-only > "$T/git-init.out" 2>&1 \
    || { cat "$T/git-init.out" >&2; fail "clean Git kickstart failed"; }
receipt=.git/substrate/maintenance-receipt.json
jq -e '.operation == "bootstrap" and .repository.status == "committed" and .noPush == true' "$receipt" >/dev/null \
    || fail "clean Git receipt is incomplete"
if git --git-dir="$T/remote.git" show-ref --verify refs/heads/main >/dev/null 2>&1; then
    fail "kickstart pushed to the remote"
fi

mkdir -p checks.d
printf '#!/usr/bin/env bash\nexit 0\n' > checks.d/85-local.sh
chmod +x checks.d/85-local.sh
git add checks.d/85-local.sh
git commit -q --no-verify -m 'chore: add local check'
printf 'dirty-user-work\n' >> app.sh
dirty_hash=$(sha256sum app.sh)
head_before=$(git rev-parse HEAD)
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/git-dirty.out" 2>&1 \
    || { cat "$T/git-dirty.out" >&2; fail "dirty-work maintenance failed"; }
[ "$dirty_hash" = "$(sha256sum app.sh)" ] || fail "maintenance changed unrelated dirty work"
[ "$(git status --porcelain=v1 -- app.sh)" = ' M app.sh' ] || fail "maintenance absorbed unrelated dirty work"
[ "$head_before" != "$(git rev-parse HEAD)" ] || fail "managed maintenance paths were not committed"
assert_exact_commit "$receipt" || fail "Git maintenance commit differs from its receipt"
".substrate/push-gate.sh" > "$T/dirty-push-gate.out" 2>&1 \
    || fail "exact receipt rejected preserved dirty work"
grep -q 'exact-state receipt accepted' "$T/dirty-push-gate.out" \
    || fail "push guard did not reuse the maintenance receipt"
if git --git-dir="$T/remote.git" show-ref --verify refs/heads/main >/dev/null 2>&1; then
    fail "dirty-work maintenance pushed to the remote"
fi

baseline_hash=$(sha256sum substrate-baseline.json)
head_before=$(git rev-parse HEAD)
printf ' ' >> substrate-baseline.json
if "$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/overlap.out" 2>&1; then
    fail "maintenance accepted a dirty baseline"
fi
grep -q 'overlaps dirty managed paths: substrate-baseline.json' "$T/overlap.out" \
    || fail "dirty overlap refusal was not actionable"
[ "$head_before" = "$(git rev-parse HEAD)" ] || fail "dirty overlap advanced the repository"
git restore substrate-baseline.json
[ "$baseline_hash" = "$(sha256sum substrate-baseline.json)" ] || fail "dirty overlap changed the baseline"

printf '#!/usr/bin/env bash\nexit 0\n' > checks.d/86-concurrent.sh
chmod +x checks.d/86-concurrent.sh
git add checks.d/86-concurrent.sh
git commit -q --no-verify -m 'chore: add concurrent check'
cat > "$T/drift.sh" <<'EOF'
#!/usr/bin/env bash
printf 'concurrent-drift\n' >> "$1/app.sh"
EOF
chmod +x "$T/drift.sh"
head_before=$(git rev-parse HEAD)
export SUBSTRATE_MAINTENANCE_TESTING=1
export SUBSTRATE_MAINTENANCE_TEST_HOOK="$T/drift.sh"
if "$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/concurrent.out" 2>&1; then
    fail "maintenance accepted concurrent working-copy drift"
fi
unset SUBSTRATE_MAINTENANCE_TEST_HOOK SUBSTRATE_MAINTENANCE_TESTING
grep -q 'working copy changed while rendering maintenance candidate' "$T/concurrent.out" \
    || fail "concurrent drift refusal was not actionable"
[ "$head_before" = "$(git rev-parse HEAD)" ] || fail "concurrent drift advanced the repository"
[ ! -e .substrate/checks.d/86-concurrent.sh ] || fail "concurrent drift applied the candidate"
git restore app.sh

for state in prepared applying applied incomplete; do
    check="checks.d/87-$state-recovery.sh"
    printf '#!/usr/bin/env bash\nexit 0\n' > "$check"
    chmod +x "$check"
    git add "$check" && git commit -q --no-verify -m "chore: add $state recovery check" \
        || fail "$state: could not commit the recovery fixture"
    fail_at=SUBSTRATE_MAINTENANCE_FAIL_AFTER
    if [ "$state" = applied ]; then
        fail_at=SUBSTRATE_MAINTENANCE_FAIL_COMMIT
    fi
    if [ "$state" = prepared ]; then
        cp -a .substrate "$T/prepared-substrate" || fail "could not save the prepared preimage"
    fi
    if env SUBSTRATE_MAINTENANCE_TESTING=1 "$fail_at=1" \
        "$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/incomplete.out" 2>&1; then
        fail "$state: injected interruption unexpectedly passed"
    fi
    recovery_id=$(jq -er 'select(.repository.status == "incomplete") | .id' "$receipt") \
        || fail "$state: interruption did not persist an incomplete receipt"
    candidate=$(jq -er '.repository.candidatePath' "$receipt") \
        || fail "$state: receipt did not name the retained candidate"
    [ -d "$candidate/.git" ] || fail "$state: interruption lost the candidate"
    if [ "$state" = prepared ]; then
        mv .substrate "$T/partially-applied" && mv "$T/prepared-substrate" .substrate \
            || fail "could not restore the prepared preimage"
        [ -z "$(git status --porcelain=v1 --untracked-files=all)" ] || fail "prepared fixture still has applied changes"
    fi
    if [ "$state" != incomplete ]; then
        jq --arg state "$state" '.repository.status = $state |
            if $state == "prepared" then .repository.units |= map(del(.applied)) else . end' \
            "$receipt" > "$T/resume.json" && mv "$T/resume.json" "$receipt" \
            || fail "$state: could not stage the recovery receipt"
    fi
    "$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/recovery.out" 2>&1 \
        || { cat "$T/recovery.out" >&2; fail "$state: interrupted transaction did not resume"; }
    jq -e --arg id "$recovery_id" '.id == $id and .repository.status == "committed" and
        .repository.candidatePath == null and .repoRuntime.status == "passed"' "$receipt" >/dev/null \
        || fail "$state: recovery did not finish the retained transaction"
    git cat-file -e "HEAD:.substrate/$check" || fail "$state: recovery did not commit the managed check"
    [ -z "$(git status --porcelain=v1 --untracked-files=all)" ] || fail "$state: recovery left pending work"
    printf 'maintenance-test: resumed %s from its retained candidate\n' "$state"
done
head_before=$(git rev-parse HEAD)
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/idempotent.out" 2>&1 \
    || fail "idempotent maintenance rerun failed"
[ "$head_before" = "$(git rev-parse HEAD)" ] || fail "idempotent rerun created another commit"
jq -e '.repository.status == "committed" and (.repository.changedPaths | length) == 0' "$receipt" >/dev/null \
    || fail "idempotent rerun did not issue an exact no-change receipt"

printf '#!/usr/bin/env bash\nexit 0\n' > checks.d/88-commit-recovery.sh
chmod +x checks.d/88-commit-recovery.sh
git add checks.d/88-commit-recovery.sh
git commit -q --no-verify -m 'chore: add commit recovery check'
head_before=$(git rev-parse HEAD)
export SUBSTRATE_MAINTENANCE_TESTING=1
export SUBSTRATE_MAINTENANCE_FAIL_COMMIT=1
if "$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/commit-fail.out" 2>&1; then
    fail "injected exact-commit failure unexpectedly passed"
fi
unset SUBSTRATE_MAINTENANCE_FAIL_COMMIT SUBSTRATE_MAINTENANCE_TESTING
jq -e '.repository.status == "incomplete"' "$receipt" >/dev/null \
    || fail "exact-commit failure did not persist resumable state"
[ "$head_before" = "$(git rev-parse HEAD)" ] || fail "failed exact commit advanced the repository"
[ -e .substrate/checks.d/88-commit-recovery.sh ] \
    || fail "exact-commit failure did not occur after managed apply"
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/commit-recovery.out" 2>&1 \
    || { cat "$T/commit-recovery.out" >&2; fail "applied transaction did not resume its exact commit"; }
jq -e '.repository.status == "committed"' "$receipt" >/dev/null \
    || fail "exact-commit recovery did not finish"
[ "$head_before" != "$(git rev-parse HEAD)" ] || fail "exact-commit recovery did not advance the repository"
[ -z "$(git status --porcelain=v1 --untracked-files=all)" ] \
    || fail "exact-commit recovery left managed paths pending"

assert_applied_retired() {
    local id
    id=$(jq -er --arg check ".substrate/$2" 'select(.repository.status == "applied" and
        .repository.checkpointRequested == false and .repository.candidatePath == null and
        any(.repository.units[]; .path == ".substrate" and .applied == true) and
        any(.repository.changedPaths[]; . == $check or . == ".substrate")) | .id' "$receipt") \
        || fail "$1: applied receipt kept its candidate or lost units: $(cat "$receipt")"
    [ ! -e ".git/substrate/maintenance/$id" ] || fail "$1: completed transaction $id left its directory"
    printf '%s\n' "$id"
}
printf '#!/usr/bin/env bash\nexit 0\n' > checks.d/89-applied.sh
chmod +x checks.d/89-applied.sh
git add checks.d/89-applied.sh
git commit -q --no-verify -m 'chore: add applied-state check'
printf 'pending user draft\n' > pending-user.txt
pending_hash=$(sha256sum pending-user.txt)
head_before=$(git rev-parse HEAD)
"$LEGACY_KIT/bin/substrate" bootstrap --repo-only > "$T/applied-first.out" 2>&1 \
    || fail "non-checkpoint maintenance failed"
first_id=$(assert_applied_retired "first non-checkpoint run" checks.d/89-applied.sh) || exit 1
[ "$head_before" = "$(git rev-parse HEAD)" ] || fail "non-checkpoint maintenance advanced the repository"
"$LEGACY_KIT/bin/substrate" bootstrap --repo-only > "$T/applied-second.out" 2>&1 \
    || fail "repeated non-checkpoint maintenance failed"
second_id=$(assert_applied_retired "second non-checkpoint run" checks.d/89-applied.sh) || exit 1
[ "$first_id" != "$second_id" ] || fail "repeated non-checkpoint maintenance reused transaction $first_id"
[ ! -e ".git/substrate/maintenance/$first_id" ] || fail "repeated maintenance restored $first_id"
[ "$head_before" = "$(git rev-parse HEAD)" ] || fail "repeated non-checkpoint maintenance advanced the repository"
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/applied-checkpoint.out" 2>&1 \
    || fail "applied maintenance did not checkpoint on request"
jq -e '.repository.status == "committed" and any(.repository.changedPaths[]; . == ".substrate/checks.d/89-applied.sh")' "$receipt" >/dev/null \
    || fail "applied maintenance checkpoint was not recorded"
[ "$(git rev-list --count "$head_before..HEAD")" -eq 1 ] || fail "applied maintenance did not commit exactly once"
assert_exact_commit "$receipt" || fail "applied maintenance commit differs from its authorized units"
[ ! -e ".git/substrate/maintenance/$(jq -r .id "$receipt")" ] || fail "checkpoint left its completed transaction"
[ "$(git status --porcelain=v1 --untracked-files=all)" = '?? pending-user.txt' ] \
    || fail "applied maintenance checkpoint left managed paths pending or absorbed user work"
[ "$pending_hash" = "$(sha256sum pending-user.txt)" ] || fail "applied maintenance changed unrelated pending work"

printf '#!/usr/bin/env bash\nexit 0\n' > checks.d/90-resume.sh
chmod +x checks.d/90-resume.sh
git add checks.d/90-resume.sh
git commit -q --no-verify -m 'chore: add non-checkpoint recovery check'
head_before=$(git rev-parse HEAD)
if env SUBSTRATE_MAINTENANCE_TESTING=1 SUBSTRATE_MAINTENANCE_FAIL_AFTER=1 \
    "$LEGACY_KIT/bin/substrate" bootstrap --repo-only > "$T/apply-fail.out" 2>&1; then
    fail "injected non-checkpoint interruption unexpectedly passed"
fi
resume_id=$(jq -er 'select(.repository.status == "incomplete" and .repository.checkpointRequested == false) | .id' "$receipt") \
    || fail "non-checkpoint interruption did not persist an incomplete receipt"
resume_candidate=$(jq -er '.repository.candidatePath' "$receipt") || fail "interrupted receipt lost its candidate"
[ "$resume_candidate" = "$PWD/.git/substrate/maintenance/$resume_id/candidate" ] && [ -d "$resume_candidate/.git" ] \
    || fail "non-checkpoint interruption did not retain its own candidate"
printf 'drift\n' > .substrate/drift.txt
if "$LEGACY_KIT/bin/substrate" bootstrap --repo-only > "$T/apply-drift.out" 2>&1; then
    fail "recovery accepted drift in a managed unit"
fi
grep -q 'maintenance recovery blocked by drift at .substrate$' "$T/apply-drift.out" \
    || fail "drifted recovery refusal was not actionable: $(cat "$T/apply-drift.out")"
[ -d "$resume_candidate/.git" ] || fail "drift refusal discarded the retained candidate"
rm .substrate/drift.txt
sibling=".git/substrate/maintenance/$resume_id-sibling"
mkdir -p "$sibling/candidate/.git"
jq --arg path "$PWD/$sibling/candidate" '.repository.candidatePath = $path' "$receipt" > "$T/misdirected.json" \
    && cp "$receipt" "$T/resume-receipt.json" && mv "$T/misdirected.json" "$receipt" || fail "could not misdirect the receipt"
if "$LEGACY_KIT/bin/substrate" bootstrap --repo-only > "$T/apply-misdirected.out" 2>&1; then
    fail "recovery accepted a candidate outside its transaction"
fi
grep -q 'resume: incomplete transaction candidate path is invalid' "$T/apply-misdirected.out" \
    || fail "misdirected candidate refusal was not actionable: $(cat "$T/apply-misdirected.out")"
[ -d "$sibling/candidate/.git" ] && [ -d "$resume_candidate/.git" ] || fail "misdirected recovery removed a transaction"
rm -r "$sibling"
mv "$T/resume-receipt.json" "$receipt"
if "$LEGACY_KIT/bin/substrate" bootstrap --repo-only > "$T/apply-resume.out" 2>&1; then
    fail "0.x non-checkpoint recovery changed its exit status"
fi
jq -e --arg id "$resume_id" '.id == $id and .repository.status == "applied" and .repository.candidatePath == null' "$receipt" >/dev/null \
    || fail "non-checkpoint recovery did not publish its terminal receipt"
[ ! -e ".git/substrate/maintenance/$resume_id" ] || fail "non-checkpoint recovery kept its completed transaction"
[ -x .substrate/checks.d/90-resume.sh ] || fail "non-checkpoint recovery did not apply the managed check"
[ "$head_before" = "$(git rev-parse HEAD)" ] || fail "non-checkpoint recovery advanced the repository"
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/apply-resume-checkpoint.out" 2>&1 \
    || fail "recovered maintenance did not checkpoint"
[ "$(git status --porcelain=v1 --untracked-files=all)" = '?? pending-user.txt' ] \
    || fail "recovered maintenance checkpoint left managed paths pending"
rm pending-user.txt

for n in 1 2 3 4 5 6; do printf '# regression %s\n' "$n" >> app.sh; done
git add app.sh
git commit -q --no-verify -m 'chore: seed metric regression'
baseline_hash=$(sha256sum substrate-baseline.json)
head_before=$(git rev-parse HEAD)
if "$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --accept-baseline --repo-only > "$T/regression.out" 2>&1; then
    fail "existing baseline regression was accepted implicitly"
fi
grep -q 'beyond their grandfathered baseline' "$T/regression.out" \
    || fail "baseline regression refusal was not actionable"
[ "$baseline_hash" = "$(sha256sum substrate-baseline.json)" ] || fail "failed regression changed the baseline"
[ "$head_before" = "$(git rev-parse HEAD)" ] || fail "failed regression advanced the repository"

mkdir -p "$T/external-home" "$T/external-repo"
export HOME="$T/external-home"
cd "$T/external-repo" || exit 9
git init -q --initial-branch=main
configure_git
printf '#!/usr/bin/env bash\nprintf "external\\n"\n' > app.sh
chmod +x app.sh
git add app.sh
git commit -qm 'chore: seed external fixture'
export SUBSTRATE_MAINTENANCE_TESTING=1
export SUBSTRATE_MAINTENANCE_FAIL_PHASE=runtime
if "$LEGACY_KIT/bin/substrate" bootstrap --profile shell --checkpoint --accept-baseline --repo-only > "$T/runtime-fail.out" 2>&1; then
    fail "injected repository runtime failure unexpectedly passed"
fi
unset SUBSTRATE_MAINTENANCE_FAIL_PHASE SUBSTRATE_MAINTENANCE_TESTING
external_receipt=.git/substrate/maintenance-receipt.json
jq -e '.repository.status == "committed" and .repoRuntime.status == "failed"' "$external_receipt" >/dev/null \
    || fail "repository runtime failure corrupted the repository phase"
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/runtime-stabilize.out" 2>&1 \
    || fail "runtime repair stabilization failed"
external_commit=$(git rev-parse HEAD)
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/runtime-repair.out" 2>&1 \
    || fail "repository runtime repair failed"
[ "$external_commit" = "$(git rev-parse HEAD)" ] || fail "runtime repair created another repository commit"
jq -e '.repoRuntime.status == "passed"' "$external_receipt" >/dev/null \
    || fail "repository runtime repair was not recorded"

unset SUBSTRATE_NO_USER_HARNESS
export SUBSTRATE_MAINTENANCE_TESTING=1
export SUBSTRATE_MAINTENANCE_FAIL_PHASE=harness
if "$LEGACY_KIT/bin/substrate" bootstrap --checkpoint > "$T/harness-fail.out" 2>&1; then
    fail "injected user harness failure unexpectedly passed"
fi
unset SUBSTRATE_MAINTENANCE_FAIL_PHASE SUBSTRATE_MAINTENANCE_TESTING
jq -e '.repository.status == "committed" and .userHarness.status == "failed"' "$external_receipt" >/dev/null \
    || fail "user harness failure corrupted the repository phase"
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint > "$T/harness-repair.out" 2>&1 \
    || fail "user harness repair failed"
export SUBSTRATE_NO_USER_HARNESS=1
[ "$external_commit" = "$(git rev-parse HEAD)" ] || fail "harness repair created another repository commit"
jq -e '.userHarness.status == "passed"' "$external_receipt" >/dev/null \
    || fail "user harness repair was not recorded"
[ -f "$HOME/.local/state/substrate/harness-receipt.json" ] \
    || fail "user harness receipt was not written"

mkdir -p "$T/jj-home" "$T/jj-repo"
export HOME="$T/jj-home"
cd "$T/jj-repo" || exit 9
git init -q --initial-branch=main
configure_git
printf '#!/usr/bin/env bash\nprintf "clean\\n"\n' > app.sh
chmod +x app.sh
git add app.sh
git commit -qm 'chore: seed jj app'
jj git init --colocate >/dev/null 2>&1 || fail "Jujutsu fixture initialization failed"
jj config set --repo user.name 'Substrate Test'
jj config set --repo user.email substrate@localhost
"$LEGACY_KIT/bin/substrate" bootstrap --profile shell --checkpoint --accept-baseline --repo-only > "$T/jj-init.out" 2>&1 \
    || { cat "$T/jj-init.out" >&2; fail "Jujutsu kickstart failed"; }
mkdir -p checks.d
printf '#!/usr/bin/env bash\nexit 0\n' > checks.d/85-jj.sh
chmod +x checks.d/85-jj.sh
jj commit -m 'chore: add jj local check' checks.d/85-jj.sh >/dev/null 2>&1 \
    || fail "Jujutsu source fixture commit failed"
printf 'dirty-jj-work\n' >> app.sh
jj_dirty_hash=$(sha256sum app.sh)
mkdir -p 'src/routes/[...rest]'
printf '#!/usr/bin/env bash\nprintf "rest\\n"\n' > 'src/routes/[...rest]/+page.sh'
"$LEGACY_KIT/bin/substrate" bootstrap --checkpoint --repo-only > "$T/jj-maintenance.out" 2>&1 \
    || { cat "$T/jj-maintenance.out" >&2; fail "Jujutsu maintenance failed"; }
jj_receipt=.git/substrate/maintenance-receipt.json
jq -e '.repository.status == "committed" and .repository.vcs == "jj" and .noPush == true' "$jj_receipt" >/dev/null \
    || fail "Jujutsu receipt is incomplete"
[ "$jj_dirty_hash" = "$(sha256sum app.sh)" ] || fail "Jujutsu maintenance changed unrelated work"
grep -qxF 'src/routes/[...rest]/+page.sh' < <(jj diff --name-only) \
    || fail "Jujutsu maintenance did not preserve a pending rest-parameter route"
assert_exact_commit "$jj_receipt" || fail "Jujutsu maintenance commit differs from its receipt"
substrate-engine maintenance receipt-matches \
    || fail "Jujutsu exact receipt rejected preserved dirty work"

v1_maintenance() {
    local kit="$T/kit-v1" head receipt=.git/substrate/maintenance-receipt.json id
    mkdir -p "$kit/build" "$T/v1-home" "$T/v1-repo"
    cp -R "$KIT_ROOT"/{bin,core,profiles,skills,agents} "$kit/" || fail "copy 1.x kit fixture"
    printf '1.0.0\n' > "$kit/VERSION"
    (cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' \
        -o "$kit/build/substrate-engine" ./cmd/substrate-engine) || fail "build 1.x engine fixture"
    export HOME="$T/v1-home" SUBSTRATE_ENGINE_BIN="$kit/build/substrate-engine" PATH="$kit/build:$PATH"
    substrate-engine pin emit > "$kit/engine.json" || fail "pin 1.x engine fixture"
    cd "$T/v1-repo" || exit 9
    git init -q --initial-branch=main
    configure_git
    printf '#!/usr/bin/env bash\nprintf "v1\\n"\n' > app.sh
    chmod +x app.sh
    mkdir .claude
    printf '{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"bash repo-hook.sh"}]}]}}\n' > .claude/settings.json
    chmod 444 .claude/settings.json
    git add app.sh .claude/settings.json
    git commit -qm 'chore: seed 1.x fixture'
    "$kit/bin/substrate" bootstrap --profile shell --checkpoint --accept-baseline --repo-only --from-worktree > "$T/v1-init.out" 2>&1 \
        || { cat "$T/v1-init.out" >&2; fail "1.x kickstart failed"; }
    grep -q 'repo-hook.sh' .claude/settings.json || fail "1.x kickstart dropped the repository hook"
    [ "$(stat -c '%a' .claude/settings.json)" = 444 ] || fail "1.x kickstart changed the mode of a repository-owned file"

    mkdir -p checks.d
    printf '#!/usr/bin/env bash\nexit 0\n' > checks.d/91-v1-resume.sh
    chmod +x checks.d/91-v1-resume.sh
    git add checks.d/91-v1-resume.sh
    git commit -q --no-verify -m 'chore: add 1.x recovery check'
    head=$(git rev-parse HEAD)
    if env SUBSTRATE_MAINTENANCE_TESTING=1 SUBSTRATE_MAINTENANCE_FAIL_AFTER=1 \
        "$kit/bin/substrate" bootstrap --repo-only --from-worktree > "$T/v1-fail.out" 2>&1; then
        fail "1.x injected interruption unexpectedly passed"
    fi
    id=$(jq -er 'select(.repository.status == "incomplete") | .id' "$receipt") || fail "1.x interruption left no recovery receipt"
    [ -d ".git/substrate/maintenance/$id/candidate/.git" ] || fail "1.x interruption lost its candidate"
    "$kit/bin/substrate" bootstrap --repo-only --from-worktree > "$T/v1-resume.out" 2>&1 \
        || { cat "$T/v1-resume.out" >&2; fail "1.x non-checkpoint recovery failed"; }
    jq -e --arg id "$id" '.id == $id and .repository.status == "applied" and .repository.candidatePath == null and
        .repoRuntime.status == "passed"' "$receipt" >/dev/null || fail "1.x recovery did not finish: $(cat "$receipt")"
    [ ! -e ".git/substrate/maintenance/$id" ] || fail "1.x recovery kept its completed transaction"
    [ "$head" = "$(git rev-parse HEAD)" ] || fail "1.x non-checkpoint recovery advanced the repository"

    printf '#!/usr/bin/env bash\nexit 0\n' > checks.d/92-v1-runtime.sh
    chmod +x checks.d/92-v1-runtime.sh
    git add checks.d/92-v1-runtime.sh
    git commit -q --no-verify -m 'chore: add 1.x runtime check'
    head=$(git rev-parse HEAD)
    if env SUBSTRATE_MAINTENANCE_TESTING=1 SUBSTRATE_MAINTENANCE_FAIL_PHASE=runtime \
        "$kit/bin/substrate" bootstrap --repo-only --from-worktree > "$T/v1-runtime.out" 2>&1; then
        fail "1.x injected runtime failure unexpectedly passed"
    fi
    id=$(jq -er 'select(.repository.status == "applied" and .repository.candidatePath == null and
        .repoRuntime.status == "failed") | .id' "$receipt") || fail "1.x runtime failure receipt: $(cat "$receipt")"
    [ ! -e ".git/substrate/maintenance/$id" ] || fail "1.x runtime failure kept its applied candidate"
    [ "$head" = "$(git rev-parse HEAD)" ] || fail "1.x runtime failure advanced the repository"
}
(v1_maintenance) || exit 1

printf 'maintenance-test: Git/Jujutsu transactions, recovery, baseline, external phases, no-push green\n'
