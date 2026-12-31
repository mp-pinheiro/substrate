#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin unread-files-test
for tool in ast-grep lint-imports python3; do
    type -P "$tool" >/dev/null || fail "$tool must be installed"
done

mkdir -p "$T/tree/nested" "$T/lint/lib" "$T/lint/dags" "$T/stub"
printf '{"unscanned": []}\n' > "$T/config.json"
jq -s 'map(. as $p | .claims | with_entries(.value += {profile: $p.name})) | add' \
    "$KIT_ROOT"/profiles/{python,typescript}/profile.json > "$T/langmap.json" || fail "langmap fixture"

run_check() {
    local check=$1
    [[ $check == /* ]] || check=$KIT_ROOT/profiles/$check
    find . -type f | sed 's|^\./||' | LC_ALL=C sort > "$T/inventory"
    CHECK_OUT=$(env REPO_ROOT="$PWD" SUBSTRATE_DIR="$KIT_ROOT/core" CONFIG="$T/config.json" LANGMAP="$T/langmap.json" \
        INVENTORY="$T/inventory" METRICS="$T/metrics" SUBSTRATE_CHECK_NAME="$(basename "$1")" "$check" 2>&1)
    CHECK_RC=$?
}

expect() {
    local want=$1 check=$2 name
    shift 2
    run_check "$check"
    [ "$CHECK_RC" -eq "$want" ] || fail "$check exited $CHECK_RC, want $want: ${CHECK_OUT:0:600}"
    for name in "$@"; do
        [ "$(grep -c -- "^$name" <<< "$CHECK_OUT")" -eq 1 ] || fail "$check did not report $name once: ${CHECK_OUT:0:600}"
    done
}

each_check() {
    expect "$1" typescript/checks.d/74-no-as-any.sh "${@:2:1}" "${@:3:1}"
    expect "$1" typescript/checks.d/75-no-inline-sql.sh "${@:4:1}" "${@:5:1}"
    expect "$1" python/checks.d/64-constructs.sh "${@:6:1}" "${@:7:1}"
}

cd "$T/tree" || fail "fixture tree"
: > empty.ts
: > empty.py
printf 'export const name = "caf\xe9";\n' > clean.ts
printf '# -*- coding: latin-1 -*-\nname = "caf\xe9"\n' > clean.py
each_check 0

printf 'export const name = "caf\xe9"; // ast-grep-ignore\nexport const a = JSON.parse(name) as any;\ndb.execute("SELECT 1");\n' > ./-latin.ts
printf '# -*- coding: latin-1 -*-\nname = "caf\xe9"\ncursor.execute("SELECT 1")\n' > nested/latin.py
if [ "$(id -u)" -ne 0 ]; then
    chmod 000 ./-latin.ts nested/latin.py
    each_check 3
    chmod 644 ./-latin.ts nested/latin.py
fi
yes 'v = 1 + 1 + 1' | head -n 215000 | tee large.ts > nested/large.py
printf 'export const a = JSON.parse("1") as any;\ndb.execute("SELECT 1");\n' >> large.ts
printf 'cursor.execute("SELECT 1")\n' >> nested/large.py
printf 'export const a = JSON.parse("1") as any;\ndb.execute("SELECT 1");\n' > plain.ts
each_check 1 -latin.ts:2 large.ts:215001 -latin.ts:3 large.ts:215002 nested/latin.py:3 nested/large.py:215001
(
    trap '' XFSZ
    ulimit -f 2048
    each_check 3
) || exit 1

mkdir "$T/mixed"
cd "$T/mixed" || fail "mixed fixture"
: | tee blank > blank.py
printf 'x = 1\n' | tee tool > ok.py
printf 'name = "caf\xe9"\nx = 1\n' | tee late.py > late.ts
cat > "$T/mixed.sh" <<'SH'
#!/usr/bin/env bash
source "$SUBSTRATE_DIR/gate-lib.sh"
resolve_sg
mapfile -t files < "$INVENTORY"
sg_pattern_batched files python 'x = 1'
jq -r '.[] | "\(.file):\(.range.start.line + 1)"' <<< "$SG_JSON"
sg_json_batched files run --config /dev/null --lang python --pattern 'x = 1' --json=compact --
jq -r 'length' <<< "$SG_JSON"
sg_json -p 'x = 1' -l python --json=compact ok.py
jq -r '.[].file' <<< "$SG_JSON"
SH
chmod +x "$T/mixed.sh"
run_check "$T/mixed.sh"
[ "$CHECK_RC:$CHECK_OUT" = $'0:ok.py:1\nlate.py:2\n2\nok.py' ] || fail "a mixed list gave: $CHECK_RC:$CHECK_OUT"
printf '<p>caf\xe9</p>\n' > page.html
expect 3 "$T/mixed.sh"

cd "$T/tree" || fail "fixture tree"
rm large.ts nested/large.py
summary='sg: summary|file: scannedFileCount=9,skippedFileCount='
for report in "${summary}9" $'ERROR: gone.py: No such file\n'"${summary}0" ''; do
    printf '#!/bin/sh\n[ "$1" != --version ] || { echo "ast-grep 0.45.0"; exit; }\necho "[]"\necho "%s" >&2\n' "$report" > "$T/stub/ast-grep"
    chmod +x "$T/stub/ast-grep"
    PATH="$T/stub:$PATH" each_check 3
done

cd "$T/lint" || fail "import-linter fixture"
printf '' | tee lib/__init__.py dags/__init__.py > lib/values.py
printf 'import lib.values\n' > dags/daily.py
cat > .importlinter <<'INI'
[importlinter]
root_packages =
    lib
    dags

[importlinter:contract:one]
name = lib must not import dags
type = forbidden
source_modules =
    lib
forbidden_modules =
    dags
INI
for module in typing_extensions types json click rich; do
    printf 'raise SystemExit(0)\n' > "$module.py"
done
imports=python/checks.d/62-import-linter.sh
COLUMNS=10 expect 0 "$imports"
printf 'import dags.daily\n' > lib/values.py
sed -i 's/^root_packages =/Root_Packages:/' .importlinter
expect 1 "$imports" '-   lib.values -> dags.daily'
PYTHONPATH=.:$PWD expect 1 "$imports" '-   lib.values -> dags.daily'
cp .importlinter "$T/importlinter"
sed -i 's/^Root_Packages/Root_Pakages/' .importlinter
expect 3 "$imports" 'could not read the root packages from .importlinter: set root_packages'
{ printf '\357\273\277'; sed 's/^/# /' "$T/importlinter"; } > .importlinter
expect 0 "$imports"
{ printf '# contracts\r'; tr '\n' '\r' < "$T/importlinter"; } > .importlinter
expect 1 "$imports" '-   lib.values -> dags.daily'
for target in missing /dev/null; do
    ln -sfn "$target" .importlinter
    expect 3 "$imports" 'could not read .importlinter: the gate cannot pass blind'
done
rm .importlinter
expect 0 "$imports"
mv "$T/importlinter" .importlinter
mkdir src
mv lib typing_extensions.py types.py src
expect 3 "$imports"
PYTHONPATH=:src expect 1 "$imports" '-   lib.values -> dags.daily'
printf '' > src/lib/values.py
PYTHONPATH=src expect 0 "$imports"

rm ./*.py src/*.py
printf 'import dags.daily\n' > src/lib/values.py
printf '#!/bin/sh\n[ -d dags ] && [ -d src ] || { echo "no version is set"; exit 126; }\nexec "%s" "$@"\n' "$(type -P lint-imports)" > "$T/stub/lint-imports"
chmod +x "$T/stub/lint-imports"
PATH="$T/stub:$PATH" PYTHONPATH=src expect 1 "$imports" '-   lib.values -> dags.daily'

printf 'import os\n\nfrom importlinter import Contract, ContractCheck\n\n\nclass NoLegacy(Contract):\n    def check(self, graph, verbose):\n        return ContractCheck(kept=not os.path.exists("legacy"))\n\n    def render_broken_contract(self, check):\n        print("legacy exists")\n' > src/lib/contracts.py
sed -i -e 's/^type = forbidden/type = no_legacy/' -e '/^Root_Packages/i contract_types =\n    no_legacy: lib.contracts.NoLegacy' .importlinter
mkdir legacy
PYTHONPATH=src expect 1 "$imports" 'legacy exists'
[ -z "$(find src -name __pycache__)" ] || fail "import-linter created bytecode in the source tree"

printf '#!/bin/sh\nexit 0\n' > "$T/stub/lint-imports"
chmod +x "$T/stub/lint-imports"
PATH="$T/stub:$PATH" expect 3 "$imports"

printf 'unread-files-test: files ast-grep skips are scanned, unreadable ones stop the gate, repository modules do not replace those of import-linter\n'
