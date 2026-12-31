#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TEST_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
LIB_DIR="$TEST_DIR/lib"
source "$LIB_DIR/engine-fixture.sh"
export LC_ALL=C
export SUBSTRATE_NO_USER_HARNESS=1
unset CI GITHUB_EVENT_NAME GITHUB_EVENT_PATH

PASS=0; FAIL=0
ok()  { printf '  [ok] %s\n' "$1"; PASS=$((PASS + 1)); }
bad() { printf '  [XX] %s\n' "$1" >&2; FAIL=$((FAIL + 1)); }

T=$(mktemp -d) || exit 9
trap 'rm -rf "$T"' EXIT
export HOME="$T/home"
mkdir -p "$HOME" || exit 9

real_bin=$(engine_build bad "transaction-rollback" "$T") || exit 2

mk_git_checkpoint_fixture() {
    local d="$1"
    mkdir -p "$d" && cd "$d" || return 1
    git init -q --initial-branch=main
    git config user.name substrate
    git config user.email substrate@localhost
    printf '#!/usr/bin/env bash\nprintf "ok\\n"\n' > owned.sh
    chmod +x owned.sh
    "$KIT_ROOT/bin/substrate" init --profile shell --vcs git >/dev/null 2>&1 || return 1
    printf '{"probe:alpha":10}\n' > .git/probe-metrics.json
    git add -A && git commit -qm 'chore: initialize'
    substrate-engine gate --update-baseline > "$T/ck-baseline.out" 2>&1 || { cat "$T/ck-baseline.out" >&2; return 1; }
    git add substrate-baseline.json && git commit -qm 'chore: establish baseline'
    printf 'printf "changed\\n"\n' >> owned.sh
}

mk_jj_restructure_fixture() {
    local d="$1"
    mkdir -p "$d" && cd "$d" || return 1
    jj config set --user user.name substrate >/dev/null 2>&1
    jj config set --user user.email substrate@localhost >/dev/null 2>&1
    git init -q --initial-branch=main
    jj git init --colocate . >/dev/null 2>&1 || return 1
    printf '#!/usr/bin/env bash\nprintf "ok\\n"\n' > script.sh
    chmod +x script.sh
    "$KIT_ROOT/bin/substrate" init --profile shell --vcs jj >/dev/null 2>&1 || return 1
    substrate-engine gate --update-baseline > "$T/rs-baseline.out" 2>&1 || { cat "$T/rs-baseline.out" >&2; return 1; }
    jj commit -m 'chore: initialize' >/dev/null 2>&1 || return 1
    printf 'printf "changed\\n"\n' >> script.sh
    substrate-engine checkpoint --message 'feat(shell): add script' --path script.sh >/dev/null 2>&1 || return 1
}

refused_git_checkpoint() (
    set -euo pipefail
    source "$LIB_DIR/slop-gate-fixture.sh"
    fail() { printf '%s\n' "$1" >&2; exit 1; }
    local scope="$1" head index output="$T/$1.refusal"
    local -a paths=(--path source.sh)
    fixture "$T/refused-$scope"
    printf 'printf "indexed value\\n"\n' > source.sh
    git config core.trustctime false
    touch -t 200001010000 source.sh
    git add source.sh
    printf 'printf "working value\\n"\n' > source.sh
    touch -t 200001010000 source.sh
    if [ "$scope" = scoped ]; then
        printf 'printf "unowned staged value\\n"\n' > target.sh
        git add target.sh
        printf 'printf "intent to add\\n"\n' > new.sh
        git add -N -- new.sh
        paths+=(--path new.sh)
    fi
    head=$(git rev-parse HEAD)
    index=$(git rev-parse --path-format=absolute --git-path index)
    touch -r source.sh "$index"
    [ "$(git diff-files --name-only -- source.sh)" = source.sh ] || fail 'the index fixture did not detect the original unstaged edit'
    git ls-files -v --stage -z > "$T/$scope.index"
    cp substrate-baseline.json "$T/$scope.baseline"
    export SUBSTRATE_CHECKPOINT_TEST_LEDGER="$T/$scope.hook-ledger"
    install_git_hook "$(git rev-parse --git-path hooks)/pre-commit" \
        'jq -r ".metrics[\"comments:source.sh\"]" substrate-baseline.json > "$SUBSTRATE_CHECKPOINT_TEST_LEDGER"
exit 1' > "$T/$scope.install" 2>&1
    local rc=0
    checkpoint "${paths[@]}" > "$output" 2>&1 || rc=$?
    [ "$rc" -eq 1 ] && grep -Fq 'checkpoint commit failed' "$output" || fail "unexpected checkpoint verdict: $(<"$output")"
    [ "$(<"$SUBSTRATE_CHECKPOINT_TEST_LEDGER")" = 0 ] || fail 'the refusing hook did not see the tightened baseline'
    cmp -s "$T/$scope.baseline" substrate-baseline.json || fail 'the refused checkpoint changed the baseline'
    git ls-files -v --stage -z > "$T/$scope.restored-index"
    cmp -s "$T/$scope.index" "$T/$scope.restored-index" || fail 'the refused checkpoint changed the staged entries'
    if [ "$scope" = scoped ]; then
        [ -z "$(git diff --cached --ita-invisible-in-index --name-only -- new.sh)" ] ||
            fail 'the refused checkpoint made the intent-to-add path committable'
    fi
    [ "$(git rev-parse HEAD)" = "$head" ] || fail 'the refused checkpoint advanced HEAD'
    [ "$(<source.sh)" = 'printf "working value\n"' ] || fail 'the refused checkpoint changed the owned edit'
    [ "$(git diff-files --name-only -- source.sh)" = source.sh ] || fail 'the restored index hid the unstaged edit'
    install_git_hook "$(git rev-parse --git-path hooks)/pre-commit" 'exit 0' > "$T/$scope.install" 2>&1
    checkpoint "${paths[@]}" > "$output" 2>&1 || fail "cannot retry the reverted checkpoint: $(<"$output")"
    [ "$(git show HEAD:source.sh)" = 'printf "working value\n"' ] || fail 'the retry committed the old staged version'
)

refused_git_checkpoint_with_staging() (
    set -euo pipefail
    source "$LIB_DIR/slop-gate-fixture.sh"
    fail() { printf '%s\n' "$1" >&2; exit 1; }
    local action="$1" output="$T/$1.hook-refusal" rc=0 owned=source.sh conflict=''
    fixture "$T/hook-$action"
    export CHECKPOINT_HOOK_ACTION="$action" CHECKPOINT_LIVE_INDEX
    CHECKPOINT_LIVE_INDEX=$(git rev-parse --path-format=absolute --git-path index)
    case "$action" in
        nested)
            rm source.sh
            conflict=source.sh/nested.sh
            ;;
        ancestor)
            owned=dir/file.sh
            conflict=dir
            mkdir dir
            printf 'printf "original\\n"\n' > "$owned"
            git add -- "$owned"
            git -c core.hooksPath=/dev/null commit -qm 'chore: seed directory fixture'
            rm "$owned"
            ;;
        *) printf 'printf "owned\\n"\n' > source.sh ;;
    esac
    local -a paths=(--path "$owned")
    if [ -n "$conflict" ]; then
        printf 'printf "other owned change\\n"\n' > imported.sh
        paths+=(--path imported.sh)
    fi
    printf 'printf "unowned\\n"\n' > target.sh
    cp substrate-baseline.json "$T/$action.hook-baseline"
    install_git_hook "$(git rev-parse --git-path hooks)/commit-msg" '(
for attempt in {1..500}; do
    if [ ! -e "$CHECKPOINT_LIVE_INDEX.lock" ]; then
        export GIT_INDEX_FILE="$CHECKPOINT_LIVE_INDEX"
        case "$CHECKPOINT_HOOK_ACTION" in
            unowned) git add -- target.sh ;;
            commit) git -c core.hooksPath=/dev/null commit -qm "chore: keep the concurrent edit" -- source.sh ;;
            flag) git update-index --assume-unchanged -- source.sh ;;
            lock) (set -o noclobber; printf "foreign lock\n" > "$CHECKPOINT_LIVE_INDEX.lock") ;;
            nested)
                mkdir source.sh
                printf "%s\n" "printf \"concurrent value\\n\"" > source.sh/nested.sh
                git add -- source.sh/nested.sh
                ;;
            ancestor)
                rmdir dir
                printf "%s\n" "printf \"concurrent value\\n\"" > dir
                git add -- dir
                ;;
        esac
        exit
    fi
    sleep .01
done
) &
exit 1' > "$T/$action.install" 2>&1
    checkpoint "${paths[@]}" > "$output" 2>&1 || rc=$?
    if [ "$rc" -ne 1 ] || ! grep -Fq 'checkpoint commit failed' "$output"; then
        fail "unexpected checkpoint verdict: $(<"$output")"
    fi
    cmp -s "$T/$action.hook-baseline" substrate-baseline.json || fail 'commit-msg refusal changed the baseline'
    case "$action" in
        unowned)
            [ "$(git diff --cached --name-only)" = target.sh ] ||
                fail "commit-msg staging outside the checkpoint was lost: $(git diff --cached --name-only)"
            [ "$(git show :target.sh)" = 'printf "unowned\n"' ] || fail 'the wrong content was left staged'
            ;;
        commit)
            [ "$(git show HEAD:source.sh)" = 'printf "owned\n"' ] || fail 'rollback reverted the concurrent commit'
            [ -z "$(git diff --cached --name-only)" ] ||
                fail "rollback staged an edit after the concurrent commit: $(git diff --cached --name-only)"
            grep -Fq 'HEAD changed at this path after checkpoint staging' "$output" || fail "missing committed-path report: $(<"$output")"
            ;;
        flag)
            [ "$(git ls-files -v -- source.sh)" = 'h source.sh' ] || fail 'rollback overwrote a later index flag change'
            [ "$(git show :source.sh)" = 'printf "owned\n"' ] || fail 'rollback overwrote the path with changed flags'
            [ "$(git diff --cached --name-only)" = source.sh ] || fail 'rollback did not clear the unrelated baseline staging'
            grep -Fq 'left staged path "source.sh" unchanged' "$output" || fail "missing skipped-path report: $(<"$output")"
            ;;
        lock)
            [ "$(<"$CHECKPOINT_LIVE_INDEX.lock")" = 'foreign lock' ] || fail 'rollback replaced a foreign lock'
            [ "$(git show :source.sh)" = 'printf "owned\n"' ] || fail 'rollback changed the index while it was locked'
            grep -Fq 'left staged paths "source.sh"' "$output" || fail "missing locked-path report: $(<"$output")"
            ;;
        nested|ancestor)
            [ "$(git show ":$conflict" 2>/dev/null)" = 'printf "concurrent value\n"' ] ||
                fail "rollback lost the user's staged $conflict"
            if git cat-file -e ":$owned" 2>/dev/null; then
                fail "rollback restored $owned over the user's $conflict"
            fi
            git diff --cached --quiet -- imported.sh substrate-baseline.json ||
                fail 'the conflicting path prevented unrelated rollback'
            grep -Fq "left staged path \"$owned\" unchanged: conflicts with staged paths \"$conflict\"" "$output" ||
                fail "the report did not name both paths: $(<"$output")"
            ;;
    esac
)

refused_git_checkpoint_own_switch() (
    set -euo pipefail
    source "$LIB_DIR/slop-gate-fixture.sh"
    fail() { printf '%s\n' "$1" >&2; exit 1; }
    local before output="$T/own-switch.refusal" bin="$T/own-switch-bin" rc=0
    fixture "$T/own-switch"
    printf 'printf "original\\n"\n' > a.sh
    git add -- a.sh
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed file-to-directory fixture'
    before=$(git ls-files -v --stage -- a.sh)
    rm a.sh
    mkdir a.sh
    printf 'printf "nested\\n"\n' > a.sh/b.sh
    mkdir "$bin"
    export CHECKPOINT_SWITCH_GIT CHECKPOINT_SWITCH_STAGED="$T/own-switch.staged"
    CHECKPOINT_SWITCH_GIT=$(command -v git)
    cat > "$bin/git" <<'SH'
#!/usr/bin/env bash
if [ "${1:-}" = --literal-pathspecs ] && [ "${2:-}" = commit ]; then
    "$CHECKPOINT_SWITCH_GIT" diff --cached --no-renames --name-status -- a.sh > "$CHECKPOINT_SWITCH_STAGED" || exit
fi
exec "$CHECKPOINT_SWITCH_GIT" "$@"
SH
    chmod +x "$bin/git"
    install_git_hook "$(git rev-parse --git-path hooks)/commit-msg" 'exit 1' > "$T/own-switch.install" 2>&1
    PATH="$bin:$PATH" checkpoint --path a.sh --path a.sh/b.sh > "$output" 2>&1 || rc=$?
    if [ "$rc" -ne 1 ] || ! grep -Fq 'checkpoint commit failed' "$output"; then
        fail "unexpected checkpoint verdict: $(<"$output")"
    fi
    grep -Fxq $'D\ta.sh' "$CHECKPOINT_SWITCH_STAGED" &&
        grep -Fxq $'A\ta.sh/b.sh' "$CHECKPOINT_SWITCH_STAGED" ||
        fail 'Git did not see the staged file-to-directory switch before refusing the commit'
    [ "$(git ls-files -v --stage -- a.sh)" = "$before" ] ||
        fail 'rollback did not restore a.sh and remove the staged a.sh/b.sh'
)

concurrent_git_checkpoint() (
    set -euo pipefail
    source "$LIB_DIR/slop-gate-fixture.sh"
    fail() { printf '%s\n' "$1" >&2; exit 1; }
    local action="$1" output="$T/$1.red" pid rc=0 staged
    fixture "$T/concurrent-$action"
    export CHECKPOINT_GATE_READY="$T/$action.ready" CHECKPOINT_GATE_RESUME="$T/$action.resume"
    mkfifo "$CHECKPOINT_GATE_READY" "$CHECKPOINT_GATE_RESUME"
    printf '%s\n' 'printf "ready\n" > "$CHECKPOINT_GATE_READY"' \
        'IFS= read -r resume < "$CHECKPOINT_GATE_RESUME"' > .substrate/checks.d/50-slow.sh
    printf '{"value":2}\n' > settings.json
    git add .substrate/checks.d/50-slow.sh settings.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: seed concurrent checkpoint fixture'
    printf '{"value":5}\n' > settings.json
    printf '# Now we print the pending rows.\nprintf "pending\\n"\n' > target.sh
    timeout 20 substrate-engine checkpoint --message 'fix: checkpoint fixture' --path target.sh > "$output" 2>&1 &
    pid=$!
    trap 'kill "$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :' EXIT
    timeout 10 bash -c 'IFS= read -r ready < "$CHECKPOINT_GATE_READY"' || fail "checkpoint did not reach the gate: $(<"$output")"
    git add settings.json
    if [ "$action" = commit ]; then
        git commit -qm 'chore: raise the settings value'
    fi
    timeout 10 bash -c 'printf "resume\n" > "$CHECKPOINT_GATE_RESUME"'
    wait "$pid" || rc=$?
    trap - EXIT
    if [ "$rc" -ne 1 ] || ! grep -Fq 'target.sh:1: authored-comment:' "$output"; then
        fail "unexpected checkpoint verdict: $(<"$output")"
    fi
    staged=$(git diff --cached --name-only)
    if [ "$action" = stage ]; then
        [ "$staged" = settings.json ] && [ "$(git show :settings.json)" = '{"value":5}' ] ||
            fail "red checkpoint lost the user's staged settings.json (staged paths: $staged)"
    else
        printf '{"other":1}\n' > other.json
        git add other.json
        git commit -qm 'chore: add other settings'
        [ "$(git show HEAD:settings.json)" = '{"value":5}' ] ||
            fail "the user's next commit reverted their settings.json (staged paths after checkpoint: $staged)"
        [ -z "$staged" ] || fail "red checkpoint manufactured staged edits: $staged"
    fi
)

interrupted_git_checkpoint() (
    set -euo pipefail
    source "$LIB_DIR/slop-gate-fixture.sh"
    fail() { printf '%s\n' "$1" >&2; exit 1; }
    local sig="$1" disposition="${2:-terminate}" pid index rc=0 timer_pid='' track_add=0
    local tag="$sig-$disposition"
    local output="$T/$tag.signaled" bin="$T/$tag-bin"
    local expected=$((128 + $(kill -l "$sig")))
    local -a launch=(env '--default-signal=INT,TERM,HUP,QUIT')
    if [ "$disposition" = ignore ]; then
        expected=0
        if [ "$sig" = HUP ]; then
            launch+=(nohup)
        else
            launch=(env '--default-signal=TERM,HUP,QUIT' --ignore-signal=INT)
        fi
    elif [ "$sig" != INT ]; then
        track_add=1
    fi
    fixture "$T/signal-$tag"
    mkdir -p "$bin"
    export CHECKPOINT_REAL_GIT CHECKPOINT_TRACK_GIT_ADD="$track_add"
    CHECKPOINT_REAL_GIT=$(command -v git)
    export CHECKPOINT_STAGE_READY="$T/$tag.ready" CHECKPOINT_STAGE_RESUME="$T/$tag.resume" CHECKPOINT_STAGE_DONE="$T/$tag.done"
    mkfifo "$CHECKPOINT_STAGE_READY" "$CHECKPOINT_STAGE_RESUME" "$CHECKPOINT_STAGE_DONE"
    mkfifo "$T/$tag.deadline"
    cat > "$bin/git" <<'SH'
#!/usr/bin/env bash
if [ "${1:-}" = --literal-pathspecs ] && [ "${2:-}" = add ]; then
    export CHECKPOINT_BLOCK_CLEAN_FILTER=1
    if [ "$CHECKPOINT_TRACK_GIT_ADD" = 1 ]; then
        {
            "$CHECKPOINT_REAL_GIT" "$@"
            printf '%s\n' "$?" > "$CHECKPOINT_STAGE_DONE"
        } &
        wait "$!"
        exit
    fi
fi
exec "$CHECKPOINT_REAL_GIT" "$@"
SH
    cat > "$bin/clean" <<'SH'
#!/usr/bin/env bash
if [ "${CHECKPOINT_BLOCK_CLEAN_FILTER:-}" = 1 ]; then
    printf 'ready\n' > "$CHECKPOINT_STAGE_READY"
    IFS= read -r resume < "$CHECKPOINT_STAGE_RESUME"
fi
exec cat
SH
    chmod +x "$bin/git" "$bin/clean"
    printf 'target.sh filter=checkpoint-test\n' > .gitattributes
    jq '.unscanned += [".gitattributes"]' substrate.json > "$T/$tag.config"
    mv "$T/$tag.config" substrate.json
    git add .gitattributes substrate.json
    git -c core.hooksPath=/dev/null commit -qm 'chore: configure checkpoint clean filter'
    git config filter.checkpoint-test.clean "$bin/clean"
    printf 'printf "pending\\n"\n' > target.sh
    index=$(git rev-parse --path-format=absolute --git-path index)
    ulimit -c 0
    PATH="$bin:$PATH" setsid "${launch[@]}" \
        substrate-engine checkpoint --message 'fix: checkpoint fixture' --path target.sh > "$output" 2>&1 &
    pid=$!
    trap 'if [ -n "$timer_pid" ]; then kill "$timer_pid" 2>/dev/null || :; fi
        kill -KILL -- "-$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :' EXIT
    timeout 10 bash -c 'IFS= read -r ready < "$CHECKPOINT_STAGE_READY"' ||
        fail "checkpoint did not reach the clean filter: $(<"$output")"
    [ -f "$index.lock" ] || fail 'checkpoint was not holding the real Git index lock'
    (IFS= read -r -t 15 <> "$T/$tag.deadline" || kill -KILL -- "-$pid" 2>/dev/null) &
    timer_pid=$!
    if [ "$sig" = INT ] && [ "$disposition" = terminate ]; then
        kill -INT -- "-$pid"
    else
        kill -s "$sig" "$pid"
    fi
    if [ "$disposition" = ignore ]; then
        timeout 10 bash -c 'printf "resume\n" > "$CHECKPOINT_STAGE_RESUME"' ||
            fail "could not release the filter after ignored SIG$sig"
    fi
    wait "$pid" 2>>"$output" || rc=$?
    kill "$timer_pid" 2>/dev/null || :
    wait "$timer_pid" 2>/dev/null || :
    timer_pid=
    [ "$rc" -eq "$expected" ] || fail "checkpoint exited $rc after SIG$sig, expected $expected: $(<"$output")"
    [ ! -e "$index.lock" ] || fail "checkpoint left the Git index locked after SIG$sig"
    [ ! -e .git/substrate-checkpoint.lock ] || fail "checkpoint left its own lock after SIG$sig"
    if [ "$track_add" = 1 ]; then
        timeout 10 bash -c 'printf "resume\n" > "$CHECKPOINT_STAGE_RESUME"; IFS= read -r result < "$CHECKPOINT_STAGE_DONE"' ||
            fail "Git did not leave the clean filter after SIG$sig"
    fi
    [ ! -e "$index.lock" ] || fail "Git recreated the checkpoint index lock after SIG$sig"
    if [ "$disposition" = ignore ]; then
        [ "$(git log -1 --format=%s)" = 'fix: checkpoint fixture' ] &&
            [ "$(git show HEAD:target.sh)" = 'printf "pending\n"' ] ||
            fail "checkpoint did not commit after ignored SIG$sig: $(<"$output")"
    fi
    printf 'printf "user\\n"\n' > imported.sh
    git add imported.sh || fail "user git add failed after SIG$sig"
    [ "$(git show :imported.sh)" = 'printf "user\n"' ] || fail 'user edit was not staged'
)

printf 'transaction-rollback: checkpoint\n'

d="$T/ck-go"; mk_git_checkpoint_fixture "$d" || { bad "checkpoint: fixture setup failed"; exit 1; }
(cd "$d" && "$real_bin" checkpoint --message 'feat(x): checkpoint' --path owned.sh) > "$T/ck-go.out" 2>&1
rc=$?
[ "$rc" -eq 0 ] && ok "checkpoint: engine succeeds (rc=$rc)" || { bad "checkpoint: engine failed (rc=$rc)"; cat "$T/ck-go.out" >&2; }

for scope in full scoped; do
    refused_git_checkpoint "$scope"
    if [ "$?" -eq 0 ]; then
        ok "checkpoint: a refused $scope commit restores its baseline and index"
    else
        bad "checkpoint: a refused $scope commit did not restore its baseline and index"
    fi
done

for action in unowned commit flag lock nested ancestor; do
    refused_git_checkpoint_with_staging "$action"
    if [ "$?" -eq 0 ]; then
        ok "checkpoint: a commit-msg refusal preserves $action index state"
    else
        bad "checkpoint: a commit-msg refusal damaged $action index state"
    fi
done

refused_git_checkpoint_own_switch
if [ "$?" -eq 0 ]; then
    ok "checkpoint: a refusal rolls back its own file-to-directory switch"
else
    bad "checkpoint: a refusal did not roll back its own file-to-directory switch"
fi

for action in stage commit; do
    concurrent_git_checkpoint "$action"
    if [ "$?" -eq 0 ]; then
        ok "checkpoint: a red gate preserves a concurrent user $action"
    else
        bad "checkpoint: a red gate damaged a concurrent user $action"
    fi
done

for sig in INT TERM HUP QUIT; do
    interrupted_git_checkpoint "$sig"
    if [ "$?" -eq 0 ]; then
        ok "checkpoint: SIG$sig releases the Git index lock"
    else
        bad "checkpoint: SIG$sig left the Git index locked or changed its exit status"
    fi
done

for sig in HUP INT; do
    interrupted_git_checkpoint "$sig" ignore
    if [ "$?" -eq 0 ]; then
        ok "checkpoint: ignored SIG$sig does not interrupt staging"
    else
        bad "checkpoint: ignored SIG$sig interrupted staging or left the Git index locked"
    fi
done

printf '\ntransaction-rollback: restructure\n'

d="$T/rs-go"; mk_jj_restructure_fixture "$d" || { bad "restructure: fixture setup failed"; exit 1; }
change=$(cd "$d" && jj log -r @- --no-graph -T 'change_id')
(cd "$d" && "$real_bin" restructure --op describe --revision "$change" --message 'feat(shell): describe' --allow-change "$change") > "$T/rs-go.out" 2>&1
rc=$?
[ "$rc" -eq 0 ] && ok "restructure: engine succeeds (rc=$rc)" || { bad "restructure: engine failed (rc=$rc)"; cat "$T/rs-go.out" >&2; }

if [ "$FAIL" -gt 0 ]; then
    printf '\ntransaction-rollback: %d passed, %d failed\n' "$PASS" "$FAIL"
    exit 1
fi
printf '\ntransaction-rollback: %d passed\n' "$PASS"
exit 0
