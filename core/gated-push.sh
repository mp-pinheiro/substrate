#!/usr/bin/env bash
# jj push alias target: validate an exact receipt or run the gate, then pass
# the caller's arguments through to jj git push. Invocation remains explicit.
set -uo pipefail

SUBSTRATE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SUBSTRATE_DIR/.." && pwd)"
cd "$REPO_ROOT" || exit 2
source "$SUBSTRATE_DIR/receipt-lib.sh"

push_jj() {
    local wrapper
    if substrate_kit_major_at_least_one \
        && jq -e '.codeowners_authors != null and .codeowners_authors != false' substrate.json >/dev/null; then
        SUBSTRATE_JJ_AUTHOR_GIT=$(jj config get git.executable-path) || exit 2
        SUBSTRATE_JJ_AUTHOR_ROOT=$REPO_ROOT
        export SUBSTRATE_JJ_AUTHOR_GIT SUBSTRATE_JJ_AUTHOR_ROOT
        wrapper=$(jq -cn --arg path "$SUBSTRATE_DIR/jj-author-git.sh" '$path') || exit 2
        exec jj git push "$@" --config "git.executable-path=$wrapper"
    fi
    exec jj git push "$@"
}

if ! "$SUBSTRATE_DIR/push-gate.sh"; then
    exit 2
fi
if [ "$#" -gt 0 ]; then
    push_jj "$@"
fi

receipt_path=$(gate_receipt_path) || { printf 'push blocked: cannot locate checkpoint receipt\n' >&2; exit 2; }
[ -f "$receipt_path" ] || { printf 'push blocked: no reusable checkpoint receipt\n' >&2; exit 2; }
commit=$(jq -r '.commit // empty' "$receipt_path" 2>/dev/null) || commit=""
bookmark=$(jq -r '.publicationBookmark // empty' "$receipt_path" 2>/dev/null) || bookmark=""
if [ -z "$commit" ]; then
    printf 'push blocked: receipt has no checkpoint commit\n' >&2
    exit 2
fi
if [ -z "$bookmark" ] && substrate_secondary_checkout; then
    state_dir=$(substrate_checkout_state_dir) || state_dir=""
    bookmark=$(jq -r '.bookmark // empty' "$state_dir/checkout.json" 2>/dev/null) || bookmark=""
    if [ -z "$bookmark" ]; then
        printf 'push blocked: this checkout has no recorded publication bookmark; run: substrate workspace bookmark <bookmark>\n' >&2
        exit 2
    fi
fi
if [ -n "$bookmark" ]; then
    actual=$(jj log -r "$bookmark" --no-graph -T commit_id 2>/dev/null) || actual=""
    if [ "$actual" != "$commit" ]; then
        printf 'push blocked: receipt bookmark %s no longer points to %s\n' "$bookmark" "$commit" >&2
        if substrate_kit_major_at_least_one; then
            if [[ "$bookmark" == -* ]]; then
                printf 'Run jj bookmark set -r %q --allow-backwards -- %q to publish this checkpoint.\n' "$commit" "$bookmark" >&2
            else
                printf 'Run jj bookmark set %q -r %q --allow-backwards to publish this checkpoint.\n' "$bookmark" "$commit" >&2
            fi
        fi
        exit 2
    fi
else
    candidates_file=$(mktemp) || { printf 'push blocked: cannot infer publication bookmark\n' >&2; exit 2; }
    while IFS=$'\t' read -r name kind rev; do
        [ "$kind" = "local" ] && [ "$rev" = "$commit" ] && printf '%s\n' "$name" >> "$candidates_file"
    done < <(jj bookmark list --template 'name ++ "\t" ++ if(self.remote(), "remote", "local") ++ "\t" ++ self.normal_target().commit_id() ++ "\n"' 2>/dev/null)
    mapfile -t candidates < "$candidates_file"
    rm -f "$candidates_file"
    if [ "${#candidates[@]}" -eq 0 ]; then
        printf 'push blocked: receipt has no publication bookmark and no local bookmark at %s\n' "$commit" >&2
        exit 2
    fi
    if [ "${#candidates[@]}" -gt 1 ]; then
        preferred=()
        for candidate in "${candidates[@]}"; do
            case "$candidate" in
                main|master) preferred+=("$candidate") ;;
            esac
        done
        if [ "${#preferred[@]}" -eq 1 ]; then
            candidates=("${preferred[0]}")
        fi
    fi
    if [ "${#candidates[@]}" -gt 1 ]; then
        printf 'push blocked: receipt bookmark is ambiguous at %s: %s\n' "$commit" "${candidates[*]}" >&2
        exit 2
    fi
    bookmark=${candidates[0]}
fi
push_jj --bookmark "$bookmark"
