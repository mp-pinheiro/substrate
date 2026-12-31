#!/usr/bin/env bash
# Dead-code gate: vulture 100%-confidence findings fail outright; everything
# at >=80% confidence feeds the ratcheted dead_code metric.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

files=()
mapfile -t files < <(profile_files_ext python .py)

if [ ${#files[@]} -eq 0 ]; then
    metric "dead_code" 0
    exit 0
fi
protect_dash_paths files

require_bin vulture "pipx install vulture"

scan=("${files[@]}")
if ! paths_fit_arguments files; then
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    write_path_list files "$work/files" vulture
    settings='{}'
    if grep -qs vulture pyproject.toml; then
        settings=$(python3 -I -c '
import json, tomllib
with open("pyproject.toml", "rb") as source:
    print(json.dumps(tomllib.load(source).get("tool", {}).get("vulture", {})))
') || die_infra "could not read [tool.vulture] from pyproject.toml (a file list this long needs Python 3.11 or later) — the gate cannot pass blind"
    fi
    jq -Rrn --argjson settings "$settings" '
        "[tool.vulture]", ($settings + {paths: [inputs]} | to_entries[] | "\(.key | tojson) = \(.value | tojson)")
    ' "$work/files" > "$work/vulture.toml" || die_infra "could not write the vulture file list"
    scan=(--config "$work/vulture.toml")
fi

out=$(vulture --min-confidence 80 "${scan[@]}" 2>&1)
rc=$?
case "$rc" in
    0)
        metric "dead_code" 0
        exit 0
        ;;
    1)
        printf '%s\n' "$out"
        exit 1
        ;;
    3) ;;
    *)
        printf '%s\n' "$out"
        die_infra "vulture failed (rc=$rc) — the gate cannot pass blind"
        ;;
esac

count=$(grep -c '% confidence)$' <<< "$out")
metric "dead_code" "$count"

sure=$(grep -F '(100% confidence)' <<< "$out")
if [ -n "$sure" ]; then
    printf '%s\n' "$sure"
    printf 'delete the dead code above (or add an intentional-use reference) — vulture is 100%%-certain\n'
    exit 1
fi
exit 0
