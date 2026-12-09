#!/usr/bin/env bash
set -uo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.." || exit 2

poll_limit=36
poll_delay=5
case "${1:-}" in
    '') ;;
    --single-poll) poll_limit=1; poll_delay=0 ;;
    *) printf 'usage: report-e2e.sh [--single-poll]\n' >&2; exit 2 ;;
esac

forge() { bash core/forge.sh "$@"; }
forge open-issue substrate-report >/dev/null
rc=$?
if [ "$rc" -eq 3 ]; then
    # CI alone does not prove a forge runner — agent harnesses also export
    # CI=true; only a runner injects GITHUB_REPOSITORY, needed to dispatch.
    if [ -n "${CI:-}" ] && [ -n "${GITHUB_REPOSITORY:-}" ]; then
        printf 'report-e2e: no usable token on the forge runner — cannot verify the queue\n' >&2
        exit 1
    fi
    printf 'report-e2e: unverifiable — no forge token and no runner repository\n' >&2
    exit 69
elif [ "$rc" -ne 0 ]; then
    printf 'report-e2e: open-issue lookup failed\n' >&2
    exit 1
fi
IFS= read -r audit_id < /proc/sys/kernel/random/uuid || exit 1
forge report-dispatch "${GITHUB_REF_NAME:-main}" "$audit_id" || exit 1
printf 'report-e2e: dispatched report audit %s\n' "$audit_id"

marker="<!-- substrate-report-audit: $audit_id -->"
issue_json=""
state=unknown
id=-
status=-
url=-
for ((poll = 0; poll < poll_limit; poll++)); do
    sleep "$poll_delay"
    if ! run=$(forge report-run "$audit_id"); then
        state=unknown
        continue
    fi
    IFS=$'\t' read -r state id status url <<< "$run"
    [ "$state" != failed ] || break
    [ "$state" = success ] || continue
    n=$(forge open-issue substrate-report) || continue
    [ -n "$n" ] || continue
    candidate=$(forge issue-json "$n") || continue
    body=$(jq -er '.body | strings' <<< "$candidate") || continue
    if grep -Fqx -- "$marker" <<< "$body"; then
        issue_json=$candidate
        break
    fi
done
printf 'report-e2e: audit %s run %s %s (%s) %s\n' "$audit_id" "$id" "$state" "$status" "$url"
[ "$state" != waiting ] || {
    printf 'report-e2e: unverifiable — the correlated run has not started\n' >&2
    exit 69
}
[ -n "$issue_json" ] || {
    printf 'report-e2e: no queue issue update attributable to the dispatched report\n' >&2
    exit 1
}

title=$(jq -r '.title' <<< "$issue_json")
body=$(jq -r '.body' <<< "$issue_json")
if [ -n "${CI:-}" ]; then
    first_line=${body%%$'\n'*}
    [ "$first_line" = "# Substrate maintenance report" ] \
        || { printf 'report-e2e: issue body is not rendered Markdown\n' >&2; exit 1; }
    [ "$title" = "Substrate maintenance report: cleanup candidates" ] \
        || { printf 'report-e2e: issue title stale (%s)\n' "$title" >&2; exit 1; }
    grep -q '^# Substrate maintenance report$' <<< "$body" \
        || { printf 'report-e2e: issue body heading missing\n' >&2; exit 1; }
    grep -q '^## Duplicate code$' <<< "$body" \
        || { printf 'report-e2e: issue body sections missing\n' >&2; exit 1; }
    if grep -q 'Status: not scanned' <<< "$body"; then
        printf 'report-e2e: issue contains an unscanned section\n' >&2
        exit 1
    fi
    if grep -Eq 'creating virtual environment|installing vulture' <<< "$body"; then
        printf 'report-e2e: issue contains pipx setup noise\n' >&2
        exit 1
    fi
fi
printf 'report-e2e: queue issue verified for report run %s\n' "$id"
