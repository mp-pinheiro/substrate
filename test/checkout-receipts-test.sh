#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin checkout-receipts-test
command -v jj >/dev/null 2>&1 || { printf 'checkout-receipts-test: jj unavailable, skipped\n'; exit 0; }
export HOME="$T/home" XDG_CONFIG_HOME="$T/home/.config" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export SUBSTRATE_VENDOR_FROM_WORKTREE=1 SUBSTRATE_NO_USER_HARNESS=1
unset REPO_ROOT SUBSTRATE_DIR CI
mkdir -p "$HOME"

key_of() { printf '%s' "$(realpath "$1")" | sha256sum | cut -c1-16; }

seed_component() {
    mkdir -p components
    printf '#!/usr/bin/env bash\nset -euo pipefail\nls "$@"\n' > components/x.sh
    chmod +x components/x.sh
}

shell_receipt_path() {
    (cd "$1" && REPO_ROOT=$PWD && source "$KIT_ROOT/core/receipt-lib.sh" && gate_receipt_path)
}

push_gate() {
    local dir="$1" log="$2"
    (cd "$dir" && bash .substrate/push-gate.sh) > "$log" 2>&1 || fail "push gate failed in $dir: $(cat "$log")"
}

git init -q --bare "$T/git-origin.git"
mkdir -p "$T/git"
cd "$T/git" || fail "git: cd"
git init -q -b main
git config user.name substrate
git config user.email substrate@localhost
git remote add origin "$T/git-origin.git"
seed_component
"$KIT_ROOT/bin/substrate" init --profile shell --from-worktree >/dev/null 2>&1 || fail "git: init failed"
printf '1.0.0\n' > .substrate/VERSION
git add -A
out=$(substrate-engine gate --update-baseline 2>&1) || fail "git: baseline not green: $out"
git add -A
git commit -qm 'feat: seed' || fail "git: seed commit"
printf '/.workspaces/\n' >> .git/info/exclude
git worktree add -q -b wt-a .workspaces/a || fail "git: worktree a"
git worktree add -q -b wt-b .workspaces/b || fail "git: worktree b"
git_shared="$T/git/.git/substrate/gate-receipt.json"
git_a="$T/git/.git/substrate/checkouts/$(key_of "$T/git/.workspaces/a")/gate-receipt.json"

[ "$(shell_receipt_path "$T/git/.workspaces/a")" = "$git_a" ] || fail "git: shell receipt path for worktree a: $(shell_receipt_path "$T/git/.workspaces/a")"
[ "$(shell_receipt_path "$T/git")" = "$git_shared" ] || fail "git: shell receipt path for the main checkout: $(shell_receipt_path "$T/git")"
printf '0.4.7\n' > .workspaces/a/.substrate/VERSION
[ "$(shell_receipt_path "$T/git/.workspaces/a")" = "$git_shared" ] || fail "git: a 0.4.7 worktree left the single receipt path"
printf '1.0.0\n' > .workspaces/a/.substrate/VERSION

push_gate "$T/git" "$T/git-main.log"
[ -f "$git_shared" ] || fail "git: the main checkout did not write the shared receipt"
cp "$git_shared" "$T/git-shared.before"
push_gate "$T/git/.workspaces/a" "$T/git-a1.log"
grep -q 'green receipt recorded' "$T/git-a1.log" || fail "git: worktree a reused a receipt it never wrote: $(cat "$T/git-a1.log")"
[ -f "$git_a" ] || fail "git: worktree a receipt missing at $git_a"
[ "$(jq -r .commit "$git_a")" = "$(git -C .workspaces/a rev-parse HEAD)" ] || fail "git: worktree a receipt names another commit"
cmp -s "$git_shared" "$T/git-shared.before" || fail "git: worktree a rewrote the main checkout's receipt"
push_gate "$T/git/.workspaces/a" "$T/git-a2.log"
grep -q 'exact-state receipt accepted' "$T/git-a2.log" || fail "git: unchanged worktree a did not reuse its receipt: $(cat "$T/git-a2.log")"
(
    cd .workspaces/b || exit 1
    printf 'printf "b\\n"\n' >> components/x.sh
    git commit -qam 'fix(shell): change b'
) || fail "git: worktree b commit"
push_gate "$T/git/.workspaces/a" "$T/git-a3.log"
grep -q 'green receipt recorded' "$T/git-a3.log" || fail "git: a branch move in worktree b left worktree a's receipt reusable: $(cat "$T/git-a3.log")"
(cd .workspaces/a && git push origin wt-a) > "$T/git-a4.log" 2>&1 || fail "git: worktree a push failed: $(cat "$T/git-a4.log")"
grep -q 'exact-state receipt accepted' "$T/git-a4.log" || fail "git: worktree a push did not reuse its receipt: $(cat "$T/git-a4.log")"
[ "$(git ls-remote "$T/git-origin.git" refs/heads/wt-a | cut -f1)" = "$(git -C .workspaces/a rev-parse HEAD)" ] || fail "git: wt-a did not reach the remote"
[ -z "$(git ls-remote "$T/git-origin.git" refs/heads/wt-b)" ] || fail "git: pushing worktree a published wt-b"

printf 'printf "locked\\n"\n' >> components/x.sh
mkdir .git/substrate-checkpoint.lock
sleep 120 &
holder=$!
printf '%s\n' "$holder" > .git/substrate-checkpoint.lock/pid
substrate-engine checkpoint --message 'fix(shell): wait for the lock' --path components/x.sh > "$T/lock.out" 2> "$T/lock.err" &
checkpoint_pid=$!
for _ in $(seq 1 100); do
    grep -q 'waiting for another substrate transaction' "$T/lock.err" && break
    sleep 0.1
done
grep -q 'waiting for another substrate transaction' "$T/lock.err" || fail "lock: checkpoint did not report that it waits: $(cat "$T/lock.err")"
kill -0 "$checkpoint_pid" 2>/dev/null || fail "lock: checkpoint stopped while another transaction held the lock: $(cat "$T/lock.err")"
rm -rf .git/substrate-checkpoint.lock
kill "$holder" 2>/dev/null
wait "$holder" 2>/dev/null
wait "$checkpoint_pid" || fail "lock: checkpoint failed after the lock was released: $(cat "$T/lock.err")"
[ "$(git log -1 --format=%s)" = 'fix(shell): wait for the lock' ] || fail "lock: the waiting checkpoint did not commit"

printf 'printf "stale\\n"\n' >> components/x.sh
mkdir .git/substrate-checkpoint.lock
bash -c 'exit 0' &
dead=$!
wait "$dead"
printf '%s\n' "$dead" > .git/substrate-checkpoint.lock/pid
if substrate-engine checkpoint --message 'fix(shell): stale lock' --path components/x.sh > "$T/stale.log" 2>&1; then
    fail "lock: checkpoint ran over a lock left by an exited process"
fi
grep -q "left by exited process $dead" "$T/stale.log" || fail "lock: stale-lock refusal did not name the exited holder: $(cat "$T/stale.log")"
rm -rf .git/substrate-checkpoint.lock
git checkout -q -- components/x.sh

git init -q --bare "$T/jj-origin.git"
mkdir -p "$T/jj"
cd "$T/jj" || fail "jj: cd"
jj git init --colocate >/dev/null 2>&1 || fail "jj: init"
jj config set --repo user.name substrate >/dev/null 2>&1
jj config set --repo user.email substrate@localhost >/dev/null 2>&1
jj metaedit --update-author @ >/dev/null 2>&1
git remote add origin "$T/jj-origin.git"
seed_component
"$KIT_ROOT/bin/substrate" init --profile shell --from-worktree >/dev/null 2>&1 || fail "jj: init failed"
printf '1.0.0\n' > .substrate/VERSION
out=$(substrate-engine gate --update-baseline 2>&1) || fail "jj: baseline not green: $out"
jj commit -m 'feat: seed' >/dev/null 2>&1 || fail "jj: seed commit"
jj bookmark set main -r @- >/dev/null 2>&1 || fail "jj: main bookmark"
printf '/.workspaces/\n' >> .git/info/exclude
mkdir -p .workspaces
jj workspace add --name a -r main .workspaces/a >/dev/null 2>&1 || fail "jj: workspace a"
jj workspace add --name b -r main .workspaces/b >/dev/null 2>&1 || fail "jj: workspace b"
jj_shared="$T/jj/.git/substrate/gate-receipt.json"
jj_a_dir="$T/jj/.git/substrate/checkouts/$(key_of "$T/jj/.workspaces/a")"
for name in a b; do
    (
        cd ".workspaces/$name" || exit 1
        jj config set --workspace experimental-advance-branches.enabled-branches '[]' >/dev/null 2>&1 || exit 1
        printf 'printf "%s\\n"\n' "$name" >> components/x.sh
        jj commit -m "fix(shell): change $name" >/dev/null 2>&1 || exit 1
        jj bookmark create "ws-$name" -r @- >/dev/null 2>&1
    ) || fail "jj: workspace $name commit"
done
jj_a_commit=$(jj -R .workspaces/a log -r ws-a --no-graph -T commit_id)
[ "$(jj log -r main --no-graph -T commit_id)" != "$jj_a_commit" ] || fail "jj: workspace a moved main"

push_gate "$T/jj/.workspaces/a" "$T/jj-a1.log"
grep -q 'green receipt recorded' "$T/jj-a1.log" || fail "jj: workspace a reused a receipt it never wrote: $(cat "$T/jj-a1.log")"
[ -f "$jj_a_dir/gate-receipt.json" ] || fail "jj: workspace a receipt missing at $jj_a_dir"
[ ! -e "$jj_shared" ] || fail "jj: workspace a wrote the main checkout's receipt"
[ "$(jq -r .commit "$jj_a_dir/gate-receipt.json")" = "$jj_a_commit" ] || fail "jj: workspace a receipt names another commit"
push_gate "$T/jj/.workspaces/a" "$T/jj-a2.log"
grep -q 'exact-state receipt accepted' "$T/jj-a2.log" || fail "jj: unchanged workspace a did not reuse its receipt: $(cat "$T/jj-a2.log")"
jj -R .workspaces/b bookmark create ws-b-next -r @- >/dev/null 2>&1 || fail "jj: bookmark in workspace b"
push_gate "$T/jj/.workspaces/a" "$T/jj-a3.log"
grep -q 'green receipt recorded' "$T/jj-a3.log" || fail "jj: a bookmark created in workspace b left workspace a's receipt reusable: $(cat "$T/jj-a3.log")"

(cd .workspaces/a && jj push) > "$T/jj-a4.log" 2>&1 && fail "jj: workspace a published without a recorded bookmark: $(cat "$T/jj-a4.log")"
grep -q 'no recorded publication bookmark' "$T/jj-a4.log" || fail "jj: unrecorded workspace push gave another refusal: $(cat "$T/jj-a4.log")"
mkdir -p "$jj_a_dir"
jq -n --arg path "$(realpath .workspaces/a)" '{path:$path,name:"a",bookmark:"ws-a",base:"main",trunk:false,createdAt:"2026-12-12T00:00:00Z"}' > "$jj_a_dir/checkout.json"
(cd .workspaces/a && jj push) > "$T/jj-a5.log" 2>&1 || fail "jj: workspace a push failed: $(cat "$T/jj-a5.log")"
grep -q 'exact-state receipt accepted' "$T/jj-a5.log" || fail "jj: workspace a push did not reuse its receipt: $(cat "$T/jj-a5.log")"
[ "$(git ls-remote "$T/jj-origin.git" refs/heads/ws-a | cut -f1)" = "$jj_a_commit" ] || fail "jj: ws-a did not reach the remote"
for other in main ws-b ws-b-next; do
    [ -z "$(git ls-remote "$T/jj-origin.git" "refs/heads/$other")" ] || fail "jj: pushing workspace a published $other"
done
[ ! -e "$jj_shared" ] || fail "jj: workspace pushes wrote the main checkout's receipt"

mkdir -p "$T/nc"
cd "$T/nc" || fail "non-colocated: cd"
jj git init --no-colocate main >/dev/null 2>&1 || fail "non-colocated: init"
mkdir -p main/.workspaces
(cd main && jj workspace add --name w .workspaces/w >/dev/null 2>&1) || fail "non-colocated: workspace"
for root in "$T/nc/main" "$T/nc/main/.workspaces/w"; do
    got=$(cd "$root" && REPO_ROOT=$PWD && source "$KIT_ROOT/core/receipt-lib.sh" && substrate_metadata_dir) || fail "non-colocated: metadata dir for $root"
    [ "$got" = "$T/nc/main/.jj" ] || fail "non-colocated: metadata dir for $root is $got"
done

printf 'checkout-receipts-test: receipts stay per checkout, pushes publish their own bookmark, locks wait for live holders\n'
