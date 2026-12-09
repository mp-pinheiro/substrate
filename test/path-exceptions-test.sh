#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"

scratch_suite path-exceptions-test
git add -A
git commit -qm 'feat: seed' || fail "seed commit failed"

set_lists() {
    jq "$1" substrate.json > "$T/config.json" || fail "config edit failed: $1"
    cat "$T/config.json" > substrate.json
}

write_hook() {
    jq -cn --arg path "$1" '{hook_event_name: "PreToolUse", tool_input: {file_path: $path}}' \
        | substrate-engine hook protect-paths >/dev/null 2>&1
}

shell_guard() {
    jq -cn --arg command "$1" '{hook_event_name: "PreToolUse", tool_input: {command: $command}}' \
        | substrate-engine hook protect-command >/dev/null 2>&1
}

scan_report() {
    substrate-engine hook changed-files-scan </dev/null 2>&1
}

expect() {
    local want="$1" label="$2" rc=0
    shift 2
    "$@" || rc=$?
    [ "$rc" -eq "$want" ] || fail "$label: exit $rc, want $want"
}

same_verdict() {
    local path="$1" want="$2" code=0 report
    [ "$want" = allow ] || code=2
    expect "$code" "write hook on $path" write_hook "$path"
    expect "$code" "shell guard on $path" shell_guard "printf 'A=1' >> $path"
    mkdir -p "$(dirname -- "$path")"
    printf 'A=1\n' > "$path"
    report=$(scan_report)
    rm -f -- "$path"
    if grep -qF "protected path written outside the write hook: $path " <<< "$report"; then
        [ "$want" = block ] || fail "scan reported $path, want $want"
    else
        [ "$want" = allow ] || fail "scan did not report $path: $report"
    fi
}

set_lists '.protected_paths = [
    {match: ".env*", except: [".env.example"]},
    {match: "**/.env*", except: ["**/.env.example"]}
]'
same_verdict .env block
same_verdict .env.production block
same_verdict apps/web/.env.local block
same_verdict .env.example allow
same_verdict apps/web/.env.example allow

expect 2 "copy onto a protected destination" shell_guard 'cp .env.example .env.local'
expect 0 "redirection into the exception" shell_guard "printf 'A=1' >> .env.example"

ln -s .env.production .env.example
expect 2 "write hook on an exception that is a symlink" write_hook .env.example
expect 2 "shell guard on an exception that resolves to a protected file" shell_guard "printf 'A=1' >> .env.example"
rm -f .env.example

set_lists '.protected_paths = [{match: ".env*", excpet: [".env.example"]}]'
expect 2 "write hook under an invalid entry" write_hook notes.txt
expect 2 "shell guard under an invalid entry" shell_guard 'ls'
printf 'note\n' > notes.txt
rc=0
report=$(scan_report) || rc=$?
[ "$rc" -eq 2 ] || fail "scan under an invalid entry: exit $rc, want 2: $report"
grep -qF 'protected_paths and ask_paths entries' <<< "$report" || fail "scan did not name the invalid entry: $report"

set_lists '.protected_paths = [{"pattern":"notes.txt"}]'
printf '0.4.7\n' > .substrate/VERSION
git add -A && git commit -qm 'test: seed legacy list' --no-verify || fail 'commit legacy config'
rm notes.txt
expect 0 '0.x deletion with a previously accepted legacy entry' scan_report
printf '1.0.0\n' > .substrate/VERSION
git add .substrate/VERSION && git commit -qm 'test: upgrade fixture kit' --no-verify || fail 'commit 1.x kit'
rc=0
report=$(scan_report) || rc=$?
[ "$rc" -eq 2 ] && [[ "$report" == *'protected_paths and ask_paths entries'* ]] \
    || fail "1.x deletion-only scan did not reject legacy entry: exit $rc: $report"

printf 'path-exceptions-test: write hook, shell guard and scan agree on 5 paths; symlink and invalid entry fail closed\n'
