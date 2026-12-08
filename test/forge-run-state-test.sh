#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin forge-run-state-test

mkdir -p "$T/bin"
printf '#!/usr/bin/env bash\ncat "$RUNS_JSON"\n' > "$T/bin/curl"
chmod +x "$T/bin/curl"

run() {
    jq -cn --arg w "$1" --arg s "$2" --arg c "$3" '{workflow_id: $w, status: $s, created: $c}'
}

expect() {
    local want="$1" got
    shift
    jq -cn '{workflow_runs: $ARGS.positional}' --jsonargs "$@" > "$T/runs.json" || fail "runs fixture"
    got=$(env PATH="$T/bin:$PATH" RUNS_JSON="$T/runs.json" GITHUB_API_URL=https://forge.invalid/api/v1 \
        GITHUB_REPOSITORY=owner/repo GITHUB_TOKEN=stub \
        bash "$KIT_ROOT/core/forge.sh" run-state substrate-report.yml 2026-01-02T00:00:00Z 2>&1) \
        || fail "run-state failed: $got"
    [ "$got" = "$want" ] || fail "run-state printed '$got', want '$want' for $(cat "$T/runs.json")"
}

report=substrate-report.yml
expect waiting "$(run "$report" waiting 2026-01-02T00:00:05Z)"
expect running "$(run "$report" running 2026-01-02T00:00:05Z)"
expect finished "$(run "$report" success 2026-01-02T00:00:05Z)"
expect finished "$(run "$report" failure 2026-01-02T00:00:05Z)"
expect none "$(run "$report" success 2026-01-01T23:59:00Z)"
expect none "$(run substrate-gate.yml running 2026-01-02T00:00:05Z)" "$(run "$report" success 2026-01-01T06:00:00Z)"
expect waiting "$(run "$report" success 2026-01-02T00:00:05Z)" "$(run "$report" waiting 2026-01-02T00:03:00Z)"
expect waiting "$(run "$report" queued 2026-01-02T00:00:05Z | jq -c '.created_at = .created | del(.created)')"
expect finished "$(run "$report" completed 2026-01-02T00:00:05Z | jq -c '.created_at = .created | del(.created)')"

printf 'forge-run-state-test: waiting, running, finished and absent runs told apart\n'
