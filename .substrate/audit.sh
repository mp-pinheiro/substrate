#!/usr/bin/env bash
# Executes plan acceptance oracles (".pi/plans/*.md"). Every checked [x] item
# must still pass — a failure there is a regression and fails the audit. On
# plans in state "committed", every item must pass. Pending [ ] items on an
# active plan report status without failing: they are open work, not lies.
# Usage: audit.sh [plan.md ...]
set -uo pipefail

# vendored at <repo>/.substrate/audit.sh — parent dir is the repo root, so a
# subdirectory invocation cannot silently green-audit an empty plans dir
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PLANS_DIR="$REPO_ROOT/.pi/plans"

plans=("$@")
if [ ${#plans[@]} -eq 0 ]; then
    [ -d "$PLANS_DIR" ] || { printf 'audit: no %s — nothing to verify\n' ".pi/plans"; exit 0; }
    while IFS= read -r f; do plans+=("$f"); done < <(find "$PLANS_DIR" -maxdepth 1 -name '*.md' | sort)
fi
[ ${#plans[@]} -gt 0 ] || { printf 'audit: no plans found\n'; exit 0; }

delegate_matrix=0
[ -n "${GITHUB_RUN_ID:-}" ] && delegate_matrix=1
max_jobs=${SUBSTRATE_AUDIT_JOBS:-$(nproc 2>/dev/null || echo 4)}
[ "$max_jobs" -lt 1 ] && max_jobs=1
unset SUBSTRATE_VENDOR_FROM_WORKTREE
results=$(mktemp -d) || exit 2
trap 'rm -rf "$results"' EXIT

{ IFS= read -r kit_version < "$(dirname "${BASH_SOURCE[0]}")/VERSION"; } 2>/dev/null || kit_version=""
kit_major="${kit_version%%.*}"
case "$kit_major" in
    '' | *[!0-9]*) kit_major=0 ;;
esac
REMOTE_UNAVAILABLE=69

unverifiable_exit() {
    if [ "$1" -eq "$REMOTE_UNAVAILABLE" ] && [ "$2" -eq 1 ]; then
        return 0
    fi
    [ "$1" -eq 3 ] && [ "$kit_major" -lt 1 ]
}

declare -A slot_of
slots=0
running=0
launch() {
    local cmd="$1" slot="$slots"
    slot_of["$cmd"]=$slot
    slots=$((slots + 1))
    : >"$results/$slot.out"
    (
        wd=$(mktemp -d) || { echo 2 >"$results/$slot.rc"; exit 0; }
        cp -r "$REPO_ROOT/." "$wd/" 2>/dev/null
        cd "$wd" && bash -c "$cmd" >"$results/$slot.out" 2>&1
        rc=$?
        cd / && rm -rf "$wd"
        echo "$rc" >"$results/$slot.rc"
    ) &
    running=$((running + 1))
    if [ "$running" -ge "$max_jobs" ]; then
        wait -n 2>/dev/null || true
        running=$((running - 1))
    fi
}

overall_rc=0
for plan in "${plans[@]}"; do
    [ -f "$plan" ] || { printf 'audit: %s: no such plan\n' "$plan" >&2; overall_rc=1; continue; }
    state=$(grep -m1 '^state: ' "$plan" | cut -d' ' -f2)
    case "$state" in
        superseded | abandoned)
            printf '=== %s (%s) — skipped\n' "$plan" "$state"
            continue
            ;;
        active | committed | draft) ;;
        *)
            printf 'audit: %s: missing or invalid "state:" line\n' "$plan" >&2
            overall_rc=1
            continue
            ;;
    esac

    printf '=== %s (%s)\n' "$plan" "$state"
    pass=0 pending=0 regressed=0 unverifiable=0 delegated=0 in_acceptance=0
    active=()
    while IFS= read -r line; do
        case "$line" in
            '## Acceptance'*) in_acceptance=1; continue ;;
            '## '*) in_acceptance=0; continue ;;
        esac
        [ "$in_acceptance" -eq 1 ] || continue
        case "$line" in
            '- ['*']'*' :: '*) ;;
            *) continue ;;
        esac
        rest="${line:6}"
        cmd="${rest#* :: }"
        cmd="${cmd#remote: }"
        if [ "$delegate_matrix" -eq 1 ] && [[ "$cmd" == *"test/matrix.sh"* ]]; then
            printf '  [~~] %s — DELEGATED (profile-matrix CI)\n' "${rest%% :: *}"
            delegated=$((delegated + 1))
        else
            active+=("$line")
            [ -n "${slot_of[$cmd]+set}" ] || launch "$cmd"
        fi
    done < "$plan"

    for ((i = 0; i < ${#active[@]}; i++)); do
        line="${active[$i]}"
        box="${line:3:1}"
        rest="${line:6}"
        claim="${rest%% :: *}"
        cmd="${rest#* :: }"
        remote=0
        case "$cmd" in
            'remote: '*)
                remote=1
                cmd="${cmd#remote: }"
                ;;
        esac
        slot="${slot_of[$cmd]}"
        while [ ! -s "$results/$slot.rc" ]; do sleep 0.1; done
        cmd_rc=$(cat "$results/$slot.rc")
        out=$(cat "$results/$slot.out")
        if [ "$cmd_rc" -eq 0 ]; then
            printf '  [ok] %s\n' "$claim"
            pass=$((pass + 1))
            [ "$box" = " " ] && printf '       ^ passing but unchecked — check the box\n'
        elif unverifiable_exit "$cmd_rc" "$remote"; then
            printf '  [--] %s — UNVERIFIABLE (no credentials/offline)\n' "$claim"
            unverifiable=$((unverifiable + 1))
            [ "$cmd_rc" -ne 3 ] || printf '       ^ kit 1.0 fails a checked claim that exits 3: mark the item "remote:" and exit %s when the forge is out of reach\n' "$REMOTE_UNAVAILABLE"
        else
            if [ "$box" = "x" ] || [ "$state" = "committed" ]; then
                printf '  [XX] %s — REGRESSION (checked claim no longer holds)\n' "$claim"
                printf '       verify: %s\n' "$cmd"
                [ -n "$out" ] && printf '%s\n' "$out" | tail -5 | while IFS= read -r ol; do printf '       > %s\n' "$ol"; done
                regressed=$((regressed + 1))
            else
                printf '  [..] %s — pending\n' "$claim"
                pending=$((pending + 1))
            fi
        fi
    done
    wait 2>/dev/null
    running=0
    printf '  audit: %d passing, %d pending, %d regressed, %d unverifiable, %d delegated\n' "$pass" "$pending" "$regressed" "$unverifiable" "$delegated"
    [ "$regressed" -eq 0 ] || overall_rc=1
done
exit "$overall_rc"
