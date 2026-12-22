#!/usr/bin/env bash
# Executes plan acceptance oracles (".pi/plans/*.md"). Every checked [x] item
# must still pass — a failure there is a regression and fails the audit. On
# plans in state "committed", every item must pass. Pending [ ] items on an
# active plan report status without failing: they are open work, not lies.
# Usage: audit.sh [plan.md ...]
set -uo pipefail

# vendored at <repo>/.substrate/audit.sh — parent dir is the repo root, so a
# subdirectory invocation cannot silently green-audit an empty plans dir
audit_dir="$(dirname "${BASH_SOURCE[0]}")"
REPO_ROOT="$(cd "$audit_dir/.." && pwd)"
PLANS_DIR="$REPO_ROOT/.pi/plans"
source "$audit_dir/status.sh" || exit 2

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

{ IFS= read -r kit_version < "$audit_dir/VERSION"; } 2>/dev/null || kit_version=""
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

declare -A slot_of diagnosed
suite_diagnostics=0
[ "${SUBSTRATE_AUDIT_SUITE_DIAGNOSTICS:-}" = 1 ] && suite_diagnostics=1
slots=0
running=0
launch() {
    local cmd="$1" slot="$slots"
    slot_of["$cmd"]=$slot
    slots=$((slots + 1))
    : >"$results/$slot.out"
    (
        wd=$(mktemp -d) || { echo 2 >"$results/$slot.rc"; exit 0; }
        cp -R "$REPO_ROOT/." "$wd/" 2>/dev/null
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

audit_git() (
    local -a git_vars
    mapfile -t git_vars < <(git rev-parse --local-env-vars)
    unset "${git_vars[@]}"
    GIT_NO_LAZY_FETCH=1 git -C "$REPO_ROOT" "$@"
)

audit_trial() (
    local revision="$1" cmd="$2" scratch rc
    scratch=$(mktemp -d /tmp/substrate-audit.XXXXXXXXXX) || { printf 'unavailable (scratch setup)'; exit; }
    trap 'rm -rf "$scratch"' EXIT
    local -a trial_env=(env -i "PATH=$PATH" "HOME=$scratch/home" "TMPDIR=$scratch/tmp"
        GIT_CONFIG_NOSYSTEM=1 GIT_NO_LAZY_FETCH=1 SUBSTRATE_NO_USER_HARNESS=1)
    if ! {
        mkdir "$scratch/home" "$scratch/tmp" &&
        cd "$scratch" &&
        "${trial_env[@]}" git init -q --template= work &&
        cd work &&
        "${trial_env[@]}" git fetch -q --no-tags --depth=1 --update-shallow "$REPO_ROOT" "$revision" &&
        "${trial_env[@]}" git checkout -q --detach FETCH_HEAD
    } >/dev/null 2>&1; then
        printf 'unavailable (checkout failed)'
        exit
    fi
    if ! "${trial_env[@]}" bash -n -c "$cmd" >/dev/null 2>&1; then
        printf 'unavailable (invalid shell command)'
        exit
    fi
    "${trial_env[@]}" bash -c "$cmd" >/dev/null 2>&1
    rc=$?
    case "$rc" in
        0) printf 'pass (0)' ;;
        3 | 69 | 126 | 127) printf 'unavailable (%s)' "$rc" ;;
        *) if [ "$rc" -ge 128 ]; then
               printf 'unavailable (%s)' "$rc"
           else
               printf 'fail (%s)' "$rc"
           fi ;;
    esac
)

acceptance_items() {
    local line in_acceptance=0
    while IFS= read -r line || [ -n "$line" ]; do
        case "$line" in
            '## Acceptance'*) in_acceptance=1 ;;
            '## '*) in_acceptance=0 ;;
            '- [ ] '*" :: "* | '- [x] '*" :: "*)
                [ "$in_acceptance" -eq 0 ] || printf '%s\n' "$line"
                ;;
        esac
    done
}

load_comparison_plan() {
    local path head_text parent_text parent_entry item claim
    head_items=()
    have_head_items=0
    parent_pending=()
    parent_checked=()
    parent_plan_status="$parent_status"
    [ -n "$audit_head" ] || return
    path=$(realpath --relative-to="$REPO_ROOT" -- "$1") || return
    [[ "$path" != ../* ]] || return
    head_text=$(audit_git show "$audit_head:$path" 2>/dev/null) || return
    while IFS= read -r item; do
        if [[ "$item" == '- [x] '* ]]; then
            head_items["$item"]=1
            have_head_items=1
        fi
    done < <(acceptance_items <<< "$head_text")
    [ "$have_head_items" -eq 1 ] && [ "$parent_status" = available ] || return
    if ! parent_entry=$(audit_git ls-tree "$audit_parent" -- ":(literal)$path" 2>/dev/null); then
        parent_plan_status=unavailable
        return
    fi
    if [ -z "$parent_entry" ]; then
        parent_plan_status=absent
        return
    fi
    if ! parent_text=$(audit_git show "$audit_parent:$path" 2>/dev/null); then
        parent_plan_status=unavailable
        return
    fi
    while IFS= read -r item; do
        claim=${item:6}
        claim=${claim%% :: *}
        [ -n "$claim" ] || continue
        if [[ "$item" == '- [x] '* ]]; then
            parent_checked["$claim"]=1
        else
            parent_pending["$claim"]=1
        fi
    done < <(acceptance_items <<< "$parent_text")
}

report_comparison() {
    local line="$1" claim="$2" cmd="$3" remote="$4" slot="$5"
    local parent_result head_result verdict
    [ -n "$claim" ] && [ -n "${head_items[$line]+set}" ] || return
    [ -z "${parent_checked[$claim]+set}" ] || return
    if [ -n "${parent_pending[$claim]+set}" ]; then
        if [ "$remote" -eq 1 ]; then
            printf '       oracle evidence: parent and HEAD not run (remote oracle)\n'
            return
        fi
        if [ -z "${trial_parent[$slot]+set}" ]; then
            trial_parent[$slot]=$(audit_trial "$audit_parent" "$cmd")
            trial_head[$slot]=$(audit_trial "$audit_head" "$cmd")
        fi
        parent_result=${trial_parent[$slot]}
        head_result=${trial_head[$slot]}
        case "$parent_result:$head_result" in
            'fail ('*':pass (0)') verdict='shown to detect the change' ;;
            *unavailable*) verdict='comparison unavailable' ;;
            *) verdict='not shown to detect the change' ;;
        esac
        printf '       oracle evidence: parent %s; HEAD %s — %s\n' "$parent_result" "$head_result" "$verdict"
    fi
}

declare -A head_items parent_pending parent_checked trial_parent trial_head
audit_head=
audit_parent=
parent_status=unavailable
if [ "$kit_major" -ge 1 ] && audit_prefix=$(audit_git rev-parse --show-prefix 2>/dev/null) && [ -z "$audit_prefix" ]; then
    audit_head=$(audit_git rev-parse --verify HEAD 2>/dev/null)
    if [ -n "$audit_head" ]; then
        if commit=$(audit_git cat-file commit "$audit_head" 2>/dev/null); then
            audit_parent=$(awk 'NF == 0 { exit } /^parent / { print $2; exit }' <<< "$commit")
            if [ -z "$audit_parent" ]; then
                parent_status=absent
            elif audit_git cat-file -e "$audit_parent^{commit}" 2>/dev/null; then
                parent_status=available
            fi
        fi
    fi
fi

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
    [ "$kit_major" -lt 1 ] || load_comparison_plan "$plan"
    if [ "$kit_major" -ge 1 ] && [ "$have_head_items" -eq 1 ] && [ "$parent_plan_status" != available ]; then
        printf '  oracle evidence: parent comparison %s; no trials run\n' "$parent_plan_status"
    fi
    active=()
    while IFS= read -r line || { [ "$kit_major" -ge 1 ] && [ -n "$line" ]; }; do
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
        if [ "$suite_diagnostics" -eq 1 ] && [ "$cmd_rc" -ne 0 ] && [ "$cmd" = 'bash test/run.sh' ] && [ -z "${diagnosed[$slot]+set}" ]; then
            diagnosed[$slot]=1
            printf '  suite diagnostics: %s (rc=%s)\n' "$cmd" "$cmd_rc"
            awk 'NR == FNR { if (/^failed suites: /) last = FNR; next }
                !start && /^\[FAIL\] / { print; next }
                !start && /^--- output of failing suites ---$/ { start = FNR }
                start && (!last || FNR <= last) { print }' "$results/$slot.out" "$results/$slot.out" \
                | while IFS= read -r ol; do printf '       | %s\n' "$ol"; done
        fi
        if [ "$cmd_rc" -eq 0 ]; then
            printf '  '
            success "$claim"
            pass=$((pass + 1))
            [ "$box" = " " ] && printf '       ^ passing but unchecked — check the box\n'
        elif unverifiable_exit "$cmd_rc" "$remote"; then
            printf '  [--] %s — UNVERIFIABLE (no credentials/offline)\n' "$claim"
            unverifiable=$((unverifiable + 1))
            [ "$cmd_rc" -ne 3 ] || printf '       ^ kit 1.0 fails a checked claim that exits 3: mark the item "remote:" and exit %s when the forge is out of reach\n' "$REMOTE_UNAVAILABLE"
            if [ "$kit_major" -ge 1 ] && [ -n "$out" ]; then
                tail -5 <<< "$out" | while IFS= read -r ol; do printf '       > %s\n' "$ol"; done
            fi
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
        if [ "$kit_major" -ge 1 ] && [ "$box" = x ]; then
            report_comparison "$line" "$claim" "$cmd" "$remote" "$slot"
        fi
    done
    wait 2>/dev/null
    running=0
    printf '  audit: %d passing, %d pending, %d regressed, %d unverifiable, %d delegated\n' "$pass" "$pending" "$regressed" "$unverifiable" "$delegated"
    [ "$regressed" -eq 0 ] || overall_rc=1
done
exit "$overall_rc"
