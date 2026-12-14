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
(
    fixture "$T/candidate-only"
    git config core.hooksPath /dev/null
    jq '.checks.disabled = ["10-comments.sh","11-prose.sh"]' substrate.json > "$T/disabled-config"
    cp "$T/disabled-config" substrate.json
    printf '# Retry the scheduler after the deploy.\nprintf "x\\n"\n' > extra.sh
    printf '\nThe report also shows %s.\n' "$artifact" >> guide.md
    git add -A
    git commit -qm 'chore: disable slop checks in the initial policy'
    push_event "$(printf '%040d' 0)" "$(git rev-parse HEAD)"
    expect 0 '10-comments.sh: disabled in substrate.json' ci push substrate-engine gate
    grep -Fq '11-prose.sh: disabled in substrate.json' "$T/out" || fail 'the first push did not honor the prose check setting'
    git rm -q substrate.json
    git commit -qm 'chore: remove the comparison policy'
    cp "$T/disabled-config" substrate.json
    expect 0 '11-prose.sh: disabled in substrate.json' substrate-engine gate
    git add substrate.json
    printf '%s\n' '{".sh":{"mode":"bogus","profile":"base"}}' > .substrate/langmap.json
    git add .substrate/langmap.json
    git commit -qm 'chore: seed an invalid committed language map'
    git show HEAD~2:.substrate/langmap.json > .substrate/langmap.json
    expect 0 'committed .substrate/langmap.json is invalid' substrate-engine gate
    grep -Fq '10-comments.sh: disabled in substrate.json' "$T/out" || fail 'the invalid committed map suppressed the candidate setting'
    git update-ref -d refs/heads/main
    git read-tree --empty
    git add -A
    expect 0 '10-comments.sh: disabled in substrate.json' substrate-engine gate
    jq '.comment.task_format = ".*"' "$T/disabled-config" > substrate.json
    expect 1 'comment.task_format must require a task reference' substrate-engine gate
    jq '.comment.task_format = "TODO "' "$T/disabled-config" > substrate.json
    expect 1 'comment.task_format must require a task reference' substrate-engine gate
    jq '.comment.task_format = "^(TODO --|FIXME —) "' "$T/disabled-config" > substrate.json
    expect 1 'comment.task_format must require a task reference' substrate-engine gate
)
(
    fixture "$T/scoped-shebang" 1.0.0 intent
    jq '.__shebang__ = [{"match":["bash"],"entry":{"profile":"base","mode":"line","markers":["#"]}}]' \
        .substrate/langmap.json > "$T/scoped-map"
    mv "$T/scoped-map" .substrate/langmap.json
    printf '#!/usr/bin/env -S bash\nprintf "seed\\n"\n' > tool
    git add .substrate/langmap.json tool
    git -c core.hooksPath=/dev/null commit -qm 'chore: claim the extensionless script'
    expect 0 'gate: all checks passed' substrate-engine gate
    printf 'printf "a\\n"\n# Now we parse the header here.\nprintf "b\\n"\n' > tool
    expect 1 'tool:2: narration:' substrate-engine gate
    ! grep -Fq 'claimed by no profile' "$T/out" || fail 'changing the shebang discarded the committed claim'
)
(
    fixture "$T/unrelated-policy-config" 1.0.0 intent
    printf 'printf "a\\n"\n# The scheduler keeps one queue per tenant.\n# Each tenant drains in insertion order.\nprintf "b\\n"\n# The drain stops when the tenant exceeds its quota.\n# Quota windows reset every minute.\nprintf "c\\n"\n' > runs.sh
    git add runs.sh
    git commit -qm 'feat: add the scheduler fixture'
    git update-ref refs/remotes/origin/main HEAD
    jq '.protected_paths = ["*.env"] | .budgets.max_file_lines = 2000' substrate.json > "$T/irrelevant-settings.json"
    mv "$T/irrelevant-settings.json" substrate.json
    git commit -qam 'chore: change settings unrelated to slop'
    sed '4d' runs.sh > "$T/runs"
    mv "$T/runs" runs.sh
    expect 0 'findings on unchanged text in comments:runs.sh; the next checkpoint records them' substrate-engine gate
    ! grep -Fq 'before committing a configuration change' "$T/out" || fail 'the gate treated an unrelated setting as a slop policy change'
    expect 0 'checkpoint complete:' checkpoint --path runs.sh
    git show HEAD:substrate-baseline.json | jq -e '.metrics["comments:runs.sh"] == 1' >/dev/null \
        || fail 'the checkpoint did not record the contextual comment count'
)
printf '%s passed\n' "$SUITE"
