#!/usr/bin/env bash
# Reuse an exact-state green receipt or run the deterministic gate before push.
set -uo pipefail

SUBSTRATE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SUBSTRATE_DIR/.." && pwd)"
cd "$REPO_ROOT" || exit 2
# shellcheck source=./receipt-lib.sh
source "$SUBSTRATE_DIR/receipt-lib.sh"
source "$SUBSTRATE_DIR/status.sh"

kit_v1=false
if substrate_kit_major_at_least_one; then
    kit_v1=true
    unset SUBSTRATE_DEPENDENCY_BASE SUBSTRATE_DEPENDENCY_TREE SUBSTRATE_CHECKPOINT_CANDIDATE SUBSTRATE_CHECKPOINT_PATHS SUBSTRATE_SLOP_SOURCE_ROOT SUBSTRATE_MAINTENANCE_CANDIDATE SUBSTRATE_FILE_LIST GITHUB_EVENT_NAME GITHUB_EVENT_PATH
    if [ "$#" -gt 0 ]; then
        author_policy=$(jq -c '.codeowners_authors // false' substrate.json) || exit 2
        if [[ $author_policy != false ]]; then
            "${SUBSTRATE_ENGINE_BIN:-substrate-engine}" author-policy push "$@" || exit 2
        fi
    fi
fi

push_receipt_matches() {
    if "$kit_v1"; then
        substrate-engine receipt matches >/dev/null 2>&1
        return
    fi
    gate_receipt_matches \
        || (substrate-engine receipt matches) >/dev/null 2>&1 \
        || { ! substrate_secondary_checkout && (substrate-engine maintenance receipt-matches) >/dev/null 2>&1; }
}

record_push_receipt() {
    if "$kit_v1"; then
        substrate-engine receipt write push "$@"
    else
        write_gate_receipt push "$@"
    fi
}

if push_receipt_matches; then
    success "push gate: exact-state receipt accepted"
    exit 0
fi
if ! substrate-engine gate; then
    printf 'push blocked: fix the failing gate checks first\n' >&2
    exit 2
fi
vcs=$(current_gate_vcs) || vcs=git
commit=$(current_gate_revision) || { printf 'push blocked: cannot resolve the checked revision\n' >&2; exit 2; }
if receipt=$(record_push_receipt "$commit" "$vcs"); then
    if [ "$(jq -r '.reusable' <<< "$receipt")" = true ]; then
        success "push gate: green receipt recorded"
    else
        warn "push gate: green, but this state is not reusable; this push may proceed" >&2
    fi
else
    warn "push gate: green, but receipt recording failed; this push may proceed" >&2
fi
exit 0
