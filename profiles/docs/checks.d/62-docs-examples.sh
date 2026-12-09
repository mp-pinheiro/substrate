#!/usr/bin/env bash
set -uo pipefail

{ IFS= read -r version < "$SUBSTRATE_DIR/VERSION"; } 2>/dev/null || exit 0
major=${version%%.*}
[[ "$major" =~ ^[0-9]+$ ]] && (( 10#$major >= 1 )) || exit 0

exec bun --config=/dev/null --no-env-file "$SUBSTRATE_DIR/profiles/docs/helpers/docs-extras.ts" verify "$REPO_ROOT" "$CONFIG" "$INVENTORY"
