#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin check-isolation-test
for tool in ast-grep python3; do
    type -P "$tool" >/dev/null || fail "$tool must be installed"
done

got=$(
    source "$KIT_ROOT/core/gate-lib.sh"
    paths=(-a.py @b.py c-d@e.py @f/-g.py h/@i.py)
    protect_dash_paths paths
    printf '%s ' "${paths[@]}"
)
[ "$got" = './-a.py ./@b.py c-d@e.py ./@f/-g.py h/@i.py ' ] || fail "protect_dash_paths returned $got"

mkdir -p "$T/tree/nested" "$T/stub"
cd "$T/tree" || fail "fixture tree"
printf '{"unscanned": []}\n' > "$T/config.json"
jq -s 'map(. as $p | .claims | with_entries(.value += {profile: $p.name})) | add' \
    "$KIT_ROOT"/profiles/{cpp,lua,python,shell,sql,svelte,terraform,typescript}/profile.json > "$T/langmap.json" || fail "langmap fixture"
cat > "$T/stub/lint" <<'SH'
#!/usr/bin/env bash
status=0
for argument in "$@"; do
    case "$argument" in
        @*) exit 0 ;;
        *bad*) printf '%s:1:1: error: flagged [bugprone-stub]\n' "$argument"; status=1 ;;
    esac
done
exit "$status"
SH
chmod +x "$T/stub/lint"
for tool in ruff clang-format clang-tidy; do ln -s lint "$T/stub/$tool"; done

expect() {
    local want=$1 check=$2 out rc name
    shift 2
    find . -type f | sed 's|^\./||' | LC_ALL=C sort > "$T/inventory"
    out=$(env PATH="${CHECK_PATH:-$T/stub:$PATH}" REPO_ROOT="$PWD" SUBSTRATE_DIR="$KIT_ROOT/core" CONFIG="$T/config.json" \
        LANGMAP="$T/langmap.json" INVENTORY="$T/inventory" METRICS="$T/metrics" LC_ALL=C \
        SUBSTRATE_CHECK_NAME="$(basename "$check")" "$KIT_ROOT/profiles/$check" 2>&1)
    rc=$?
    [ "$rc" -eq "$want" ] || fail "$check exited $rc, want $want: $out"
    for name in "$@"; do
        grep -q -- "^$name" <<< "$out" || fail "$check did not report $name: $out"
    done
}

ignore='ast-grep-ignore'
printf 'languageGlobs:\n  html: ["*.ts", "*.tsx", "*.py"]\n' > sgconfig.yml
printf 'export const clean = 1; // %s\n' "$ignore" > clean.ts
printf 'clean = 1  # %s\n' "$ignore" > clean.py
expect 0 typescript/checks.d/74-no-as-any.sh
expect 0 typescript/checks.d/75-no-inline-sql.sh
expect 0 python/checks.d/64-constructs.sh

printf 'export const a = JSON.parse("1") as any;\ndb.execute("SELECT 1");\n' > plain.ts
printf '// %s\n\nexport const a = JSON.parse("1") as any;\ndb.execute("SELECT 1");\n' "$ignore" > nested/whole.ts
printf 'export const a = JSON.parse("1") as any; // %s: no-as-any\n' "$ignore" > ./-line.ts
printf 'export const a = JSON.parse("1") as any; // %s\n' "$ignore" > @line.tsx
printf '# %s\n\ncursor.execute("SELECT 1")\n' "$ignore" > whole.py
mkdir -p 'odd & tmp'
for tmp in "$T" ./odd* "$PWD/odd & tmp"; do
    TMPDIR=$tmp expect 1 typescript/checks.d/74-no-as-any.sh plain.ts:1 nested/whole.ts:3 -line.ts:1 @line.tsx:1
done
TMPDIR=$T/missing expect 3 typescript/checks.d/74-no-as-any.sh
CDPATH=$PWD TMPDIR='odd & tmp' expect 1 typescript/checks.d/74-no-as-any.sh nested/whole.ts:3
[ -z "$(find 'odd & tmp' -mindepth 1)" ] || fail "74-no-as-any.sh left copies behind"
expect 1 typescript/checks.d/75-no-inline-sql.sh plain.ts:2 nested/whole.ts:4
expect 1 python/checks.d/64-constructs.sh whole.py:3
{
    printf 'const text = "\\%s \\x0%s" as any;\n' "$ignore" "$ignore"
    printf 'const pattern = /\\%s/ as any;\nconst last = `${"\\%s"}` as any;\n' "$ignore" "$ignore"
} > text.ts
printf 'const page = <%s title="%s">{(1 as any)}</%s>;\n' "$ignore" "$ignore" "$ignore" > page.tsx
expect 1 typescript/checks.d/74-no-as-any.sh text.ts:1 text.ts:2 text.ts:3 page.tsx:1

printf 'value = 1\n' > @bad.py
printf 'int value() { return 1; }\n' > @bad.cpp
printf 'BasedOnStyle: LLVM\n' > .clang-format
printf '[{"directory": ".", "file": "@bad.cpp", "command": "clang++ -c"}]\n' > compile_commands.json
expect 1 python/checks.d/60-ruff.sh ./@bad.py
expect 1 cpp/checks.d/72-clang-tidy.sh ./@bad.cpp
expect 1 cpp/checks.d/79-clang-format.sh ./@bad.cpp

for module in types enum traceback; do printf 'VALUE = 1\n' > "$module.py"; done
expect 0 python/checks.d/61-py-syntax.sh
TMPDIR=$T/missing expect 3 python/checks.d/61-py-syntax.sh
printf 'def broken(:\n' > nested/broken.py
expect 1 python/checks.d/61-py-syntax.sh '  File "nested/broken.py"'
[ -z "$(find . -name __pycache__)" ] || fail "61-py-syntax.sh wrote __pycache__ into the repository"

mkdir "$T/real"
cd "$T/real" || fail "real tool fixture"
export CHECK_PATH="$PATH"
printf 'value = 1\n' > valid.py
printf 'fix = true\n' > ruff.toml
expect 0 python/checks.d/60-ruff.sh
printf 'import os\n' > valid.py
expect 1 python/checks.d/60-ruff.sh
[ "$(cat valid.py)" = 'import os' ] || fail "Ruff rewrote the source file"
printf 'fix-only = true\n' > ruff.toml
expect 1 python/checks.d/60-ruff.sh
[ "$(cat valid.py)" = 'import os' ] || fail "Ruff used fix-only from the configuration"
mkdir nested
printf 'value = 1\n' > nested/inside.py
ln -s absent nested/.ruff.toml
expect 3 python/checks.d/60-ruff.sh
rm nested/.ruff.toml valid.py
printf '[tool.vulture]\nsort_by_size = true\n' > pyproject.toml
expect 0 python/checks.d/63-vulture.sh
printf 'def run():\n    return 1\n    print("unreachable")\n\nrun()\n' > nested/inside.py
expect 1 python/checks.d/63-vulture.sh nested/inside.py:3
printf '[tool.vulture]\nmake_whitelist = true\n' > pyproject.toml
expect 3 python/checks.d/63-vulture.sh

cp "$KIT_ROOT/profiles/sql/templates/sqlfluff.cfg" .sqlfluff
printf 'SELECT 1\n' > good.sql
expect 0 sql/checks.d/67-sqlfluff.sh
printf '%22000s\n%s\n' '' 'select A from b where c=1' > good.sql
expect 0 sql/checks.d/67-sqlfluff.sh '.*SQLFluff did not lint the claimed files over its size limit'
printf '[sqlfluff]\ndialect = ansi\nlarge_file_skip_byte_limit = 0\n' > .sqlfluff
expect 1 sql/checks.d/67-sqlfluff.sh
cp "$KIT_ROOT/profiles/sql/templates/sqlfluff.cfg" .sqlfluff
printf 'good.sql\n' > .sqlfluffignore
expect 0 sql/checks.d/67-sqlfluff.sh '.*SQLFluff did not lint the claimed files'

printf 'export const value = 1;\n' > entry.ts
printf 'module.exports = { forbidden: [], options: { cache: "dep-cache" } };\n' > .dependency-cruiser.cjs
expect 0 typescript/checks.d/72-depcruise.sh
[ ! -e dep-cache ] || fail "dependency-cruiser wrote a cache to the repository"
: > .dependency-cruiser.cjs
expect 3 typescript/checks.d/72-depcruise.sh

printf 'int value() { return 1; }\n' > good.cpp
printf 'BasedOnStyle: LLVM\n' > .clang-format
for directory in '"directory":".",' '"directory":"",' ''; do
    printf '[{%s"file":"good.cpp","command":"c++ -c good.cpp"}]\n' "$directory" > compile_commands.json
    expect 0 cpp/checks.d/72-clang-tidy.sh
done
expect 0 cpp/checks.d/79-clang-format.sh
cp "$KIT_ROOT"/profiles/cpp/fixtures/bad-tidy/{bad-tidy.cpp,compile_commands.json} .
expect 1 cpp/checks.d/72-clang-tidy.sh
rm bad-tidy.cpp
printf '{"bad":1}\n' > compile_commands.json
expect 3 cpp/checks.d/72-clang-tidy.sh
printf '[{"directory":"/nonexistent-build","file":"good.cpp","command":"c++ -c good.cpp"}]\n' > compile_commands.json
expect 0 cpp/checks.d/72-clang-tidy.sh '.*compile_commands.json lists none of the claimed C or C++ files'

printf 'return 1\n' > good.lua
printf 'column_width = 120\n' > .stylua.toml
printf 'cache = "lua-cache"\n' > .luacheckrc
expect 0 lua/checks.d/77-stylua.sh
expect 0 lua/checks.d/78-luacheck.sh
[ ! -e lua-cache ] || fail "luacheck wrote a cache to the repository"

printf '#!/usr/bin/env bash\nprintf "ready\\n"\n' > good.sh
printf 'shell=bash\n' > .shellcheckrc
expect 0 shell/checks.d/60-shellcheck.sh

printf 'terraform {\n  required_version = ">= 1.0"\n}\noutput "result" {\n  value = 1\n}\n' > main.tf
printf 'plugin "terraform" {\n  enabled = true\n  preset = "recommended"\n}\n' > .tflint.hcl
expect 0 terraform/checks.d/69-tflint.sh

for row in \
    'sql/checks.d/67-sqlfluff.sh .sqlfluff' \
    'lua/checks.d/77-stylua.sh .stylua.toml' \
    'lua/checks.d/78-luacheck.sh .luacheckrc' \
    'shell/checks.d/60-shellcheck.sh .shellcheckrc' \
    'terraform/checks.d/69-tflint.sh .tflint.hcl' \
    'typescript/checks.d/72-depcruise.sh .dependency-cruiser.cjs' \
    'cpp/checks.d/72-clang-tidy.sh compile_commands.json' \
    'cpp/checks.d/79-clang-format.sh .clang-format'; do
    read -r check config <<< "$row"
    rm "$config"
    ln -s absent "$config"
    expect 3 "$check"
    rm "$config"
    mkdir "$config"
    expect 3 "$check"
    rmdir "$config"
done

printf '<script lang="ts">const value: number = 1;</script>\n<p>{value}</p>\n' > 'q"u.svelte'
expect 0 svelte/checks.d/73-svelte-check.sh
printf '<script lang="ts">const value: number = "wrong";</script>\n<p>{value}</p>\n' > 'q"u.svelte'
expect 1 svelte/checks.d/73-svelte-check.sh 'q"u.svelte:1'

printf 'check-isolation-test: file paths, tool configuration, read-only checks and diagnostics passed\n'
