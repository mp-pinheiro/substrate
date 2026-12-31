#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin long-file-lists-test
ulimit -Ss 8192 || fail "cannot set the stack limit that decides ARG_MAX"

batches() (
    limit=$1
    shift
    source "$KIT_ROOT/core/gate-lib.sh"
    export PATH_ARGUMENT_BYTES=$limit
    paths=("$@")
    record() { printf '<%s>' "$@"; printf '\n'; return "$#"; }
    run_batched paths record
    printf 'rc=%s for %s paths\n' "$?" "${#paths[@]}"
)
want=$'<aa><bb>\n<cc>\n<dddddddd>\n<e>\nrc=2 for 5 paths'
got=$(batches 6 aa bb cc dddddddd e)
[ "$got" = "$want" ] || fail "run_batched split the list as $got, want $want"
got=$(batches 6)
[ "$got" = 'rc=0 for 0 paths' ] || fail "run_batched ran a command for an empty list: $got"

for tool in ast-grep vulture depcruise luacheck; do
    type -P "$tool" >/dev/null || fail "$tool must be installed"
done

mkdir -p "$T/stub"
cat > "$T/stub/flag-bad-names" <<'SH'
#!/usr/bin/env bash
status=0
for argument in "$@"; do
    case "$argument" in
        *bad*) printf '%s:1:1: error: flagged [bugprone-stub]\n' "$argument"; status=1 ;;
    esac
done
exit "$status"
SH
chmod +x "$T/stub/flag-bad-names"
for tool in ruff stylua clang-format clang-tidy sqlfluff shellcheck; do ln -s flag-bad-names "$T/stub/$tool"; done
printf '#!/bin/sh\necho 1\n' > "$T/stub/nproc"
chmod +x "$T/stub/nproc"

segment=$(printf 'd%.0s' {1..250})
deep=$(printf "$segment/%.0s" {1..8})

start_tree() {
    extension=$1
    tree="$T/tree$extension"
    mkdir -p "$tree/$deep"
    cd "$tree" || fail "fixture tree $tree"
    printf '{"unscanned": []}\n' > substrate.json
    local i
    for i in {1..1100}; do printf '%s\n' "$2" > "${deep}file$i$extension"; done
}

list_tree() {
    local entry
    entry=$(jq -c --arg e "$extension" --arg p "$1" '.claims[$e] + {profile: $p}' "$KIT_ROOT/profiles/$1/profile.json")
    find . -type f -name "*$extension" | sed 's|^\./||' | LC_ALL=C sort > "$T/inventory"
    jq -Rr --argjson entry "$entry" '[., $entry.profile, $entry.ast_lang // "", $entry.mode, ($entry | tojson)] | join("\u001f")' \
        "$T/inventory" > "$T/claims"
    [ "$(wc -c < "$T/inventory")" -gt "$(getconf ARG_MAX)" ] || fail "the $extension list fits on one command line"
}

run_check() {
    local path_value="$1" check="$KIT_ROOT/profiles/$2"
    : > "$T/metrics"
    CHECK_OUT=$(env PATH="$path_value" REPO_ROOT="$tree" SUBSTRATE_DIR="$KIT_ROOT/core" CONFIG="$tree/substrate.json" \
        LANGMAP="$T/langmap.json" INVENTORY="$T/inventory" CLAIMS="$T/claims" METRICS="$T/metrics" LC_ALL=C \
        SUBSTRATE_CHECK_NAME="$(basename "$check")" "$check" 2>&1)
    CHECK_RC=$?
}

expect() {
    local rc="$1" name
    shift
    [ "$CHECK_RC" -eq "$rc" ] || fail "$CASE exited $CHECK_RC on a long list, want $rc: ${CHECK_OUT:0:600}"
    for name in "$@"; do
        grep -qF -- "$name" <<< "$CHECK_OUT" || fail "$CASE did not name $name: ${CHECK_OUT:0:600}"
    done
}

findings_at_both_ends() {
    CASE=$(basename "$2" .sh)
    run_check "$1" "$2"
    expect 1 "a_bad$extension" "z_bad$extension"
}

printf '{}\n' > "$T/langmap.json"
stubs="$T/stub:$PATH"
odd_name=$'odd]=====]):gmatch("@") do end local files = {} for file in ((""):rep(0) --[=====[\\n\r"]]'

start_tree .py 'VALUE = 1'
printf 'def broken(:\n' | tee "${deep}a_bad.py" "${deep}z_bad.py" >/dev/null
list_tree python
findings_at_both_ends "$stubs" python/checks.d/60-ruff.sh
findings_at_both_ends "$PATH" python/checks.d/61-py-syntax.sh
printf 'cursor.execute("SELECT 1")\n' | tee "${deep}a_bad.py" "${deep}z_bad.py" >/dev/null
findings_at_both_ends "$PATH" python/checks.d/64-constructs.sh

CASE=63-vulture
printf 'def handler(request):\n    return 1\n\n\nhandler(1)\n' > "${deep}a_bad.py"
printf 'request = 1\nprint(request)\n' > "${deep}z_bad.py"
printf 'def keep(ignored):\n    return 1\n\n\nkeep(1)\n' > "${deep}keep.py"
printf '[tool.vulture]\nignore_names = ["ignored"]\npaths = ["another/tree"]\n' > pyproject.toml
printf 'raise SystemExit("the check imported json.py from the repository")\n' > json.py
list_tree python
run_check "$PATH" python/checks.d/63-vulture.sh
expect 0
jq -e '.name == "dead_code" and .value == 0' "$T/metrics" >/dev/null || fail "$CASE recorded $(cat "$T/metrics"), want 0"
printf 'def handler(never):\n    return 1\n\n\nhandler(1)\n' | tee "${deep}a_bad.py" "$odd_name.py" >/dev/null
list_tree python
run_check "$PATH" python/checks.d/63-vulture.sh
expect 1 "a_bad.py:1: unused variable 'never'" "$odd_name.py:1: unused variable 'never'"

start_tree .ts 'export const value = 1;'
printf 'export const x = JSON.parse("1") as any;\ndb.execute("SELECT 1");\n' | tee "${deep}a_bad.ts" "${deep}z_bad.ts" >/dev/null
list_tree typescript
findings_at_both_ends "$PATH" typescript/checks.d/74-no-as-any.sh
findings_at_both_ends "$PATH" typescript/checks.d/75-no-inline-sql.sh

CASE=72-depcruise
printf 'export const first = 1;\n' > "${deep}a_bad.ts"
printf 'import { first } from "./a_bad";\nexport const last = first;\n' > "${deep}z_bad.ts"
printf 'module.exports = { forbidden: [{ name: "used", severity: "error", from: { orphan: true, path: "_bad" }, to: {} }] };\n' > .dependency-cruiser.cjs
run_check "$PATH" typescript/checks.d/72-depcruise.sh
expect 0
printf 'export const last = 1;\n' > "${deep}z_bad.ts"
mkdir relative
TMPDIR=relative run_check "$PATH" typescript/checks.d/72-depcruise.sh
expect 1 a_bad.ts z_bad.ts

start_tree .lua 'return 1'
printf 'return 1\n' | tee "${deep}a_bad.lua" "${deep}z_bad.lua" >/dev/null
list_tree lua
findings_at_both_ends "$stubs" lua/checks.d/77-stylua.sh

CASE=78-luacheck
printf 'shared_total = 1\n' > "${deep}a_bad.lua"
printf 'print(shared_total)\n' > "${deep}z_bad.lua"
printf 'allow_defined_top = true\nmax_line_length = false\n' > .luacheckrc
run_check "$PATH" lua/checks.d/78-luacheck.sh
expect 0
printf 'print(never_defined)\n' | tee "${deep}z_bad.lua" "$odd_name.lua" >/dev/null
list_tree lua
run_check "$PATH" lua/checks.d/78-luacheck.sh
expect 1 "z_bad.lua:1:7: accessing undefined variable" "$odd_name.lua:1:7: accessing undefined variable"

start_tree .cpp 'int value() { return 1; }'
printf 'int value() { return 1; }\n' | tee "${deep}a_bad.cpp" "${deep}z_bad.cpp" >/dev/null
printf 'BasedOnStyle: LLVM\n' > .clang-format
list_tree cpp
jq -Rn '[inputs | {directory: ".", file: ., command: "clang++ -c"}]' "$T/inventory" > compile_commands.json
findings_at_both_ends "$stubs" cpp/checks.d/72-clang-tidy.sh
findings_at_both_ends "$stubs" cpp/checks.d/79-clang-format.sh

start_tree .sql 'SELECT 1'
printf 'SELECT 1\n' | tee "${deep}a_bad.sql" "${deep}z_bad.sql" >/dev/null
list_tree sql
findings_at_both_ends "$stubs" sql/checks.d/67-sqlfluff.sh

start_tree .sh '#!/usr/bin/env bash'
printf '#!/usr/bin/env bash\n' | tee "${deep}a_bad.sh" "${deep}z_bad.sh" >/dev/null
list_tree shell
findings_at_both_ends "$stubs" shell/checks.d/60-shellcheck.sh

printf 'long-file-lists-test: 13 checks report findings from both ends of a list longer than one command line\n'
