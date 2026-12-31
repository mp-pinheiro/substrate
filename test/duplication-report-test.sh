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

tree="$T/build/tree"
segment=$(printf 'd%.0s' {1..250})
deep=$(printf "$segment/%.0s" {1..8})
mkdir -p "$tree/$deep" "$tree/skipped" "$T/spy" "$T/direct"
cd "$tree" || fail "long list fixture"
body=$(for line in {1..12}; do printf 'export function shared%s(a, b) { return a * %s + b; }\n' "$line" "$line"; done)
for i in {1..270}; do printf 'export const only%s = %s;\n' "$i" "$i" > "${deep}f$i.js"; done
for i in 1 2 3; do printf '%s\nexport const tail%s = %s;\n' "$body" "$i" "$i" > "${deep}dup$i.js"; done
printf '%s\n' "$body" > skipped/copy.js
for i in {1..9}; do printf 'export function own%s(a, b, c) { return a - %s + b * c; }\n' "$i" "$i"; done > ./-dash.js
printf '{"duplication":{"min_tokens":35}}\n' > "$T/long-config.json"
printf '{".js":{"mode":"ast","ast_lang":"javascript","profile":"typescript"}}\n' > "$T/long-langmap.json"
find . -name '*.js' | sed 's|^\./||' > "$T/long-inventory"
detector=$(type -P jscpd) || fail "jscpd 5.0.14 must be installed"
cat > "$T/spy/jscpd" <<SH
#!/usr/bin/env bash
case " \$* " in *' --config '*) : > "$T/read-a-list" ;; esac
exec "$detector" "\$@"
SH
chmod +x "$T/spy/jscpd"
mapfile -t files < <(sed 's|^-|./-|' "$T/long-inventory")

long_list_matches_arguments() {
    local name="$1" out want
    printf '%s\n' "$2" > .jscpd.json
    rm -f "$T/read-a-list"
    : > "$T/long-metrics"
    out=$(PATH="$T/spy:$PATH" SUBSTRATE_DIR="$KIT_ROOT/core" CONFIG="$T/long-config.json" LANGMAP="$T/long-langmap.json" \
        INVENTORY="$T/long-inventory" METRICS="$T/long-metrics" bash "$KIT_ROOT/core/checks.d/20-duplication.sh" 2>&1) \
        || fail "$name: a long file list failed the duplication check: $out"
    [ -e "$T/read-a-list" ] || fail "$name: the fixture's file list was short enough to pass as arguments"
    "$detector" --min-tokens 35 --reporters json --output "$T/direct" "${files[@]}" >/dev/null 2>&1 \
        || fail "$name: jscpd refused the fixture"
    want=$(jq '.statistics.total.percentage' "$T/direct/jscpd-report.json")
    [ "$(jq 'select(.name == "dup_pct").value' "$T/long-metrics")" = "$want" ] \
        || fail "$name: a long file list recorded $(cat "$T/long-metrics"), want $want as with arguments"
    awk -v pct="$want" 'BEGIN { exit !(pct > 0) }' || fail "$name: the long list fixture has no duplicates"
}
long_list_matches_arguments 'relative globs' '{"ignore":["**/build/**","skipped/**"],"minLines":4}'
root=$(pwd -P)
long_list_matches_arguments 'absolute pattern' "{\"absolute\":true,\"pattern\":\"$root/ddd*/**\",\"minLines\":4}"
long_list_matches_arguments 'absolute ignore' "{\"absolute\":true,\"ignore\":[\"$root/skipped/**\"],\"minLines\":4}"

printf 'duplication-report-test: empty scan records 0, report without a percentage is red, long lists match arguments\n'
