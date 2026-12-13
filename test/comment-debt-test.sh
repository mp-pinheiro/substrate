set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
source "$KIT_ROOT/test/lib/docs-kit.sh"
suite_begin comment-debt-test
kit="$T/kit-0.4.7"
mkdir -p "$kit/bin" "$T/home" "$T/old-bin"
cp "$KIT_ROOT/bin/substrate" "$kit/bin/"
cp "$KIT_ROOT/engine.json" "$kit/"
for dir in agents core profiles skills; do ln -s "$KIT_ROOT/$dir" "$kit/$dir"; done
printf '0.4.7\n' > "$kit/VERSION"
docs_kit_copy "$KIT_ROOT" "$T/kit-1.0.0" > "$T/kit-install" 2>&1 || fail "prepare 1.x kit: $(<"$T/kit-install")"
substrate="$T/kit-1.0.0/bin/substrate"
candidate="$T/kit-1.0.0/build/substrate-engine"
engine=${SUBSTRATE_ENGINE_BIN:-$(command -v substrate-engine)}
legacy_seed='{"allow_tags":["SAFETY:","WHY:","PERF:","HACK:"]}'
directives_seed='{"policy":"directives"}'

assert_comment() {
    local path="$1" want="$2" operation="$3"
    jq -e --argjson want "$want" '.comment == $want' "$path" >/dev/null \
        || fail "$operation wrote comment config $(jq -c '.comment' "$path"), want $want"
}

for version in 0.4.7 1.0.0; do
    repo="$T/repo-$version"
    git init -q -b main --template= "$repo"
    init_engine="$engine"
    seed="$legacy_seed"
    if [ "$version" = 1.0.0 ]; then
        init_engine="$candidate"
        seed="$directives_seed"
    fi
    (cd "$repo" && HOME="$T/home" SUBSTRATE_ENGINE_BIN="$init_engine" "$T/kit-$version/bin/substrate" \
        init --profile shell --vcs git --from-worktree --repo-only) \
        > "$T/install" 2>&1 || fail "init $version: $(<"$T/install")"
    assert_comment "$repo/substrate.json" "$seed" "init $version"
    for root in .claude/skills .omp/skills; do
        if [ "$version" = 0.4.7 ]; then
            [ ! -e "$repo/$root/deslop" ] || fail "0.x installed deslop in $root"
        else
            cmp -s "$repo/$root/deslop/SKILL.md" "$KIT_ROOT/skills/deslop/SKILL.md" \
                || fail "1.x did not install deslop in $root"
        fi
    done
    cd "$repo"
    mkdir docs
    printf '# Get the value.\nvalue: 1\n# Added the new counter.\ncounter: 1\n# Changed the setting gate:allow-comment\nsetting: 1\n' > settings.yml
    printf 'The record ends with turn0search2.\n\nThe parser stopped \u2014 see the log.\n' > docs/guide.md
    cp docs/guide.md outside.md
    cp settings.yml hidden.yml
    jq --arg version "$version" '
        if $version == "1.0.0" then .comment = {policy:"intent"} else . end
        | .unscanned = ["hidden.yml"] | .prose.include = ["docs/**/*.md"]
    ' substrate.json > "$T/config"
    mv "$T/config" substrate.json
    git add -- settings.yml docs/guide.md outside.md hidden.yml
done

git init -q -b main --template= "$T/bootstrap"
(cd "$T/bootstrap" && HOME="$T/home" SUBSTRATE_ENGINE_BIN="$candidate" "$substrate" \
    bootstrap --profile shell --from-worktree --repo-only) \
    > "$T/bootstrap.out" 2>&1 || fail "bootstrap 1.0.0: $(<"$T/bootstrap.out")"
assert_comment "$T/bootstrap/substrate.json" "$directives_seed" 'bootstrap 1.0.0'

(cd "$T/repo-1.0.0" && HOME="$T/home" SUBSTRATE_NO_USER_HARNESS=0 "$substrate" __maintenance-sync user-harness) \
    > "$T/harness" 2>&1 || fail "user harness: $(<"$T/harness")"
for root in .claude/skills .omp/agent/skills; do
    [ ! -e "$T/home/$root/deslop" ] || fail "deslop installed in user $root"
done

printf '#!/usr/bin/bash\nif [ "$1" = version ]; then echo 0.4.7+release; else exit 79; fi\n' > "$T/old-bin/substrate-engine"
chmod +x "$T/old-bin/substrate-engine"
cd "$T/repo-0.4.7"
printf '%s\n' '{"source":"release","version":"0.4.7"}' > .substrate/vendor.json
legacy=$(env -u SUBSTRATE_ENGINE_SELECTED PATH="$T/old-bin:$PATH" SUBSTRATE_ENGINE_BIN="$engine" "$substrate" comments --summary) \
    || fail 'the command did not stay on the current engine'
[[ "$legacy" = $'restates-code\tblock\t1\nsettings.yml\t1' ]] || fail "0.x debt included 1.x findings: $legacy"
legacy_report=$("$substrate" report)
[[ "$legacy_report" != *'## Comment and prose debt'* ]] || fail '0.x report included the debt section'

printf 'state: steady\n' > job.yml
git add -A
git -c user.name=substrate -c user.email=substrate@localhost -c commit.gpgSign=false \
    commit --no-verify -qm 'chore: seed 0.4.7 consumer'
HOME="$T/home" SUBSTRATE_ENGINE_BIN="$candidate" "$substrate" update --apply --repo-only --from-worktree \
    > "$T/upgrade.out" 2>&1 || fail "upgrade to 1.0.0: $(<"$T/upgrade.out")"
[ "$(<.substrate/VERSION)" = 1.0.0 ] || fail 'update did not vendor 1.0.0'
assert_comment substrate.json "$legacy_seed" 'update to 1.0.0'

intent_sentence="Under this repository's comment policy, a comment states a reason, invariant, unit or external constraint the code cannot show; the hooks refuse new comments that narrate, restate or annotate the edit."
start=$(printf '{"session_id":"upgraded"}\n' | HOME="$T/home" "$candidate" hook agent-lifecycle start)
jq -e --arg sentence "$intent_sentence" '.hookSpecificOutput |
    .hookEventName == "SessionStart" and (.additionalContext | endswith($sentence))' <<< "$start" >/dev/null \
    || fail "upgraded SessionStart lost intent guidance: $start"

protect_write() {
    jq -cn --arg cwd "$PWD" --arg content "$1" \
        '{cwd:$cwd,hook_event_name:"PreToolUse",tool_name:"Write",permission_mode:"default",
          tool_input:{file_path:($cwd + "/job.yml"),content:$content}}' \
        | HOME="$T/home" "$candidate" hook protect-paths
}

printf '%s\n' 'substrate: this edit adds comments the comment policy refuses' 'job.yml:2: restates-code: # Set the state.' \
    'Delete these comments, or move the fact into names or structure. A comment that stays states a reason, invariant, unit or external constraint the code cannot show, for example: // The API drops the first request after a deploy, so retry once (#412).' \
    > "$T/refusal"
rc=0
protect_write $'state: steady\n# Set the state.\n' > "$T/write.out" 2> "$T/write.err" || rc=$?
[ "$rc" -eq 2 ] && [ ! -s "$T/write.out" ] && cmp -s "$T/refusal" "$T/write.err" \
    || fail "upgraded write did not refuse a restatement with intent guidance (exit $rc): $(<"$T/write.err")"
protect_write $'state: steady\n# Driver timeout is in milliseconds.\n' > "$T/write.out" 2>&1 \
    || fail "upgraded write refused a useful comment: $(<"$T/write.out")"
[ ! -s "$T/write.out" ] || fail "upgraded write did not silently allow a useful comment: $(<"$T/write.out")"

cd "$T/repo-1.0.0"
summary=$("$substrate" comments --summary)
want=$(printf 'change-note\tadvisory\t1\nprose/artifacts: chat-citation\tblock\t1\nprose/typography: em-dash\tadvisory\t1\nrestates-code\tblock\t1\ndocs/guide.md\t2\nsettings.yml\t2\n')
[[ "$summary" = "$want" ]] || fail "unexpected summary: $summary"
findings=$("$substrate" comments)
want=$(printf '%s\n' 'docs/guide.md:1: block prose/artifacts: chat-citation: turn0search2'
    printf 'docs/guide.md:3: advisory prose/typography: em-dash: \u2014\n'
    printf '%s\n' 'settings.yml:1: block restates-code: # Get the value.' \
        'settings.yml:3: advisory change-note: # Added the new counter.' '' 'Totals per rule:' \
        '  change-note (advisory): 1' '  prose/artifacts: chat-citation (block): 1' \
        '  prose/typography: em-dash (advisory): 1' '  restates-code (block): 1')
[[ "$findings" = "$want" ]] || fail "unexpected findings: $findings"
scoped=$(cd docs && "$substrate" comments --summary -- guide.md "$PWD/guide.md")
[[ "$scoped" = $'prose/artifacts: chat-citation\tblock\t1\nprose/typography: em-dash\tadvisory\t1\ndocs/guide.md\t2' ]] \
    || fail "unexpected path selection: $scoped"
[[ -z $("$substrate" comments --summary outside.md hidden.yml) ]] || fail 'the inventory scanned excluded paths'
printf '#!/usr/bin/env zsh\n# Added the new counter.\ncounter=1\n' > untracked
[[ $("$substrate" comments --summary untracked) = $'change-note\tadvisory\t1\nuntracked\t1' ]] \
    || fail 'an explicit shebang claim was missed'

mkdir extra
for n in {01..10}; do printf '# Added the new counter.\ncounter: 1\n' > "extra/$n.yml"; done
git add -- extra
report=$("$substrate" report)
section=$(awk '/^## Comment and prose debt$/ { show=1; print; next } /^## / { show=0 } show' <<< "$report")
for expected in '| `change-note` | advisory | 11 |' '| `restates-code` | block | 1 |' \
    '| `prose/artifacts: chat-citation` | block | 1 |' '| `prose/typography: em-dash` | advisory | 1 |' \
    '| `docs/guide.md` | 2 |' '| `settings.yml` | 2 |' '| `extra/08.yml` | 1 |' \
    'Run `substrate comments` to list findings and their locations.'; do
    grep -Fxq "$expected" <<< "$section" || fail "report missing $expected: $section"
done
[[ "$section" = *'| `docs/guide.md` | 2 |'*'| `settings.yml` | 2 |'*'| `extra/01.yml` | 1 |'* ]] \
    || fail "report did not rank files by count: $section"
[[ "$section" != *'extra/09.yml'* && "$section" != *'extra/10.yml'* ]] || fail 'report listed more than ten files'
[[ "$report" = *'| `gate:allow-comment` | 1 | 0 |'* ]] || fail 'report missed a marker that suppresses a 1.x rule'

jq '.comment.policy = "unknown"' substrate.json > "$T/bad-config"
mv "$T/bad-config" substrate.json
rc=0
"$substrate" comments --summary > "$T/output" 2> "$T/error" || rc=$?
[ "$rc" -eq 2 ] && [ ! -s "$T/output" ] && grep -Fq 'unknown' "$T/error" \
    || fail "invalid policy returned $rc: $(<"$T/error")"
report=$("$substrate" report 2> "$T/report-error") || fail 'unavailable inventory failed the report'
[[ "$report" = *'The debt scan failed.'* ]] || fail 'report hid the inventory failure'
printf 'comment-debt-test: inventory, report, kit seeds and upgrade, and skill installation verified\n'
