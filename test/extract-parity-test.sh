set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$KIT_ROOT/test/lib/slop-gate-fixture.sh"
suite_begin extract-parity-test
export XDG_CONFIG_HOME="$T/config" SUBSTRATE_ENGINE_BIN="$T/substrate-engine" PATH="$T:$PATH"
export SUBSTRATE_VENDOR_FROM_WORKTREE=1 SUBSTRATE_NO_USER_HARNESS=1
mkdir -p "$XDG_CONFIG_HOME" "$T/omp-home"
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$SUBSTRATE_ENGINE_BIN" ./cmd/substrate-engine)

claims='{
  ".cpp": {"mode":"ast","ast_lang":"cpp","markers":["//"],"block":[["/*","*/"]]},
  ".h": {"mode":"ast","ast_lang":"cpp","markers":["//"],"block":[["/*","*/"]]},
  ".go": {"mode":"ast","ast_lang":"go","markers":["//"],"block":[["/*","*/"]]},
  ".lua": {"mode":"ast","ast_lang":"lua","markers":["--"]},
  ".py": {"mode":"ast","ast_lang":"python","markers":["#"]},
  ".sh": {"mode":"ast","ast_lang":"bash","markers":["#"]},
  ".ts": {"mode":"ast","ast_lang":"typescript","markers":["//"],"block":[["/*","*/"]]},
  ".sql": {"mode":"line","markers":["--"],"block":[["/*","*/"]]},
  ".yml": {"mode":"line","markers":["#"]},
  ".tf": {"mode":"line","markers":["#","//"],"block":[["/*","*/"]],"heredoc":true},
  ".zsh": {"mode":"line","markers":["#"],"heredoc":true}
}'
for policy in intent directives; do
    fixture "$T/$policy" 1.0.0 "$policy"
    jq -c --argjson claims "$claims" '. + $claims' .substrate/langmap.json > "$T/langmap.json"
    mv "$T/langmap.json" .substrate/langmap.json
done
git init -q -b main --template= "$T/attributes"
cp -R "$T/directives/.substrate" "$T/attributes/"
jq '.comment.doc_comments = "allowed"' "$T/directives/substrate.json" > "$T/attributes/substrate.json"
HOME="$T/omp-home" bun "$KIT_ROOT/test/lib/extract-parity-probe.ts" "$KIT_ROOT" "$T/intent" "$T/directives" "$T/attributes"
printf '%s passed\n' "$SUITE"
