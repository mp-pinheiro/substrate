#!/usr/bin/env bash
# Restructure transaction: allow-listed targets, atomic split/describe/squash,
# tree preservation, session integration, and the omp tool wrapper.
set -uo pipefail
export SUBSTRATE_ENGINE="${GOLDEN_ENGINE:-go}"

fail() { printf 'restructure-test FAIL: %s\n' "$1" >&2; exit 1; }

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
T=$(mktemp -d) || fail "scratch dir"
trap 'rm -rf "$T"' EXIT
export SUBSTRATE_NO_USER_HARNESS=1
export HOME="$T/home"
mkdir -p "$HOME" "$T/jj-repo"

cd "$T/jj-repo" || exit 9
git init -q --initial-branch=main
jj config set --user user.name substrate >/dev/null 2>&1
jj config set --user user.email substrate@localhost >/dev/null 2>&1
jj git init --colocate . >/dev/null 2>&1 || fail "jj init failed"
"$KIT_ROOT/bin/substrate" init --profile shell --vcs jj >/dev/null 2>&1 || fail "substrate init failed"
substrate-engine gate --update-baseline >/dev/null 2>&1 || fail "baseline failed"
jj commit -m 'chore: initialize' >/dev/null 2>&1 || fail "seed commit failed"
seed_change=$(jj log -r @- --no-graph -T 'change_id')

printf '#!/usr/bin/env bash\nset -euo pipefail\nprintf "one\\n"\n' > one.sh
printf '#!/usr/bin/env bash\nset -euo pipefail\nprintf "two\\n"\n' > two.sh
chmod +x one.sh two.sh
substrate-engine checkpoint --message 'feat(shell): add both scripts' --path one.sh --path two.sh >/dev/null \
    || fail "checkpoint of the split fixture failed"
target_change=$(jj log -r @- --no-graph -T 'change_id')

if substrate-engine restructure --op split --revision "$seed_change" --path one.sh \
    --message 'refactor(shell): steal seed' --allow-change "$target_change" > "$T/out" 2>&1; then
    fail "restructure accepted a non-session revision"
fi
grep -q 'not an agent session-authored commit' "$T/out" || fail "allow-list rejection was not actionable"

if substrate-engine restructure --op split --revision "$target_change" --path one.sh \
    --message 'no conventional prefix' --allow-change "$target_change" > "$T/out" 2>&1; then
    fail "restructure accepted a non-conventional message"
fi
grep -q 'Conventional Commits' "$T/out" || fail "message rejection was not actionable"

substrate-engine restructure --op split --revision "$target_change" --path one.sh \
    --message 'refactor(shell): isolate one' --message2 'refactor(shell): keep two' \
    --allow-change "$target_change" --json > "$T/split.json" 2> "$T/split.err" \
    || fail "split transaction failed: $(cat "$T/split.err")"
receipt=$(tail -n 1 "$T/split.json")
jq -e '.status == "restructured" and .op == "split" and (.newChangeIds | length == 1) and (.operations | length == 2)' <<< "$receipt" >/dev/null \
    || fail "split receipt is malformed: $receipt"
remainder_change=$(jq -r '.newChangeIds[0]' <<< "$receipt")
[ "$(jj log -r "$target_change" --no-graph -T 'description.first_line()')" = 'refactor(shell): isolate one' ] \
    || fail "split selected commit has the wrong message"
[ "$(jj log -r "$remainder_change" --no-graph -T 'description.first_line()')" = 'refactor(shell): keep two' ] \
    || fail "split remainder has the wrong message"
[ "$(jj diff -r "$target_change" --name-only)" = 'one.sh' ] || fail "split selected commit carries the wrong paths"
grep -qx 'two.sh' < <(jj diff -r "$remainder_change" --name-only) || fail "split remainder lost two.sh"
grep -qx 'one.sh' < <(jj diff -r "$remainder_change" --name-only) && fail "split remainder still carries one.sh"
[ -z "$(jj diff --name-only)" ] || fail "split left the working copy dirty"
jq -e '.operation == "restructure"' "$(git rev-parse --git-common-dir)/substrate/restructure-receipt.json" >/dev/null \
    || fail "restructure receipt file missing"

substrate-engine restructure --op describe --revision "$target_change" \
    --message 'refactor(shell): isolate one better' \
    --allow-change "$target_change" --allow-change "$remainder_change" >/dev/null 2>&1 \
    || fail "describe transaction failed"
[ "$(jj log -r "$target_change" --no-graph -T 'description.first_line()')" = 'refactor(shell): isolate one better' ] \
    || fail "describe did not rename the commit"

substrate-engine restructure --op squash --revision "$target_change" --into "$remainder_change" \
    --message 'refactor(shell): merge halves' \
    --allow-change "$target_change" --allow-change "$remainder_change" >/dev/null 2>&1 \
    || fail "squash transaction failed"
[ "$(jj log -r "$remainder_change" --no-graph -T 'description.first_line()')" = 'refactor(shell): merge halves' ] \
    || fail "squash did not apply the combined message"
grep -qx 'one.sh' < <(jj diff -r "$remainder_change" --name-only) || fail "squash result lost one.sh"
grep -qx 'two.sh' < <(jj diff -r "$remainder_change" --name-only) || fail "squash result lost two.sh"
[ -z "$(jj diff --name-only)" ] || fail "squash left the working copy dirty"

for word in four five six; do
    printf '#!/usr/bin/env bash\nset -euo pipefail\nprintf "%s\\n"\n' "$word" > two.sh
    substrate-engine checkpoint --message "refactor(shell): print $word" --path two.sh >/dev/null \
        || fail "checkpoint of the conflict fixture failed"
done
oldest=$(jj log -r @--- --no-graph -T 'change_id')
newest=$(jj log -r @- --no-graph -T 'change_id')
stack=$(jj log -r '::@' --no-graph -T 'commit_id ++ "\n"')
jj workspace add "$T/other" >/dev/null 2>&1 || fail "second workspace fixture failed"
mkdir "$T/busy"
cat > "$T/busy/jj" <<SH
#!/usr/bin/env bash
"$(type -P jj)" "\$@"
rc=\$?
case " \$* " in *" \$AFTER "*) PATH="$PATH" bash -c "\$MEANWHILE" >/dev/null 2>&1 || exit 99 ;; esac
exit "\$rc"
SH
chmod +x "$T/busy/jj"
attempt=0
refuse_squash() {
    local moment="$1" meanwhile="$2" expected="$3"
    shift 3
    attempt=$((attempt + 1))
    if PATH="$T/busy:$PATH" AFTER="$moment" MEANWHILE="$meanwhile" substrate-engine restructure --op squash --revision "$newest" "$@" \
        --message "refactor(shell): print words $attempt" --allow-change "$oldest" --allow-change "$newest" > "$T/out" 2>&1; then
        fail "a squash that must fail succeeded after $moment"
    fi
    grep -q "$expected" "$T/out" || fail "the failed squash did not report '$expected': $(cat "$T/out")"
    [ -z "$(jj log -r 'conflicts()' --no-graph -T 'change_id')" ] || fail "a failed squash left conflicts in the repository"
    grep -q six two.sh || fail "a failed squash changed the working copy"
}
for moment in squash 'conflicts()'; do
    into=(--into "$oldest")
    expected="produced conflicts in ${oldest:0:12}; its changes were undone\$"
    [ "$moment" = squash ] || { into=(); expected='squash requires --into; nothing was changed'; }
    refuse_squash "$moment" "cd '$T/other' && date +%N > other.txt && jj commit -m 'feat: other work $moment'" "$expected" "${into[@]}"
    [ "$(jj log -r '::@' --no-graph -T 'commit_id ++ "\n"')" = "$stack" ] || fail "a failed squash rewrote the commits"
    [ "$(jj log -r "description(substring:\"other work $moment\")" --no-graph -T '"found"')" = found ] \
        || fail "a failed squash discarded a commit that another workspace made after $moment"
done
parents=$(jj log -r '::@-' --no-graph -T 'commit_id ++ "\n"')
refuse_squash squash 'echo "echo edited" >> two.sh' 'its changes were undone$' --into "$oldest"
grep -q edited two.sh && [ "$(jj diff --name-only)" = two.sh ] || fail "undoing a squash lost a file edit: $(cat two.sh)"
[ "$(jj log -r '::@-' --no-graph -T 'commit_id ++ "\n"')" = "$parents" ] || fail "undoing a squash around a file edit rewrote the commits"
[ -z "$(jj log -r 'all()' --no-graph -T 'if(divergent, change_id)')" ] || fail "undoing a squash left two versions of a commit"
jj restore two.sh >/dev/null 2>&1 || fail "the edited file could not be restored"
middle=$(jj log -r @-- --no-graph -T 'change_id')
undisturbed=$(jj op log -n 1 --no-graph -T 'id.short(64)')
refuse_squash squash "jj describe -r $middle -m 'refactor(shell): rename five'" "jj shows two versions of ${middle:0:12}" --into "$oldest"
jj op restore "$undisturbed" >/dev/null 2>&1 || fail "the fixture could not be reset"
stack=$(jj log -r '::@' --no-graph -T 'commit_id ++ "\n"')
jj duplicate "$newest" --destination "$seed_change" >/dev/null 2>&1 || fail "unrelated conflict fixture failed"
[ -n "$(jj log -r 'conflicts()' --no-graph -T 'change_id')" ] || fail "the unrelated fixture has no conflict"
substrate-engine restructure --op describe --revision "$newest" --message 'refactor(shell): print the last word' \
    --allow-change "$newest" --json > "$T/out" 2>&1 || fail "an unrelated conflict blocked a restructure: $(cat "$T/out")"
jj op revert "$(tail -n 1 "$T/out" | jq -r '.operations[0]')" >/dev/null 2>&1 || fail "the receipt names no operation to revert"
[ "$(jj log -r '::@' --no-graph -T 'commit_id ++ "\n"')" = "$stack" ] || fail "reverting the named operation did not undo the describe"

mkdir -p 'src/routes/(app)/admin' 'src/routes/blog/[slug]'
printf '#!/usr/bin/env bash\nset -euo pipefail\nprintf "admin\\n"\n' > 'src/routes/(app)/admin/+page.sh'
printf '#!/usr/bin/env bash\nset -euo pipefail\nprintf "slug\\n"\n' > 'src/routes/blog/[slug]/+page.sh'
printf '#!/usr/bin/env bash\nset -euo pipefail\nprintf "three\\n"\n' > three.sh
chmod +x 'src/routes/(app)/admin/+page.sh' 'src/routes/blog/[slug]/+page.sh' three.sh
substrate-engine checkpoint --message 'feat(shell): add route scripts' \
    --path 'src/routes/(app)/admin/+page.sh' --path 'src/routes/blog/[slug]/+page.sh' --path three.sh >/dev/null \
    || fail "checkpoint of the route split fixture failed"
route_change=$(jj log -r @- --no-graph -T 'change_id')
substrate-engine restructure --op split --revision "$route_change" \
    --path 'src/routes/(app)/admin' --path 'src/routes/blog/[slug]/+page.sh' \
    --message 'refactor(shell): isolate routes' --allow-change "$route_change" > "$T/out" 2>&1 \
    || fail "split rejected route-style paths: $(cat "$T/out")"
[ "$(jj diff -r "$route_change" --name-only)" = "$(printf '%s\n' \
    'src/routes/(app)/admin/+page.sh' 'src/routes/blog/[slug]/+page.sh')" ] \
    || fail "route split selected the wrong paths"

printf '{"session_id":"restructure-session"}\n' | substrate-engine hook agent-lifecycle start >/dev/null
printf '#!/usr/bin/env bash\nset -euo pipefail\nprintf "cli\\n"\n' > cli.sh
chmod +x cli.sh
printf '{"session_id":"restructure-session"}\n' | substrate-engine hook agent-lifecycle observe >/dev/null
substrate-engine checkpoint --session restructure-session --message 'feat(shell): add cli script' >/dev/null \
    || fail "session checkpoint failed"
session_state="$(git rev-parse --git-common-dir)/substrate/agent-sessions/restructure-session.json"
session_change=$(jq -r '.sessionChanges[0] // empty' "$session_state")
[ -n "$session_change" ] || fail "complete did not seed sessionChanges"
substrate-engine restructure --op describe --revision "$session_change" \
    --message 'feat(shell): add cli entrypoint' --session restructure-session >/dev/null 2>&1 \
    || fail "session-scoped describe failed"
[ "$(jj log -r "$session_change" --no-graph -T 'description.first_line()')" = 'feat(shell): add cli entrypoint' ] \
    || fail "session describe did not rename the commit"
[ "$(jq -r '.completedCommit' "$session_state")" = "$(jj log -r @- --no-graph -T 'commit_id')" ] \
    || fail "session state did not track the restructured revision"
printf '{"session_id":"restructure-session","stop_hook_active":false}\n' \
    | substrate-engine hook agent-lifecycle stop >/dev/null 2>&1 \
    || fail "stop stayed blocked after session restructure"
printf '{"session_id":"restructure-session"}\n' | substrate-engine hook agent-lifecycle end >/dev/null

mkdir -p "$T/git-only"
git init -q "$T/git-only"
(
    cd "$T/git-only" || exit 9
    SUBSTRATE_VENDOR_FROM_WORKTREE=1 "$KIT_ROOT/bin/substrate" init --profile shell --vcs git >/dev/null 2>&1
) >/dev/null 2>&1
if ( cd "$T/git-only" && substrate-engine restructure --op describe --revision abc --message 'fix: x' \
    --allow-change abc ) > "$T/out" 2>&1; then
    fail "restructure ran outside a jj repository"
fi
grep -q 'requires a Jujutsu repository' "$T/out" || fail "git-repo rejection was not actionable"

cat > "$T/omp-restructure.ts" <<'TS'
import { writeFileSync } from "node:fs";

const { bootProbe } = await import(process.argv[3]);
const probe = await bootProbe(process.argv[2]);
const repo = process.argv[4];
const ctx = probe.context(repo);
await probe.callAll("session_start", {}, ctx);
const extraEvent = probe.writeEvent("extra-write", `${repo}/agent-extra.sh`);
await probe.callAll("tool_call", extraEvent, ctx);
writeFileSync(`${repo}/agent-extra.sh`, '#!/usr/bin/env bash\nset -euo pipefail\nprintf "extra\\n"\n', {
	mode: 0o755,
});
await probe.resultAll(extraEvent, ctx);
const checkpoint = await probe.tools.substrate_checkpoint.execute(
	"cp",
	{ message: "feat(shell): add extra script" },
	undefined,
	undefined,
	ctx,
);
const commit = checkpoint?.details?.commit ?? "";
const changeProc = Bun.spawnSync(["jj", "log", "-r", commit, "--no-graph", "-T", "change_id"], { cwd: repo });
const change = new TextDecoder().decode(changeProc.stdout).trim();
const restructure = await probe.tools.substrate_restructure.execute(
	"rs",
	{ op: "describe", revision: change, message: "feat(shell): rename extra script" },
	undefined,
	undefined,
	ctx,
);
const stop = (await probe.handlers.session_stop[0]({ stop_hook_active: false }, ctx)) ?? null;
console.log(JSON.stringify({ checkpoint, restructure, change, stop }));
TS

omp_results=$(bun "$T/omp-restructure.ts" "$KIT_ROOT/core/omp/substrate-quality.ts" \
    "$KIT_ROOT/test/lib/pi-probe.ts" "$T/jj-repo") \
    || fail "omp restructure probe failed"
jq -e '.checkpoint.details.status == "passed"' <<< "$omp_results" >/dev/null \
    || fail "omp checkpoint did not pass: $omp_results"
jq -e '.restructure.details.status == "restructured" and (.restructure.isError // false) == false
    and (.restructure.details.operations[0][:12] as $id | .restructure.content[0].text | contains("Undo with: jj op revert " + $id))' \
    <<< "$omp_results" >/dev/null || fail "omp restructure tool did not apply: $omp_results"
jq -e '.stop == null' <<< "$omp_results" >/dev/null \
    || fail "omp stop stayed blocked after restructure: $omp_results"
probe_change=$(jq -r '.change' <<< "$omp_results")
[ "$(jj log -r "$probe_change" --no-graph -T 'description.first_line()')" = 'feat(shell): rename extra script' ] \
    || fail "omp restructure did not rename the commit"

printf 'restructure-test: allow-list, split, describe, squash, session, omp tool green\n'
