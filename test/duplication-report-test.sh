#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
scratch_suite duplication-report-test shell

printf '#!/usr/bin/env bash\nset -euo pipefail\nprintf "%%s\\n" ready\n' > unique.sh
chmod +x unique.sh
git add -A
git commit -qm 'chore: initialize' || fail "fixture commit failed"

out=$(substrate-engine gate --update-baseline 2>&1) || fail "a scan with no duplicates failed: $out"
jq -e '.metrics.dup_pct == 0' substrate-baseline.json >/dev/null \
    || fail "a scan with no duplicates did not record dup_pct 0: $(jq -c .metrics substrate-baseline.json)"

mkdir -p "$T/stub"
cat > "$T/stub/jscpd" <<'SH'
#!/usr/bin/env bash
if [ "${1:-}" = --version ]; then
    printf '5.0.14\n'
    exit 0
fi
while [ "$#" -gt 0 ]; do
    if [ "$1" = --output ]; then
        printf '{}\n' > "$2/jscpd-report.json"
        exit 0
    fi
    shift
done
exit 0
SH
chmod +x "$T/stub/jscpd"

if out=$(PATH="$T/stub:$PATH" substrate-engine gate 2>&1); then
    fail "a jscpd report without a percentage passed the gate: $out"
fi
grep -q 'cannot pass blind' <<< "$out" || fail "the gate did not report the blind duplication scan: $out"
grep -q '20-duplication.sh' <<< "$out" || fail "the failure did not name 20-duplication.sh: $out"
jq -e '.metrics.dup_pct == 0' substrate-baseline.json >/dev/null \
    || fail "the blind scan moved the dup_pct ceiling: $(jq -c .metrics substrate-baseline.json)"

printf 'duplication-report-test: empty scan records 0, report without a percentage is red\n'
