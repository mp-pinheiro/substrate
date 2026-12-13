set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source "$KIT_ROOT/test/lib/slop-gate-fixture.sh"
suite_begin config-slop-parity-test
export HOME="$T/home" XDG_CONFIG_HOME="$T/config"
mkdir -p "$HOME" "$XDG_CONFIG_HOME"

eval "base_$(declare -f install_vcs_hooks)"
install_vcs_hooks() {
    base_install_vcs_hooks "$@" || return
    jq -c '. + {".js":{"profile":"base","mode":"line","markers":["//"],"block":[["/*","*/"]]}}' .substrate/langmap.json > "$T/langmap"
    mv "$T/langmap" .substrate/langmap.json
    printf '%s\n' 'export function reserve() { return 1; }' > lib.js
    if [ "$PWD" = "$T/repair" ]; then
        jq '.comment.task_format = "("' substrate.json > "$T/broken"
        mv "$T/broken" substrate.json
        git config core.hooksPath /dev/null
    fi
}

fixture "$T/intent" 1.0.0 intent
fixture "$T/repair" 1.0.0 intent
bun "$KIT_ROOT/test/lib/config-slop-parity-probe.ts" "$KIT_ROOT" "$T/intent" "$T/repair"
printf '%s passed\n' "$SUITE"
