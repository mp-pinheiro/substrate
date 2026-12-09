#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
scratch_suite marker-scope-test shell,python
printf '0.4.7\n' > .substrate/VERSION
mkdir src
for name in narrated keepers; do cp "$KIT_ROOT/test/lib/marker-scope/$name.txt" "src/$name.sh"; done
cp "$KIT_ROOT/test/lib/marker-scope/review.txt" test_review.py
jq '.unscanned += ["test_review.py"]' substrate.json > "$T/config"
cp "$T/config" substrate.json
git add -A || fail 'stage fixtures'
export SUBSTRATE_FILE_LIST="$T/files"
printf '%s\n' src/{keepers,narrated}.sh > "$T/files"
out=$(substrate-engine gate --update-baseline 2>&1) || fail "0.x gate: $out"
jq -e '.metrics["comments:src/narrated.sh"] == 0' substrate-baseline.json >/dev/null || fail '0.x rejected a foreign marker'
out=$(substrate-engine hook changed-files-scan </dev/null 2>&1) || fail "0.x scan: $out"
report=$("$KIT_ROOT/bin/substrate" report) || fail '0.x report'
[[ "$report" != *'Suppression markers'* ]] || fail '1.x report appeared at 0.x'
printf '1.0.0\n' > .substrate/VERSION
out=$(substrate-engine hook changed-files-scan </dev/null 2>&1) && fail 'the 0.x pass memo hid a 1.x finding'
[[ "$out" == *'src/narrated.sh:3: restates-code'* ]] || fail "1.x scan: $out"
out=$(substrate-engine gate 2>&1) && fail '1.x gate accepted cross-rule narration'
for n in 3 4; do [[ "$out" == *"src/narrated.sh:$n: restates-code"* ]] || fail "1.x gate line $n: $out"; done
[[ "$out" != *'A rare keeper'* ]] || fail '1.x gate suggested adding a marker'
out=$(substrate-engine hook comment-ratchet src/keepers.sh 2>&1) || fail "1.x keepers: $out"
out=$(substrate-engine hook comment-ratchet src/narrated.sh 2>&1) && fail 'the 1.x hook accepted narration'
[[ "$out" != *'A rare, genuinely'* ]] || fail '1.x hook suggested adding a marker'
report=$("$KIT_ROOT/bin/substrate" report) || fail '1.x report'
[[ "$report" == *'Unused markers:'*"\`src/keepers.sh:7\` \`gate:allow-comment\`"* ]] || fail "unused marker missing: $report"
[[ "$report" != *"\`src/keepers.sh:5\`"* ]] || fail "a necessary keeper appeared unused: $report"
[[ "$report" == *"| \`gate:allow-skip\` | 2 | 1 |"* && "$report" == *"\`test_review.py:6\` \`gate:allow-skip\`"* ]] || fail "skip marker usage: $report"
[[ "$report" == *"| \`gate:allow-direct-install\` | 2 | not checked |"* ]] || fail "foreign marker reported as checked: $report"
printf 'marker-scope-test: 0.x decisions, 1.x findings, keeper and unused marker verified\n'
