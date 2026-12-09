#!/usr/bin/env bash
# Negative battery for the audit runner: a checked claim whose verify command
# fails must fail the audit; a committed plan with any failing item must fail;
# an active plan with pending items must not.
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
mkdir -p "$T/.pi/plans" "$T/.substrate"
cp "$KIT_ROOT/core/audit.sh" "$T/.substrate/audit.sh"
chmod +x "$T/.substrate/audit.sh"

fail() { printf 'audit-test FAIL: %s\n' "$1" >&2; exit 1; }

cat > "$T/.pi/plans/regressed.md" <<'EOF'
# Plan: regression case
state: active
## Acceptance
- [x] locked claim that broke :: false
EOF
"$T/.substrate/audit.sh" >/dev/null 2>&1 && fail "regressed [x] claim did not fail the audit"
rm "$T/.pi/plans/regressed.md"

cat > "$T/.pi/plans/committed.md" <<'EOF'
# Plan: committed case
state: committed
## Acceptance
- [x] holds :: true
- [x] broke :: false
EOF
"$T/.substrate/audit.sh" >/dev/null 2>&1 && fail "committed plan with failing item did not fail the audit"
rm "$T/.pi/plans/committed.md"

cat > "$T/.pi/plans/pending.md" <<'EOF'
# Plan: pending case
state: active
## Acceptance
- [x] holds :: true
- [ ] open work :: false
EOF
"$T/.substrate/audit.sh" >/dev/null 2>&1 || fail "active plan with pending item wrongly failed the audit"
rm "$T/.pi/plans/pending.md"

cat > "$T/.pi/plans/offline.md" <<'EOF'
# Plan: unverifiable case
state: committed
## Acceptance
- [x] local thing :: true
- [x] remote thing :: exit 3
EOF
out=$("$T/.substrate/audit.sh" 2>&1)
rc=$?
[ "$rc" -eq 0 ] || fail "unverifiable oracle failed the audit (rc=$rc): $out"
grep -q '\[--\] remote thing — UNVERIFIABLE' <<< "$out" || fail "unverifiable item not marked [--]: $out"
grep -q '1 unverifiable' <<< "$out" || fail "unverifiable count missing from summary: $out"
rm "$T/.pi/plans/offline.md"

cat > "$T/.pi/plans/mixed.md" <<'EOF'
# Plan: unverifiable does not mask regression
state: committed
## Acceptance
- [x] remote thing :: exit 3
- [x] broke :: false
EOF
"$T/.substrate/audit.sh" >/dev/null 2>&1 && fail "regression masked by unverifiable sibling"

rm "$T/.pi/plans/mixed.md"

export AUDIT_RUNS="$T/runs"
for name in shared-a shared-b; do
    printf '%s\n' 'state: committed' '## Acceptance' '- [x] shared claim :: echo run >> "$AUDIT_RUNS"' > "$T/.pi/plans/$name.md"
done
out=$("$T/.substrate/audit.sh" 2>&1) || fail "shared oracle failed the audit: $out"
[ "$(grep -c '\[ok\] shared claim' <<< "$out")" -eq 2 ] || fail "shared oracle not reported for both plans: $out"
[ "$(wc -l < "$AUDIT_RUNS")" -eq 1 ] || fail "an oracle listed by two plans must run once per audit"

printf 'audit-test: 6 cases green\n'
rm "$T/.pi/plans/shared-a.md" "$T/.pi/plans/shared-b.md"

plan_case() {
    printf '%s\n' 'state: committed' '## Acceptance' "$@" > "$T/.pi/plans/case.md"
    out=$("$T/.substrate/audit.sh" 2>&1)
}

plan_case '- [x] forge thing :: remote: exit 69' || fail "an unreachable remote item failed the audit: $out"
grep -q '\[--\] forge thing .* UNVERIFIABLE' <<< "$out" || fail "an unreachable remote item was not marked unverifiable: $out"

plan_case '- [x] local thing :: exit 69' && fail "exit 69 on an item not marked remote passed the audit: $out"
grep -q '\[XX\] local thing' <<< "$out" || fail "exit 69 without the remote mark was not a regression: $out"

plan_case '- [x] legacy thing :: exit 3' || fail "a 0.x kit failed the audit on exit 3: $out"
grep -q 'kit 1.0 fails a checked claim that exits 3' <<< "$out" || fail "a 0.x kit did not announce the exit 3 change: $out"

printf '1.0.0\n' > "$T/.substrate/VERSION"
export KIT_GATE_LIB="$KIT_ROOT/core/gate-lib.sh"
plan_case '- [x] broken detector :: bash -c '\''source "$KIT_GATE_LIB"; die_infra "detector broke"'\''' \
    && fail "a 1.x kit passed a committed plan whose oracle calls die_infra: $out"
grep -q '\[XX\] broken detector' <<< "$out" || fail "die_infra was not reported as a regression: $out"

plan_case '- [x] forge thing :: remote: exit 69' || fail "a 1.x kit failed the audit on an unreachable remote item: $out"
grep -q '1 unverifiable' <<< "$out" || fail "a 1.x kit did not count the unreachable remote item: $out"

plan_case '- [x] forge thing :: remote: exit 3' && fail "a 1.x kit accepted exit 3 on a remote item: $out"
plan_case '- [x] local thing :: exit 69' && fail "a 1.x kit accepted exit 69 without the remote mark: $out"
rm "$T/.substrate/VERSION" "$T/.pi/plans/case.md"

printf 'audit-test: 13 cases green\n'
