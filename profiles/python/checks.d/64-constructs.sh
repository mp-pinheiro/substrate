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

sg_pattern_batched files python 'cursor.execute($SQL)'
sql1=$SG_JSON
sg_pattern_batched files python 'cursor.execute($SQL, $$$REST)'
sql2=$SG_JSON
sg_pattern_batched files python 'try:
    $$$BODY
except Exception:
    pass'
swallow=$SG_JSON

sql_rows=$(jq -r '.[] | [.file, (.range.start.line + 1), (.metaVariables.single.SQL.text // "")] | @tsv' \
    <(printf '%s' "$sql1") <(printf '%s' "$sql2")) || die_infra "could not read the ast-grep matches: the gate cannot pass blind"
swallow_rows=$(jq -r '.[] | [.file, (.range.start.line + 1)] | @tsv' <<< "$swallow") \
    || die_infra "could not read the ast-grep matches: the gate cannot pass blind"

report=""
sql_re="^[bBrRuUfF]*[\"']{1,3}[[:space:]]*(SELECT|INSERT|UPDATE|DELETE)([^A-Za-z0-9_]|\$)"
while IFS=$'\t' read -r f line sqltext; do
    [ -n "$f" ] || continue
    case "$f" in
        db/*|*/db/*|queries.py|*/queries.py) continue ;;
    esac
    [[ "$sqltext" =~ $sql_re ]] || continue
    report+="$f:$line — inline SQL literal in cursor.execute — move SQL into the query layer (db/ or queries.py)"$'\n'
done <<< "$sql_rows" || die_infra "could not read the ast-grep matches: the gate cannot pass blind"

while IFS=$'\t' read -r f line; do
    [ -n "$f" ] || continue
    report+="$f:$line — except Exception: pass — handle or re-raise; silent except is banned"$'\n'
done <<< "$swallow_rows" || die_infra "could not read the ast-grep matches: the gate cannot pass blind"

if [ -n "$report" ]; then
    printf '%s' "$report"
    exit 1
fi
exit 0
