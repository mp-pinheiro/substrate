#!/usr/bin/env bash
set -uo pipefail
export SUBSTRATE_ENGINE="${GOLDEN_ENGINE:-go}"

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
export HOME="$T/home"
export SUBSTRATE_NO_USER_HARNESS=1
mkdir -p "$HOME" "$T/git-repo"

. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"

fail() { printf 'checkpoint-test FAIL: %s\n' "$1" >&2; exit 1; }
lifecycle() { printf '{"session_id":"%s","stop_hook_active":false}\n' "$2" | substrate-engine hook agent-lifecycle "$1"; }
ROUTES=('src/routes/(app)/admin/+page.sh' 'src/routes/[...rest]/+page.sh' 'src/routes/blog/[slug]/+page.sh')
SIBLING_ROUTE='src/routes/blog/s/+page.sh'
ROUTE_PATHS=()
for route in "${ROUTES[@]}"; do
    ROUTE_PATHS+=(--path "$route")
done
write_routes() {
    local route
    for route in "${ROUTES[@]}" "$SIBLING_ROUTE"; do
        mkdir -p "$(dirname -- "$route")"
        printf '#!/usr/bin/env bash\nprintf "route\\n"\n' > "$route"
        chmod +x "$route"
    done
}

cd "$T/git-repo" || exit 9
git init -q --initial-branch=main
git config user.name substrate
git config user.email substrate@localhost
printf '#!/usr/bin/env bash\nprintf "owned\\n"\n' > owned.sh
printf '#!/usr/bin/env bash\nprintf "user\\n"\n' > user.sh
chmod +x owned.sh user.sh
"$KIT_ROOT/bin/substrate" init --profile shell --vcs git --from-worktree >/dev/null 2>&1 || fail "Git init failed"
scratch_repo_legacy_kit || fail "legacy kit stamp failed"
cat > .substrate/checks.d/58-baseline-probe.sh <<'SH'
#!/usr/bin/env bash
set -uo pipefail
source "$SUBSTRATE_DIR/gate-lib.sh"
while IFS=$'\t' read -r name value; do
    case "$name" in
        hi:*) metric_hi "$name" "$value" ;;
        *) metric "$name" "$value" ;;
    esac
done < <(jq -r 'to_entries[] | [.key, .value] | @tsv' "$REPO_ROOT/.git/probe-metrics.json")
SH
chmod +x .substrate/checks.d/58-baseline-probe.sh
printf '{"probe:alpha":10}\n' > .git/probe-metrics.json
git add -A
git commit -qm 'chore: initialize'
substrate-engine gate --update-baseline >/dev/null 2>&1 || fail "Git baseline failed"
git add substrate-baseline.json
git commit -qm 'chore: establish baseline'
[ -z "$(git status --porcelain=v1 --untracked-files=all)" ] || fail "probe seed left the tree dirty"
printf '{"probe:alpha":20}\n' > .git/probe-metrics.json
printf 'printf "grow\\n"\n' >> owned.sh
if substrate-engine checkpoint --message 'feat(x): grow' --path owned.sh --json > "$T/accept.out" 2>&1; then
    fail "checkpoint accepted an unreviewed metric regression"
fi
if ! jq -e '.status == "blocked" and .code == "gate.ratchet" and .owner == "agent" and .retry == "after-change" and ([.details[] | contains("probe:alpha")] | any) and (.next | contains("refactor first"))' "$T/accept.out" >/dev/null; then
    fail "unreviewed regression recovery report was not actionable: $(cat "$T/accept.out")"
fi
if substrate-engine checkpoint --message 'feat(x): grow' --path owned.sh --accept-regression=probe:alpha > "$T/noreason.out" 2>&1; then
    fail "checkpoint accepted regression without --reason"
fi
grep -q 'requires --reason' "$T/noreason.out" || fail "missing reason rejection was not actionable"
before_msg=$(git log -1 --pretty=%s)
[ "$before_msg" = 'chore: establish baseline' ] || fail "rejected checkpoint advanced the commit log"
substrate-engine checkpoint --message 'feat(x): grow' --path owned.sh --accept-regression=probe:alpha --reason 'probe alpha regressed because the owned fixture grew intentionally' > "$T/accept.out" 2>&1 \
    || fail "keyed accept-regression checkpoint failed: $(cat "$T/accept.out")"
jq -e '.metrics["probe:alpha"] == 20' substrate-baseline.json >/dev/null \
    || fail "accepted regression did not persist the new floor"
grep -qx 'owned.sh' < <(git show --name-only --pretty= HEAD) || fail "owned.sh missing from accepted-regression commit"
grep -qx 'substrate-baseline.json' < <(git show --name-only --pretty= HEAD) || fail "baseline was not co-committed with the accepted regression"
[ -z "$(git status --porcelain=v1 --untracked-files=all)" ] || fail "accepted-regression checkpoint left pending work"
jq -e '.acceptedRegressions == ["probe:alpha"]' .git/substrate/gate-receipt.json >/dev/null \
    || fail "accepted regression key missing from the gate receipt"
if substrate-engine checkpoint --message 'feat(x): y' --path owned.sh --accept-regression > "$T/bare.out" 2>&1; then
    fail "checkpoint accepted the bare --accept-regression form"
fi
grep -q 'requires the keyed form' "$T/bare.out" || fail "bare accept-regression rejection was not actionable"
printf '{"session_id":"clean-session"}\n' | substrate-engine hook agent-lifecycle start >/dev/null 
printf '# now we check the thing\n# first we validate, then we proceed\n# finally we finish\n' >> owned.sh
printf '{"session_id":"clean-session"}\n' | substrate-engine hook agent-lifecycle observe >/dev/null
if printf '{"session_id":"clean-session","stop_hook_active":false}\n' \
    | substrate-engine hook agent-lifecycle stop > "$T/stop.out" 2>&1; then
    fail "Claude stop accepted red owned work"
fi
grep -q 'completion blocked' "$T/stop.out" || fail "Claude stop rejection was not actionable"
grep -q 'fix before proceeding\|hand to user' "$T/stop.out" || fail "auto-checkpoint recovery was not surfaced: $(cat "$T/stop.out")"
if grep -q 'checkpoint blocked: gate or baseline tightening failed' "$T/stop.out"; then
    fail "generic checkpoint retry text was emitted"
fi
git checkout -q -- owned.sh
printf 'printf "changed\\n"\n' >> owned.sh
printf '{"session_id":"clean-session"}\n' | substrate-engine hook agent-lifecycle observe >/dev/null
printf '{"session_id":"clean-session","stop_hook_active":false}\n' \
    | substrate-engine hook agent-lifecycle stop > "$T/stop.out" 2>&1 \
    || fail "Claude stop did not auto-checkpoint green owned work"
grep -q 'auto-checkpoint' "$T/stop.out" || fail "auto-checkpoint success was not surfaced"
jq -e '.status == "passed" and .source == "checkpoint" and .reusable == true' \
    .git/substrate/gate-receipt.json >/dev/null || fail "Git checkpoint receipt is not reusable"
[ -z "$(git status --porcelain=v1 --untracked-files=all)" ] || fail "Git auto-checkpoint left pending work"
[ "$(git log -1 --pretty=%s)" = 'chore(agent): checkpoint owned work at session stop' ] \
    || fail "Git auto-checkpoint wrote the wrong commit"
printf '{"session_id":"clean-session"}\n' | substrate-engine hook agent-lifecycle end >/dev/null
[ ! -e .git/substrate/agent-sessions/clean-session.json ] || fail "Claude session state survived SessionEnd"

printf 'printf "unowned\\n"\n' >> user.sh
printf '{"session_id":"dirty-session"}\n' | substrate-engine hook agent-lifecycle start >/dev/null
printf 'printf "agent\\n"\n' >> owned.sh
printf '{"session_id":"dirty-session"}\n' | substrate-engine hook agent-lifecycle observe >/dev/null
before=$(git rev-parse HEAD)
substrate-engine checkpoint --session dirty-session --message 'fix(shell): checkpoint owned beside unowned' > "$T/checkpoint.out" 2>&1 \
    || fail "path-scoped checkpoint did not commit owned work beside unowned changes"
[ "$before" != "$(git rev-parse HEAD)" ] || fail "path-scoped checkpoint did not advance HEAD"
grep -qx 'owned.sh' < <(git show --name-only --pretty=format: HEAD) || fail "owned.sh missing from path-scoped commit"
grep -qx 'user.sh' < <(git show --name-only --pretty=format: HEAD) && fail "unowned user.sh leaked into the agent commit"
[ -n "$(git status --porcelain=v1 -- user.sh)" ] || fail "unowned user.sh vanished after path-scoped checkpoint"
grep -q 'unowned pending paths in place' "$T/checkpoint.out" || fail "leftover paths were not surfaced"
jq -e '.reusable == false' .git/substrate/gate-receipt.json >/dev/null \
    || fail "path-scoped receipt on a dirty tree claims reusability"
printf '{"session_id":"dirty-session","stop_hook_active":false}\n' \
    | substrate-engine hook agent-lifecycle stop >/dev/null 2>&1 \
    || fail "Claude stop stayed blocked after path-scoped checkpoint of owned work"
printf '{"session_id":"dirty-session"}\n' | substrate-engine hook agent-lifecycle end >/dev/null

printf 'printf "agent\\n"\n' >> owned.sh
if substrate-engine checkpoint --message 'fix(shell): reject unpending path' --path owned.sh --path ghost.sh > "$T/checkpoint.out" 2>&1; then
    fail "checkpoint accepted a path that is not pending"
fi
grep -q 'not pending working-copy changes' "$T/checkpoint.out" || fail "not-pending rejection was not actionable"
substrate-engine checkpoint --message 'fix(shell): checkpoint explicit subset' --path owned.sh > "$T/checkpoint.out" 2>&1 \
    || fail "explicit-path subset checkpoint failed"
[ -n "$(git status --porcelain=v1 -- user.sh)" ] || fail "explicit subset consumed unowned user.sh"
grep -qx 'owned.sh' < <(git show --name-only --pretty=format: HEAD) || fail "owned.sh missing from explicit subset commit"
git checkout -q -- user.sh

jq '.metrics.protected_probe = 1' substrate-baseline.json > baseline.tmp 
mv baseline.tmp substrate-baseline.json
if substrate-engine checkpoint --message 'fix(shell): reject governed path' --path substrate-baseline.json > "$T/checkpoint.out" 2>&1; then
    fail "checkpoint accepted a governed baseline path"
fi
grep -q 'checkpoint/baseline-transaction owned' "$T/checkpoint.out" || fail "governed path rejection was not actionable"
git restore -- substrate-baseline.json

lifecycle start ask-mixed >/dev/null
printf 'printf "agent\\n"\n' >> owned.sh
printf 'Approved rule\n' > CLAUDE.md
lifecycle observe ask-mixed >/dev/null
substrate-engine checkpoint --session ask-mixed --message 'fix(shell): checkpoint beside a guide edit' > "$T/mixed.out" 2>&1 \
    || fail "checkpoint refused owned work beside an ask-level path: $(cat "$T/mixed.out")"
grep -qx owned.sh < <(git show --name-only --pretty=format: HEAD) || fail "owned.sh missing from the checkpoint commit"
grep -qx CLAUDE.md < <(git show --name-only --pretty=format: HEAD) && fail "CLAUDE.md leaked into the agent commit"
[ -n "$(git status --porcelain=v1 -- CLAUDE.md)" ] || fail "the approved CLAUDE.md edit vanished"
grep -q 'CLAUDE.md' < <(grep -A1 'for the user to review and commit' "$T/mixed.out") \
    || fail "checkpoint did not name the handed-off path: $(cat "$T/mixed.out")"
grep -q 'unowned pending paths' "$T/mixed.out" && fail "handed-off path was reported as unowned: $(cat "$T/mixed.out")"
lifecycle stop ask-mixed > "$T/stop.out" 2>&1 || fail "stop stayed blocked after the handoff checkpoint: $(cat "$T/stop.out")"
git add CLAUDE.md
git commit -qm 'docs: approve guide edit'
lifecycle end ask-mixed >/dev/null

lifecycle start ask-only >/dev/null
printf 'Agent rule\n' > AGENTS.md
lifecycle observe ask-only >/dev/null
before=$(git rev-parse HEAD)
if substrate-engine checkpoint --session ask-only --message 'docs: agent guide' --json > "$T/only.out" 2>&1; then
    fail "checkpoint committed an ask-level path"
fi
jq -Rne '[inputs | fromjson? | select(.code == "checkpoint.handoff" and .owner == "user" and (.details | index("AGENTS.md")))] | length == 1' \
    < "$T/only.out" >/dev/null || fail "ask-only checkpoint did not hand off to the user: $(cat "$T/only.out")"
[ "$before" = "$(git rev-parse HEAD)" ] || fail "refused ask-only checkpoint advanced HEAD"
lifecycle stop ask-only > "$T/stop.out" 2>&1 || fail "stop blocked on a path only the user can commit: $(cat "$T/stop.out")"
grep -q 'hand to user' "$T/stop.out" || fail "stop did not hand the ask-level path to the user: $(cat "$T/stop.out")"
rm AGENTS.md
lifecycle end ask-only >/dev/null

printf 'printf "explicit\\n"\n' >> owned.sh
printf 'Explicit rule\n' >> CLAUDE.md
before=$(git rev-parse HEAD)
if substrate-engine checkpoint --message 'fix(shell): explicit paths' --path owned.sh --path CLAUDE.md > "$T/explicit.out" 2>&1; then
    fail "explicit-path checkpoint committed CLAUDE.md"
fi
grep -q 'review and commit' "$T/explicit.out" || fail "explicit-path refusal was not a handoff: $(cat "$T/explicit.out")"
[ "$before" = "$(git rev-parse HEAD)" ] || fail "explicit-path refusal advanced HEAD"
git checkout -q -- owned.sh CLAUDE.md

lifecycle start ask-auto >/dev/null
printf 'printf "auto\\n"\n' >> owned.sh
printf 'Auto rule\n' >> CLAUDE.md
lifecycle observe ask-auto >/dev/null
lifecycle stop ask-auto > "$T/auto.out" 2>&1 || fail "stop did not auto-checkpoint beside an ask-level path: $(cat "$T/auto.out")"
jq -e '.systemMessage | contains("auto-checkpoint") and contains("Left for the user to review and commit: CLAUDE.md")' "$T/auto.out" >/dev/null \
    || fail "auto-checkpoint did not report the handoff: $(cat "$T/auto.out")"
grep -qx CLAUDE.md < <(git show --name-only --pretty=format: HEAD) && fail "CLAUDE.md leaked into the auto-checkpoint"
[ -n "$(git status --porcelain=v1 -- CLAUDE.md)" ] || fail "auto-checkpoint consumed the CLAUDE.md edit"
git checkout -q -- CLAUDE.md
lifecycle end ask-auto >/dev/null

write_routes
git add src/routes
git commit -qm 'feat(routes): add route scripts'
for route in "${ROUTES[@]}" "$SIBLING_ROUTE"; do
    printf 'printf "edit\\n"\n' >> "$route"
done
substrate-engine checkpoint --message 'fix(routes): edit route scripts' "${ROUTE_PATHS[@]}" > "$T/routes.out" 2>&1 \
    || fail "Git checkpoint rejected route-style paths: $(cat "$T/routes.out")"
[ "$(git show --name-only --pretty=format: HEAD | grep '^src/routes/')" = "$(printf '%s\n' "${ROUTES[@]}")" ] \
    || fail "Git route checkpoint committed the wrong paths"
[ "$(git status --porcelain=v1 --untracked-files=all)" = " M $SIBLING_ROUTE" ] \
    || fail "Git route checkpoint staged or committed the unowned sibling route"
git checkout -q -- "$SIBLING_ROUTE"

mkdir -p "$T/jj-repo"
cd "$T/jj-repo" || exit 9
jj config set --user user.name substrate >/dev/null 2>&1
jj config set --user user.email substrate@localhost >/dev/null 2>&1
git init -q --initial-branch=main
jj git init --colocate . >/dev/null 2>&1 || fail "Jujutsu init failed"
printf '#!/usr/bin/env bash\nprintf "owned\\n"\n' > owned.sh
chmod +x owned.sh
"$KIT_ROOT/bin/substrate" init --profile shell --vcs jj --from-worktree >/dev/null 2>&1 || fail "Jujutsu substrate init failed"
substrate-engine gate --update-baseline >/dev/null 2>&1 || fail "Jujutsu baseline failed"
jj commit -m 'chore: initialize' >/dev/null 2>&1 || fail "Jujutsu seed commit failed"
printf 'printf "changed\\n"\n' >> owned.sh
substrate-engine checkpoint --message 'fix(shell): checkpoint jj work' --path owned.sh >/dev/null \
    || fail "Jujutsu checkpoint failed"
[ -z "$(jj diff --name-only)" ] || fail "Jujutsu checkpoint left pending work"
[ "$(jj log -r @- --no-graph -T description)" = 'fix(shell): checkpoint jj work' ] \
    || fail "Jujutsu checkpoint wrote the wrong commit"
commit=$(jj log -r @- --no-graph -T commit_id)
jq -e --arg commit "$commit" '.commit == $commit and .vcs == "jj" and .reusable == true' \
    .git/substrate/gate-receipt.json >/dev/null || fail "Jujutsu checkpoint receipt is not reusable"

write_routes
substrate-engine checkpoint --message 'feat(routes): add route scripts' "${ROUTE_PATHS[@]}" > "$T/routes.out" 2>&1 \
    || fail "Jujutsu checkpoint rejected route-style paths: $(cat "$T/routes.out")"
[ "$(jj diff -r @- --name-only | grep '^src/routes/')" = "$(printf '%s\n' "${ROUTES[@]}")" ] \
    || fail "Jujutsu route checkpoint committed the wrong paths"
[ "$(jj diff --name-only)" = "$SIBLING_ROUTE" ] \
    || fail "Jujutsu route checkpoint did not leave exactly the unowned sibling route pending"

checkout_state() {
    git rev-parse HEAD
    jj log -r @- --no-graph -T commit_id
    git ls-files -s | sha256sum
    git status --porcelain=v1 --untracked-files=all
    sha256sum .git/substrate/gate-receipt.json
}
state_before=$(checkout_state)
usage='usage: substrate-engine checkpoint --message "type(scope): subject" [--session <id> | --path <repo-relative-path> ...] [--accept-regression=<metric>[,<metric>] --reason <text>] [--json]'
help_case() {
    local rc=0
    "$@" > "$T/help.out" 2> "$T/help.err" || rc=$?
    [ "$rc" -eq 2 ] && [ ! -s "$T/help.out" ] && [ "$(cat "$T/help.err")" = "$usage" ] \
        || fail "$* did not return usage with its preflight exit (rc=$rc): $(cat "$T/help.out" "$T/help.err")"
}
help_case "$KIT_ROOT/bin/substrate" checkpoint --help
help_case substrate-engine checkpoint --help
[ "$(checkout_state)" = "$state_before" ] || fail "checkpoint help changed the checkout"

printf 'checkpoint-test: lifecycle, ownership, governed paths, Git, Jujutsu green\n'
