#!/usr/bin/env bash
set -euo pipefail
KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
export HOME="$T/home" XDG_CONFIG_HOME="$T/home/.config" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export http_proxy=http://127.0.0.1:9 https_proxy=http://127.0.0.1:9 ALL_PROXY=http://127.0.0.1:9
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST SUBSTRATE_DEPENDENCY_BASE SUBSTRATE_DEPENDENCY_TREE GIT_INDEX_FILE CI GITHUB_EVENT_NAME GITHUB_EVENT_PATH
mkdir -p "$HOME" "$T/repo"
engine=${SUBSTRATE_DEPENDENCY_TEST_ENGINE:-"$T/substrate-engine"}
if [ -z "${SUBSTRATE_DEPENDENCY_TEST_ENGINE:-}" ]; then
    (cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$engine" ./cmd/substrate-engine)
fi
engine="$(realpath "$engine")"
engine_version=$("$engine" version)
engine_sha=$(sha256sum "$engine" | cut -d ' ' -f 1)
export SUBSTRATE_ENGINE_BIN="$engine"
cd "$T/repo"
git init -q -b main
git config user.name substrate
git config user.email substrate@localhost
git config core.hooksPath /dev/null

mkdir -p .substrate/checks.d .substrate/profiles/base .substrate/profiles/{python,typescript}/helpers apps/{primary,sibling}
cp "$KIT_ROOT"/core/{dependency-lock-base,gate-lib,status}.sh .substrate/
cp "$KIT_ROOT/profiles/python/helpers/dependency-lock.py" .substrate/profiles/python/helpers/
cp "$KIT_ROOT/profiles/typescript/helpers/dependency-lock.ts" .substrate/profiles/typescript/helpers/
cp "$KIT_ROOT/profiles/python/checks.d/65-python-dependency-lock.sh" .substrate/checks.d/
cp "$KIT_ROOT/profiles/typescript/checks.d/76-typescript-dependency-lock.sh" .substrate/checks.d/
for profile in base python typescript; do
    cp "$KIT_ROOT/profiles/$profile/profile.json" ".substrate/profiles/$profile/"
done
export SUBSTRATE_TEST_DEPENDENCY_GATE_CALLS="$T/gate-calls"
printf '%s\n' '[ -z "${GIT_INDEX_FILE:-}" ] || exit 3' \
    'printf "%s\n" gate >> "$SUBSTRATE_TEST_DEPENDENCY_GATE_CALLS"' > .substrate/checks.d/90-checkpoint-gate-calls.sh
printf '%s\n' '{}' > unrelated.json
printf '%s\n' 1.0.0 > .substrate/VERSION
jq -n --arg v "$engine_version" '{source:"worktree",version:$v}' > .substrate/vendor.json
jq -n --arg v "$engine_version" --arg sha "$engine_sha" '{version:$v,binary_sha256:$sha}' > .substrate/engine.json
printf '%s\n' '{".json":{"profile":"base","mode":"exempt"}}' > .substrate/langmap.json
printf '%s\n' '{"profiles":["base","python","typescript"],"unscanned":[".substrate/**","*.toml","*.lock"]}' > substrate.json
printf '%s\n' '{"metrics":{},"direction":{}}' > substrate-baseline.json

printf '%s\n' '{"name":"parent","packageManager":"npm@11.0.0","workspaces":["apps/*"]}' > package.json
printf '%s\n' '{"name":"primary","dependencies":{"old-unlocked":"^1.0.0"}}' > apps/primary/package.json
printf '%s\n' '{"name":"sibling","dependencies":{"fresh-dep":"^1.0.0"}}' > apps/sibling/package.json
printf '%s\n' '[tool.uv.workspace]' 'members = ["apps/*"]' > pyproject.toml
printf '%s\n' '[project]' 'name = "primary"' 'version = "0.1.0"' 'dependencies = ["old-unlocked>=1"]' > apps/primary/pyproject.toml
printf '%s\n' '[project]' 'name = "sibling"' 'version = "0.1.0"' 'dependencies = ["fresh_deP>=1"]' > apps/sibling/pyproject.toml

lock_npm() {
    local section="$1"
    printf '%s\n' '{"name":"parent","lockfileVersion":3,"packages":{' \
        '"":{"name":"parent","workspaces":["apps/*"]},' \
        "\"apps/primary\":{\"name\":\"primary\"$section}," \
        '"apps/sibling":{"name":"sibling","dependencies":{"fresh-dep":"^1.0.0"}},' \
        '"node_modules/fresh-dep":{"version":"1.0.0","resolved":"https://registry.invalid/fresh-dep-1.0.0.tgz"}}}' > package-lock.json
}

lock_uv() {
    local edge="$1"
    printf '%s\n' 'version = 1' 'revision = 3' 'requires-python = ">=3.11"' '' \
        '[[package]]' 'name = "primary"' 'version = "0.1.0"' 'source = {virtual = "apps/primary"}' "$edge" '' \
        '[[package]]' 'name = "sibling"' 'version = "0.1.0"' 'source = {virtual = "apps/sibling"}' 'dependencies = [{name = "fresh-dep"}]' '' \
        '[[package]]' 'name = "fresh-dep"' 'version = "1.0.0"' 'source = {registry = "https://registry.invalid/simple"}' > uv.lock
}

expect_green() {
    if ! "$engine" gate > "$T/gate.log" 2>&1; then
        cat "$T/gate.log" >&2
        exit 1
    fi
}

expect_findings() {
    if "$engine" gate > "$T/gate.log" 2>&1; then
        printf 'expected dependency findings, but the gate passed\n' >&2
        exit 1
    fi
    for finding in "$@"; do
        if ! grep -Fq "$finding" "$T/gate.log"; then
            cat "$T/gate.log" >&2
            exit 1
        fi
    done
}

expect_ci_infra() {
    local needle="$1" event="${2:-push}" check rc
    git ls-files > "$T/ci-inventory"
    for check in .substrate/checks.d/{65-python,76-typescript}-dependency-lock.sh; do
        rc=0
        GITHUB_EVENT_NAME="$event" REPO_ROOT="$PWD" SUBSTRATE_DIR="$PWD/.substrate" INVENTORY="$T/ci-inventory" \
            bash "$check" > "$T/gate.log" 2>&1 || rc=$?
        if [ "$rc" -ne 3 ] || ! grep -Fq "$needle" "$T/gate.log"; then
            cat "$T/gate.log" >&2
            printf '%s returned %s; wanted infrastructure error %s\n' "$check" "$rc" "$needle" >&2
            exit 1
        fi
    done
}

checkpoint() {
    : > "$SUBSTRATE_TEST_DEPENDENCY_GATE_CALLS"
    "$engine" checkpoint --message 'fix: check dependency transaction' "$@" > "$T/checkpoint.log" 2>&1
}

checkpoint_rejects() {
    local message="$1" base="$2"
    shift 2
    if checkpoint "$@" || ! grep -Fq "$message" "$T/checkpoint.log"; then
        cat "$T/checkpoint.log" >&2
        exit 1
    fi
    [ "$(git rev-parse HEAD)" = "$base" ]
    git diff --cached --quiet
    [ "$(wc -l < "$SUBSTRATE_TEST_DEPENDENCY_GATE_CALLS")" -eq 1 ]
}

manifest() {
    printf '%s\n' '{"name":"standalone","dependencies":{"fresh-dep":"^1.0.0"}}' > "$1/package.json"
}

matching_lock() {
    printf '%s\n' '{"lockfileVersion":3,"packages":{"":{"dependencies":{"fresh-dep":"^1.0.0"}},"node_modules/fresh-dep":{"version":"1.0.0"}}}' > "$1/package-lock.json"
}

lock_npm ''
lock_uv ''
git add -A
git commit -qm seed
base=$(git rev-parse HEAD)
expect_green

mkdir standalone
manifest standalone
checkpoint_rejects 'standalone/package.json: standalone: stage or commit a supported lockfile' "$base" --path standalone/package.json
printf '%s\n' '{"lockfileVersion":3,"packages":{"":{"name":"standalone"}}}' > standalone/package-lock.json
checkpoint_rejects 'new dependencies entry fresh-dep (^1.0.0) does not resolve' "$base" \
    --path standalone/package.json --path standalone/package-lock.json
matching_lock standalone
checkpoint --path standalone/package.json --path standalone/package-lock.json || { cat "$T/checkpoint.log" >&2; exit 1; }
[ "$(wc -l < "$SUBSTRATE_TEST_DEPENDENCY_GATE_CALLS")" -eq 2 ]
[ "$(git diff --name-only "$base" HEAD -- ':(exclude)substrate-baseline.json')" = $'standalone/package-lock.json\nstandalone/package.json' ]
git diff --cached --quiet

mkdir scoped-app
manifest scoped-app
matching_lock scoped-app
printf '%s\n' '{"staged":true}' > unrelated.json
git add unrelated.json
unrelated_blob=$(git rev-parse :unrelated.json)
checkpoint --path scoped-app/package.json --path scoped-app/package-lock.json || { cat "$T/checkpoint.log" >&2; exit 1; }
[ "$(wc -l < "$SUBSTRATE_TEST_DEPENDENCY_GATE_CALLS")" -eq 1 ]
[ "$(git diff --cached --name-only)" = unrelated.json ]
[ "$(git rev-parse :unrelated.json)" = "$unrelated_blob" ]
git commit -qm 'keep staged unrelated change'

printf '%s\n' 0.4.7 > .substrate/VERSION
git add .substrate/VERSION
git commit -qm 'switch fixture to old kit'
mkdir legacy-app
manifest legacy-app
checkpoint --path legacy-app/package.json || { cat "$T/checkpoint.log" >&2; exit 1; }
[ "$(wc -l < "$SUBSTRATE_TEST_DEPENDENCY_GATE_CALLS")" -eq 2 ]
printf '%s\n' 1.0.0 > .substrate/VERSION
git add .substrate/VERSION
git commit -qm 'restore current fixture kit'
base=$(git rev-parse HEAD)

printf '%s\n' '{"name":"primary","dependencies":{"fresh-dep":"^1.0.0","old-unlocked":"^1.0.0"}}' > apps/primary/package.json
printf '%s\n' '[project]' 'name = "primary"' 'version = "0.1.0"' 'dependencies = ["old-unlocked>=1", "Fresh_Dep>=1"]' > apps/primary/pyproject.toml
git add apps/primary
js_finding='apps/primary/package.json: new dependencies entry fresh-dep (^1.0.0) does not resolve for this workspace in package-lock.json'
py_finding='apps/primary/pyproject.toml: new project dependency fresh-dep does not resolve for this workspace in uv.lock'
expect_findings "$js_finding" "$py_finding"
printf 'apps/primary/pyproject.toml\napps/sibling/package.json\n' > "$T/scope"
SUBSTRATE_FILE_LIST="$T/scope" expect_findings "$py_finding"
if grep -Fq "$js_finding" "$T/gate.log"; then
    cat "$T/gate.log" >&2
    exit 1
fi

mkdir "$T/no-history"
cp -R .substrate substrate.json substrate-baseline.json apps "$T/no-history/"
if ( cd "$T/no-history" && SUBSTRATE_FILE_LIST="$T/scope" "$engine" gate --update-baseline ) > "$T/gate.log" 2>&1; then
    printf 'expected scoped baseline update without history to fail\n' >&2
    exit 1
fi
if ! grep -Fq 'pyproject.toml: dependency-lock consistency requires a Git worktree' "$T/gate.log"; then
    cat "$T/gate.log" >&2
    exit 1
fi

printf '%s\n' 0.4.7 > .substrate/VERSION
expect_green
printf '%s\n' 1.0.0 > .substrate/VERSION

git commit -qm additions
export GITHUB_EVENT_PATH="$T/event.json"
printf '{"before":"%s"}\n' "$base" > "$GITHUB_EVENT_PATH"
GITHUB_EVENT_NAME=push expect_findings "$js_finding" "$py_finding"
printf '{"pull_request":{"base":{"sha":"%s"}}}\n' "$base" > "$GITHUB_EVENT_PATH"
GITHUB_EVENT_NAME=pull_request expect_findings "$js_finding" "$py_finding"

git update-ref refs/remotes/origin/main "$base"
lock_npm ',"dependencies":{"fresh-dep":"^1.0.0"}'
lock_uv 'dependencies = [{name = "fresh-dep"}]'
expect_findings "$js_finding" "$py_finding"
git add package-lock.json uv.lock
printf '%s\n' 'preload = ["./untrusted-preload.js"]' > bunfig.toml
printf '%s\n' 'throw new Error("project preload must not run");' > untrusted-preload.js
printf 'GIT_INDEX_FILE=%s\n' "$T/wrong-index" > .env
mkdir "$T/pythonpath"
printf '%s\n' 'raise SystemExit("project Python module must not run")' > "$T/pythonpath/sitecustomize.py"
PYTHONPATH="$T/pythonpath" expect_green
rm -- bunfig.toml untrusted-preload.js .env
GITHUB_EVENT_NAME=pull_request expect_green
printf '{"before":"%040d","ref":"refs/heads/feature","repository":{"default_branch":"main"}}\n' 0 > "$GITHUB_EVENT_PATH"
GITHUB_EVENT_NAME=push expect_findings 'new dependencies entry old-unlocked' 'new project dependency old-unlocked'
printf '{"before":"%040d","ref":"refs/heads/feature","repository":{"default_branch":"main"}}\n' 1 > "$GITHUB_EVENT_PATH"
GITHUB_EVENT_NAME=push expect_findings 'new dependencies entry old-unlocked' 'new project dependency old-unlocked'
printf '{"before":"%040d","ref":"refs/heads/main","repository":{"default_branch":"main"}}\n' 1 > "$GITHUB_EVENT_PATH"
expect_ci_infra 'the rewritten push to the default branch refs/heads/main has no comparable previous tip'
rewritten=$(git commit-tree "$base^{tree}" -m 'chore: rewritten tip')
printf '{"before":"%s","ref":"refs/heads/feature","repository":{"default_branch":"main"}}\n' "$rewritten" > "$GITHUB_EVENT_PATH"
GITHUB_EVENT_NAME=push expect_findings 'new dependencies entry old-unlocked' 'new project dependency old-unlocked'
printf '{"before":"%s","ref":"refs/heads/release","repository":{"default_branch":"release"}}\n' "$rewritten" > "$GITHUB_EVENT_PATH"
expect_ci_infra 'the rewritten push to the default branch refs/heads/release has no comparable previous tip'
printf '{"pull_request":{"base":{"sha":"%s"}}}\n' "$rewritten" > "$GITHUB_EVENT_PATH"
expect_ci_infra 'cannot find a common ancestor' pull_request
git update-ref refs/remotes/origin/main "$rewritten"
printf '{"before":"%040d","ref":"refs/heads/unrelated","repository":{"default_branch":"main"}}\n' 0 > "$GITHUB_EVENT_PATH"
expect_ci_infra 'cannot find a common ancestor'
git update-ref refs/remotes/origin/main "$base"
git clone -q --depth=1 "file://$T/repo" "$T/shallow"
printf '{"before":"%s","ref":"refs/heads/main","repository":{"default_branch":"main"}}\n' "$base" > "$GITHUB_EVENT_PATH"
(cd "$T/shallow" && expect_ci_infra 'fetch-depth: 0')

git commit -qm locks
mkdir -p tools/legacy
cp apps/primary/package.json apps/primary/pyproject.toml tools/legacy/
git add tools/legacy
git commit -qm 'seed legacy manifests without locks'
git update-ref refs/remotes/origin/main HEAD
git mv tools/legacy tools/moved
expect_green
git commit -qm 'move manifests without adding dependencies'
git update-ref refs/remotes/origin/main HEAD
mkdir -p tools/bun
printf '%s\n' '{"name":"tool","packageManager":"bun@1.3.14","devDependencies":{"sibling":"file:../../apps/sibling"}}' > tools/bun/package.json
printf '%s\n' '{"lockfileVersion":1,"workspaces":{"":{"name":"tool","devDependencies":{"sibling":"file:../../apps/sibling"},},},"packages":{"sibling":["sibling@file:../../apps/sibling",{},],},}' > tools/bun/bun.lock
git add tools/bun
expect_green
printf '%s\n' '{"lockfileVersion":1,"workspaces":{"":{"name":"tool","devDependencies":{"sibling":"file:../../apps/sibling"}}},"packages":{}}' > tools/bun/bun.lock
git add tools/bun/bun.lock
expect_findings 'tools/bun/package.json: new devDependencies entry sibling (file:../../apps/sibling) does not resolve for this workspace in tools/bun/bun.lock'

git commit -qm 'seed Bun project with missing resolution'
git update-ref refs/remotes/origin/main HEAD
(
    export JJ_USER=substrate JJ_EMAIL=substrate@localhost
    jj git clone --no-colocate "$T/repo" "$T/origin-clone" > "$T/jj.log" 2>&1
    cd "$T/origin-clone"
    jq '.dependencies["never-resolved"] = "^1.0.0"' apps/primary/package.json > "$T/new-package.json"
    mv "$T/new-package.json" apps/primary/package.json
    jj describe -m 'feat: add an unlocked dependency' >> "$T/jj.log" 2>&1
    jj new >> "$T/jj.log" 2>&1
    expect_findings 'apps/primary/package.json: new dependencies entry never-resolved'
)
jj git init --colocate > "$T/jj.log" 2>&1 || { cat "$T/jj.log" >&2; exit 1; }
jj --config git.colocate=false workspace add -r main "$T/noncolocated" >> "$T/jj.log" 2>&1 || { cat "$T/jj.log" >&2; exit 1; }
if [ -e "$T/noncolocated/.git" ]; then
    printf '%s\n' 'expected a non-colocated Jujutsu workspace' >&2
    exit 1
fi
for checkout in "$T/repo" "$T/noncolocated"; do
    cd "$checkout"
    printf '%s\n' '{"name":"tool","packageManager":"bun@1.3.14","devDependencies":{"new-dep":"file:../../apps/sibling","sibling":"file:../../apps/sibling"}}' > tools/bun/package.json
    expect_findings 'tools/bun/package.json: new devDependencies entry new-dep'
    printf '%s\n' '{"lockfileVersion":1,"workspaces":{"":{"name":"tool","devDependencies":{"new-dep":"file:../../apps/sibling"}}},"packages":{"new-dep":["sibling@file:../../apps/sibling",{}]}}' > tools/bun/bun.lock
    expect_green
done

printf '%s\n' 'dependency-lock: offline, stale and wrong workspace checks passed for npm, Bun and uv; Git, jj, CI and 0.x covered'
