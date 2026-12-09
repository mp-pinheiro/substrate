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

mkdir -p "$T/work/core" "$T/work/test"
cp "$KIT_ROOT/core/forge.sh" "$T/work/core/"
cp "$KIT_ROOT/test/report-e2e.sh" "$T/work/test/"
cat > "$T/bin/curl" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
transport=${0##*/}
endpoint=
for arg; do
    case "$arg" in
        https://forge.invalid/api/v1/repos/owner/repo/* | repos/owner/repo/*)
            endpoint=${arg#*repos/owner/repo/} ;;
    esac
done
case "$endpoint" in
    'actions/workflows/substrate-report.yml/dispatches')
        if [ "$transport" = curl ]; then
            [[ "$*" == *' -X POST '* ]] || exit 2
            payload=${!#}
        else
            [ "$*" = 'api --method POST repos/owner/repo/actions/workflows/substrate-report.yml/dispatches --input -' ] || exit 2
            payload=$(cat)
        fi
        jq -er 'select(.ref == "fixture") | .inputs.audit_id' <<< "$payload" > "$AUDIT_ID"
        ;;
    'actions/runs?workflow_id=substrate-report.yml&page=1&limit=50' | 'actions/workflows/substrate-report.yml/runs?event=workflow_dispatch&per_page=50')
        [ "$RUN_STATE" != offline ] || exit 7
        jq -cn --arg dispatch "$(cat "$AUDIT_ID")" --arg state "$RUN_STATE" --arg transport "$transport" '
          def run($id; $title; $event; $workflow; $status):
            if $transport == "curl" then
                {id:$id, title:$title, trigger_event:$event, workflow_id:$workflow, status:$status}
            else
                {id:$id, display_title:$title, event:$event}
                + (if $status == "waiting" then {status:"queued"} else {status:"completed", conclusion:$status} end)
            end;
          {workflow_runs: [
            (if $state != "absent" then run(21; $dispatch; "workflow_dispatch"; "substrate-report.yml"; $state) else empty end),
            run(22; ($dispatch + "-extra"); "workflow_dispatch"; "substrate-report.yml"; "waiting"),
            run(23; $dispatch; "schedule"; "substrate-report.yml"; "success"),
            (if $transport == "curl" then run(24; $dispatch; "workflow_dispatch"; "other-workflow.yml"; "success") else empty end)
          ]}'
        ;;
    'issues?state=open&labels=substrate-report&limit=1' | 'issues?labels=substrate-report&state=open')
        [ "$RUN_STATE" != lookup-offline ] || exit 7
        if [ "$transport" = curl ]; then printf '[{"number":7}]\n'; else printf '7\n'; fi
        ;;
    'issues/7')
        marker=$(cat "$AUDIT_ID")
        [ "$ISSUE_STATE" = current ] || marker="$marker-extra"
        jq -cn --arg body "$(printf '# Substrate maintenance report\n\n## Duplicate code\n\n<!-- substrate-report-audit: %s -->' "$marker")" \
            '{title:"Substrate maintenance report: cleanup candidates", body:$body}'
        ;;
    *)
        [ "$*" != 'auth token' ] || exit 1
        printf 'unexpected %s call: %s\n' "$transport" "$*" >&2
        exit 2
        ;;
esac
SH
chmod +x "$T/bin/curl" || fail "make local transports executable"
ln -s curl "$T/bin/gh" || fail "link GitHub transport"

check_dispatch() {
    local want_rc="$1" want_output="$2" state="$3" issue="$4" out rc=0
    shift 4
    rm -f "$T/dispatch-id"
    out=$(timeout --kill-after=1s 8s env -i PATH="$T/bin:$PATH" AUDIT_ID="$T/dispatch-id" \
        GITHUB_REF_NAME=fixture CI=true SUBSTRATE_FORGE_API="$api" SUBSTRATE_FORGE_SLUG=owner/repo \
        SUBSTRATE_FORGE_TOKEN=stub RUN_STATE="$state" ISSUE_STATE="$issue" "$@" \
        bash "$T/work/test/report-e2e.sh" --single-poll 2>&1) || rc=$?
    [ "$rc" -eq "$want_rc" ] || fail "$api ($state/$issue): report-e2e rc $rc, want $want_rc: $out"
    grep -Fq -- "$want_output" <<< "$out" || fail "$api ($state/$issue): report-e2e missing '$want_output': $out"
    case "$state" in
        lookup-offline | no-token) [ ! -e "$T/dispatch-id" ] || fail "$api: dispatched without prerequisites" ;;
        *) [ -s "$T/dispatch-id" ] || fail "$api: no dispatch reached the local transport" ;;
    esac
}

for api in https://forge.invalid/api/v1 https://api.github.com; do
    check_dispatch 69 'run 21 waiting' waiting unrelated
    check_dispatch 1 'run - none' absent current
    check_dispatch 1 'run 21 failed' failure current
    check_dispatch 1 'no queue issue update attributable' success unrelated
    check_dispatch 0 'queue issue verified for report run 21' success current
    check_dispatch 1 'run - unknown' offline unrelated
    check_dispatch 1 'open-issue lookup failed' lookup-offline unrelated
    check_dispatch 69 'no forge token and no runner repository' no-token unrelated SUBSTRATE_FORGE_TOKEN=
    check_dispatch 1 'no usable token on the forge runner' no-token unrelated SUBSTRATE_FORGE_TOKEN= GITHUB_REPOSITORY=owner/repo
done
printf 'forge-run-state-test: report evidence tracks the dispatched run and issue update\n'
