#!/usr/bin/env bash
# Parses the dbt project against a vendored duckdb profile so refs and
# configs are validated without a warehouse connection.
set -uo pipefail
# shellcheck source=../gate-lib.sh
source "$SUBSTRATE_DIR/gate-lib.sh"
# shellcheck source=../helpers/parse.sh
source "$SUBSTRATE_DIR/profiles/dbt/helpers/parse.sh"

if ! config_file_exists "$REPO_ROOT/dbt_project.yml"; then
    warn "no dbt_project.yml — dbt profile inactive; drop the profile from substrate.json or add a dbt project"
    exit 0
fi

work=$(mktemp -d) || die_infra "Could not create a directory for dbt. Check the temporary directory."
trap 'rm -rf "$work"' EXIT
dbt_parse "$work" --no-write-json
