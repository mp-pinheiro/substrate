#!/usr/bin/env bash
set -uo pipefail

if [ -n "${BATTERY_PATH_FAIL:-}" ]; then
    for i in $(seq 1 60); do printf 'battery-path-test line %d\n' "$i"; done
    exit 1
fi
if [ -n "${BATTERY_PATH_PROBE:-}" ]; then
    [[ $(type -P substrate-engine) -ef ${SUBSTRATE_ENGINE_BIN:?} ]] || exit 1
    { command -v substrate-engine || echo; command -v battery-path-tool || echo; } > "$BATTERY_PATH_PROBE"
    exit 0
fi

fail() { printf 'battery-path-test FAIL: %s\n' "$1" >&2; exit 1; }

cd "$(dirname "${BASH_SOURCE[0]}")/.." || fail "kit root"
T=$(mktemp -d) || fail "scratch dir"
trap 'rm -rf "$T"' EXIT
mkdir -p "$T/ahead" "$T/installed" || fail "scratch layout"
for stub in "$T/installed/gitleaks" "$T/installed/substrate-engine" "$T/installed/battery-path-tool" "$T/ahead/battery-path-tool"; do
    printf '#!/usr/bin/env bash\nexit 0\n' > "$stub"
    chmod +x "$stub"
done

PATH="$T/ahead:$T/installed:$PATH" BATTERY_PATH_PROBE="$T/resolved" \
    bash test/run.sh --only battery-path-test > "$T/run.out" 2>&1 \
    || fail "the probe run failed: $(cat "$T/run.out")"
mapfile -t resolved < "$T/resolved"
[ "${resolved[0]:-}" != "$T/installed/substrate-engine" ] && [ -n "${resolved[0]:-}" ] \
    || fail "suites resolved the installed engine ahead of the test candidate"
[ "${resolved[1]:-}" = "$T/ahead/battery-path-tool" ] \
    || fail "suites resolved a tool to '${resolved[1]:-}', behind the gitleaks directory that follows it on PATH"

BATTERY_PATH_FAIL=1 SUBSTRATE_AUDIT_SUITE_DIAGNOSTICS='' bash test/run.sh --only battery-path-test > "$T/plain.out" 2>&1 \
    && fail "a failing suite passed the battery: $(cat "$T/plain.out")"
grep -q '^failed suites:' "$T/plain.out" && fail "default battery output gained the diagnostic footer: $(cat "$T/plain.out")"
[ "$(tail -3 "$T/plain.out" | head -1)" = 'battery-path-test line 60' ] \
    || fail "default battery tail no longer ends with the failing suite output: $(cat "$T/plain.out")"
BATTERY_PATH_FAIL=1 SUBSTRATE_AUDIT_SUITE_DIAGNOSTICS=1 bash test/run.sh --only battery-path-test > "$T/fail.out" 2>&1 \
    && fail "a failing suite passed the battery: $(cat "$T/fail.out")"
grep -Fxq 'failed suites: battery-path-test' "$T/fail.out" || fail "failing suite names missing: $(cat "$T/fail.out")"
grep -Fxq 'battery-path-test line 25' "$T/fail.out" && grep -Fxq 'battery-path-test line 36' "$T/fail.out" \
    && grep -Fxq '... 10 lines omitted ...' "$T/fail.out" || fail "failing suite head and tail missing: $(cat "$T/fail.out")"
grep -Fxq 'battery-path-test line 26' "$T/fail.out" && fail "failing suite output was not bounded: $(cat "$T/fail.out")"
[ "$(sed -n '/^failed suites:/=' "$T/fail.out")" -lt "$(sed -n '/^battery:/=' "$T/fail.out")" ] \
    || fail "failing suite names followed the summary: $(cat "$T/fail.out")"

printf 'battery-path-test: suites resolve the checkout engine and keep PATH order around a gitleaks directory\n'
