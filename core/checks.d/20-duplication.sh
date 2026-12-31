#!/usr/bin/env bash
# Copy/paste detection over claimed source files (jscpd). Ratcheted via dup_pct.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"

JSCPD=()
if command -v jscpd >/dev/null 2>&1; then
    version_out=$(jscpd --version 2>/dev/null) || version_out=""
    if [[ "$version_out" == *"5.0.14"* ]]; then
        JSCPD=(jscpd)
    fi
fi
if [ ${#JSCPD[@]} -eq 0 ]; then
    require_bin bunx "install bun: https://bun.sh (or: bun install -g jscpd@5.0.14)"
    JSCPD=(bunx --yes jscpd@5.0.14)
fi

files=()
# Managed files are generated mirrors; their canonical source remains in scope.
while IFS= read -r f; do
    scan_source "$f" || continue
    IFS= read -r first < "$f" || first=""
    [ "$first" = "# substrate-managed" ] && continue
    files+=("$f")
done < "$INVENTORY"
[ ${#files[@]} -eq 0 ] && { metric dup_pct 0; exit 0; }
protect_dash_paths files

min_tokens=$(cfg '.duplication.min_tokens')
[ -n "$min_tokens" ] || min_tokens=35

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

safe_argument_bytes=524288
scan=("${files[@]}")
printf '%s\n' "${files[@]}" > "$work/files"
if [ "$(wc -c < "$work/files")" -gt "$safe_argument_bytes" ]; then
    jq -Rr . "$work/files" | cmp -s - "$work/files" \
        || die_infra "a source file name is not UTF-8, and jscpd cannot read one from a list this long — the gate cannot pass blind"
    if ! "${JSCPD[@]}" --debug > "$work/settings.json" 2> "$work/settings.log" \
        || ! jq -e --arg root "$(pwd -P)" --rawfile files "$work/files" '
            ($root | gsub("(?<meta>[][{}*?\\\\])"; "\\\(.meta)") + "/**/") as $inside
            | with_entries(.key |= gsub("_(?<first>.)"; .first | ascii_upcase))
            | .ignorePattern = .ignorePatterns
            | .maxSize |= tostring
            | if .absolute then . else
                .ignore |= map($inside + sub("^/+"; ""))
                | if (.pattern // "") == "" then del(.pattern) else .pattern |= $inside + sub("^(\\./)+"; "") end
              end
            | .path = [$files | rtrimstr("\n") | split("\n")[] | "\($root)/\(.)"]
            | del(.paths, .ignorePatterns, .outputDir, .reporters, .workers)
        ' "$work/settings.json" > "$work/config.json"; then
        cat "$work/settings.log"
        die_infra "jscpd did not report its settings — the gate cannot pass blind"
    fi
    scan=(--config "$work/config.json")
fi

out=$("${JSCPD[@]}" --min-tokens "$min_tokens" --reporters json --output "$work" "${scan[@]}" 2>&1)
rc=$?
pct=$(jq -r '.statistics.total.percentage' "$work/jscpd-report.json" 2>/dev/null)

if [ "$rc" -ne 0 ] || [ -z "$pct" ] || [ "$pct" = "null" ]; then
    printf '%s\n' "$out"
    die_infra "jscpd failed (rc=$rc) — the gate cannot pass blind"
fi

metric dup_pct "$pct"
exit 0
