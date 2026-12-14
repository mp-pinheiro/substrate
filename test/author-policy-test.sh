#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin author-policy-test
export HOME="$T/home" XDG_CONFIG_HOME="$T/home/.config" GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export SUBSTRATE_NO_USER_HARNESS=1
unset REPO_ROOT SUBSTRATE_DIR CI GITHUB_EVENT_NAME GITHUB_EVENT_PATH GIT_AUTHOR_NAME GIT_AUTHOR_EMAIL GIT_COMMITTER_NAME GIT_COMMITTER_EMAIL JJ_CONFIG
mkdir -p "$HOME" "$T/kit" "$T/bin"
if [ -n "${SUBSTRATE_AUTHOR_TEST_ENGINE:-}" ]; then
    ln -s "$(realpath "$SUBSTRATE_AUTHOR_TEST_ENGINE")" "$T/bin/substrate-engine"
else
    (cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$T/bin/substrate-engine" ./cmd/substrate-engine)
fi
export SUBSTRATE_ENGINE_BIN="$T/bin/substrate-engine" PATH="$T/bin:$PATH"
cp -R "$KIT_ROOT"/{bin,core,profiles,skills,agents} "$T/kit/"
printf '1.0.0\n' > "$T/kit/VERSION"
export SUBSTRATE_KIT_VERSION
SUBSTRATE_KIT_VERSION=$(substrate-engine version)
substrate-engine pin emit > "$T/kit/engine.json"

allowed=owner@example.test
rejected=other@example.test
expect() {
    local result="$1" text="$2" rc=0
    shift 2
    "$@" > "$T/result" 2>&1 || rc=$?
    case "$result:$rc" in pass:0) ;; block:0|pass:*) fail "$*: $rc: $(<"$T/result")" ;; esac
    if [ -n "$text" ]; then
        grep -Fq -- "$text" "$T/result" || fail "$*: missing $text: $(<"$T/result")"
    fi
}
checkpoint() { substrate-engine checkpoint --message 'fix: checkpoint author fixture' --path owned.json; }
policy() {
    jq --argjson enabled "$1" '.codeowners_authors = $enabled' substrate.json > "$T/config.json"
    mv "$T/config.json" substrate.json
}
seed() {
    git init -q -b main "$1"
    cd "$1"
    git config user.name Tester
    git config user.email "$rejected"
    printf '{"value":0}\n' > owned.json
    if [ "$2" = jj ]; then
        jj git init --colocate .
    fi
    expect pass '' "$T/kit/bin/substrate" init --profile base --vcs "$2" --from-worktree --repo-only
    if [ "$2" = git ]; then
        git add -A
    fi
    expect pass '' substrate-engine gate --update-baseline
}

seed "$T/git" git
git add -A
git commit -qm 'chore: establish legacy history'
printf '{"value":-1}\n' > owned.json
expect pass '' checkpoint
[ "$(git log -1 --format=%ae)" = "$rejected" ] || fail 'unset policy did not preserve the default checkpoint author'
git init -q --bare "$T/git-origin.git"
git remote add origin "$T/git-origin.git"
expect pass '' git push origin main
base=$(git rev-parse HEAD)
expect pass '' substrate-engine author-policy ci missing HEAD
policy true
printf '{"value":1}\n' > owned.json
expect block 'missing CODEOWNERS file' checkpoint
mkdir -p .github
printf '* @maintainer @organization/team\n' > .github/CODEOWNERS
expect block 'no literal maintainer email owners' checkpoint
printf '/docs OWNER@example.test @organization/team # helper@example.test\n' > .github/CODEOWNERS
expect block "$rejected" checkpoint
grep -Fq '.github/CODEOWNERS' "$T/result" || fail 'checkpoint rejection omitted the policy file'

git config user.email "$allowed"
git config author.email "$rejected"
expect block "$rejected" checkpoint
expect pass '' env GIT_AUTHOR_EMAIL="$allowed" substrate-engine checkpoint --message 'fix: Git author environment wins' --path owned.json
[ "$(git log -1 --format=%ae)" = "$allowed" ] || fail 'Git checkpoint recorded a different email'
printf '{"value":2}\n' > owned.json
git config user.email "$rejected"
git config author.email "$allowed"
expect block "$rejected" env GIT_AUTHOR_EMAIL="$rejected" substrate-engine checkpoint --message 'fix: Git override rejected' --path owned.json
expect pass '' checkpoint
[ "$(git log -1 --format=%ae)" = "$allowed" ] || fail 'Git author.email was not recorded'

printf '{"value":3}\n' > owned.json
git add owned.json
printf '{"value":4}\n' > owned.json
old_head=$(git rev-parse HEAD)
old_index=$(git rev-parse :owned.json)
cat > .git/hooks/post-commit <<'SH'
#!/usr/bin/env bash
set -euo pipefail
old=$(git rev-parse HEAD)
rewrite=$(printf 'fix: rewritten author\n' | GIT_AUTHOR_EMAIL=other@example.test git commit-tree "$old^{tree}" -p "$old^")
git update-ref HEAD "$rewrite" "$old"
SH
chmod +x .git/hooks/post-commit
expect block "$rejected" checkpoint
rm .git/hooks/post-commit
[ "$(git rev-parse HEAD)" = "$old_head" ] || fail 'post-commit author mismatch was not rolled back'
[ "$(git rev-parse :owned.json)" = "$old_index" ] || fail 'post-commit rollback lost staged content'
[ "$(<owned.json)" = '{"value":4}' ] || fail 'post-commit rollback lost unstaged content'
expect pass '' checkpoint

git add substrate.json .github/CODEOWNERS
git commit -qm 'chore: approve CODEOWNERS author policy'
expect pass '' substrate-engine author-policy ci "$base" "$(git rev-parse HEAD)"
expect pass '' git push origin main
published=$(git rev-parse HEAD)
git branch -f separate "$published"
bad=$(printf 'fix: unauthorised branch\n' | GIT_AUTHOR_EMAIL="$rejected" git commit-tree "$published^{tree}" -p "$published")
git branch -f separate "$bad"
expect block "$rejected" substrate-engine author-policy ci "$published" "$bad"
zero=0000000000000000000000000000000000000000
good=$(printf 'fix: authorised new branch\n' | GIT_AUTHOR_EMAIL="$allowed" git commit-tree "$published^{tree}" -p "$published")
git update-ref refs/remotes/origin/separate "$good"
git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/separate
expect pass '' substrate-engine author-policy ci "$zero" "$good" refs/heads/separate
git update-ref refs/remotes/origin/separate "$bad"
expect block "$rejected" substrate-engine author-policy ci "$zero" "$bad" refs/heads/separate
expect block "$rejected" substrate-engine author-policy ci "$zero" "$good"
clean_root=$(printf 'feat: authorised initial history\n' | GIT_AUTHOR_EMAIL="$allowed" git commit-tree "$published^{tree}")
expect pass '' substrate-engine author-policy ci "$zero" "$clean_root"
expect pass '' substrate-engine author-policy ci 1111111111111111111111111111111111111111 "$good" refs/heads/separate
expect block "$rejected" substrate-engine author-policy ci 1111111111111111111111111111111111111111 "$bad" refs/heads/separate
advanced=$(printf 'fix: advance the target branch\n' | GIT_AUTHOR_EMAIL="$allowed" git commit-tree "$published^{tree}" -p "$published")
expect pass '' substrate-engine author-policy ci "$advanced" "$good" refs/pull/1/merge
expect block "$rejected" substrate-engine author-policy ci "$advanced" "$bad" refs/pull/1/merge
expect block 'cannot inspect outgoing range' substrate-engine author-policy ci 1111111111111111111111111111111111111111 "$good" refs/pull/1/merge
expect block 'has no comparable previous tip' substrate-engine author-policy ci "$advanced" "$good" refs/heads/main
git update-ref refs/remotes/origin/release "$published"
printf '{"ref":"refs/heads/release","repository":{"default_branch":"release"}}\n' > "$T/release-event"
expect block 'has no comparable previous tip' env GITHUB_EVENT_NAME=push GITHUB_EVENT_PATH="$T/release-event" \
    substrate-engine author-policy ci "$advanced" "$good" refs/heads/release
expect pass '' substrate-engine author-policy ci "$bad" "$published" refs/heads/separate
expect pass '' substrate-engine author-policy ci "$zero" "$published" refs/tags/release-fixture
expect pass '' substrate-engine author-policy ci "$bad" "$published" refs/tags/release-fixture
expect pass '' substrate-engine author-policy ci "$advanced" "$good" refs/tags/feature
expect block "$rejected" substrate-engine author-policy ci "$advanced" "$bad" refs/tags/feature
git clone -q --depth=1 "file://$T/git" "$T/git-shallow"
(
    cd "$T/git-shallow"
    expect block 'fetch-depth: 0' substrate-engine author-policy ci "$base" "$(git rev-parse HEAD)" refs/heads/main
    git fetch -q --deepen=1 origin main
    tip=$(git rev-parse HEAD)
    expect pass '' substrate-engine author-policy ci "$(git rev-parse "$tip^")" "$tip" refs/heads/main
)
(
    ancestor=$(printf 'fix: side change\n' | GIT_AUTHOR_EMAIL="$rejected" git commit-tree "$published^{tree}" -p "$published")
    side=$(printf 'fix: side tip\n' | GIT_AUTHOR_EMAIL="$allowed" git commit-tree "$published^{tree}" -p "$ancestor")
    merge=$(printf 'fix: merge side branch\n' | GIT_AUTHOR_EMAIL="$allowed" git commit-tree "$published^{tree}" -p "$published" -p "$side")
    git branch -f author-merge-fixture "$merge"
    expect block "$rejected" env GITHUB_EVENT_NAME=push substrate-engine author-policy ci "$published" "$merge" refs/heads/author-merge-fixture
    git clone -q --depth=2 --branch author-merge-fixture "file://$T/git" "$T/author-merge-shallow"
    cd "$T/author-merge-shallow"
    expect block 'fetch-depth: 0' env GITHUB_EVENT_NAME=push substrate-engine author-policy ci "$published" "$merge" refs/heads/author-merge-fixture
)
expect block 'valid event base and head object IDs' substrate-engine author-policy ci malformed "$good" refs/heads/separate
expect pass '' substrate-engine author-policy ci "$bad" "$zero" refs/heads/separate
git symbolic-ref --delete refs/remotes/origin/HEAD
git update-ref -d refs/remotes/origin/separate
expect pass '' bash .substrate/push-gate.sh
expect pass 'exact-state receipt accepted' bash .substrate/push-gate.sh
expect block "$rejected" git push origin separate:main
[ "$(git --git-dir="$T/git-origin.git" rev-parse refs/heads/main)" = "$published" ] || fail 'Git pushed an unauthorised non-HEAD ref on a cached receipt'
expect pass 'exact-state receipt accepted' git push origin main:refs/heads/approved

descendant=$(printf 'fix: authorised child of unapproved commit\n' | GIT_AUTHOR_EMAIL="$allowed" git commit-tree "$published^{tree}" -p "$bad")
git -c core.hooksPath=/dev/null push -q --atomic origin "$descendant:refs/heads/separate" separate:refs/heads/companion
expect block "$rejected" substrate-engine author-policy ci "$zero" "$descendant" refs/heads/separate
expect pass '' substrate-engine author-policy ci "$zero" "$good" refs/heads/separate
git update-ref refs/remotes/origin/master "$published"
git update-ref -d refs/remotes/origin/main
expect pass '' substrate-engine author-policy ci "$zero" "$good" refs/heads/separate
expect block "$rejected" substrate-engine author-policy ci "$zero" "$good" refs/heads/master
git update-ref refs/remotes/origin/main "$published"
git update-ref -d refs/remotes/origin/master
git --git-dir="$T/git-origin.git" update-ref -d refs/heads/separate
git --git-dir="$T/git-origin.git" update-ref -d refs/heads/companion
expect block "$rejected" git push origin "$descendant:refs/heads/restored"
expect pass '' git push origin "$good:refs/heads/clean"

jj config set --user user.name Tester
jj config set --user user.email "$rejected"
seed "$T/jj" jj
jj config set --repo experimental-advance-branches.enabled-branches '[]'
policy true
mkdir -p .github
printf '* %s\n' "$allowed" > .github/CODEOWNERS
jj commit -m 'chore: establish Jujutsu legacy history'
jj bookmark set main -r @-
jj_base=$(jj log -r @- -T commit_id --no-graph)
git init -q --bare "$T/jj-origin.git"
jj git remote add origin "$T/jj-origin.git"
expect pass '' jj git push --bookmark main
jj config set --user user.email "$allowed"
printf '{"value":1}\n' > owned.json
expect block "$rejected" checkpoint
[ "$(jj log -r @- -T commit_id --no-graph)" = "$jj_base" ] || fail 'Jujutsu author rejection changed the checkpoint parent'
jj commit -m 'fix: wrong stored author'
jj config set --user user.email "$rejected"
printf '{"value":2}\n' > owned.json
expect pass '' checkpoint
[ "$(jj log -r @- --no-graph -T 'author.email()')" = "$allowed" ] || fail 'checkpoint ignored approved stored Jujutsu author'
[ "$(jj log -r main --no-graph -T commit_id)" = "$(jj log -r @- --no-graph -T commit_id)" ] ||
    fail 'checkpoint did not fast-forward the Jujutsu main bookmark'
expect pass '' bash .substrate/push-gate.sh
expect pass 'exact-state receipt accepted' bash .substrate/push-gate.sh
expect block "$rejected" jj push --bookmark main
[ "$(git --git-dir="$T/jj-origin.git" rev-parse refs/heads/main)" = "$jj_base" ] || fail 'Jujutsu reached the remote with a cached receipt and a bad ancestor'
expect block "managed 'jj push' alias" bash -c 'printf '\''{"tool_input":{"command":"jj git push --bookmark main"}}\n'\'' | substrate-engine hook gate-before-push'
jj config set --user user.email "$allowed"
jj_old_main=$(jj log -r main --no-graph -T commit_id)
jj new "$jj_base"
printf '{"value":3}\n' > owned.json
expect pass '' checkpoint
jj_checkpoint=$(jj log -r @- --no-graph -T commit_id)
[ "$(jj log -r main --no-graph -T commit_id)" = "$jj_old_main" ] ||
    fail 'checkpoint moved the Jujutsu main bookmark off its unpublished line'
grep -Fq -- "checkpoint left publication bookmark \"main\" at $jj_old_main; run jj bookmark set main -r $jj_checkpoint --allow-backwards to publish this checkpoint" "$T/result" ||
    fail "checkpoint omitted the publication command: $(<"$T/result")"
expect block "receipt bookmark main no longer points to $jj_checkpoint" jj push
grep -Fq -- "Run jj bookmark set main -r $jj_checkpoint --allow-backwards to publish this checkpoint." "$T/result" ||
    fail "push refusal omitted the publication command: $(<"$T/result")"
jj bookmark set main -r @- --allow-backwards
expect pass '' jj push --bookmark main
[ "$(git --git-dir="$T/jj-origin.git" rev-parse refs/heads/main)" = "$(jj log -r @- --no-graph -T commit_id)" ] || fail 'approved Jujutsu commit did not reach the remote'
printf '{"value":4}\n' > owned.json
expect pass '' checkpoint
jj_abandoned=$(jj log -r main --no-graph -T commit_id)
[ "$jj_abandoned" = "$(jj log -r @- --no-graph -T commit_id)" ] && [ "$jj_abandoned" != "$jj_checkpoint" ] ||
    fail 'checkpoint did not leave an unpublished Jujutsu main bookmark to abandon'
jj abandon main
[ -z "$(jj log -r 'bookmarks(exact:"main")' --no-graph -T commit_id)" ] &&
    [ "$(jj log -r main@origin --no-graph -T commit_id)" = "$jj_checkpoint" ] ||
    fail 'abandon did not delete the local bookmark while keeping its tracked remote'
printf '{"value":5}\n' > owned.json
expect pass '' checkpoint
[ "$(jj log -r main --no-graph -T commit_id)" = "$(jj log -r @- --no-graph -T commit_id)" ] ||
    fail 'checkpoint did not recreate the deleted Jujutsu main bookmark'
expect pass '' jj push
[ "$(git --git-dir="$T/jj-origin.git" rev-parse refs/heads/main)" = "$(jj log -r main --no-graph -T commit_id)" ] ||
    fail 'recreated Jujutsu main bookmark did not publish its checkpoint'

jj bookmark set approved -r @-
expect pass '' jj push --bookmark approved
[ "$(git --git-dir="$T/jj-origin.git" rev-parse refs/heads/approved)" = "$(jj log -r @- --no-graph -T commit_id)" ] || fail 'approved Jujutsu new bookmark did not reach the remote'

printf '0.4.7\n' > "$T/kit/VERSION"
seed "$T/legacy" git
policy true
git add -A
git commit -qm 'chore: seed 0.x policy fixture'
printf '{"value":1}\n' > owned.json
expect pass '' checkpoint
[ "$(git log -1 --format=%ae)" = "$rejected" ] || fail '0.x checkpoint used 1.x author policy'
expect pass '' substrate-engine author-policy ci missing HEAD
git init -q --bare "$T/legacy-origin.git"
git remote add origin "$T/legacy-origin.git"
expect pass '' git push origin main
printf '%s\n' 'author-policy-test: Git and Jujutsu checkpoint identities, exact push/CI ranges, receipts and legacy kit green'
