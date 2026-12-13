set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$KIT_ROOT/test/lib/slop-gate-fixture.sh"
suite_begin prose-parity-test
export XDG_CONFIG_HOME="$T/config"
export SUBSTRATE_ENGINE_BIN="${SUBSTRATE_ENGINE_BIN:-$(command -v substrate-engine)}"
mkdir -p "$XDG_CONFIG_HOME"

probe() {
    bun "$KIT_ROOT/test/lib/prose-parity-probe.ts" "$KIT_ROOT" "$PWD" "$1"
}

fixture "$T/markdown"
jq '.prose.placeholders = ["\\{\\{[A-Z_]+\\}\\}", "TBD.*"]' substrate.json > "$T/markdown-config"
cp "$T/markdown-config" substrate.json
probe markdown

fixture "$T/messages"
export CI=true
probe checkpoint
jj git init --colocate . > "$T/jj.log" 2>&1
probe bash

unset CI
cp substrate.json "$T/default-config"
jq '.prose.preset = "strict" | .prose.block = ["typography"] | .prose.placeholders = ["TBD.*"]' substrate.json > "$T/strict-config"
cp "$T/strict-config" substrate.json
jj describe -m 'chore: configure message prose' >> "$T/jj.log" 2>&1
jj new >> "$T/jj.log" 2>&1
cp "$T/default-config" substrate.json
probe strict
printf '%s passed\n' "$SUITE"
