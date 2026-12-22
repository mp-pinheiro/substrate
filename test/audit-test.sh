#!/usr/bin/env bash
# Negative battery for the audit runner: a checked claim whose verify command
# fails must fail the audit; a committed plan with any failing item must fail;
# an active plan with pending items must not.
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
mkdir -p "$T/.pi/plans" "$T/.substrate"
cp "$KIT_ROOT/core/"{audit.sh,status.sh} "$T/.substrate/"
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
grep -Fxq '  [ok] local thing' <<< "$out" || fail "redirected passing status changed: $out"
tty_out=$(cd "$T" && env -u NO_COLOR script -qec '.substrate/audit.sh' /dev/null) || fail "interactive audit failed"
[[ $tty_out == *$'  \033[0;32m[ok]\033[0m local thing'* ]] || fail "interactive audit did not use the green status prefix"
tty_out=$(cd "$T" && NO_COLOR=1 script -qec '.substrate/audit.sh' /dev/null) || fail "NO_COLOR audit failed"
[[ $tty_out != *$'\033['* && $tty_out == *'  [ok] local thing'* ]] || fail "audit ignored NO_COLOR"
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

mkdir -p "$T/test"
cat > "$T/test/run.sh" <<'EOF'
echo run >> "$AUDIT_RUNS"
printf '[ok]   passing-test       10 ms\n[FAIL] first-test         20 ms  (rc=1)\n[FAIL] second-test        30 ms  (rc=1)\n'
printf '\n--- output of failing suites ---\n\n===== first-test\nfirst-test FAIL: named assertion\n'
printf '%s\n' '--- output of failing suites ---' 'failed suites: nested-test' 'battery: 1 suite(s), 1 failed, 1 ms wall'
for i in $(seq 1 30); do printf 'first-test stack %d\n' "$i"; done
printf '\n===== second-test\nsecond-test FAIL: other assertion\n\nfailed suites: first-test second-test\n'
printf '\nbattery: 3 suite(s), 2 failed, 60 ms wall\n'
exit 1
EOF
for name in shared-a shared-b; do
    printf '%s\n' 'state: committed' '## Acceptance' '- [x] battery green :: bash test/run.sh' > "$T/.pi/plans/$name.md"
done
: > "$AUDIT_RUNS"
default_out=$(env -u SUBSTRATE_AUDIT_SUITE_DIAGNOSTICS "$T/.substrate/audit.sh" 2>&1) && fail "a failing battery passed the audit: $default_out"
grep -q 'suite diagnostics\|^       | ' <<< "$default_out" && fail "default audit printed suite diagnostics: $default_out"
[ "$(grep -c '^       > ' <<< "$default_out")" -eq 10 ] || fail "default audit changed its five-line excerpt: $default_out"
: > "$AUDIT_RUNS"
out=$(SUBSTRATE_AUDIT_SUITE_DIAGNOSTICS=1 "$T/.substrate/audit.sh" 2>&1) && fail "diagnostics masked a failing battery: $out"
[ "$(wc -l < "$AUDIT_RUNS")" -eq 1 ] || fail "a diagnosed battery ran more than once: $out"
[ "$(grep -c '\[XX\] battery green — REGRESSION' <<< "$out")" -eq 2 ] || fail "diagnostics changed the regressions: $out"
[ "$(grep -c '^  suite diagnostics: bash test/run.sh (rc=1)$' <<< "$out")" -eq 1 ] || fail "diagnostics not printed once per slot: $out"
grep -Fxq '       | failed suites: first-test second-test' <<< "$out" || fail "diagnostics omitted the failing suite names: $out"
grep -Fxq '       | first-test FAIL: named assertion' <<< "$out" || fail "diagnostics omitted the first named assertion: $out"
grep -Fxq '       | second-test FAIL: other assertion' <<< "$out" || fail "diagnostics omitted the second suite: $out"
grep -Fxq '       | first-test stack 30' <<< "$out" || fail "nested battery output ended the diagnostics: $out"
grep -Fxq '       | failed suites: nested-test' <<< "$out" || fail "diagnostics dropped nested suite output: $out"
grep -Fq 'passing-test' <<< "$out" && fail "diagnostics reported a passing suite: $out"
grep -Fq 'battery: 3 suite(s)' <<< "$(grep '^       | ' <<< "$out")" && fail "diagnostics repeated the battery summary: $out"
[ "$(sed -n '/suite diagnostics/=' <<< "$out")" -lt "$(sed -n '/\[XX\] battery green/{=;q}' <<< "$out")" ] || fail "diagnostics followed claim reporting: $out"
rm -r "$T/test"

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

export HOME="$T/home" GIT_CONFIG_NOSYSTEM=1
unset GITHUB_RUN_ID
mkdir -p "$HOME" "$T/repo/.pi/plans"
cp -R "$T/.substrate" "$T/repo/" || fail "copy audit script into fixture"
cd "$T/repo" || fail "enter evidence fixture"
git init -q --template= || fail "init evidence fixture"
git config user.name substrate
git config user.email substrate@localhost
printf '1.0.0\n' > .substrate/VERSION
cat > .pi/plans/evidence.md <<'EOF'
state: active

## Acceptance
- [ ] vacuous :: true
- [ ] detects :: if [ ! -f expected ]; then touch parent-wrote "$HOME/parent-wrote"; git config audit.parent touched; fi; test -f expected
- [ ] missing verifier :: bash verifier.sh
- [ ] missing interpreter :: bash -c 'exec ./needs-interpreter'
- [ ] remote :: remote: printf '%s\n' run >> "$AUDIT_RUNS"
- [x] already checked :: test -z "$(git status --porcelain -- expected)"
- [ ] working copy only :: test -z "$(git status --porcelain -- expected)"
- [ ] checked but regressed :: test ! -f dirty
EOF
printf '%s' '- [ ] final item :: test -f expected' >> .pi/plans/evidence.md
printf '#!/interpreter/that/does/not/exist\n' > needs-interpreter
chmod +x needs-interpreter
git add .pi .substrate needs-interpreter
git commit -qm parent || fail "commit evidence parent"
parent=$(git rev-parse HEAD)
out=$(.substrate/audit.sh 2>&1) || fail "root revision audit: $out"
rm -f "$HOME/parent-wrote"
grep -Fq 'parent comparison absent; no trials run' <<< "$out" || fail "root revision mislabeled: $out"

sed -i '/^- \[ \] working copy only/!s/^- \[ \]/- [x]/' .pi/plans/evidence.md
printf 'exit 0\n' > verifier.sh
printf '#!/usr/bin/env bash\nexit 0\n' > needs-interpreter
touch expected
git add .pi expected verifier.sh needs-interpreter
git commit -qm head || fail "commit evidence HEAD"
sed -i 's/^- \[ \] working copy only/- [x] working copy only/' .pi/plans/evidence.md
: > "$AUDIT_RUNS"
before=$(git status --porcelain)
out=$(.substrate/audit.sh 2>&1) || fail "advisory comparison changed normal verdict: $out"
grep -Fq 'parent pass (0); HEAD pass (0) — not shown to detect the change' <<< "$out" || fail "vacuous oracle: $out"
grep -Fq 'parent fail (1); HEAD pass (0) — shown to detect the change' <<< "$out" || fail "firing oracle: $out"
grep -Fq 'parent fail (1); HEAD pass (0) — shown to detect the change' < <(grep -A1 -Fx '  [ok] final item' <<< "$out") \
    || fail "unterminated checked item not compared: $out"
grep -Fq 'parent unavailable (127); HEAD pass (0) — comparison unavailable' <<< "$out" || fail "missing verifier: $out"
grep -Eq 'parent unavailable \((126|127)\); HEAD pass \(0\) — comparison unavailable' <<< "$out" || fail "missing interpreter: $out"
grep -Fq 'parent and HEAD not run (remote oracle)' <<< "$out" || fail "remote trial was not explicitly skipped: $out"
[ "$(grep -c 'oracle evidence:' <<< "$out")" -eq 7 ] || fail "compared a claim that did not newly become checked: $out"
[ "$(wc -l < "$AUDIT_RUNS")" -eq 1 ] || fail "ran remote oracle again for evidence"
[ ! -e parent-wrote ] && [ ! -e "$HOME/parent-wrote" ] || fail "parent oracle escaped its scratch directory"
git config --local --get audit.parent >/dev/null && fail "parent touched original Git config"
[ "$(git status --porcelain)" = "$before" ] || fail "parent run dirtied the working tree"

touch dirty
out=$(.substrate/audit.sh 2>&1) && fail "passing HEAD evidence masked a regression: $out"
grep -Fq 'checked but regressed — REGRESSION' <<< "$out" || fail "working-copy regression misplaced: $out"
rm dirty

git clone -q --depth=1 "file://$T/repo" "$T/shallow" || fail "shallow fixture"
out=$("$T/shallow/.substrate/audit.sh" 2>&1) || fail "missing parent changed audit status: $out"
grep -Fq 'parent comparison unavailable; no trials run' <<< "$out" || fail "shallow commit mislabeled: $out"
[ "$(git rev-parse HEAD^)" = "$parent" ] || fail "audit changed repository history"
git clone -q --depth=2 "file://$T/repo" "$T/shallow-two" || fail "depth-two fixture"
out=$("$T/shallow-two/.substrate/audit.sh" 2>&1) || fail "depth-two audit: $out"
grep -Fq 'parent fail (1); HEAD pass (0) — shown to detect the change' <<< "$out" || fail "failed to run the available shallow parent: $out"

printf '0.4.7\n' > .substrate/VERSION
out=$(.substrate/audit.sh 2>&1) || fail "0.x audit changed its verdict: $out"
grep -Fq 'oracle evidence:' <<< "$out" && fail "0.x kit ran comparison evidence: $out"
grep -Fxq '  [ok] final item' <<< "$out" && fail "0.x kit changed parsing of an unterminated item: $out"
printf 'audit-test: parent and HEAD evidence is isolated and advisory\n'
