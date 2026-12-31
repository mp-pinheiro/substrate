#!/usr/bin/env bash
# Battery runner: selects suites, runs them concurrently, reports per-suite wall time.
# Usage: test/run.sh [--only a,b,...] [--jobs N] [--list]
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$KIT_ROOT" || exit 2
# suites vendor from the checkout under test, by definition
export SUBSTRATE_VENDOR_FROM_WORKTREE=1
export SUBSTRATE_NO_USER_HARNESS=1
unset GITHUB_EVENT_NAME GITHUB_EVENT_PATH
shared_results=${SUBSTRATE_SUITE_RESULTS:-}
unset SUBSTRATE_SUITE_RESULTS

# Explicit, never a glob: test/ also holds capture-*.sh, which REWRITE frozen vectors.
SUITES=(
    ab-hooks-test ab-stop-test ast-grep-checks-test baseline-floor-test baseline-merge-test baseline-test battery-path-test bootstrap-test bunx-lock-test
    changed-scan-test check-isolation-test
    checkout-receipts-test checkpoint-test claims-table-test claude-checkouts-test comment-colon-test commit-forms-test contract-drift-test doctor-attestation-test
    comment-debt-test completion-test
    duplication-report-test engine-rollback-test forge-run-state-test gate-empty-checks-test gitleaks-deep-test gitleaks-scope-test
    golden-ledger-test
    golden-vectors-test governed-scan-test import-linter-packaging-test init-idempotent-test kit-embed-test long-file-lists-test maintenance-test
    marker-scope-test
    omp-checkouts-test
    parity-test
    path-exceptions-test profile-workspace-test ratchet-tolerance-test receipt-cross-engine-test receipt-test release-bump-test
    read-note-test
    release-lane-test
    slop-gate-base-test slop-gate-hooks-test
    unread-files-test upgrade-preview-test upgrade-test verifier-policy-test
    release-notes-test release-wait-gate-test restructure-test toolchain-parity-test transaction-ab-test vcs-hooks-test vendor-drift-test
    advisory-reports-test author-policy-test blocked-outcome-test checkpoint-interrupt-test checkpoint-scope-test dependency-lock-test
    docs-extras-test docs-scan-test governance-asks-test owned-claim-test user-harness-test
    vendor-source-test
    workspace-test default-branch-test
    write-refusal-test
    config-slop-parity-test extract-parity-test prose-parity-test
)

KEEP_GITLEAKS=" gitleaks-deep-test gitleaks-scope-test golden-vectors-test claims-table-test baseline-test "

only=""
jobs=$(nproc 2>/dev/null || printf '4')
while [ "$#" -gt 0 ]; do
    case "$1" in
        --only) only="$2"; shift 2 ;;
        --only=*) only="${1#--only=}"; shift ;;
        --jobs) jobs="$2"; shift 2 ;;
        --jobs=*) jobs="${1#--jobs=}"; shift ;;
        --list) printf '%s\n' "${SUITES[@]}"; exit 0 ;;
        *) printf 'usage: %s [--only a,b] [--jobs N] [--list]\n' "$0" >&2; exit 2 ;;
    esac
done

selected=()
if [ -n "$only" ]; then
    IFS=, read -r -a want <<< "$only"
    for w in "${want[@]}"; do
        [ -n "$w" ] || continue
        if [ -f "test/$w.sh" ]; then selected+=("$w")
        else printf 'no such suite: %s\n' "$w" >&2; exit 2; fi
    done
else
    selected=("${SUITES[@]}")
fi

run_dir=$(mktemp -d) || exit 2
trap 'rm -rf "$run_dir"' EXIT
mkdir -p "$run_dir/bin" || exit 2
if [ -n "${SUBSTRATE_ENGINE_BIN:-}" ]; then
    candidate=$(realpath -e -- "$SUBSTRATE_ENGINE_BIN") && [ -x "$candidate" ] || exit 2
    ln -s -- "$candidate" "$run_dir/bin/substrate-engine" || exit 2
else
    go build -trimpath -buildvcs=false -ldflags "-X main.version=$(cat VERSION)" -o "$run_dir/bin/substrate-engine" ./cmd/substrate-engine || exit 2
fi
export SUBSTRATE_ENGINE_BIN="$run_dir/bin/substrate-engine"
export PATH="$run_dir/bin:$PATH"

shim="$run_dir/stub-bin"
mkdir -p "$shim" || exit 2
fixture_path=""
IFS=: read -r -a path_parts <<< "$PATH"
for i in "${!path_parts[@]}"; do
    d="${path_parts[$i]}"
    if [ -x "$d/gitleaks" ]; then
        mirror="$run_dir/path-$i"
        mkdir -p "$mirror" || exit 2
        for f in "$d"/*; do
            b=$(basename "$f")
            [ "$b" = gitleaks ] && continue
            [ -x "$f" ] && ln -s "$f" "$mirror/$b"
        done
        d="$mirror"
    fi
    fixture_path="${fixture_path:+$fixture_path:}$d"
done
cat > "$shim/gitleaks" <<'SH'
#!/usr/bin/env bash
if [ "${1:-}" = version ]; then
    printf '8.30.1-test\n'
fi
exit 0
SH
chmod +x "$shim/gitleaks"
fixture_path="$shim:$fixture_path"

run_suite() {
    local s="$1" suite_path="$PATH" t0 t1 rc
    case "$KEEP_GITLEAKS" in *" $s "*) ;; *) suite_path="$fixture_path" ;; esac
    t0=$(date +%s%N)
    env PATH="$suite_path" bash "test/$s.sh" > "$run_dir/$s.out" 2>&1
    rc=$?
    t1=$(date +%s%N)
    printf '%s %s\n' "$rc" $(( (t1 - t0) / 1000000 )) > "$run_dir/$s.rc"
}

run_suite_once() {
    local s="$1" lock
    exec {lock}> "$shared_results/$s.lock" && flock "$lock" || return
    if [ ! -s "$shared_results/$s.rc" ]; then
        run_suite "$s" {lock}>&-
        cp -- "$run_dir/$s.out" "$shared_results/$s.out" && cp -- "$run_dir/$s.rc" "$shared_results/$s.rc"
        return
    fi
    cp -- "$shared_results/$s.out" "$run_dir/$s.out" && cp -- "$shared_results/$s.rc" "$run_dir/$s.rc"
}

runner=run_suite
if [ -n "$shared_results" ]; then
    mkdir -p "$shared_results" || exit 2
    runner=run_suite_once
fi

started=$(date +%s%N)
running=0
for s in "${selected[@]}"; do
    "$runner" "$s" &
    running=$((running + 1))
    if [ "$running" -ge "$jobs" ]; then wait -n 2>/dev/null || wait; running=$((running - 1)); fi
done
wait
elapsed=$(( ($(date +%s%N) - started) / 1000000 ))

failed=0
printf '\n'
for s in "${selected[@]}"; do
    read -r rc ms < "$run_dir/$s.rc" 2>/dev/null || { rc=70; ms=0; }
    if [ "$rc" -eq 0 ]; then
        printf '[ok]   %-28s %6d ms\n' "$s" "$ms"
    else
        printf '[FAIL] %-28s %6d ms  (rc=%s)\n' "$s" "$ms" "$rc"
        failed=$((failed + 1))
    fi
done
if [ "$failed" -gt 0 ]; then
    failed_names=()
    printf '\n--- output of failing suites ---\n'
    for s in "${selected[@]}"; do
        read -r rc _ < "$run_dir/$s.rc" 2>/dev/null || rc=70
        [ "$rc" -eq 0 ] && continue
        failed_names+=("$s")
        printf '\n===== %s\n' "$s"
        lines=$(wc -l < "$run_dir/$s.out")
        if [ "${SUBSTRATE_AUDIT_SUITE_DIAGNOSTICS:-}" != 1 ]; then
            tail -25 "$run_dir/$s.out"
        elif [ "$lines" -le 50 ]; then
            cat "$run_dir/$s.out"
        else
            head -25 "$run_dir/$s.out"
            printf '... %d lines omitted ...\n' $((lines - 50))
            tail -25 "$run_dir/$s.out"
        fi
    done
    [ "${SUBSTRATE_AUDIT_SUITE_DIAGNOSTICS:-}" != 1 ] || printf '\nfailed suites: %s\n' "${failed_names[*]}"
fi
printf '\nbattery: %s suite(s), %s failed, %d ms wall\n' "${#selected[@]}" "$failed" "$elapsed"
[ "$failed" -eq 0 ]
