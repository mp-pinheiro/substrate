#!/usr/bin/env bash
set -euo pipefail

fail() { printf 'release-rehearsal-test FAIL: %s\n' "$*" >&2; exit 1; }
step() { printf '[release-rehearsal] %s\n' "$*"; }

[ "$#" -le 2 ] || fail 'usage: bash test/release-rehearsal-test.sh [absolute 0.4.7 archive] [absolute 0.4.7 oracle repo]'
kit_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
archive=${1:-}
oracle=${2:-}
case "$archive" in
    ''|/*) ;;
    *) fail 'the release tarball path must be absolute' ;;
esac
[ "$(uname -s)" = Linux ] || fail 'the published 0.4.7 engine requires Linux'
case "$(uname -m)" in
    x86_64) arch=amd64; sum=01ef212fcb675194a02104a4ff91a96c64db3198ca30458a8112ef6602a133d7 ;;
    aarch64) arch=arm64; sum=41d38fa885fceea19dc5449b6cc166d59eba9479204f4df5181835f51b646700 ;;
    *) fail 'no published 0.4.7 engine for this architecture' ;;
esac

work=$(mktemp -d)
work=$(cd "$work" && pwd -P)
trap 'rm -rf -- "$work"' EXIT

installed_identities() {
    local tool executable
    for tool in substrate substrate-engine; do
        if executable=$(type -P "$tool"); then
            printf '%s -> %s\n' "$tool" "$(readlink -f "$executable")"
            sha256sum -- "$executable" || return
        fi
    done
}
host_path="$PATH"
host_pwd="$PWD"
installed_before=$(installed_identities)
version_before=$(<"$kit_root/VERSION")
case "$version_before" in
    1.*) candidate=$version_before ;;
    *) fail "the rehearsal stamps a 1.x candidate, but VERSION is $version_before" ;;
esac

while IFS= read -r key; do
    case "$key" in
        SUBSTRATE_*|GIT_*|JJ_*|GITHUB_*|FORGEJO_*|CLAUDE_*|OMP_*|BASH_ENV|ENV|\
        REPO_ROOT|CONFIG|LANGMAP|INVENTORY|METRICS|GOBIN|GOROOT|GOFLAGS|GOOS|GOARCH|\
        PYTHONUSERBASE|UV_CACHE_DIR|BUN_INSTALL_CACHE_DIR|NPM_CONFIG_CACHE|GOLANGCI_LINT_CACHE|RUFF_CACHE_DIR)
            unset "$key" ;;
    esac
done < <(compgen -e)
export HOME="$work/home" XDG_CACHE_HOME="$work/cache" XDG_CONFIG_HOME="$work/config"
export XDG_DATA_HOME="$work/data" XDG_STATE_HOME="$work/state" TMPDIR="$work/tmp"
export GOENV=off GOPATH="$work/go" GOCACHE="$work/go-cache" GOMODCACHE="$work/go-mod" GOWORK=off
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null LC_ALL=C
mkdir -p "$HOME" "$TMPDIR" "$work/old" "$work/release" "$work/kit"
for tool in git go jq tar sha256sum; do
    command -v "$tool" >/dev/null || fail "required tool missing: $tool"
done

kit="$work/kit"
old="$work/old"
release="$work/release"
asset="substrate_0.4.7_linux_$arch.tar.gz"
if [ -z "$archive" ]; then
    archive="$work/$asset"
    curl -qfsSL --max-time 90 "https://github.com/mp-pinheiro/substrate/releases/download/v0.4.7/$asset" -o "$archive" \
        || fail "cannot download published $asset"
fi
printf '%s  %s\n' "$sum" "$archive" | sha256sum --check - || fail 'published release checksum mismatch'
tar -xzf "$archive" -C "$old"
[ "$("$old/substrate-engine" version)" = 0.4.7+release ] || fail 'previous release engine did not report 0.4.7+release'

for path in .omp/agent/extensions/substrate-quality.ts .claude/hooks/substrate-launch.sh .local/bin/substrate .local/bin/substrate-engine; do
    mkdir -p "$HOME/$(dirname "$path")"
    printf 'preexisting %s\n' "$path" > "$HOME/$path"
done
cp -a "$HOME" "$work/home-before"

init_git() {
    git init -q -b main --template=
    git config user.name substrate
    git config user.email substrate@localhost
}

vendor_is() {
    local version="$1" source="$2"
    [ "$(<.substrate/VERSION)" = "$version" ] || fail "expected vendored VERSION $version"
    jq -e --arg version "$version" --arg source "$source" \
        '.version == $version and .source == $source' .substrate/vendor.json >/dev/null \
        || fail "expected vendored $source kit $version"
}

no_release_refs() {
    [ -z "$(git remote)" ] && [ -z "$(git tag --list)" ] || fail 'scratch repository acquired a remote or tag'
}

step 'Snapshotting current tracked and pending kit sources'
git -C "$kit_root" ls-files --cached --others --exclude-standard -z -- . ':!.workspaces' > "$work/paths"
(
    cd "$kit_root"
    while IFS= read -r -d '' path; do
        if [ -e "$path" ] || [ -L "$path" ]; then
            printf '%s\0' "$path"
        fi
    done < "$work/paths" | tar --null --no-recursion -T - -cf -
) | tar -xf - -C "$kit"

step "Building and self-vendoring the scratch kit at $candidate"
(
    cd "$kit"
    init_git
    printf '%s\n' "$candidate" > VERSION
    go build -trimpath -buildvcs=false -ldflags "-X main.version=$candidate" -o build/substrate-engine ./cmd/substrate-engine
    bin/substrate engine pin --bin "$kit/build/substrate-engine"
    git add -A
    git commit -qm 'chore: stage release rehearsal' --no-verify
    PATH="$kit/build:$kit/bin:$PATH" bin/substrate update --apply --from-worktree --repo-only --accept-baseline
    vendor_is "$candidate" worktree
    jq -r '.metrics | to_entries[] | select(.key | startswith("skipped-tests:")) | "\(.key) = \(.value)"' substrate-baseline.json
    cmp engine.json .substrate/engine.json || fail 'scratch kit did not vendor its candidate pin'
    git add -A
    git commit --allow-empty -qm 'chore: self-vendor release rehearsal' --no-verify
    step 'Requiring the full gate on the self-vendored scratch kit'
    PATH="$kit/build:$kit/bin:$PATH" substrate-engine gate
    no_release_refs
    revision=$(git rev-parse HEAD)
    CGO_ENABLED=0 go build -trimpath -buildvcs=false \
        -ldflags "-X main.version=$candidate -X main.channel=release -X main.kitRevision=$revision" \
        -o "$release/substrate" ./cmd/substrate
    ln -s substrate "$release/substrate-engine"
)
[ "$("$release/substrate-engine" version)" = "$candidate+release" ] || fail "candidate release engine did not report $candidate+release"
export PATH="$release:$old:$PATH"

expect_result() {
    local expected="$1" message="$2" actual=0 out
    shift 2
    out=$("$@" 2>&1) || actual=$?
    [ "$actual" -eq "$expected" ] && [[ "$out" == *"$message"* ]] \
        || fail "$*: expected exit $expected with '$message'; got $actual: $out"
}

scan_deletion() {
    rm -- secrets/sample.txt
    local rc=0
    jq -cn --arg cwd "$PWD" '{hook_event_name:"PostToolUse", session_id:"rehearsal", tool_name:"Bash", cwd:$cwd,
        tool_input:{command:"rm -- secrets/sample.txt"}}' | "$release/substrate-engine" hook changed-files-scan || rc=$?
    git restore --worktree -- secrets/sample.txt
    return "$rc"
}

audit_oracle() {
    "$release/substrate" audit "$work/audit-plan.md"
}

assert_user_work() {
    [ "$(git diff -- README.md)" = "$unstaged" ] && [ "$(git diff --cached -- notes.txt)" = "$staged" ] \
        && [ "$(<draft.txt)" = 'untracked draft' ] && [ "$(git ls-files --others --exclude-standard -- draft.txt)" = draft.txt ] \
        || fail 'upgrade or rollback changed preexisting user work'
}

step 'Installing the checksum-verified 0.4.7 consumer kit'
mkdir "$work/consumer"
cd "$work/consumer"
init_git
mkdir secrets
printf 'fixture text\n' > secrets/sample.txt
printf 'original\n' > README.md
printf 'original notes\n' > notes.txt
git add -A
git commit -qm 'chore: seed consumer'
PATH="$old:$PATH" SUBSTRATE_NO_USER_HARNESS=1 "$old/substrate" init --profile base --vcs git --repo-only
jq '.protected_paths = ["secrets/*"]' substrate.json > "$work/consumer-config.json"
mv "$work/consumer-config.json" substrate.json
git add -A
git commit -qm 'chore: vendor the 0.4.7 release' --no-verify
vendor_is 0.4.7 release
expect_result 2 'unknown command: markers' "$release/substrate-engine" markers
expect_result 0 '' scan_deletion
printf '%s\n' 'state: committed' '## Acceptance' '- [x] legacy oracle :: exit 3' > "$work/audit-plan.md"
expect_result 0 'UNVERIFIABLE' audit_oracle
printf 'unstaged work\n' >> README.md
printf 'staged work\n' >> notes.txt
git add notes.txt
printf 'untracked draft\n' > draft.txt
unstaged=$(git diff -- README.md)
staged=$(git diff --cached -- notes.txt)

step "Previewing then deliberately updating the consumer to $candidate"
expect_result 0 "kit $candidate" "$release/substrate" update
vendor_is 0.4.7 release
git diff --quiet HEAD -- .substrate || fail 'preview changed the vendored kit'
previous=$(git rev-parse HEAD)
"$release/substrate" update --apply --repo-only
[ "$(git rev-parse HEAD)" = "$previous" ] || fail 'update committed changes without being asked'
vendor_is "$candidate" release
assert_user_work
"$release/substrate" update --apply --repo-only --checkpoint --accept-baseline
[ "$(git rev-parse HEAD^)" = "$previous" ] || fail 'upgrade did not make one local checkpoint'
jq -e '.repository.status == "committed" and .userHarness.status == "skipped"' .git/substrate/maintenance-receipt.json >/dev/null || fail 'upgrade receipt lacks its committed, repo-only outcome'
git diff --quiet "$previous" HEAD -- . ':(exclude).substrate' ':(exclude)substrate-baseline.json' || fail 'upgrade checkpoint committed unrelated paths'
assert_user_work
[ "$(git config --local --get merge.substrate-baseline.driver)" = 'substrate-engine baseline merge %O %A %B %P' ] \
    || fail 'upgrade did not install the baseline merge driver'
grep -Fxq 'substrate-baseline.json merge=substrate-baseline' .git/info/attributes || fail 'upgrade did not route the baseline through its merge driver'
printf '%s\n' '*.png binary' >> .git/info/attributes
! jq -e '.hooks | has("WorktreeCreate") or has("WorktreeRemove")' .claude/settings.json >/dev/null \
    || fail 'update rewrote the project scaffold that only bootstrap owns'
"$release/substrate" bootstrap --repo-only --checkpoint
assert_user_work
jq -e '[.hooks.WorktreeCreate[]?.hooks[]?.command, .hooks.WorktreeRemove[]?.hooks[]?.command] == ["substrate-engine workspace hook-create", "substrate-engine workspace hook-remove"]' \
    .claude/settings.json >/dev/null || fail 'bootstrap did not register the Claude workspace hooks'
jq -e '[.hooks.PostToolUse[]? | select(.matcher == "Read") | .hooks[]?.command] == ["substrate-engine hook read-note"]' \
    .claude/settings.json >/dev/null || fail 'bootstrap did not register the Claude read-note hook'
git diff --quiet HEAD -- .claude/settings.json || fail 'bootstrap left the workspace hooks uncommitted'
expect_result 0 '' "$release/substrate-engine" markers
expect_result 2 'protected path deleted outside the write hook: secrets/sample.txt' scan_deletion
expect_result 1 '[XX] legacy oracle' audit_oracle

step 'Rolling back the committed consumer kit to 0.4.7 with the released CLI'
upgraded=$(git rev-parse HEAD)
PATH="$old:$PATH" SUBSTRATE_NO_USER_HARNESS=1 "$old/substrate" update --apply --force --repo-only
[ "$(git rev-parse HEAD)" = "$upgraded" ] || fail 'rollback rewrote consumer history'
vendor_is 0.4.7 release
git diff --exit-code "$previous" -- .substrate || fail 'rollback did not restore the exact 0.4.7 kit'
expect_result 2 'unknown command: markers' "$release/substrate-engine" markers
expect_result 0 '' scan_deletion
expect_result 0 'UNVERIFIABLE' audit_oracle
assert_user_work
grep -q 'substrate-engine workspace' .claude/settings.json || fail 'the 0.4.7 installer now removes the workspace hooks; update the rollback notes'
grep -q 'substrate-engine hook read-note' .claude/settings.json || fail 'the 0.4.7 installer now removes the read-note hook; update the rollback notes'
settings=.claude/settings.json
if tmp=$(mktemp "$settings.XXXXXX"); then
    if jq '.hooks |= with_entries(.value as $before | .value |= map(. as $group | .hooks |= map(select((.command // "") as $c | ($c | startswith("substrate-engine workspace ")) or $c == "substrate-engine hook read-note" | not)) | select(.hooks != [] or $group.hooks == [])) | select(.value != [] or $before == []))' "$settings" > "$tmp"; then mv "$tmp" "$settings"; else rm -f "$tmp"; fi
fi
git config --local --unset-all merge.substrate-baseline.driver
drop_baseline_attribute() {
    local attributes="$1" tmp rc
    if tmp=$(mktemp "$attributes.XXXXXX"); then
        rc=0
        grep -Fvx 'substrate-baseline.json merge=substrate-baseline' "$attributes" > "$tmp" || rc=$?
        case $rc in 0|1) mv "$tmp" "$attributes" ;; *) rm -f "$tmp" ;; esac
    fi
}
drop_baseline_attribute "$(git rev-parse --git-common-dir)/info/attributes"
mkdir "$work/unreadable-info"
drop_baseline_attribute "$work/unreadable-info/attributes"
[ -z "$(ls -A "$work/unreadable-info")" ] || fail 'documented rollback cleanup wrote attributes it could not read'
grep -Fxq '*.png binary' .git/info/attributes || fail 'documented rollback cleanup dropped an unrelated attribute'
[ -z "$(find .claude .git/info -mindepth 1 -maxdepth 1 -name '*.??????')" ] || fail 'documented rollback cleanup left a temporary file'
jq -e '(.hooks | has("WorktreeCreate") or has("WorktreeRemove") | not) and (.hooks.PreToolUse | length > 0)
        and ([.hooks[][]?.hooks[]?.command] | index("substrate-engine hook read-note") | not)
        and ([.hooks.PostToolUse[]?.hooks[]?.command] | length > 0)' .claude/settings.json >/dev/null \
    || fail 'documented rollback cleanup left 1.x hooks or dropped other hooks'
! git config --local --get merge.substrate-baseline.driver >/dev/null || fail 'documented rollback cleanup left the merge driver'
! grep -q 'merge=substrate-baseline' .git/info/attributes || fail 'documented rollback cleanup left the merge attribute'
no_release_refs

for path in .omp .claude .local/bin; do
    diff -r "$work/home-before/$path" "$HOME/$path" || fail "repo-only changed the isolated user's $path"
done
installed_after=$(cd "$host_pwd" && PATH="$host_path" installed_identities)
[ "$installed_after" = "$installed_before" ] || fail 'host Substrate binaries changed'
[ "$(<"$kit_root/VERSION")" = "$version_before" ] || fail 'checkout VERSION changed'

step 'Checking the installed candidate harness with the published 0.4.7 engine'
cache="$work/compat-inputs"
mkdir "$cache"
ln -s "$archive" "$cache/$asset"
if [ -n "$oracle" ]; then
    [[ "$oracle" == /* ]] || fail 'the oracle repo path must be absolute'
    ln -s "$oracle" "$cache/kit-v0.4.7.git"
else
    remote=https://github.com/mp-pinheiro/substrate.git
    if git -C "$kit_root" rev-parse --verify --quiet refs/tags/v0.4.7 >/dev/null; then
        remote="file://$kit_root"
    fi
    git init -q --bare "$cache/kit-v0.4.7.git"
    git -C "$cache/kit-v0.4.7.git" fetch -q --depth=1 "$remote" refs/tags/v0.4.7:refs/tags/v0.4.7
fi
PATH="$host_path" bash "$kit_root/test/release-harness-compat-test.sh" "$release/substrate" "$cache"
step "Green $candidate kit gate, consumer upgrade and rollback; user work and installations intact"
