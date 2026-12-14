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

fixture "$T/table"
jj git init --colocate . > "$T/jj.log" 2>&1
printf 'The flags are:\n| Flag | Meaning |\n| --- | --- |\n| old | see %s |\n| new | old text |\n' "$artifact" > guide.md
jj describe -m 'docs: seed flag table' >> "$T/jj.log" 2>&1
jj new >> "$T/jj.log" 2>&1
sed -i 's/old text/new text/' guide.md
jq -cn --arg cwd "$PWD" '{hook_event_name:"PostToolUse",tool_name:"Bash",cwd:$cwd,tool_input:{command:"sh render"}}' |
    expect 0 "" substrate-engine hook changed-files-scan
expect 0 "checkpoint complete:" substrate-engine checkpoint --message 'docs: update the flag table' --path guide.md

fixture "$T/messages"
export CI=true
probe checkpoint
probe git-bash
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
