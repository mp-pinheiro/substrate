#!/usr/bin/env bash
set -uo pipefail
version=$(<"$SUBSTRATE_DIR/VERSION") || exit 0
version=${version%%$'\n'*}
major=${version%%.*}
[[ "$major" =~ ^[0-9]+$ ]] && [ "$major" -ge 1 ] || exit 0
source "$SUBSTRATE_DIR/gate-lib.sh"
source "$SUBSTRATE_DIR/dependency-lock-base.sh"
dependency_lock_check package.json bun "$SUBSTRATE_DIR/profiles/typescript/helpers/dependency-lock.ts" --config=/dev/null --no-env-file --no-install
