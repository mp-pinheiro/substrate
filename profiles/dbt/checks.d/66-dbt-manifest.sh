#!/usr/bin/env bash
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"
# shellcheck source=../helpers/parse.sh
source "$SUBSTRATE_DIR/profiles/dbt/helpers/parse.sh"

manifest="$REPO_ROOT/target/manifest.json"
has_manifest=0
if config_file_exists "$manifest"; then
    has_manifest=1
fi
parse_disabled=$(jq 'any((.checks.disabled // [])[]; contains("65-dbt-parse.sh"))' "$CONFIG")
if config_file_exists "$REPO_ROOT/dbt_project.yml" && [ "$parse_disabled" != true ] \
    && { have dbt || [ "$has_manifest" -eq 0 ]; }; then
    work=$(mktemp -d) || die_infra "Could not create a directory for the dbt manifest. Check the temporary directory."
    trap 'rm -rf "$work"' EXIT
    dbt_parse "$work" --write-json
    manifest="$work/target/manifest.json"
elif [ "$has_manifest" -eq 0 ]; then
    warn "no target/manifest.json — manifest discipline inactive (run: dbt parse)"
    exit 0
fi
jq -e '.nodes | type == "object"' "$manifest" >/dev/null 2>&1 \
    || die_infra "dbt did not provide a readable manifest with model nodes. Fix the dbt configuration and rerun the gate."

findings=$(jq -r '
    .nodes // {} | to_entries[]
    | select(.value.resource_type == "model")
    | select((.value.config.materialized // "") == "incremental")
    | select(
        (.value.config.unique_key // "")
        | (if type == "array" then length else (tostring | length) end) == 0
      )
    | "\(.value.original_file_path // .key) — incremental models must declare unique_key (\(.key)) — set config.unique_key"
' "$manifest") || die_infra "jq failed reading $manifest"

undocumented=$(jq -r '
    [.nodes // {} | to_entries[]
     | select(.value.resource_type == "model")
     | select(((.value.description // "") | length) == 0)]
    | length
' "$manifest") || die_infra "jq failed reading $manifest"
metric "dbt_undocumented" "$undocumented"

if [ -n "$findings" ]; then
    printf '%s\n' "$findings"
    exit 1
fi
exit 0
