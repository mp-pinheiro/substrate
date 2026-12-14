set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source "$KIT_ROOT/core/status.sh"
source "$KIT_ROOT/core/install-lib.sh"

fail() { printf 'read-note-test FAIL: %s\n' "$1" >&2; exit 1; }
die() { fail "$1"; }

T=$(mktemp -d)
trap 'rm -rf -- "$T"' EXIT
home="$T/home"
mkdir -p "$home"

for version in 0.4.7 1.0.0; do
    repo="$T/repo-$version"
    kit="$T/kit-$version"
    git init -q -b main "$repo"
    mkdir -p "$kit" "$repo/.substrate" "$repo/src" "$repo/.claude"
    printf '%s\n' "$version" > "$kit/VERSION"
    printf '%s\n' "$version" > "$repo/.substrate/VERSION"
    printf '%s\n' '{".sh":{"mode":"line","markers":["#"],"profile":"shell"}}' > "$repo/.substrate/langmap.json"
    printf '# Set the state.\nstate=steady\n# Added the new counter.\n' > "$repo/src/debt.sh"
    printf 'printf "hello\\n"\n' > "$repo/src/clean.sh"
    printf '{"metrics":{"comments:src/debt.sh":2}}\n' > "$repo/substrate-baseline.json"
    (cd "$repo" && KIT_ROOT="$kit" seed_config '["shell"]')
    (cd "$repo" && project_hook_template) > "$T/settings-$version.json"
    git -C "$repo" add -A
    git -C "$repo" -c user.name=substrate -c user.email=substrate@localhost commit -qm 'chore: seed read note fixture'
done

legacy="$T/repo-0.4.7"
live="$T/repo-1.0.0"
jq -e '.comment == {allow_tags:["SAFETY:","WHY:","PERF:","HACK:"]}' "$legacy/substrate.json" >/dev/null \
    || fail 'legacy seed lost its exact comment config'
jq -e '.comment == {policy:"directives"}' "$live/substrate.json" >/dev/null \
    || fail '1.x seed did not default to directives without allow tags'
jq -e 'all(.hooks.PostToolUse[]; .matcher != "Read")' "$T/settings-0.4.7.json" >/dev/null \
    || fail 'legacy project template registered Read'

read_command() {
    jq -er '.hooks.PostToolUse[] | select(.matcher == "Read") | .hooks[] | select(.type == "command") | .command' "$1"
}

HOME="$home" SUBSTRATE_NO_USER_HARNESS=0 install_user_harness >/dev/null || fail 'user harness install failed'
source "$KIT_ROOT/core/verify.sh"
module="$home/.omp/agent/extensions/substrate-quality/read-note.ts"
mv -- "$module" "$T/read-note.ts"
verify_out=$(HOME="$home" verify_omp_runtime 2>&1) && fail 'verify accepted a missing installed read-note module'
doctor_out=$(cd "$legacy" && HOME="$home" "$KIT_ROOT/bin/substrate" doctor 2>&1)
mv -- "$T/read-note.ts" "$module"
[[ "$verify_out" = *'OMP runtime is not installed'* ]] || fail "verify did not diagnose the missing read-note module: $verify_out"
[[ "$doctor_out" != *'user-level omp extension current'* ]] || fail 'doctor missed the missing read-note module in a 0.x repository'
user_read=$(read_command "$home/.claude/settings.json") || fail 'installed user Read hook missing'
project_read=$(read_command "$T/settings-1.0.0.json") || fail '1.x project Read hook missing'
[ "$project_read" = 'substrate-engine hook read-note' ] || fail 'project Read does not delegate to the engine'

run_read() {
    local project="$1" cwd="$2" session="$3" command="$4" file="${5:-src/debt.sh}" agent="${6:-}"
    jq -nc --arg cwd "$cwd" --arg session "$session" --arg file "$file" --arg agent "$agent" \
        '{cwd:$cwd,session_id:$session,agent_id:$agent,tool_name:"Read",hook_event_name:"PostToolUse",tool_input:{file_path:($cwd + "/" + $file)}}' \
        | (cd "$project" && HOME="$home" CLAUDE_PROJECT_DIR="$project" /usr/bin/bash -c "$command")
}

note="Substrate: this file has 2 grandfathered comment(s) recorded as debt in substrate-baseline.json. They are not this repository's comment style. This repository allows no authored comments except machine directives, so put the fact in names or structure; new or edited comments are refused."

assert_note() {
    jq -e --arg note "$note" '.hookSpecificOutput |
        .hookEventName == "PostToolUse" and .additionalContext == $note' "$1" >/dev/null \
        || fail "unexpected Read hook context: $(<"$1")"
}

mkdir "$T/old-bin"
printf '#!/usr/bin/bash\nprintf "unexpected engine call\\n" >&2\nexit 77\n' > "$T/old-bin/substrate-engine"
chmod +x "$T/old-bin/substrate-engine"
for project in "$legacy" "$live"; do
    PATH="$T/old-bin:$PATH" run_read "$project" "$legacy" legacy-user "$user_read" > "$T/read.out" 2>&1 \
        || fail 'launcher called the engine for a 0.x read'
    [ ! -s "$T/read.out" ] || fail '0.x user hook produced output'
done

run_read "$live" "$live" live-user "$user_read" > "$T/read.out"
assert_note "$T/read.out"
printf '0.4.7\n' > "$live/.substrate/VERSION"
run_read "$live" "$live" live-downgraded-user "$user_read" > "$T/read.out"
assert_note "$T/read.out"
printf '1.0.0\n' > "$live/.substrate/VERSION"
run_read "$live" "$live" live-user-clean "$user_read" src/clean.sh > "$T/read.out" 2>&1
[ ! -s "$T/read.out" ] || fail "user launcher noted a clean tracked file: $(<"$T/read.out")"
cp "$T/settings-0.4.7.json" "$legacy/.claude/settings.json"
cp "$T/settings-1.0.0.json" "$live/.claude/settings.json"
run_read "$live" "$live" live-project "$user_read" > "$T/read.out" 2>&1
[ ! -s "$T/read.out" ] || fail 'user launcher duplicated the registered project Read hook'
run_read "$live" "$live" live-project "$project_read" > "$T/read.out"
assert_note "$T/read.out"
run_read "$live" "$live" live-project "$project_read" > "$T/read.out" 2>&1
[ ! -s "$T/read.out" ] || fail 'project Read repeated the note for the same session'
for agent in child-one child-two; do
    run_read "$live" "$live" live-project "$project_read" src/debt.sh "$agent" > "$T/read.out"
    assert_note "$T/read.out"
    run_read "$live" "$live" live-project "$project_read" src/debt.sh "$agent" > "$T/read.out"
    [ ! -s "$T/read.out" ] || fail "project Read repeated the note in $agent"
done
run_read "$live" "$live" live-project-clean "$project_read" src/clean.sh > "$T/read.out" 2>&1
[ ! -s "$T/read.out" ] || fail "project Read noted a clean tracked file: $(<"$T/read.out")"

for repo in "$legacy" "$live"; do
    out=$(cd "$repo" && HOME="$home" "$KIT_ROOT/bin/substrate" doctor 2>&1)
    grep -Fq 'claude hooks wired' <<< "$out" || fail "doctor rejected the rendered settings in $repo"
done
jq '.hooks.PostToolUse |= map(select(.matcher != "Read"))' "$T/settings-1.0.0.json" > "$live/.claude/settings.json"
out=$(cd "$live" && HOME="$home" "$KIT_ROOT/bin/substrate" doctor 2>&1)
grep -Fq 'PostToolUse hook registration missing or malformed: substrate-engine hook read-note' <<< "$out" \
    || fail 'doctor did not report the missing 1.x Read hook'

map_repo="$T/committed-invalid-map"
git -C "$live" worktree add -q --detach "$map_repo"
printf '{".sh":{"mode":"broken"}}\n' > "$map_repo/.substrate/langmap.json"
git -C "$map_repo" add .substrate/langmap.json
git -C "$map_repo" -c user.name=substrate -c user.email=substrate@localhost commit -qm 'chore: record broken claims'
printf '{".sh":{"mode":"line","markers":["#"]}}\n' > "$map_repo/.substrate/langmap.json"
printf '{"comment":{"policy":"intent"}}\n' > "$map_repo/substrate.json"

for exemption in unscanned disabled; do
    exempt_repo="$T/note-$exemption"
    git -C "$live" worktree add -q --detach "$exempt_repo"
    case "$exemption" in
        unscanned) filter='.unscanned += ["src/debt.sh"]' ;;
        disabled) filter='.checks.disabled += ["10-comments.sh"]' ;;
    esac
    jq "$filter" "$exempt_repo/substrate.json" > "$T/exempt-config"
    mv "$T/exempt-config" "$exempt_repo/substrate.json"
    git -C "$exempt_repo" add substrate.json
    git -C "$exempt_repo" -c user.name=substrate -c user.email=substrate@localhost commit -qm "chore: exempt read fixture ($exemption)"
done

probe=$(HOME="$home" bun "$KIT_ROOT/test/lib/read-note-probe.ts" \
    "$home/.omp/agent/extensions/substrate-quality.ts" "$live" "$legacy" "$map_repo" "$T/note-unscanned" "$T/note-disabled") \
    || fail 'omp read note probe failed'
jq -e --arg note "$note" '.first == ("\n[substrate comment debt]\n" + $note) and
    .child == .first and .second == null and .legacy == null' <<< "$probe" || fail "unexpected omp read results: $probe"

HOME="$home" verify_omp_runtime >/dev/null || fail 'verify did not recognize the runtime that actually loaded'
out=$(cd "$live" && HOME="$home" "$KIT_ROOT/bin/substrate" doctor 2>&1)
grep -Fq 'omp runtime loaded:' <<< "$out" || fail "doctor did not recognize the runtime that actually loaded: $out"
printf '\n' >> "$module"
verify_out=$(HOME="$home" verify_omp_runtime 2>&1) && fail 'verify accepted a stale read-note module'
doctor_out=$(cd "$legacy" && HOME="$home" "$KIT_ROOT/bin/substrate" doctor 2>&1)
[[ "$verify_out" = *'OMP runtime is stale'* ]] || fail "verify hid the stale read-note module: $verify_out"
[[ "$doctor_out" = *'user-level omp extension stale'* ]] || fail 'doctor hid the stale read-note module in a 0.x repository'

session_start() {
    (cd "$1" && printf '{"session_id":"read-note-start"}\n' | substrate-engine hook agent-lifecycle start)
}
assert_policy() {
    session_start "$1" | jq -e --arg sentence "$2" '.hookSpecificOutput |
        .hookEventName == "SessionStart" and (.additionalContext | endswith($sentence))' >/dev/null
}
assert_policy "$live" 'This repository allows no authored comments except machine directives, and the hooks refuse any other new comment.' \
    || fail 'directives sentence missing from SessionStart'
printf '{"comment":{"policy":"intent"}}\n' > "$live/substrate.json"
assert_policy "$live" 'This repository allows no authored comments except machine directives, and the hooks refuse any other new comment.' \
    || fail 'a policy switch took effect before it was committed'
git -C "$live" add substrate.json
git -C "$live" -c user.name=substrate -c user.email=substrate@localhost commit -qm 'chore: choose intent'
assert_policy "$live" "Under this repository's comment policy, a comment states a reason, invariant, unit or external constraint the code cannot show; the hooks refuse new comments that narrate, restate or annotate the edit." \
    || fail 'intent sentence missing from SessionStart'
session_start "$legacy" | jq -e '.hookSpecificOutput.additionalContext | endswith("Never commit or push directly.")' >/dev/null \
    || fail 'legacy SessionStart gained policy context'

printf 'read-note-test: seeds, Claude wiring, session policy, and omp read dedupe passed\n'
