#!/usr/bin/env bash
# Shared Gitleaks scope construction for the cheap pending scan and cached deep scan.
# shellcheck source=./engine-shim.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/engine-shim.sh" 2>/dev/null || true

pending_scan_uses_jj() {
    [ -e .jj ] && command -v jj >/dev/null 2>&1
}

pending_git_tip() {
    local tip
    if pending_scan_uses_jj; then
        tip=$(jj log -r @ --no-graph -T 'commit_id' 2>/dev/null) || return 1
        [ -n "$tip" ] || return 1
        printf '%s\n' "$tip"
    else
        git rev-parse --verify -q HEAD || true
    fi
}

pending_gitleaks_log_opts() {
    local tip oid first
    local -a revs
    tip=$(pending_git_tip) || return 1
    [ -n "$tip" ] || return 0
    revs=("$tip")
    while IFS= read -r oid; do
        [ -n "$oid" ] || continue
        revs+=("^$oid")
    done < <(git for-each-ref --format='%(objectname)' refs/remotes | LC_ALL=C sort -u)
    first=$(git rev-list -n 1 "${revs[@]}" --) || return 1
    [ -n "$first" ] || return 0
    local IFS=' '
    printf '%s\n' "${revs[*]}"
}

pending_git_index() {
    local index live
    pending_scan_uses_jj && return 0
    index=$(mktemp) || return 1
    live=$(git rev-parse --git-path index) || { rm -f "$index"; return 1; }
    if [ -f "$live" ]; then
        cp -- "$live" "$index" || { rm -f "$index"; return 1; }
    else
        rm -f "$index"
    fi
    GIT_INDEX_FILE="$index" git add -A -- . || { rm -f "$index"; return 1; }
    printf '%s\n' "$index"
}

gitleaks_config_hash() {
    local config=.gitleaks.toml
    if [ -f "$config" ]; then
        sha256sum "$config" | cut -d ' ' -f 1
    else
        printf 'builtin\n'
    fi
}

gitleaks_deep_key_v1() {
    local refs_hash version config_hash
    refs_hash=$({
        git for-each-ref --format='%(refname) %(objectname)' refs/heads refs/tags refs/remotes
        git rev-parse HEAD 2>/dev/null || true
    } | LC_ALL=C sort -u | sha256sum | cut -d ' ' -f 1) || return 1
    version=$(gitleaks version 2>/dev/null | tr -d '\r\n') || return 1
    config_hash=$(gitleaks_config_hash) || return 1
    printf '%s\n' "$refs_hash:$version:$config_hash" | sha256sum | cut -d ' ' -f 1
}

gitleaks_deep_key() {
    declare -F _substrate_engine_delegate >/dev/null 2>&1 || { gitleaks_deep_key_v1; return; }
    _substrate_engine_delegate gitleaks-deep-key gitleaks_deep_key_v1 gitleaks-deep-key --
}
