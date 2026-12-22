#!/usr/bin/env bash
# Negative-test battery in a sandbox copy of the repo. The gate is only
# trustworthy if it demonstrably goes red when attacked and hard-exits when
# its own machinery is corrupted — green-on-empty is the failure mode this
# file exists to make impossible.
set -uo pipefail

SUBSTRATE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SUBSTRATE_DIR/.." && pwd)"
cd "$REPO_ROOT" || exit 2
source "$SUBSTRATE_DIR/status.sh"

PASS=0
FAIL=0
ok()   { success "selftest: $*"; PASS=$((PASS + 1)); }
bad()  { status_line 31 XX "selftest: $*"; FAIL=$((FAIL + 1)); }
note() { info "selftest: $*"; }

if [ -d .jj ]; then
    listing_cmd=(jj file list -T 'path ++ "\0"')
else
    listing_cmd=(git ls-files -z)
fi

SANDBOX=$(mktemp -d)
trap 'rm -rf "$SANDBOX"' EXIT

inventory="$SANDBOX/.inventory"
"${listing_cmd[@]}" > "$inventory" || { echo "inventory failed"; exit 2; }

LIST="$SANDBOX/.filelist"
: > "$LIST"
while IFS= read -r -d '' f; do
    [ -f "$f" ] || continue
    cp --parents -- "$f" "$SANDBOX/"
    printf '%s\n' "$f" >> "$LIST"
done < "$inventory"
cp -R .substrate "$SANDBOX/.substrate"
[ -f substrate.json ] && cp substrate.json "$SANDBOX/"
[ -f substrate-baseline.json ] && cp substrate-baseline.json "$SANDBOX/"

cd "$SANDBOX" || exit 2
sandbox_history='no .git'
strict_claims=false
if [[ -f .substrate/VERSION && $(<.substrate/VERSION) =~ ^0*[1-9][0-9]*([.]|$) ]]; then
    strict_claims=true
fi
if "$strict_claims"; then
    if [ -f .substrate/checks.d/65-python-dependency-lock.sh ] || [ -f .substrate/checks.d/76-typescript-dependency-lock.sh ]; then
        git init -q --template= && git -c core.hooksPath=/dev/null add -f -A \
            && SUBSTRATE_DEPENDENCY_BASE=$(git write-tree) \
            || { bad "cannot snapshot the sandbox dependency comparison base"; exit 2; }
        export SUBSTRATE_DEPENDENCY_BASE
        sandbox_history='synthetic comparison tree only'
    fi
fi
while IFS= read -r -d '' lockfile; do
    dir=$(dirname "$lockfile")
    if command -v bun >/dev/null 2>&1; then
        note "sandbox: bun install --frozen-lockfile in $dir"
        (cd "$dir" && bun install --frozen-lockfile >/dev/null 2>&1) || note "sandbox: bun install failed in $dir"
    fi
done < <(find . -name 'bun.lock' -print0)
export SUBSTRATE_FILE_LIST="$LIST"

jq '.checks.disabled += ["50-gitleaks.sh"] | .checks.disabled |= unique' substrate.json > substrate.json.tmp \
    && mv substrate.json.tmp substrate.json
note "sandbox: 50-gitleaks.sh disabled ($sandbox_history)"

GATE="substrate-engine gate"

out=$($GATE 2>&1)
rc=$?
if [ "$rc" -eq 0 ]; then
    ok "steady state green"
else
    printf '%s\n' "$out"
    bad "steady state expected green, got rc=$rc"
fi

all_ran=1
for chk in .substrate/checks.d/*.sh; do
    name=$(basename "$chk")
    if ! grep -qF "$name" <<< "$out"; then
        bad "check $name left no trace in gate output — silent self-disable"
        all_ran=0
    fi
done
[ "$all_ran" -eq 1 ] && ok "every check reported (no silent self-disable)"

mapfile -t other_checks < <($GATE --list-checks | sed -n 's/^\[[a-z]*\] //p' | grep -vxF 10-comments.sh)
[ "${#other_checks[@]}" -gt 0 ] || { bad "gate listed no checks besides 10-comments.sh"; exit 2; }
jq '.checks.disabled += $ARGS.positional | .checks.disabled |= unique' substrate.json \
    --args "${other_checks[@]}" > substrate.json.tmp && mv substrate.json.tmp substrate.json \
    || { bad "cannot narrow the sandbox to the comment check"; exit 2; }
note "sandbox: slop probes run 10-comments.sh only (the steady-state gate ran every check)"

for pjson in .substrate/profiles/*/profile.json; do
    [ -f "$pjson" ] || continue
    pname=$(jq -r '.name' "$pjson")
    if "$strict_claims" && ! jq -e '(.claims // {}) | all(.[]; .mode == "ast" or .mode == "line" or .mode == "exempt" or .mode == "owned")' \
        "$pjson" >/dev/null; then
        bad "profile $pname has an invalid claim mode"
        continue
    fi
    if "$strict_claims" && ! jq -e '(.claims // {}) | any(.[]; .mode == "ast" or .mode == "line")' "$pjson" >/dev/null; then
        note "profile $pname claims no scannable files — slop injection n/a"
        continue
    fi
    fixtures=$(jq -r '(.slop_fixtures // [])[]' "$pjson")
    if [ -z "$fixtures" ]; then
        if "$strict_claims" || jq -e '(.claims // {}) | any(.[]; .mode != "exempt")' "$pjson" >/dev/null; then
            bad "profile $pname claims scannable files but has no slop_fixtures — cannot prove the comment gate bites"
        else
            note "profile $pname claims no scannable files — slop injection n/a"
        fi
        continue
    fi
    while IFS= read -r fixture_rel; do
        [ -n "$fixture_rel" ] || continue
        fixture="$(dirname "$pjson")/$fixture_rel"
        target="substrate-selftest-$(basename "${fixture%.txt}")"
        cp "$fixture" "$target"
        printf '%s\n' "$target" >> "$LIST"
        out=$($GATE 2>&1)
        rc=$?
        if [ "$rc" -ne 0 ] && grep -qE "^$target:[0-9]+: (narration|restates-code|prose-block|todo-chatter|banner|step-numbering|authored-comment):" <<< "$out"; then
            ok "profile $pname: injected $(basename "$fixture") went red, named at the original path"
        else
            printf '%s\n' "$out"
            bad "profile $pname: injected $(basename "$fixture") rc=$rc (want red with a finding at $target)"
        fi
        rm -f "$target"
        grep -vF "$target" "$LIST" > "$LIST.tmp" && mv "$LIST.tmp" "$LIST"
    done <<< "$fixtures"
done

if jq -e '[to_entries[] | select(.value | type == "object")] | any(.value.mode == "ast")' .substrate/langmap.json >/dev/null; then
    SHIM=$(mktemp -d)
    printf '#!/usr/bin/env bash\nexit 1\n' > "$SHIM/ast-grep"
    printf '#!/usr/bin/env bash\nexit 1\n' > "$SHIM/bunx"
    chmod +x "$SHIM/ast-grep" "$SHIM/bunx"
    out=$(PATH="$SHIM:$PATH" $GATE 2>&1)
    rc=$?
    if [ "$rc" -ne 0 ] && grep -q "cannot pass blind" <<< "$out"; then
        ok "broken detector tool goes red (cannot pass blind)"
    else
        printf '%s\n' "$out"
        bad "broken detector tool rc=$rc (want red with 'cannot pass blind')"
    fi
    rm -rf "$SHIM"
else
    note "no ast-mode claims — detector-break case skipped"
fi

had_baseline=0
[ -f substrate-baseline.json ] && { had_baseline=1; cp substrate-baseline.json baseline.bak; }
echo 'garbage' > substrate-baseline.json
$GATE >/dev/null 2>&1
rc=$?
if [ "$rc" -eq 12 ]; then
    ok "corrupt baseline hard-exits (rc=12)"
else
    bad "corrupt baseline rc=$rc (want 12)"
fi
if [ "$had_baseline" -eq 1 ]; then mv baseline.bak substrate-baseline.json; else rm -f substrate-baseline.json; fi

cp .substrate/langmap.json langmap.bak
echo 'garbage' > .substrate/langmap.json
$GATE >/dev/null 2>&1
rc=$?
if [ "$rc" -eq 12 ]; then
    ok "corrupt langmap hard-exits (rc=12)"
else
    bad "corrupt langmap rc=$rc (want 12)"
fi
mv langmap.bak .substrate/langmap.json

printf '\nselftest: %d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
