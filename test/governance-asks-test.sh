#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin governance-asks-test
export HOME="$T/home" XDG_CONFIG_HOME="$T/config" GIT_CONFIG_GLOBAL=/dev/null SUBSTRATE_ENGINE_BIN="$T/substrate-engine"
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$T/repo/.substrate/profiles/base"
cp "$KIT_ROOT/profiles/base/profile.json" "$T/repo/.substrate/profiles/base/profile.json"
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST CI
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$SUBSTRATE_ENGINE_BIN" ./cmd/substrate-engine)
cd "$T/repo"
git init -q -b main
bun "$KIT_ROOT/test/lib/governance-asks-probe.ts" "$KIT_ROOT" "$PWD"
printf '%s passed\n' "$SUITE"
