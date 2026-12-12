#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin advisory-reports-test
command -v ast-grep >/dev/null || fail 'ast-grep must be installed; this test does not install tools'
version=$(jscpd --version) || fail 'jscpd 5.0.14 must be installed; this test does not install tools'
[[ "$version" == *'5.0.14'* ]] || fail "expected jscpd 5.0.14, got $version"
cache=$(go env GOCACHE)
mkdir -p "$T/home" "$T/repo/.substrate/checks.d"
export HOME="$T/home" GOCACHE="$cache" GOPROXY=off GOTOOLCHAIN=local
export SUBSTRATE_ENGINE_BIN="$T/substrate-engine" SUBSTRATE_NO_USER_HARNESS=1 SUBSTRATE_ENGINE_SELECTED=1
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$SUBSTRATE_ENGINE_BIN" ./cmd/substrate-engine)
cd "$T/repo"
git init -q -b main
git config user.name substrate
git config user.email substrate@localhost
cp "$KIT_ROOT/core/"{report.sh,gate-lib.sh,status.sh} .substrate/
cp "$KIT_ROOT/core/checks.d/20-duplication.sh" .substrate/checks.d/
for profile in base go typescript; do
    mkdir -p ".substrate/profiles/$profile"
    cp "$KIT_ROOT/profiles/$profile/profile.json" ".substrate/profiles/$profile/"
done
printf '1.0.0\n' > .substrate/VERSION
printf '{"source":"worktree","version":"1.0.0"}\n' > .substrate/vendor.json
"$SUBSTRATE_ENGINE_BIN" pin emit > .substrate/engine.json
cat > .substrate/langmap.json <<'JSON'
{".go":{"mode":"ast","ast_lang":"go","profile":"go"},".ts":{"mode":"ast","ast_lang":"typescript","profile":"typescript"}}
JSON
cat > substrate.json <<'JSON'
{"version":1,"profiles":["base","go","typescript"],"inventory":"git","scopes":{"ignored/":{"profiles":["typescript"]}},"budgets":{"max_file_lines":200}}
JSON
mkdir ignored
cat > calculation.go <<'GO'
package sample

func estimate(left, right int) int {
    if left > 0 && right > 0 { return 1 }
    return 0
}
GO
cp calculation.go ignored/scoped.go
printf 'calculation.go filter=advisorytest\n' > .gitattributes
printf 'calculation.go\n' > "$T/gate-files"
git add .
git commit -qm initial
export SUBSTRATE_FILE_LIST="$T/gate-files"
if ! out=$("$SUBSTRATE_ENGINE_BIN" gate --update-baseline 2>&1); then
    fail "initial gate: $out"
fi
printf '/substrate-baseline.json\n' >> .git/info/exclude
sed 's/if left > 0 \&\& right > 0 { return 1 }/if left > 0 { if right > 0 { return 1 } }/' calculation.go > "$T/complex.go"
[ "$(wc -l < calculation.go)" = "$(wc -l < "$T/complex.go")" ] || fail 'complexity control changed line count'
cp "$T/complex.go" calculation.go
cp "$T/complex.go" ignored/scoped.go
git config filter.advisorytest.clean "touch '$T/filter-ran' && cat"
out=$("$SUBSTRATE_ENGINE_BIN" advisory complexity)
[[ ! -e "$T/filter-ran" ]] || fail 'complexity ran the repository content filter'
git config --unset filter.advisorytest.clean
[[ "$out" == *'estimate'*'calculation.go:3'*'| 2 | 3 | +1 |'* ]] || fail "equal-line complexity delta missing: $out"
[[ "$out" != *'ignored/scoped.go'* ]] || fail 'scope-disallowed file appeared'
cat >> calculation.go <<'GO'

func firstHelper(raw int) string {
    value := clean(raw, 1)
    adjusted := combine(value, 2)
    threshold := validate(adjusted, 3)
    return publish(threshold, true)
}

func editedHelper(raw int) string {
    incoming := clean(raw, 1)
    transformed := combine(incoming, 2)
    inspect(transformed)
    limit := validate(transformed, 3)
    return publish(limit, true)
}

func differentHelper(raw int) string {
    incoming := prepare(raw, 1)
    transformed := disallow(incoming, 2)
    limit := discard(transformed, 3)
    return revert(limit, false)
}

func sumBreakdown(input int) int {
    normalized := (input + 10) * 3
    doubled := normalized * input
    combined := doubled + normalized
    return combined*(input+2) + normalized
}

func subtractBreakdown(input int) int {
    normalized := (input + 10) * 3
    doubled := normalized * input
    combined := doubled - normalized
    return combined*(input+2) + normalized
}
GO
out=$("$SUBSTRATE_ENGINE_BIN" advisory near-miss)
[[ "$out" == *'2 candidate pairs'*'firstHelper'*'editedHelper'* && "$out" != *'differentHelper'* ]] || fail "clone controls: $out"
[[ "$out" == *'sumBreakdown'*'subtractBreakdown'* ]] || fail "different-behavior candidate missing: $out"
cat > "$T/cpd-known.json" <<'JSON'
{"statistics":{"total":{"percentage":1.5,"clones":1}},"duplicates":[{"firstFile":{"name":"./calculation.go","start":9,"end":11},"secondFile":{"name":"calculation.go","start":16,"end":18}}]}
JSON
out=$("$SUBSTRATE_ENGINE_BIN" advisory near-miss --jscpd "$T/cpd-known.json")
[[ "$out" == *'2 candidate pairs; 1 already covered; 1 extra.'* && "$out" != *'editedHelper'* ]] || fail "already-covered pair: $out"
if ! out=$("$SUBSTRATE_ENGINE_BIN" gate 2>&1); then
    fail "the advisory changes did not pass the blocking gate: $out"
fi
for kit_version in 1.0.0 01.0.0; do
    printf '%s\n' "$kit_version" > .substrate/VERSION
    out=$(bash .substrate/report.sh)
    [[ "$out" == *'## Duplicate code'*'## Near-miss duplicates'*'2 extra.'*'## Cognitive complexity'*'estimate'* ]] || fail "integrated report on kit $kit_version: $out"
done
printf '1.0.0\n' > .substrate/VERSION
git add calculation.go ignored/scoped.go
git commit -qm 'add nested branches and copy helper'
out=$("$SUBSTRATE_ENGINE_BIN" advisory complexity)
[[ "$out" == *'estimate'*'calculation.go:3'*'| 2 | 3 | +1 |'* ]] || fail "clean checkout missed the last commit: $out"
printf '0.4.7\n' > .substrate/VERSION
for mode in near-miss complexity; do
    out=$("$SUBSTRATE_ENGINE_BIN" advisory "$mode")
    [[ -z "$out" ]] || fail "1.x $mode activated on a 0.x kit: $out"
done
out=$(bash .substrate/report.sh)
[[ "$out" == *'## Duplicate code'* && "$out" != *'## Near-miss duplicates'* && "$out" != *'## Cognitive complexity'* ]] || fail "0.x report changed: $out"
printf 'advisory-reports-test: complexity, near-miss, gate and 0.x compatibility verified\n'
