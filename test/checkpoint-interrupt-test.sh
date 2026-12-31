#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=test/lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin checkpoint-interrupt-test
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$T/substrate-engine" ./cmd/substrate-engine) \
    || fail "engine build"
export HOME="$T/home" PATH="$T:$PATH" SUBSTRATE_ENGINE_BIN="$T/substrate-engine" JJ_USER=substrate JJ_EMAIL=substrate@localhost
export HOLD="$T/hold" READY="$T/ready" RESUME="$T/resume" REAL_PATH="$PATH" TMPDIR="$T/tmp"
mkdir -p "$HOME" "$TMPDIR" "$T/bin"
mkfifo "$READY" "$RESUME"
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST CI

cat > "$T/bin/git" <<'SH'
#!/usr/bin/env bash
hold=
[ ! -e "$HOLD" ] || hold=$(<"$HOLD")
pause() {
    printf 'ready\n' > "$READY"
    read -r _ < "$RESUME"
}
survive_a_dead_reader() { exec > /dev/null 2>&1; }
if [[ "$hold" = before-* && " $* " = *" ${hold#before-} "* ]]; then
    pause
    survive_a_dead_reader
fi
env PATH="$REAL_PATH" "${0##*/}" "$@"
rc=$?
[[ "$hold" != @(add|commit|describe|op) || " $* " != *" $hold "* ]] || pause
exit "$rc"
SH
chmod +x "$T/bin/git"
cp "$T/bin/git" "$T/bin/jj"

seed='test: seed' settled='fix: settle the baseline' change='fix: change the work'
pid='' reader='' waiter='' rc=0 lock='' reshape=()

stop_held() {
    [ -z "$pid" ] || kill -KILL -- "-$pid" 2>/dev/null || :
    [ -z "$reader" ] || kill "$reader" 2>/dev/null || :
    [ -z "$waiter" ] || kill "$waiter" 2>/dev/null || :
}

seed_repo() {
    trap stop_held EXIT
    git init -q -b main "$2"
    cd "$2" || fail "$1 fixture"
    git config user.name substrate
    git config user.email substrate@localhost
    git config core.hooksPath /dev/null
    mkdir -p .substrate/checks.d .substrate/profiles/base
    cp "$KIT_ROOT/profiles/base/profile.json" .substrate/profiles/base/
    printf '1.0.0\n' > .substrate/VERSION
    printf '{"source":"worktree","version":"1.0.0"}\n' > .substrate/vendor.json
    printf '{"version":"1.0.0","binary_sha256":"%064d"}\n' 0 > .substrate/engine.json
    printf '{".txt":{"profile":"base","mode":"exempt"},".json":{"profile":"base","mode":"exempt"}}\n' > .substrate/langmap.json
    printf '{"profiles":["base"],"unscanned":[".substrate/**"]}\n' > substrate.json
    printf '{"metrics":{},"direction":{}}\n' > substrate-baseline.json
    cat > .substrate/checks.d/50-hold.sh <<'SH'
[ -e "$HOLD" ] && [ "$(<"$HOLD")" = "$(git log -1 --format=%s 2>/dev/null)" ] || exit 0
printf 'ready\n' > "$READY"
read -r _ < "$RESUME"
SH
    printf 'one\n' > work.txt
    printf 'one\n' > other.txt
    git add -A
    git commit -qm "$seed"
    if [ "$1" = jj ]; then
        jj git init --colocate > "$T/jj.log" 2>&1 || fail "jj fixture: $(<"$T/jj.log")"
    fi
    printf 'two\n' >> work.txt
    lock="$PWD/.git/substrate-checkpoint.lock"
}

seed_settled() {
    seed_repo "$1" "$2"
    substrate-engine checkpoint --message "$settled" --path work.txt > "$T/out" 2>&1 || fail "$1 fixture: $(<"$T/out")"
    printf 'three\n' >> work.txt
}

subject() { git log -1 --format=%s; }
receipt_commit() { jq -r .commit .git/substrate/gate-receipt.json; }
resume() { timeout 10 bash -c 'printf "resume\n" > "$RESUME"' || fail "$1: nothing waited to be resumed"; }

hold_at() {
    local where="$1" out="$2"
    shift 2
    printf '%s\n' "$where" > "$HOLD"
    PATH="$T/bin:$PATH" setsid env --default-signal=INT,TERM,HUP,QUIT substrate-engine "$@" > "$out" 2>&1 &
    pid=$!
    timeout 30 bash -c 'read -r _ < "$READY"' || fail "the $1 did not reach the point where the test holds it"
    rm "$HOLD"
    [ -d "$lock" ] || fail "the held $1 has no lock"
}

hold_checkpoint_at() { hold_at "$1" "$2" checkpoint --message "$change" --path work.txt --json; }

seed_reshape() {
    seed_settled jj "$1"
    local id
    id=$(jj log --no-graph -r @- -T change_id)
    lock="$PWD/.git/substrate-restructure.lock"
    reshape=(restructure --op describe --revision "$id" --allow-change "$id" --json --message 'fix: say more')
}

interrupt() {
    case "$1" in
        INT) kill -INT -- "-$pid" ;;
        KILL) kill -KILL -- "-$pid" ;;
        *) kill -s "$1" "$pid" ;;
    esac
}

ended() {
    rc=0
    {
        timeout "$1" tail --pid="$pid" -s 0.1 -f /dev/null || rc=running
        [ "$rc" = running ] || wait "$pid" || rc=$?
    } 2>/dev/null
    [ "$rc" != running ] || fail "the checkpoint was still running after $1 s"
    kill -KILL -- "-$pid" 2>/dev/null || :
    pid=''
}

kill_engine_alone() {
    kill -KILL "$pid"
    wait "$pid" 2>/dev/null || :
}

next_one_waits() {
    local name="$1"
    shift
    substrate-engine "$@" > "$T/next" 2>&1 &
    waiter=$!
    for _ in {1..100}; do
        ! grep -q 'waiting for another substrate transaction' "$T/next" || return 0
        sleep 0.1
    done
    fail "$name: the next $1 did not wait: $(<"$T/next")"
}

next_one_ended() {
    rc=0
    wait "$waiter" || rc=$?
    waiter=''
    return "$rc"
}

released() { [ ! -e "$lock" ] || fail "$1 left its lock (exit $rc): $(<"$T/out")"; }

next_checkpoint_commits() {
    printf 'next\n' >> work.txt
    substrate-engine checkpoint --message 'fix: commit the next work' --path work.txt --json > "$T/out" 2>&1 ||
        fail "$1: the next checkpoint failed: $(<"$T/out")"
    [ "$(subject)" = 'fix: commit the next work' ] || fail "$1: the next checkpoint did not commit"
    released "$1: the next checkpoint"
}

expect_landed() {
    [ "$(subject)" = "$change" ] || fail "$1 lost its commit"
    [ ! -d .jj ] || [ "$(jj log --no-graph -r main -T commit_id)" = "$(git rev-parse HEAD)" ] ||
        fail "$1 did not move its bookmark"
}

expect_unverified() {
    expect_landed "$1"
    grep -q '"code":"checkpoint.interrupted"' "$T/out" && grep -q "commit: $(git rev-parse HEAD)" "$T/out" ||
        fail "$1 did not name the commit it left unverified: $(<"$T/out")"
    [ ! -e .git/substrate/gate-receipt.json ] || fail "$1 wrote a receipt without its final verification"
}

for vcs in git jj; do
    if [ "$vcs" = jj ] && ! command -v jj > /dev/null; then
        printf 'checkpoint-interrupt-test: jj not on PATH, jj cases skipped\n'
        continue
    fi

    for sig in TERM INT; do
        (
            name="$vcs: a checkpoint stopped by SIG$sig"
            seed_repo "$vcs" "$T/$vcs-stop-$sig"
            baseline=$(sha256sum substrate-baseline.json)
            hold_checkpoint_at "$seed" "$T/out"
            interrupt "$sig"
            ended 10
            [ "$rc" -eq $((128 + $(kill -l "$sig"))) ] || fail "$name exited $rc: $(<"$T/out")"
            released "$name"
            [ "$(subject)" = "$seed" ] || fail "$name committed"
            [ "$(<work.txt)" = $'one\ntwo' ] && [ "$(sha256sum substrate-baseline.json)" = "$baseline" ] || fail "$name changed the pending work"
            grep -q '"code":"checkpoint.interrupted"' "$T/out" || fail "$name did not say so: $(<"$T/out")"
            ! grep -q 'protocol-invalid' "$T/out" || fail "$name reported a broken gate: $(<"$T/out")"
            next_checkpoint_commits "$name"
        )
    done

    (
        name="$vcs: a path-scoped checkpoint stopped by SIGTERM"
        seed_repo "$vcs" "$T/$vcs-scoped-stop"
        printf 'unowned\n' >> other.txt
        hold_checkpoint_at '' "$T/out"
        interrupt TERM
        ended 10
        [ "$rc" -eq 143 ] || fail "$name exited $rc: $(<"$T/out")"
        released "$name"
        [ "$(subject)" = "$seed" ] || fail "$name committed"
        [ -z "$(find "$TMPDIR" -maxdepth 1 -name 'substrate-candidate-*')" ] || fail "$name left its copy of the repository"
        next_checkpoint_commits "$name"
    )

    for sig in TERM INT; do
        (
            name="$vcs: a checkpoint stopped by SIG$sig during its commit"
            seed_repo "$vcs" "$T/$vcs-commit-$sig"
            hold_checkpoint_at commit "$T/out"
            interrupt "$sig"
            [ "$sig" = INT ] || resume "$name"
            ended 10
            [ "$rc" -eq $((128 + $(kill -l "$sig"))) ] || fail "$name exited $rc: $(<"$T/out")"
            released "$name"
            expect_unverified "$name"
            next_checkpoint_commits "$name"
        )
    done

    (
        name="$vcs: a path-scoped checkpoint stopped during its commit"
        seed_repo "$vcs" "$T/$vcs-scoped-commit"
        printf 'unowned\n' >> other.txt
        hold_checkpoint_at commit "$T/out"
        interrupt TERM
        resume "$name"
        ended 10
        [ "$rc" -eq 0 ] || fail "$name exited $rc: $(<"$T/out")"
        released "$name"
        expect_landed "$name"
        [ "$(receipt_commit)" = "$(git rev-parse HEAD)" ] || fail "$name wrote no receipt"
    )

    (
        name="$vcs: a checkpoint stopped during its final verification"
        seed_repo "$vcs" "$T/$vcs-unverified"
        hold_checkpoint_at "$change" "$T/out"
        interrupt TERM
        ended 10
        [ "$rc" -eq 143 ] || fail "$name exited $rc: $(<"$T/out")"
        released "$name"
        expect_unverified "$name"
        next_checkpoint_commits "$name"
    )

    (
        name="$vcs: a checkpoint whose reader went away"
        seed_repo "$vcs" "$T/$vcs-reader"
        : > "$T/out"
        mkfifo "$T/$vcs-pipe"
        cat "$T/$vcs-pipe" > /dev/null &
        reader=$!
        hold_checkpoint_at "$change" "$T/$vcs-pipe"
        kill "$reader"
        wait "$reader" 2>/dev/null || :
        reader=''
        resume "$name"
        ended 30
        released "$name"
        expect_landed "$name"
        [ "$rc" -eq 0 ] || fail "$name exited $rc"
        [ "$(receipt_commit)" = "$(git rev-parse HEAD)" ] || fail "$name wrote no receipt"
    )

    (
        name="$vcs: a checkpoint killed before its commit"
        seed_repo "$vcs" "$T/$vcs-killed"
        hold_checkpoint_at "$seed" "$T/out"
        interrupt KILL
        ended 10
        [ -d "$lock" ] || fail "$name did not leave a lock"
        next_checkpoint_commits "$name"
        grep -q 'cleared the lock .* it had changed nothing' "$T/out" || fail "$name was cleared without a word: $(<"$T/out")"
    )

    (
        name="$vcs: a checkpoint killed during its final verification"
        seed_repo "$vcs" "$T/$vcs-killed-late"
        hold_checkpoint_at "$change" "$T/out"
        interrupt KILL
        ended 10
        commit=$(git rev-parse HEAD)
        next_checkpoint_commits "$name"
        grep -q "cleared the lock .* it had committed $commit" "$T/out" || fail "$name was cleared without naming its commit: $(<"$T/out")"
    )

    (
        name="$vcs: a checkpoint killed during its commit"
        seed_repo "$vcs" "$T/$vcs-killed-commit"
        hold_checkpoint_at commit "$T/out"
        interrupt KILL
        ended 10
        commit=$(git rev-parse HEAD)
        printf 'next\n' >> work.txt
        ! substrate-engine checkpoint --message 'fix: run over it' --path work.txt --json > "$T/out" 2>&1 || fail "$name was run over"
        grep -q '"code":"checkpoint.lock"' "$T/out" && grep -q "$commit" "$T/out" && grep -qF "$lock" "$T/out" ||
            fail "$name: the refusal did not name the commit and the lock: $(<"$T/out")"
        [ -d "$lock" ] && [ "$(git rev-parse HEAD)" = "$commit" ] || fail "$name: the refusal changed the repository"
        rm -r "$lock"
        next_checkpoint_commits "$name"
    )

    (
        name="$vcs: a checkpoint killed alone while its commit goes on"
        seed_settled "$vcs" "$T/$vcs-orphan-commit"
        hold_checkpoint_at before-commit "$T/out"
        kill_engine_alone
        next_one_waits "$name" checkpoint --message 'fix: run over it' --path work.txt --json
        resume "$name"
        ! next_one_ended || fail "$name was run over"
        [ "$(subject)" = "$change" ] || fail "$name: the commit that went on is not the last one: $(subject)"
        grep -q '"code":"checkpoint.lock"' "$T/next" && grep -q "$(git rev-parse HEAD)" "$T/next" ||
            fail "$name: the refusal did not name the commit that went on: $(<"$T/next")"
    )

    (
        name="$vcs: a checkpoint killed alone during its gate"
        seed_settled "$vcs" "$T/$vcs-orphan-gate"
        hold_checkpoint_at "$settled" "$T/out"
        pgrep -g "$pid" -f 'substrate-engine gate' > /dev/null || fail "$name: the test cannot see its gate"
        kill_engine_alone
        for _ in {1..50}; do
            pgrep -g "$pid" -f 'substrate-engine gate' > /dev/null || break
            sleep 0.1
        done
        ! pgrep -g "$pid" -f 'substrate-engine gate' > /dev/null || fail "$name left its gate running"
        next_checkpoint_commits "$name"
        grep -q 'cleared the lock .* it had changed nothing' "$T/out" || fail "$name was cleared without a word: $(<"$T/out")"
    )

    (
        name="$vcs: a killed checkpoint whose baseline changed"
        seed_repo "$vcs" "$T/$vcs-killed-baseline"
        hold_checkpoint_at "$seed" "$T/out"
        interrupt KILL
        ended 10
        printf '{"metrics":{"new":1},"direction":{"new":"lo"}}\n' > substrate-baseline.json
        if [ "$vcs" = git ]; then git worktree add -q --detach "$PWD-other"; else jj workspace add -r @- "$PWD-other" > /dev/null 2>&1; fi
        for checkout in "$PWD" "$PWD-other"; do
            ! (cd "$checkout" && substrate-engine checkpoint --message 'fix: run over it' --path work.txt --json) > "$T/out" 2>&1 ||
                fail "$name was run over from $checkout"
            grep -qF "$PWD/substrate-baseline.json differs from the copy it saved in $lock/substrate-baseline.json" "$T/out" ||
                fail "$name: the refusal in $checkout did not name the baseline: $(<"$T/out")"
        done
        cp "$lock/substrate-baseline.json" substrate-baseline.json
        next_checkpoint_commits "$name"
    )

    [ "$vcs" != git ] || (
        name='git: a checkpoint killed while it staged its paths'
        seed_settled git "$T/git-killed-staging"
        hold_checkpoint_at add "$T/out"
        interrupt KILL
        ended 10
        [ -e .git/index.lock ] || fail "$name did not leave the Git index locked"
        ! substrate-engine checkpoint --message 'fix: run over it' --path work.txt --json > "$T/out" 2>&1 || fail "$name was run over"
        grep -qF "the Git index is locked by $PWD/.git/index.lock" "$T/out" || fail "$name: the refusal did not name the Git index lock: $(<"$T/out")"
        rm .git/index.lock
        next_checkpoint_commits "$name"
    )
    [ "$vcs" = jj ] || continue

    (
        name='a reshape stopped by SIGTERM'
        seed_reshape "$T/reshape-stop"
        hold_at describe "$T/out" "${reshape[@]}"
        interrupt TERM
        resume "$name"
        ended 10
        [ "$rc" -eq 0 ] || fail "$name exited $rc: $(<"$T/out")"
        released "$name"
        [ "$(subject)" = 'fix: say more' ] || fail "$name was cut short"
    )

    (
        name='a reshape killed before it changed anything'
        seed_reshape "$T/reshape-killed-early"
        hold_at op "$T/out" "${reshape[@]}"
        interrupt KILL
        ended 10
        substrate-engine "${reshape[@]}" > "$T/out" 2>&1 || fail "$name blocked the next one: $(<"$T/out")"
        grep -q 'cleared the lock .* it had changed nothing' "$T/out" || fail "$name was cleared without a word: $(<"$T/out")"
        [ "$(subject)" = 'fix: say more' ] || fail "$name: the next reshape did nothing"
        released "$name: the next reshape"
    )

    (
        name='a reshape killed alone while its jj command goes on'
        seed_reshape "$T/reshape-orphan"
        hold_at before-describe "$T/out" "${reshape[@]}"
        kill_engine_alone
        next_one_waits "$name" "${reshape[@]}"
        resume "$name"
        ! next_one_ended || fail "$name was run over"
        [ "$(subject)" = 'fix: say more' ] || fail "$name: the jj command that went on did not finish"
        grep -q 'it started from jj operation' "$T/next" || fail "$name: the refusal did not name the operation: $(<"$T/next")"
    )

    (
        name='a reshape killed after it changed the repository'
        seed_reshape "$T/reshape-killed"
        hold_at describe "$T/out" "${reshape[@]}"
        interrupt KILL
        ended 10
        ! substrate-engine "${reshape[@]}" > "$T/out" 2>&1 || fail "$name was run over"
        grep -q 'it started from jj operation' "$T/out" && grep -qF "remove $lock" "$T/out" ||
            fail "$name: the refusal did not name the operation and the lock: $(<"$T/out")"
        rm -r "$lock"
        substrate-engine "${reshape[@]}" > "$T/out" 2>&1 || fail "$name: the reshape after a manual cleanup failed: $(<"$T/out")"
    )
done

(
    seed_repo git "$T/omp"
    git checkout -q -- work.txt
    printf '%s\n' "$seed" > "$HOLD"
    timeout 60 bun "$KIT_ROOT/test/lib/checkpoint-interrupt-probe.ts" "$KIT_ROOT/core/omp/substrate-quality.ts" "$PWD" "$HOLD" "$READY" > "$T/out" 2>&1 ||
        fail "omp: $(<"$T/out")"
)

printf 'checkpoint-interrupt-test: stopped, orphaned and killed checkpoints release or explain their lock\n'
