#!/usr/bin/env bash
set -uo pipefail
source "$SUBSTRATE_DIR/gate-lib.sh"
require_bin bun 'install the Substrate toolchain'
rc=0
bun --config=/dev/null --no-env-file "$SUBSTRATE_DIR/profiles/docs/helpers/docs-scan.ts" inventory --gate || rc=$?
case "$rc" in
    0) exit 0 ;;
    10) exit 1 ;;
    *) die_infra 'docs inventory scanner failed' ;;
esac
