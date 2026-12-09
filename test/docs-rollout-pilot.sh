#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
usage() {
    printf 'usage: bash test/docs-rollout-pilot.sh [--kit-worktree] [--dotfiles-patch PATCH] /absolute/path/to/dotfiles\n' >&2
    exit 2
}
kit_input=committed
dotfiles_patch=
dotfiles_path=
while [ "$#" -gt 0 ]; do
    case "$1" in
        --kit-worktree) kit_input=worktree; shift ;;
        --dotfiles-patch)
            [ "$#" -ge 2 ] || usage
            dotfiles_patch=$(realpath -e -- "$2") || exit 2
            shift 2
            ;;
        --*) usage ;;
        *) [ -z "$dotfiles_path" ] || usage; dotfiles_path=$1; shift ;;
    esac
done
[ -n "$dotfiles_path" ] || usage
while IFS= read -r key; do
    case "$key" in GIT_*|JJ_*) unset "$key" ;; esac
done < <(compgen -e)
unset SUBSTRATE_KIT_VERSION SUBSTRATE_KIT_SOURCE SUBSTRATE_KIT_REVISION
DOTFILES=$(git -C "$dotfiles_path" rev-parse --show-toplevel)
source "$KIT_ROOT/test/lib/docs-kit.sh"
WORK=$(mktemp -d)
trap 'rm -rf -- "$WORK"' EXIT
mkdir -p "$WORK"/{home,tmp,config,cache,data,state}
export HOME="$WORK/home" TMPDIR="$WORK/tmp" XDG_CONFIG_HOME="$WORK/config"
export XDG_CACHE_HOME="$WORK/cache" XDG_DATA_HOME="$WORK/data" XDG_STATE_HOME="$WORK/state"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C TZ=UTC
export SUBSTRATE_NO_USER_HARNESS=1 SUBSTRATE_VENDOR_FROM_WORKTREE=1
export SUBSTRATE_MAINTENANCE_RENDER=1 SUBSTRATE_RENDER_VCS=git
kit="$WORK/kit-source"
if [ -n "${SUBSTRATE_DOCS_ENGINE_BIN:-}" ]; then
    docs_kit_copy "$KIT_ROOT" "$kit" "$SUBSTRATE_DOCS_ENGINE_BIN"
else
    docs_kit_sources "$KIT_ROOT" "$kit"
fi

pilot() (
    set -euo pipefail
    name=$1 origin=$2 input=$3 patch=${4:-}
    root="$WORK/$name" inventory="$WORK/$name-inventory" original="$WORK/$name-original.json"
    mkdir -p "$root"
    rev=$(git -C "$origin" rev-parse HEAD)
    if [ "$input" = worktree ]; then
        (
            cd "$origin"
            git ls-files --cached --others --exclude-standard -z -- . ':!.workspaces' |
                while IFS= read -r -d '' file; do
                    if [ -f "$file" ] || [ -L "$file" ]; then
                        printf '%s\0' "$file"
                    fi
                done |
                tar --null --no-recursion -T - -cf -
        ) | tar -xf - -C "$root"
    else
        git -C "$origin" archive "$rev" | tar -xf - -C "$root"
    fi
    cd "$root"
    git init -q -b main --template=
    git add -f -A
    if [ -n "$patch" ]; then
        snapshot=$(git write-tree)
        git apply --index -- "$patch"
        if ! git diff --cached --quiet "$snapshot" -- . ':(exclude,glob)**/*.md' ':(exclude,glob)*.md'; then
            printf '[%s] fixture patch must only change Markdown\n' "$name" >&2
            exit 2
        fi
        printf '[%s] fixture patch applied from %s\n' "$name" "$patch"
    fi
    cp substrate.json "$original"
    sha256sum substrate-baseline.json > "$WORK/$name-baseline"
    git -c core.quotePath=false ls-files > "$inventory"
    printf '\n[%s] %s %s: %s tracked Markdown files\n' "$name" "$input" "$rev" "$(grep -cE '\.md$' "$inventory")"
    jq --arg name "$name" '
        def exception($glob; $checks; $reason): {glob:$glob, checks:$checks, reason:$reason};
        del(.docs) | .docs = {
            dialect:"gfm-v1", directory_links:"index",
            include:["README.md", "CONTRIBUTING.md", "SECURITY.md", "CODE_OF_CONDUCT.md", "docs/**/*.md", "guides/**/*.md"],
            entrypoints:["README.md"],
            exceptions:[
                exception(".pi/plans/**"; ["navigation"]; "Historical implementation and audit records"),
                exception(".substrate/**"; ["links","navigation"]; "Vendored profiles contain deliberate failing fixtures"),
                exception(".omp/agents/**"; ["links","navigation"]; "Installed OMP agent assets"),
                exception(".omp/skills/**"; ["links","navigation"]; "Installed OMP skill assets")
            ]
        } | if $name == "substrate" then
            .docs.exceptions += [
                exception(".github/pull_request_template.md"; ["navigation"]; "Rendered by pull request creation"),
                exception(".claude/agents/**"; ["links","navigation"]; "Installed Claude agent assets"),
                exception(".claude/skills/**"; ["links","navigation"]; "Installed Claude skill assets"),
                exception("core/jj-workflow.md"; ["links","navigation"]; "Source of the generated docs/jj-workflow.md copy"),
                exception("profiles/*/fixtures/**"; ["links","navigation"]; "Deliberate negative gate fixtures"),
                exception("agents/**"; ["navigation"]; "Canonical agent assets are installed outside publication navigation"),
                exception("skills/**"; ["navigation"]; "Canonical skill assets are installed outside publication navigation")
            ]
        else
            .docs.include += ["AGENTS.md", "CLAUDE.md", "pi/README.md", "tern-runtime/android/README.md"]
            | .docs.exceptions += [
                exception("antigravity/agents/**"; ["navigation"]; "Runtime agent assets"),
                exception("claude/**"; ["navigation"]; "Claude runtime configuration and skills"),
                exception("omp/**"; ["navigation"]; "OMP runtime configuration and skills"),
                exception("pi/config/**"; ["navigation"]; "Pi runtime configuration"),
                exception("pi/skills/**"; ["navigation"]; "Pi runtime skills")
            ]
        end' "$original" > substrate.json
    export REPO_ROOT="$root" CONFIG="$root/substrate.json" INVENTORY="$inventory"
    scanner="$kit/profiles/docs/helpers/docs-scan.ts"
    printf '[%s] shadow inventory (original unscanned ledger)\n' "$name"
    bun --no-env-file "$scanner" inventory
    printf '[%s] shadow advisory\n' "$name"
    bun --no-env-file "$scanner" report
    printf '[%s] shadow links\n' "$name"
    shadow_rc=0
    bun --no-env-file "$scanner" links || shadow_rc=$?
    printf '[%s] shadow integrity exit %s\n' "$name" "$shadow_rc"
    [ "$shadow_rc" -lt 2 ] || exit "$shadow_rc"

    jq '.profiles += ["docs"]' substrate.json > substrate.json.tmp
    mv substrate.json.tmp substrate.json
    profiles=$(jq -r '.profiles | join(",")' substrate.json)
    "$kit/bin/substrate" __maintenance-render update --apply --from-worktree > "$WORK/$name-render.log" 2>&1 \
        || { cat "$WORK/$name-render.log"; exit 2; }
    [ "$(<.substrate/VERSION)" = "1.0.0" ]
    jq -e --slurpfile old "$original" '.profiles == ($old[0].profiles + ["docs"])' substrate.json >/dev/null
    printf '[%s] active 1.x profiles: %s\n' "$name" "$profiles"
    jq -e '.[".md"] | .mode == "owned" and .owner == "docs"' .substrate/langmap.json >/dev/null
    git add -f -A
    git -c core.quotePath=false ls-files > "$inventory"
    bun --no-env-file "$scanner" inventory
    jq '.unscanned -= ["*.md", "**/*.md"]' substrate.json > substrate.json.tmp
    mv substrate.json.tmp substrate.json
    sha256sum --status -c "$WORK/$name-baseline"
    diff -u <(jq -S 'del(.docs,.profiles,.unscanned)' "$original") <(jq -S 'del(.docs,.profiles,.unscanned)' substrate.json)
    export SUBSTRATE_DIR="$root/.substrate" LANGMAP="$root/.substrate/langmap.json"
    export BASELINE="$root/substrate-baseline.json" METRICS="$WORK/$name-metrics"
    (
        unset CLAIMS
        source "$SUBSTRATE_DIR/gate-lib.sh"
        claimed README.md && scan_target README.md && ! scan_source README.md
    )
    printf '[%s] cutover inventory (%s tracked Markdown files)\n' "$name" "$(grep -cE '\.md$' "$inventory")"
    .substrate/checks.d/60-docs-inventory.sh
    printf '[%s] cutover local integrity\n' "$name"
    cutover_rc=0
    .substrate/checks.d/61-docs-local-links.sh || cutover_rc=$?
    printf '[%s] cutover integrity exit %s\n' "$name" "$cutover_rc"
    exit "$cutover_rc"
)

set +e
pilot substrate "$KIT_ROOT" "$kit_input"
rc=$?
pilot dotfiles "$DOTFILES" committed "$dotfiles_patch"
dotfiles_rc=$?
[ "$dotfiles_rc" -le "$rc" ] || rc=$dotfiles_rc
exit "$rc"
