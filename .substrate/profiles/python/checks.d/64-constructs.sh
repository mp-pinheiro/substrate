#!/usr/bin/env bash
# Banned-construct gate, matched structurally with ast-grep: inline SQL
# outside the query layer, and silent exception swallowing.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

files=()
mapfile -t files < <(profile_files_ext python .py)

[ ${#files[@]} -gt 0 ] || exit 0
protect_dash_paths files

resolve_sg

sg_json run --pattern 'cursor.execute($SQL)' --lang python --json=compact "${files[@]}"
sql1=$SG_JSON
sg_json run --pattern 'cursor.execute($SQL, $$$REST)' --lang python --json=compact "${files[@]}"
sql2=$SG_JSON
sg_json run --pattern 'try:
    $$$BODY
except Exception:
    pass' --lang python --json=compact "${files[@]}"
swallow=$SG_JSON

report=""
sql_re="^[bBrRuUfF]*[\"']{1,3}[[:space:]]*(SELECT|INSERT|UPDATE|DELETE)([^A-Za-z0-9_]|\$)"
while IFS=$'\t' read -r f line sqltext; do
    [ -n "$f" ] || continue
    case "$f" in
        db/*|*/db/*|queries.py|*/queries.py) continue ;;
    esac
    [[ "$sqltext" =~ $sql_re ]] || continue
    report+="$f:$line — inline SQL literal in cursor.execute — move SQL into the query layer (db/ or queries.py)"$'\n'
done < <(jq -r '.[] | [.file, (.range.start.line + 1), (.metaVariables.single.SQL.text // "")] | @tsv' \
    <(printf '%s' "$sql1") <(printf '%s' "$sql2"))

while IFS=$'\t' read -r f line; do
    [ -n "$f" ] || continue
    report+="$f:$line — except Exception: pass — handle or re-raise; silent except is banned"$'\n'
done < <(jq -r '.[] | [.file, (.range.start.line + 1)] | @tsv' <<< "$swallow")

if [ -n "$report" ]; then
    printf '%s' "$report"
    exit 1
fi
exit 0
