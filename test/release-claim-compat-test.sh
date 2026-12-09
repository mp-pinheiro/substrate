#!/usr/bin/env bash
set -euo pipefail

kit=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
released=${1:?released distribution and repo required}
current=${2:?candidate distribution and repo required}
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
reference="$released/bin/substrate-engine"
strict="$current/bin/substrate-engine"
legacy="$work/compat-engine"
(cd "$kit" && go build -trimpath -buildvcs=false -ldflags '-X main.version=0.4.7+module' -o "$legacy" ./cmd/substrate-engine)
[[ $("$reference" version) == 0.4.7+release && $("$legacy" version) == 0.4.7+module && $("$strict" version) == 1.* ]]
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_ENGINE_SELECTED SUBSTRATE_ENGINE_BIN SUBSTRATE_CLAIMS_OUT SUBSTRATE_METRICS_OUT
export SUBSTRATE_FILE_LIST="$work/inventory" LC_ALL=C

fixture() {
    local root=$1 vendor=$2
    mkdir -p "$root/.substrate/checks.d"
    cp "$vendor"/{VERSION,vendor.json,engine.json,gate-lib.sh} "$root/.substrate/"
    if [[ -f $vendor/status.sh ]]; then cp "$vendor/status.sh" "$root/.substrate/"; fi
    cp -R "$vendor/profiles" "$root/.substrate/"
    cp "$vendor/checks.d/45-contract-drift.sh" "$root/.substrate/checks.d/"
    printf '%s\n' '{"profiles":["base"],"budgets":{"max_file_lines":2}}' > "$root/substrate.json"
    printf 'value: 1\n' > "$root/source.yml"
}
fixture "$work/old" "$released/repo/.substrate"
fixture "$work/modern" "$current/repo/.substrate"
[[ $(<"$work/old/.substrate/VERSION") == 0.4.7 && $(<"$work/modern/.substrate/VERSION") == 1.* ]]
jq -e '.source == "release" and .version == "0.4.7"' "$work/old/.substrate/vendor.json" >/dev/null

compare() {
    local want=$1 name=$2 bin label rc
    for label in reference candidate; do
        bin=$reference
        if [[ $label == candidate ]]; then bin=$legacy; fi
        rc=0
        SUBSTRATE_CLAIMS_OUT="$work/$label.claims" SUBSTRATE_METRICS_OUT="$work/$label.metrics" "$bin" gate > "$work/$label.log" 2>&1 || rc=$?
        if [[ $rc != "$want" ]]; then cat "$work/$label.log" >&2; return 1; fi
        jq -s 'sort_by(.name)' "$work/$label.metrics" > "$work/$label.sorted"
    done
    cmp "$work/reference.claims" "$work/candidate.claims"
    diff -u "$work/reference.sorted" "$work/candidate.sorted"
    printf 'release-claim-compat: %s matched on both engines (exit %s, identical claims and metrics)\n' "$name" "$want"
}

cd "$work/old"
printf 'source.yml\n' > "$SUBSTRATE_FILE_LIST"
for kind in extension shebang; do
    jq -n --arg kind "$kind" '{".yml":{mode:"line",profile:"base",markers:["#"]}} +
        (if $kind == "extension" then {".unused":{mode:"custom",profile:"base"}} else
         {__shebang__:[{match:["not-used"],entry:{mode:"custom",profile:"base"}}]} end)' > .substrate/langmap.json
    compare 0 "unused $kind claim"
    cp .substrate/langmap.json "$work/modern/.substrate/langmap.json"
    rc=0
    (cd "$work/modern" && "$strict" gate) > "$work/strict.log" 2>&1 || rc=$?
    if [[ $rc != 3 ]] || ! grep -Fq 'invalid claim mode "custom"' "$work/strict.log"; then cat "$work/strict.log" >&2; exit 1; fi
done

printf 'first\nsecond\nthird\n' > data.legacy
cp data.legacy doc.note
printf '#!/usr/bin/env custom-source\nfirst\nsecond\n' > tool
printf '%s\n' data.legacy doc.note tool > "$SUBSTRATE_FILE_LIST"
printf '%s\n' '{".legacy":{"mode":"custom","profile":"base","markers":["#"],"owner":{"team":"legacy"}},".note":{"mode":"owned","profile":"base","markers":["#"]},"__shebang__":[{"match":["custom-source"],"entry":{"mode":"custom","profile":"base","markers":["#"]}}]}' > .substrate/langmap.json
compare 0 'used legacy modes'
jq -e 'any(.[]; .name == "oversized_files" and .value == 3)' "$work/candidate.sorted" >/dev/null
"$reference" gate --update-baseline > "$work/baseline.log" 2>&1 || { cat "$work/baseline.log" >&2; exit 1; }
for path in data.legacy doc.note tool; do printf '# now we check the result\n' >> "$path"; done
compare 1 'new comment findings in legacy sources'
for path in data.legacy doc.note tool; do
    grep -Fq "$path:4:" "$work/reference.log" && grep -Fq "$path:4:" "$work/candidate.log" || { cat "$work/reference.log" "$work/candidate.log" >&2; exit 1; }
done
printf 'release-claim-compat: 1.x rejected both unused modes; 0.4.7 kept used custom and owned spellings under the source ratchets\n'
