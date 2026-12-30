#!/usr/bin/env bash
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

if [ ! -f tsconfig.json ]; then
    warn "no tsconfig.json — tsc check inactive (substrate init installs a template)"
    exit 0
fi

override=$(cfg_check .command)
if [ -n "$override" ]; then
    if [ -z "$(find . -maxdepth 3 -name node_modules \( -type d -o -type l \) -print -quit 2>/dev/null)" ]; then
        die_infra "node_modules absent — install dependencies before running the gate"
    fi
    errf=$(mktemp)
    out=$(eval "$override" 2>"$errf")
    rc=$?
    err=$(cat "$errf")
    rm -f "$errf"
    [ "$rc" -eq 0 ] && exit 0
    printf '%s\n' "$out"
    if grep -q 'error TS' <<< "$out"; then
        exit 1
    fi
    die_infra "configured tsc command failed (rc=$rc) — ${err:-no stderr output}"
fi

require_bin bun "profile toolchain — https://bun.sh"

errf=$(mktemp)
out=$(bunx_locked --yes -p typescript@6.0.3 tsc --noEmit 2>"$errf")
rc=$?
err=$(cat "$errf")
rm -f "$errf"

[ "$rc" -eq 0 ] && exit 0

if grep -q 'error TS' <<< "$out"; then
    printf '%s\n' "$out"
    exit 1
fi
die_infra "tsc via bunx failed without diagnostics (rc=$rc) — ${err:-no stderr output}"
