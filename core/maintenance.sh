#!/usr/bin/env bash
maintenance_record_phase() {
    "$1" maintenance external-status "$2" "$3" \
        || warn "maintenance receipt still reports the $2 phase as the engine left it"
}

maintenance_run() {
    local dir root bin rc arg caps harness=1
    dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    root="$(cd "$dir/.." && pwd)"
    bin="${SUBSTRATE_ENGINE_BIN:-$root/build/substrate-engine}"
    for arg in "$@"; do
        [ "$arg" != --repo-only ] || harness=0
    done
    [ "${SUBSTRATE_NO_USER_HARNESS:-}" != "1" ] || harness=0
    declare -F install_user_harness >/dev/null 2>&1 || harness=0
    caps=$("$bin" capabilities) || return 1
    SUBSTRATE_KIT_ROOT="$root" "$bin" maintenance "$@"
    rc=$?
    [ "$rc" -eq 0 ] || return "$rc"
    if ! grep -Fxq 'maintenance.external-phases' <<< "$caps"; then
        if declare -F sync_repo_runtime >/dev/null 2>&1 && ! sync_repo_runtime; then
            rc=1
            maintenance_record_phase "$bin" repoRuntime failed
            [ "$harness" -eq 0 ] || maintenance_record_phase "$bin" userHarness pending
        elif [ "$harness" -eq 1 ] && ! install_user_harness; then
            rc=1
            maintenance_record_phase "$bin" userHarness failed
        fi
    fi
    if [ "$rc" -eq 0 ] && [ -f substrate.json ] \
        && [ "$(jq -r '.ci.provider // "github"' substrate.json 2>/dev/null)" = "external" ]; then
        info "repository CI owns gate execution; invoke substrate-engine gate or just gate"
    fi
    return "$rc"
}
