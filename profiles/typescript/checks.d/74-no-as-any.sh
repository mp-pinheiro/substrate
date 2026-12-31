#!/usr/bin/env bash
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

ts_files=()
mapfile -t ts_files < <(profile_files typescript typescript)
tsx_files=()
mapfile -t tsx_files < <(profile_files typescript tsx)

[ $((${#ts_files[@]} + ${#tsx_files[@]})) -gt 0 ] || exit 0
protect_dash_paths ts_files
protect_dash_paths tsx_files

resolve_sg

work=""
trap '[ -z "$work" ] || rm -rf "$work"' EXIT

disarm_ignore_comments() {
    local -n _sources=$1
    local found rc=0 path i
    local -A marked=()
    found=$(run_batched "$1" grep -lF -e ast-grep-ignore --) || rc=$?
    ((rc <= 1)) || die_infra "could not search for ast-grep-ignore comments: the gate cannot pass blind"
    while IFS= read -r path; do
        [ -z "$path" ] || marked[$path]=1
    done <<< "$found" || die_infra "could not read the files with ast-grep-ignore comments: the gate cannot pass blind"
    [ "${#marked[@]}" -gt 0 ] || return 0
    if [ -z "$work" ]; then
        work=$(mktemp -d) || die_infra "could not create a directory for ast-grep: the gate cannot pass blind"
        [[ $work == /* ]] || work=$PWD/$work
    fi
    for i in "${!_sources[@]}"; do
        path=${_sources[i]}
        [ -n "${marked[$path]:-}" ] || continue
        [[ $path != */* ]] || mkdir -p "$work/${path%/*}"
        LC_ALL=C sed 's/ast-grep-ignore/ast-grep-ignorx/g' < "$path" > "$work/$path" \
            || die_infra "could not copy $path for ast-grep: the gate cannot pass blind"
        _sources[i]=$work/$path
    done
}

asserts_any='constraints:
  T:
    any:
      - kind: predefined_type
        regex: ^any$
      - has:
          kind: predefined_type
          regex: ^any$
          stopBy: end
'
ts_rule='id: no-as-any
language: TypeScript
rule:
  any:
    - pattern: $X as $T
    - pattern: <$T>$X
'"$asserts_any"
tsx_rule='id: no-as-any
language: Tsx
rule:
  pattern: $X as $T
'"$asserts_any"

ts_out='[]'
if [ ${#ts_files[@]} -gt 0 ]; then
    disarm_ignore_comments ts_files
    sg_json_batched ts_files scan --config /dev/null --inline-rules "$ts_rule" --json=compact
    ts_out=$SG_JSON
fi
tsx_out='[]'
if [ ${#tsx_files[@]} -gt 0 ]; then
    disarm_ignore_comments tsx_files
    sg_json_batched tsx_files scan --config /dev/null --inline-rules "$tsx_rule" --json=compact
    tsx_out=$SG_JSON
fi

rows=$(jq -r --arg work "$work/" '.[] | [(.file | ltrimstr($work) | ltrimstr("./")), .range.start.line + 1] | @tsv' \
    <(printf '%s' "$ts_out") <(printf '%s' "$tsx_out")) || die_infra "could not read the ast-grep matches: the gate cannot pass blind"
FOUND=0
while IFS=$'\t' read -r f line; do
    [ -n "$f" ] || continue
    printf '%s:%s — as any — type the value or use unknown + narrowing\n' "$f" "$line"
    FOUND=1
done <<< "$rows" || die_infra "could not read the ast-grep matches: the gate cannot pass blind"

exit "$FOUND"
