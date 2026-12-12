#!/usr/bin/env bash
set -uo pipefail

{ IFS= read -r version < "$SUBSTRATE_DIR/VERSION"; } 2>/dev/null || exit 0
major=${version%%.*}
[[ "$major" =~ ^[0-9]+$ ]] && (( 10#$major >= 1 )) || exit 0

source "$SUBSTRATE_DIR/gate-lib.sh"
require_bin bun 'install the Substrate toolchain'
rc=0
bun --config=/dev/null --no-env-file "$SUBSTRATE_DIR/profiles/docs/helpers/docs-extras.ts" \
    verify "$REPO_ROOT" "$CONFIG" "${SUBSTRATE_FULL_INVENTORY:-$INVENTORY}" --gate || rc=$?
case "$rc" in
    0) exit 0 ;;
    10) exit 1 ;;
    *) die_infra 'docs example runner failed' ;;
esac
