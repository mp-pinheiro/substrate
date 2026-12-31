#!/usr/bin/env bash
# Dependency boundaries for claimed .ts files via dependency-cruiser, pinned to
# the repo's .dependency-cruiser.cjs (installed as a template by init).
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

if ! config_file_exists "$REPO_ROOT/.dependency-cruiser.cjs"; then
    warn "no .dependency-cruiser.cjs — dependency-cruiser inactive (substrate init installs a template)"
    exit 0
fi

files=()
mapfile -t files < <(profile_files typescript typescript)

[ ${#files[@]} -gt 0 ] || exit 0
protect_dash_paths files
[ -s "$REPO_ROOT/.dependency-cruiser.cjs" ] \
    || die_infra ".dependency-cruiser.cjs is empty. Restore the dependency rules before running the gate."

# global depcruise, pinned by the ci install line (bunx would re-resolve gate:allow-comment
# the latest release on every run — version drift in the verdict path).
require_bin depcruise "profile toolchain — see profiles/typescript/profile.json"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
scan=("${files[@]}")
if ! paths_fit_arguments files; then
    write_path_list files "$work/files" depcruise
    cat > "$work/arguments.cjs" <<'JS'
const { readFileSync } = require("node:fs");
const marker = "@substrate-files:";
const at = process.argv.findIndex((argument) => argument.startsWith(marker));
if (at > 0) {
    const files = readFileSync(process.argv[at].slice(marker.length), "utf8").split("\n").filter(Boolean);
    process.argv = [...process.argv.slice(0, at), ...files];
}
JS
    preload=$(cd "$work" && pwd)/arguments.cjs
    export NODE_OPTIONS="${NODE_OPTIONS:+$NODE_OPTIONS }--require \"$preload\""
    scan=("@substrate-files:$work/files")
fi
out=$(depcruise --no-cache --config "$REPO_ROOT/.dependency-cruiser.cjs" --output-type json "${scan[@]}" 2>"$work/errors")
rc=$?
err=$(cat "$work/errors")

if [ "$rc" -ne 0 ]; then
    printf '%s\n' "${err:-$out}"
    die_infra "dependency-cruiser failed (rc=$rc, not findings) — fix .dependency-cruiser.cjs or the invocation"
fi

errors=$(jq -er '.summary.error' <<< "$out" 2>/dev/null) \
    || die_infra "dependency-cruiser emitted unparseable JSON — cannot pass blind"

warns=$(jq -r '.summary.warn // 0' <<< "$out")
if [ "$warns" -gt 0 ]; then
    warn "$warns warn-severity dependency violations (non-blocking):"
    jq -r '.summary.violations[] | select(.rule.severity != "error")
        | "  \(.from) -> \(.to) — \(.rule.name)"' <<< "$out"
fi

[ "$errors" -eq 0 ] && exit 0

jq -r '.summary.violations[] | select(.rule.severity == "error")
    | "\(.from) -> \(.to) — \(.rule.name) — break the dependency (rules and rationale live in .dependency-cruiser.cjs)"' <<< "$out"
exit 1
