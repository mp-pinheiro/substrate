#!/usr/bin/env bash
# Ruff-lints python-claimed .py files against the repo ruff.toml.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

files=()
mapfile -t files < <(profile_files_ext python .py)

[ ${#files[@]} -gt 0 ] || exit 0
protect_dash_paths files

require_bin ruff "profile toolchain — see profiles/python/profile.json"

declare -A checked=()
for file in "${files[@]}"; do
    dir=${file%/*}
    [ "$dir" != "$file" ] || dir=.
    while [ -z "${checked[$dir]:-}" ]; do
        checked[$dir]=1
        for config in "$dir"/{.ruff.toml,ruff.toml,pyproject.toml}; do
            config_file_exists "$config" || :
        done
        case "$dir" in
            */*) dir=${dir%/*} ;;
            .) break ;;
            *) dir=. ;;
        esac
    done
done

# only the user-global XDG layer dies here; in-repo hierarchical discovery gate:allow-comment
# (monorepo pyproject/ruff.toml) stays live — ~/.config is just the XDG
# default, so a void XDG_CONFIG_HOME kills both spellings.
out=$(
    export XDG_CONFIG_HOME=/substrate-nonexistent
    run_batched files ruff check --no-cache --no-fix --no-fix-only --quiet 2>&1
)
rc=$?
case "$rc" in
    0) exit 0 ;;
    1) printf '%s\n' "$out"; exit 1 ;;
    *)
        printf '%s\n' "$out"
        die_infra "ruff failed (rc=$rc) — the gate cannot pass blind"
        ;;
esac
