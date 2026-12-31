#!/usr/bin/env bash
# Enforces the repo's .clang-format on claimed C/C++ files; without a repo
# config the check is inactive rather than guessing a style.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

if ! config_file_exists "$REPO_ROOT/.clang-format"; then
    warn "no .clang-format at repo root — formatting check inactive"
    exit 0
fi

files=()
mapfile -t files < <(profile_files cpp cpp)

[ ${#files[@]} -gt 0 ] || exit 0
protect_dash_paths files

require_bin clang-format "profile toolchain — see profiles/cpp/profile.json"

out=$(run_batched files clang-format --dry-run -Werror -style="file:$REPO_ROOT/.clang-format" 2>&1)
rc=$?
[ "$rc" -eq 0 ] && exit 0
printf '%s\n' "$out"
exit 1
