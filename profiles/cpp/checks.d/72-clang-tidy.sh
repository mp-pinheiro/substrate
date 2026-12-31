#!/usr/bin/env bash
# Runs clang-tidy (bugprone + performance, pinned) over claimed C/C++ files
# listed in the repo compile database; without one the check is inactive.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

compile_db="$REPO_ROOT/compile_commands.json"
if ! config_file_exists "$compile_db"; then
    warn "no compile_commands.json at repo root — clang-tidy inactive (export it via CMAKE_EXPORT_COMPILE_COMMANDS=ON or bear)"
    exit 0
fi

norm_dir=$(mktemp -d) || die_infra "Could not create a directory for the compile database. Check the temporary directory."
trap 'rm -rf "$norm_dir"' EXIT
normalized="$norm_dir/compile_commands.json"
jq -se --arg root "$REPO_ROOT" '
    if length == 1 and (.[0] | type == "array") then
        .[0] | map(
            if (.file | type != "string" or length == 0) then error("missing file")
            elif (.command | type == "string" and length > 0)
                or (.arguments | type == "array" and length > 0 and all(.[]; type == "string"))
            then .directory |= (if . == null or . == "" then $root
                elif type != "string" then error("invalid directory")
                elif startswith("/") then . else $root + "/" + . end)
            else error("missing compile command") end
        )
    else error("expected an array of compile commands") end
' "$compile_db" > "$normalized" \
    || die_infra "compile_commands.json is not a readable compile database. Regenerate it for this checkout."

files=()
mapfile -t files < <(profile_files cpp cpp)

[ ${#files[@]} -gt 0 ] || exit 0
protect_dash_paths files

require_bin clang-tidy "profile toolchain — see profiles/cpp/profile.json"

declare -A in_db=()
jq -j '.[] | (if .file | startswith("/") then .file else .directory + "/" + .file end), "\u0000"' \
    "$normalized" > "$norm_dir/paths" \
    || die_infra "Could not read file paths in compile_commands.json. Regenerate the compile database."
while IFS= read -r -d '' path; do
    in_db["$(realpath -m "$path")"]=1
done < "$norm_dir/paths"

targets=()
for f in "${files[@]}"; do
    [ -n "${in_db[$(realpath -m "$REPO_ROOT/$f")]:-}" ] && targets+=("$f")
done
if [ ${#targets[@]} -eq 0 ]; then
    warn "compile_commands.json lists none of the claimed C or C++ files, so clang-tidy linted nothing. Regenerate it for this checkout."
    exit 0
fi

out=$(run_batched targets clang-tidy -p "$norm_dir" --quiet --config='{}' \
    '--checks=-*,bugprone-*,performance-*' \
    '--warnings-as-errors=bugprone-*,performance-*' 2>&1)
rc=$?
if grep -qF 'Compile command not found' <<< "$out"; then
    printf '%s\n' "$out"
    die_infra "clang-tidy could not match a target to the compile database — cannot pass blind"
fi
if [ "$rc" -eq 0 ]; then
    exit 0
fi
printf '%s\n' "$out"
if grep -qE '\[(bugprone|performance)-' <<< "$out"; then
    exit 1
fi
die_infra "clang-tidy failed (rc=$rc) without findings — fix the compile database or the invocation"
