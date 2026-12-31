#!/usr/bin/env bash
# Byte-compiles every python-claimed file (including extensionless
# shebang scripts); syntax errors are findings.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

files=()
mapfile -t files < <(profile_files python)

[ ${#files[@]} -gt 0 ] || exit 0
protect_dash_paths files

require_bin python3 "profile toolchain — see profiles/python/profile.json"

cache=$(mktemp -d) || die_infra "could not create a directory for the bytecode: the gate cannot pass blind"
out=$(run_batched files python3 -I -X pycache_prefix="$cache" -m py_compile 2>&1)
rc=$?
rm -rf "$cache"
case "$rc" in
    0) exit 0 ;;
    1) printf '%s\n' "$out"; exit 1 ;;
    *)
        printf '%s\n' "$out"
        die_infra "py_compile failed (rc=$rc) — the gate cannot pass blind"
        ;;
esac
