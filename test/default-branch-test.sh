#!/usr/bin/env bash
# 1.x kits render and wire the repository's own default branch; 0.x kits keep main.
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export SUBSTRATE_NO_USER_HARNESS=1

fail() { printf 'default-branch-test FAIL: %s\n' "$1" >&2; exit 1; }

T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT

V1="$T/v1"
mkdir -p "$V1/kit" "$V1/bin" "$V1/home"
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$V1/bin/substrate-engine" ./cmd/substrate-engine) \
    || fail "1.x engine build failed"
cp -R "$KIT_ROOT"/{bin,core,profiles,skills,agents} "$V1/kit/"
printf '1.0.0\n' > "$V1/kit/VERSION"
v1_run() {
    env PATH="$V1/bin:$PATH" SUBSTRATE_ENGINE_BIN="$V1/bin/substrate-engine" SUBSTRATE_KIT_VERSION=1.0.0 \
        HOME="$V1/home" XDG_CONFIG_HOME="$V1/home/.config" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
        JJ_CONFIG="$V1/jj.toml" "$V1/kit/bin/substrate" "$@"
}
printf '[user]\nname = "substrate"\nemail = "substrate@localhost"\n' > "$V1/jj.toml"
"$V1/bin/substrate-engine" pin emit > "$V1/kit/engine.json" || fail "1.x engine pin failed"
v1_repo() {
    local dir="$1" branch="$2"
    git init -q -b "$branch" "$dir" || return 1
    git -C "$dir" config user.name substrate
    git -C "$dir" config user.email substrate@localhost
    printf 'seed\n' > "$dir/README.md"
    git -C "$dir" add -A
    git -C "$dir" commit -qm 'chore: seed default-branch fixture'
    git init -q --bare -b "$branch" "$dir.git"
    git -C "$dir" remote add origin "$dir.git"
    git -C "$dir" push -qu origin "$branch" 2> /dev/null
    git -C "$dir" remote set-head origin "$branch"
}
v1_init() {
    local dir="$1" vcs="${2:-git}"
    (cd "$dir" && v1_run init --profile base --vcs "$vcs" --from-worktree --repo-only) > "$T/v1-init.out" 2>&1 \
        || { cat "$T/v1-init.out" >&2; fail "1.x init failed in $dir"; }
}
v1_rebootstrap() {
    (cd "$1" && v1_run bootstrap --from-worktree --repo-only) > "$T/v1-boot.out" 2>&1 \
        || { cat "$T/v1-boot.out" >&2; fail "1.x bootstrap failed in $1"; }
}
V1_GATE=.github/workflows/substrate-gate.yml

v1_repo "$V1/main" main
v1_init "$V1/main"
grep -qx '    branches: \[main\]' "$V1/main/$V1_GATE" || fail "1.x main checkout changed its push filter"
grep -qx '  pull_request: {}' "$V1/main/$V1_GATE" || fail "1.x main checkout lost its pull_request trigger"
stock_before=$(sha256sum "$V1/main/$V1_GATE")
v1_rebootstrap "$V1/main"
[ "$stock_before" = "$(sha256sum "$V1/main/$V1_GATE")" ] || fail "1.x main rerender was not idempotent"

v1_repo "$V1/work" work
v1_init "$V1/work"
grep -qx '    branches: \["work"\]' "$V1/work/$V1_GATE" || fail "1.x render did not filter on the default branch work"
! grep -q 'branches: \[main\]' "$V1/work/$V1_GATE" || fail "1.x render kept the main filter on a work default"
grep -qx '  pull_request: {}' "$V1/work/$V1_GATE" || fail "1.x render lost its pull_request trigger"
grep -qx '# substrate-managed' "$V1/work/$V1_GATE" || fail "1.x work workflow is not managed"
sed 's/branches: \["work"\]/branches: [main]/' "$V1/work/$V1_GATE" | cmp -s - "$V1/main/$V1_GATE" \
    || fail "1.x work render differs from the main render beyond the push filter"
work_before=$(sha256sum "$V1/work/$V1_GATE")
v1_rebootstrap "$V1/work"
[ "$work_before" = "$(sha256sum "$V1/work/$V1_GATE")" ] || fail "1.x work rerender was not idempotent"

v1_repo "$V1/master" master
mkdir -p "$V1/master/.github/workflows"
tail -n +2 "$V1/main/$V1_GATE" > "$V1/master/$V1_GATE"
v1_init "$V1/master"
grep -qx '# substrate-managed' "$V1/master/$V1_GATE" && grep -qx '    branches: \["master"\]' "$V1/master/$V1_GATE" \
    || fail "an unmarked stock workflow was not adopted on a master checkout"

v1_repo "$V1/owned" work
mkdir -p "$V1/owned/.github/workflows"
printf '# substrate-repo-owned\nname: repo gate\non:\n  push:\n    branches: [main]\n' > "$V1/owned/$V1_GATE"
owned_before=$(sha256sum "$V1/owned/$V1_GATE")
v1_init "$V1/owned"
[ "$owned_before" = "$(sha256sum "$V1/owned/$V1_GATE")" ] || fail "a repo-owned workflow was rewritten for a work default"

v1_repo "$V1/glob" 'team/a+b'
v1_init "$V1/glob"
grep -qxF '    branches: ["team/a\\+b"]' "$V1/glob/$V1_GATE" || fail "1.x render did not escape Actions glob characters in the default branch"

if command -v jj > /dev/null 2>&1; then
    v1_repo "$V1/jj-work" work
    (cd "$V1/jj-work" && export JJ_CONFIG="$V1/jj.toml" HOME="$V1/home" && jj git init --colocate && jj bookmark track work@origin) > "$T/v1-jj.out" 2>&1 \
        || { cat "$T/v1-jj.out" >&2; fail "jj work fixture failed"; }
    v1_jj() { (cd "$V1/jj-work" && env JJ_CONFIG="$V1/jj.toml" HOME="$V1/home" XDG_CONFIG_HOME="$V1/home/.config" jj --ignore-working-copy "$@"); }
    v1_init "$V1/jj-work" jj
    grep -qx '    branches: \["work"\]' "$V1/jj-work/$V1_GATE" || fail "jj render did not filter on the default branch work"
    [ "$(v1_jj config get experimental-advance-branches.enabled-branches)" = '["work"]' ] \
        || fail "jj runtime did not auto-advance the default branch work"
    [ -z "$(v1_jj bookmark list -T 'if(!remote && present, name ++ "\n")' main master 2> /dev/null)" ] \
        || fail "jj wiring created a conventional trunk on a work default"
    jj_before=$(sha256sum "$V1/jj-work/$V1_GATE")
    v1_rebootstrap "$V1/jj-work"
    [ "$jj_before" = "$(sha256sum "$V1/jj-work/$V1_GATE")" ] || fail "jj work rerender switched the push filter"
    [ -z "$(v1_jj bookmark list -T 'if(!remote && present, name ++ "\n")' main master 2> /dev/null)" ] \
        || fail "jj rebootstrap created a conventional trunk on a work default"
    doctor_out=$(cd "$V1/jj-work" && v1_run doctor 2>&1)
    grep -q 'jj trunk auto-advance configured (work)' <<< "$doctor_out" && grep -q 'jj local trunk bookmark exists (work)' <<< "$doctor_out" \
        || fail "doctor did not check the 1.x jj default branch: $doctor_out"
    grep -q 'jj trunk tracks origin (work@origin)' <<< "$doctor_out" || fail "doctor missed the tracked trunk: $doctor_out"
    grep -q 'jj workflow hooks wired' <<< "$doctor_out" || fail "doctor missed the wired jj hook: $doctor_out"
    jq '.jj.auto_advance_trunk = false' "$V1/jj-work/substrate.json" > "$T/jj-substrate.json" && mv "$T/jj-substrate.json" "$V1/jj-work/substrate.json"
    v1_rebootstrap "$V1/jj-work"
    [ "$(v1_jj config get experimental-advance-branches.enabled-branches)" = '[]' ] \
        || fail "auto_advance_trunk=false did not keep the 1.x jj wiring empty"
    grep -qx '    branches: \["work"\]' "$V1/jj-work/$V1_GATE" || fail "disabling jj auto-advance changed the push filter"
else
    printf 'default-branch-test: jj unavailable, 1.x jj default-branch case skipped\n'
fi

v1_engine() {
    env PATH="$V1/bin:$PATH" SUBSTRATE_ENGINE_BIN="$V1/bin/substrate-engine" SUBSTRATE_KIT_VERSION=1.0.0 \
        HOME="$V1/home" XDG_CONFIG_HOME="$V1/home/.config" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
        JJ_CONFIG="$V1/jj.toml" "$V1/bin/substrate-engine" "$@"
}
v1_jj_in() {
    local dir="$1"
    shift
    (cd "$dir" && env JJ_CONFIG="$V1/jj.toml" HOME="$V1/home" XDG_CONFIG_HOME="$V1/home/.config" jj --ignore-working-copy "$@")
}
v1_jj_init() {
    (cd "$1" && export JJ_CONFIG="$V1/jj.toml" HOME="$V1/home" && jj git init --colocate && jj bookmark track "$2" --remote=origin) > "$T/v1-jj.out" 2>&1 \
        || { cat "$T/v1-jj.out" >&2; fail "jj fixture failed in $1"; }
}
v1_local_bookmarks() {
    v1_jj_in "$1" bookmark list -T 'if(!remote && present, name ++ "\n")' "${@:2}" 2> /dev/null
}

mkdir -p "$T/kit0/bin" "$T/kit0/kit"
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=0.4.7' -o "$T/kit0/bin/substrate-engine" ./cmd/substrate-engine) \
    || fail "0.x engine build failed"
cp -R "$KIT_ROOT"/{bin,core,profiles,skills,agents} "$T/kit0/kit/"
printf '0.4.7\n' > "$T/kit0/kit/VERSION"
"$T/kit0/bin/substrate-engine" pin emit > "$T/kit0/kit/engine.json" || fail "0.x engine pin failed"
v1_repo "$T/zero-work" work
(cd "$T/zero-work" && env PATH="$T/kit0/bin:$PATH" SUBSTRATE_ENGINE_BIN="$T/kit0/bin/substrate-engine" SUBSTRATE_KIT_VERSION=0.4.7 \
    HOME="$V1/home" GIT_CONFIG_GLOBAL=/dev/null "$T/kit0/kit/bin/substrate" init --profile base --vcs git --repo-only) > "$T/zero.out" 2>&1 \
    || { cat "$T/zero.out" >&2; fail "0.x init failed on a work default"; }
[ "$(<"$T/zero-work/.substrate/VERSION")" = 0.4.7 ] || fail "0.x guard fixture did not vendor a 0.x kit"
grep -qx '    branches: \[main\]' "$T/zero-work/$V1_GATE" || fail "0.x render followed the default branch"

for odd in 'a]b' '!bang' 'x.y_z-1'; do
    v1_repo "$V1/odd" "$odd"
    v1_init "$V1/odd"
    grep -qxF "    branches: [$(jq -cn --arg b "${odd//!/\\!}" '$b')]" "$V1/odd/$V1_GATE" || fail "unexpected push filter for default branch $odd"
    if command -v actionlint > /dev/null 2>&1; then
        actionlint -shellcheck= -pyflakes= "$V1/odd/$V1_GATE" > "$T/actionlint.out" 2>&1 \
            || { cat "$T/actionlint.out" >&2; fail "generated workflow for default branch $odd fails actionlint"; }
    fi
    rm -rf "$V1/odd" "$V1/odd.git"
done

if command -v jj > /dev/null 2>&1; then
    v1_repo "$V1/jj-cp" work
    v1_jj_init "$V1/jj-cp" work
    (cd "$V1/jj-cp" && v1_run bootstrap --profile base --vcs jj --from-worktree --repo-only --checkpoint --accept-baseline --message 'chore: adopt substrate') > "$T/v1-boot.out" 2>&1 \
        || { cat "$T/v1-boot.out" >&2; fail "jj work onboarding checkpoint failed"; }
    printf 'note\n' > "$V1/jj-cp/note.txt"
    (cd "$V1/jj-cp" && v1_engine checkpoint --message 'docs: add note' --path note.txt --json) > "$T/v1-cp.out" 2>&1 \
        || { cat "$T/v1-cp.out" >&2; fail "jj work checkpoint failed"; }
    grep -q '"publicationBookmark":"work"' "$T/v1-cp.out" || fail "jj checkpoint did not publish to the default branch work"
    [ -z "$(v1_local_bookmarks "$V1/jj-cp" main master)" ] || fail "jj checkpoint created a conventional trunk on a work default"
    [ "$(v1_jj_in "$V1/jj-cp" log -r 'bookmarks(exact:"work")' --no-graph -T commit_id)" = "$(v1_jj_in "$V1/jj-cp" log -r @- --no-graph -T commit_id)" ] \
        || fail "jj checkpoint did not advance work"
    (cd "$V1/jj-cp" && v1_run update --apply --from-worktree --repo-only) > "$T/v1-update.out" 2>&1 \
        || { cat "$T/v1-update.out" >&2; fail "jj work update failed"; }
    v1_rebootstrap "$V1/jj-cp"
    [ "$(v1_jj_in "$V1/jj-cp" config get experimental-advance-branches.enabled-branches)" = '["work"]' ] \
        || fail "jj wiring left work after a checkpoint and update"
    grep -qx '    branches: \["work"\]' "$V1/jj-cp/$V1_GATE" || fail "push filter left work after a checkpoint and update"
    [ -z "$(v1_local_bookmarks "$V1/jj-cp" main master)" ] || fail "update or rebootstrap created a conventional trunk"
    [ "$(cd "$V1/jj-cp" && v1_engine workspace default-branch)" = work ] || fail "default branch left work after a checkpoint and update"

    v1_lag_repo() {
        v1_repo "$V1/jj-$1" work
        git clone -q "$V1/jj-$1.git" "$V1/jj-$1-other"
        git -C "$V1/jj-$1-other" -c user.name=o -c user.email=o@o commit -q --allow-empty -m 'chore: remote-only work commit'
        (cd "$V1/jj-$1" && export JJ_CONFIG="$V1/jj.toml" HOME="$V1/home" && jj git init --colocate && jj bookmark untrack --remote=origin -- exact:work) > "$T/v1-jj.out" 2>&1 \
            || { cat "$T/v1-jj.out" >&2; fail "jj $1 fixture failed"; }
        if [ "$1" = diverged ]; then
            printf 'local\n' > "$V1/jj-$1/local.txt"
            (cd "$V1/jj-$1" && export JJ_CONFIG="$V1/jj.toml" HOME="$V1/home" && jj commit -m 'chore: local-only work commit' && jj bookmark set work -r @-) > "$T/v1-jj.out" 2>&1 \
                || { cat "$T/v1-jj.out" >&2; fail "jj diverged fixture failed"; }
        fi
        git -C "$V1/jj-$1-other" push -q origin work
        (cd "$V1/jj-$1" && export JJ_CONFIG="$V1/jj.toml" HOME="$V1/home" && jj git fetch) > "$T/v1-jj.out" 2>&1 \
            || { cat "$T/v1-jj.out" >&2; fail "jj $1 fetch failed"; }
    }
    v1_lag_repo diverged
    local_before=$(v1_jj_in "$V1/jj-diverged" log -r 'bookmarks(exact:"work")' --no-graph -T 'commit_id ++ "\n"')
    if (cd "$V1/jj-diverged" && v1_run bootstrap --profile base --vcs jj --from-worktree --repo-only --checkpoint --accept-baseline --message 'chore: adopt substrate') > "$T/v1-boot.out" 2>&1; then
        fail "jj wiring tracked a diverged work@origin"
    fi
    grep -q 'reconcile the local bookmark with work@origin' "$T/v1-boot.out" || fail "jj diverged refusal did not say how to proceed: $(cat "$T/v1-boot.out")"
    [ "$(v1_jj_in "$V1/jj-diverged" log -r 'bookmarks(exact:"work")' --no-graph -T 'commit_id ++ "\n"')" = "$local_before" ] \
        || fail "jj wiring moved or conflicted work for a diverged remote"
    [ -z "$(v1_jj_in "$V1/jj-diverged" config list --repo experimental-advance-branches 2> /dev/null)" ] \
        || fail "jj wiring wrote auto-advance configuration before refusing a diverged remote"

    v1_lag_repo behind
    (cd "$V1/jj-behind" && v1_run bootstrap --profile base --vcs jj --from-worktree --repo-only --checkpoint --accept-baseline --message 'chore: adopt substrate') > "$T/v1-boot.out" 2>&1 \
        || { cat "$T/v1-boot.out" >&2; fail "jj wiring refused a behind-only work@origin"; }
    [ "$(v1_jj_in "$V1/jj-behind" log -r 'bookmarks(exact:"work")' --no-graph -T 'commit_id ++ "\n"')" = "$(git -C "$V1/jj-behind-other" rev-parse HEAD)" ] \
        || fail "jj wiring did not fast-forward a behind-only work to work@origin"
    [ -n "$(v1_jj_in "$V1/jj-behind" bookmark list --all-remotes -T 'if(remote == "origin" && tracked, name)' work)" ] \
        || fail "jj wiring did not track work@origin"
    [ "$(v1_jj_in "$V1/jj-behind" config get experimental-advance-branches.enabled-branches)" = '["work"]' ] \
        || fail "jj wiring did not enable auto-advance for work after tracking"

    v1_repo "$V1/jj-merge" work
    git -C "$V1/jj-merge" symbolic-ref --delete refs/remotes/origin/HEAD
    (
        cd "$V1/jj-merge" && export JJ_CONFIG="$V1/jj.toml" HOME="$V1/home"
        jj git init --colocate && jj config set --repo experimental-advance-branches.enabled-branches '["previous"]'
        jj new work -m left && jj new work -m right && jj new 'description(exact:"left\n")' 'description(exact:"right\n")'
    ) > "$T/v1-jj.out" 2>&1 || { cat "$T/v1-jj.out" >&2; fail "jj merge fixture failed"; }
    if (cd "$V1/jj-merge" && v1_run bootstrap --profile base --vcs jj --from-worktree --repo-only --accept-baseline) > "$T/v1-boot.out" 2>&1; then
        fail "jj wiring succeeded without a bookmarkable parent"
    fi
    [ "$(v1_jj_in "$V1/jj-merge" config get experimental-advance-branches.enabled-branches)" = '["previous"]' ] \
        || fail "jj wiring rewrote auto-advance configuration before its trunk validation passed"

    v1_repo "$V1/jj-conflict" main
    git clone -q "$V1/jj-conflict.git" "$V1/jj-conflict-other"
    git -C "$V1/jj-conflict-other" -c user.name=o -c user.email=o@o commit -q --allow-empty -m 'chore: remote move'
    git -C "$V1/jj-conflict-other" push -q origin main
    v1_jj_init "$V1/jj-conflict" main
    printf 'x\n' > "$V1/jj-conflict/x.txt"
    (cd "$V1/jj-conflict" && export JJ_CONFIG="$V1/jj.toml" HOME="$V1/home" && jj commit -m 'chore: local move' && jj bookmark set main -r @- && jj git fetch) > "$T/v1-jj.out" 2>&1 \
        || { cat "$T/v1-jj.out" >&2; fail "jj conflicted trunk fixture failed"; }
    mkdir -p "$V1/jj-conflict/.substrate"
    printf '1.0.0\n' > "$V1/jj-conflict/.substrate/VERSION"
    [ "$(cd "$V1/jj-conflict" && v1_engine workspace default-branch)" = main ] || fail "a conflicted trunk bookmark stopped the default branch lookup"
fi

printf 'default-branch-test: 1.x render, jj wiring, checkpoint, lane names and 0.x guard green\n'
