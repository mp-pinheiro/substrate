#!/usr/bin/env bash
# Lints claimed Lua files with luacheck; every warning or error is a finding.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

files=()
mapfile -t files < <(profile_files lua lua)

[ ${#files[@]} -gt 0 ] || exit 0
protect_dash_paths files

require_bin luacheck "profile toolchain — see profiles/lua/profile.json"

if config_file_exists "$REPO_ROOT/.luacheckrc"; then
    lc_args=(--config "$REPO_ROOT/.luacheckrc")
else
    lc_args=(--no-config --no-default-config)
fi
scan=("${files[@]}")
if ! paths_fit_arguments files; then
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    {
        printf 'build = {modules = {\n' \
            && printf '%s\n' "${files[@]}" | sed -e 's/[\\"]/\\&/g' -e $'s/\r/\\\\r/g' -e 's/^/"/' -e 's/$/",/' \
            && printf '}}\n'
    } > "$work/files.rockspec" || die_infra "could not write the file list for luacheck — the gate cannot pass blind"
    scan=("$work/files.rockspec")
fi
out=$(luacheck --no-color --no-cache "${lc_args[@]}" "${scan[@]}" 2>&1)
rc=$?
case "$rc" in
    0) exit 0 ;;
    1 | 2)
        printf '%s\n' "$out"
        exit 1
        ;;
    *)
        printf '%s\n' "$out"
        die_infra "luacheck failed to run (rc=$rc)"
        ;;
esac
