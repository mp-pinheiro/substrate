#!/usr/bin/env bash
set -euo pipefail
KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin omp-checkouts-test
engine=${SUBSTRATE_ENGINE_BIN:?set SUBSTRATE_ENGINE_BIN to a temporary candidate engine}
engine=$(realpath "$engine")
engine_version=$("$engine" version)
engine_sha=$(sha256sum "$engine" | cut -d ' ' -f 1)
export HOME="$T/home" XDG_CONFIG_HOME="$T/home/.config" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export SUBSTRATE_ENGINE_BIN="$engine" SUBSTRATE_NO_USER_HARNESS=1
unset GIT_DIR GIT_WORK_TREE JJ_CONFIG REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST
mkdir -p "$HOME" "$T/plain"

seed() {
    local layout=$1 kit_version=$2 workspace=topic root="$T/${3:-$1-$2}"
    mkdir -p "$root"
    cd "$root"
    case "$layout" in
        git)
            git init -q -b main
            git config user.name substrate
            git config user.email substrate@localhost
            ;;
        jj-colocated) jj git init --colocate ;;
        jj-noncolocated) jj --config git.colocate=false git init ;;
    esac
    if [ "$layout" != git ]; then
        jj config set --repo user.name substrate
        jj config set --repo user.email substrate@localhost
    fi
    mkdir -p .substrate/{checks.d,profiles/base}
    printf '%s\n' "$kit_version" > .substrate/VERSION
    jq -n --arg v "$engine_version" '{source:"worktree",version:$v}' > .substrate/vendor.json
    jq -n --arg v "$engine_version" --arg sha "$engine_sha" '{version:$v,binary_sha256:$sha}' > .substrate/engine.json
    cp "$KIT_ROOT/profiles/base/profile.json" .substrate/profiles/base/
    printf '{}\n' > .substrate/langmap.json
    printf '%s\n' '{"profiles":["base"],"unscanned":["*","**/*"],"protected_paths":["protected.txt"]}' > substrate.json
    printf '%s\n' '{"metrics":{},"direction":{}}' > substrate-baseline.json
    printf '%s\n' '! grep -Fxq red "$REPO_ROOT/blocked.txt"' > .substrate/checks.d/70-checkout-probe.sh
    printf '/.workspaces/\n' > .gitignore
    printf 'seed\n' > work.txt
    printf 'seed\n' > second.txt
    printf 'green\n' > blocked.txt
    printf 'seed\n' > AGENTS.md
    printf 'seed\n' > CLAUDE.md
    printf 'seed\n' > protected.txt
    if [ "$layout" != git ]; then
        jj commit -m 'test: seed checkout fixture'
        jj bookmark create main -r @-
    else
        git add -A
        git commit -qm 'test: seed checkout fixture'
    fi
    if [ "$kit_version" = 1.0.0 ]; then
        "$engine" workspace new bash-only --from main --json
        "$engine" workspace new flags-only --from main --json
        workspace=bash-only
    elif [ "$layout" != git ]; then
        mkdir .workspaces
        jj workspace add .workspaces/topic -r main
    else
        git worktree add -qb topic .workspaces/topic main
    fi
    local linked=".workspaces/$workspace"
    case "$layout" in
        jj-colocated)
            [ -f "$linked/.jj/repo" ] && [ -f "$linked/.git" ] \
                || fail "expected both jj and a linked Git worktree in $linked"
            local primary_meta linked_meta
            primary_meta=$(git rev-parse --path-format=absolute --git-common-dir) || fail 'cannot resolve main Git metadata'
            linked_meta=$(git -C "$linked" rev-parse --path-format=absolute --git-common-dir) || fail 'cannot resolve workspace Git metadata'
            [ "$primary_meta" = "$linked_meta" ] || fail "the colocated workspace did not share Git metadata with main"
            ;;
        jj-noncolocated)
            [ -f "$linked/.jj/repo" ] && [ ! -e "$linked/.git" ] \
                || fail "expected a non-colocated jj workspace in $linked"
            ;;
    esac
}

probe() {
    bun "$KIT_ROOT/test/lib/omp-checkouts-probe.ts" "$KIT_ROOT/core/omp/substrate-quality.ts" "$1" "$2" "$T/plain" "$3" "${4:-}"
}

for layout in git jj-noncolocated jj-colocated; do
    seed "$layout" 1.0.0 > "$T/seed.log" 2>&1 || fail "1.x $layout fixture: $(cat "$T/seed.log")"
    probe "$layout" 1.0.0 seed || fail "1.x $layout checkout routing"
    probe "$layout" 1.0.0 resume || fail "1.x $layout checkout recovery after restart"
    if [ "$layout" != jj-noncolocated ]; then
        seed "$layout" 1.0.0 "$layout-neighbors" > "$T/seed.log" 2>&1 || fail "neighbors $layout fixture: $(cat "$T/seed.log")"
        probe "$layout" 1.0.0 neighbors || fail "1.x $layout credited work to the wrong session"
    fi
    if [ "$layout" = git ]; then
        seed git 1.0.0 git-subagents > "$T/seed.log" 2>&1 || fail "subagents fixture: $(cat "$T/seed.log")"
        "$engine" workspace new topic --from main --json > "$T/seed.log" 2>&1 || fail "subagents workspace: $(cat "$T/seed.log")"
        probe git 1.0.0 subagents || fail "omp left a subagent outside Substrate"
    fi
    seed "$layout" 0.4.7 > "$T/seed.log" 2>&1 || fail "0.x $layout fixture: $(cat "$T/seed.log")"
    probe "$layout" 0.4.7 legacy || fail "0.x $layout changed checkout behavior"
    probe "$layout" 0.4.7 mixed "$T/$layout-1.0.0" || fail "mixed-kit $layout blocked outcome routing"
done
printf '%s\n' 'omp-checkouts-test: checkout targeting, guards, stop and recovery passed for colocated jj, non-colocated jj and Git worktrees on both kit levels'
