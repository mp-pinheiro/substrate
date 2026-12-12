#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin commit-forms-test

engine="${SUBSTRATE_ENGINE_BIN:-$(command -v substrate-engine)}"
export HOME="$T/home" XDG_CONFIG_HOME="$T/config" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export SUBSTRATE_TEST_ALIAS=commit
unset REPO_ROOT SUBSTRATE_DIR GIT_DIR GIT_WORK_TREE JJ_CONFIG CI
mkdir -p "$HOME" "$XDG_CONFIG_HOME"

one="$T/kit-one"
zero="$T/kit-zero"
outside="$T/ungoverned repo"
for repo in "$one" "$zero" "$outside"; do
    jj git init --colocate "$repo" >/dev/null 2>&1
    jj -R "$repo" config set --repo aliases.finish '["commit"]'
    jj -R "$repo" config set --repo aliases.chain '["finish"]'
    jj -R "$repo" config set --repo aliases.shell-commit '["util", "exec", "--", "bash", "-c", "jj --no-pager ci"]'
    jj -R "$repo" config set --repo aliases.argv-commit '["util", "exec", "--", "git", "--no-pager", "commit"]'
    jj -R "$repo" config set --repo aliases.shell-log '["util", "exec", "--", "bash", "-c", "jj --no-pager log"]'
    git -C "$repo" config alias.ci commit
    git -C "$repo" config alias.shell-commit '!git --no-pager commit'
    git -C "$repo" config alias.shell-log '!git -c core.pager=cat log'
    printf '[aliases]\nfrom-file = ["describe"]\n' > "$repo/aliases.toml"
done
mkdir -p "$one/.substrate" "$zero/.substrate" "$one/subdir" "$zero/subdir"
mkdir -p "$outside/subdir"
printf '1.0.0\n' > "$one/.substrate/VERSION"
printf '0.4.7\n' > "$zero/.substrate/VERSION"
for repo in "$one" "$zero"; do
    target="$repo/alias-target"
    jj git init --colocate "$target" >/dev/null 2>&1
    jj -R "$target" config set --repo aliases.finish '["log"]'
    jj -R "$target" config set --repo aliases.scoped '["commit"]'
    git -C "$target" config alias.ci log
    git -C "$target" config alias.scoped commit
    ln -s "$repo/subdir" "$outside/${repo##*/}-link"
    ln -s "$outside/subdir" "$repo/outside-link"
done

probe() {
    local template="$1" want_one="$2" want_zero="$3" omp_zero="${4:-$3}" root command want got payload output
    for root in "$one" "$zero"; do
        if [ "$root" = "$one" ]; then want="$want_one"; else want="$want_zero"; fi
        command=${template//@checkout@/${root##*/}}
        payload=$(jq -cn --arg command "$command" --arg cwd "$root" \
            '{hook_event_name:"PreToolUse",tool_name:"Bash",cwd:$cwd,tool_input:{command:$command}}')
        got=0
        output=$(REPO_ROOT="$root" "$engine" hook protect-command <<< "$payload" 2>&1) || got=$?
        [ "$got" = "$want" ] || fail "${root##*/}: want $want, got $got for $command ($output)"
        if [ "$got" = 2 ]; then
            [[ $output == *'Substrate checkpoint transaction'* ]] || fail "wrong denial for $command ($output)"
        fi
    done
    jq -cn --arg command "$template" --argjson one "$want_one" --argjson zero "$omp_zero" \
        '{command:$command,one:$one,zero:$zero}' >> "$T/cases.jsonl"
}

probe 'jj commit -m "fix: x"' 2 2
probe 'jj --no-pager commit -m "fix: x"' 2 0 2
probe 'jj --ignore-working-copy squash' 2 0 2
probe 'jj --color=never describe -m "fix: x"' 2 0 2
probe 'jj --config ui.color=never commit -m "fix: x"' 2 0
probe 'jj ci -m "fix: x"' 2 0
probe 'jj desc -m "fix: x"' 2 0
probe 'jj split -m "fix: x" a.txt' 2 0
probe 'jj metaedit -m "fix: x"' 2 0
probe 'git -c user.name=x commit -m "fix: x"' 2 0 2
probe 'git --no-pager commit -m "fix: x"' 2 0 2
probe 'git --work-tree=. commit -m "fix: x"' 2 0 2

probe 'jj --debug --quiet --no-integrate-operation --ignore-immutable --at-operation @ --color never commit' 2 0
probe 'jj --at-op=@ --repository=. --no-pager ci' 2 0
probe 'jj -R . --config k=v commit' 2 0
probe 'jj --config-file aliases.toml from-file' 2 0
probe 'jj --config-file=aliases.toml from-file' 2 0
probe 'git -P --no-replace-objects --namespace=ns --exec-path=/tmp --git-dir .git --work-tree . commit' 2 0 2
probe 'git --config-env=alias.envci=SUBSTRATE_TEST_ALIAS envci' 2 0
probe 'git --config-env alias.envci=SUBSTRATE_TEST_ALIAS envci' 2 0
probe 'git --git-dir=.git --work-tree=. commit' 2 0 2
probe 'git -C subdir -C .. -c x=y commit' 2 0 2

probe 'jj finish' 2 0
probe 'jj chain' 2 0
probe 'git ci' 2 0
probe 'jj -R alias-target finish' 0 0
probe 'jj -R alias-target scoped' 2 0
probe 'git -C alias-target ci' 0 0
probe 'git -C alias-target scoped' 2 0
probe 'jj shell-commit' 2 0
probe 'jj argv-commit' 2 0
probe "jj util --ignore-working-copy exec -- bash -c 'jj --config k=v commit'" 2 0
probe 'git shell-commit' 2 0
probe 'git -c alias.inline=commit inline' 2 0
probe $'jj --config \'aliases.inline=["commit"]\' inline' 2 0
probe $'jj --config \'aliases.ci=["log"]\' ci' 0 0
probe $'jj inline --config \'aliases.inline=["commit"]\'' 2 0
probe $'jj ci --config \'aliases.ci=["log"]\'' 0 0
probe 'git shell-log' 0 0
probe 'jj shell-log' 0 0

probe 'jj --no-pager log' 0 0
probe 'jj --color=never status' 0 0
probe 'jj --config ui.paginate=never diff' 0 0
probe 'git -c core.pager=cat log' 0 0
probe 'printf "%s\n" "jj --no-pager commit"' 0 0
probe $'cat <<\'TEXT\' # illustration\njj --no-pager commit\nTEXT\n' 0 0 2
probe $'cat <<\'TEXT\'\nnotes\nTEXT\njj ci' 2 0
probe "jj -R '$outside' --no-pager commit" 0 0
probe "jj --repository='$outside' --no-pager commit" 0 0 2
probe "jj --repository '$outside' finish" 0 0
probe "jj --no-pager ci -R '$outside'" 0 0
probe "jj commit --repository='$outside'" 0 2 2
probe "git -C '$outside' -c x=y commit" 0 0
probe "git --git-dir='$outside/.git' --work-tree '$outside' ci" 0 0
probe "cd -- '$outside' && jj commit" 0 2
probe "cd '$outside' && git ci" 0 0
probe "cd -- '$outside/missing'; jj ci" 2 0

for wrapper in 'env -C ' 'env -C' 'env --chdir=' 'env --chdir ' 'sudo -D ' 'sudo -D' 'sudo --chdir=' 'sudo --chdir '; do
    probe "cd -- '$outside' && ${wrapper}'../@checkout@' jj --no-pager commit" 2 0
    probe "${wrapper}'../${outside##*/}' git --no-pager commit" 0 0
done
probe "cd -- '$outside' && /usr/bin/env -u MISSING -iC'../@checkout@' -- sh -c 'jj ci'" 2 0
probe "cd -- '$outside' && env -C .. env --chdir=./@checkout@ jj finish" 2 0
probe "cd -- '$outside' && sudo --user=root --chdir '../@checkout@' git ci" 2 0
probe "env -C '$outside' true; jj ci" 2 0
probe "cd -- '$outside' && env -C '@checkout@-link/..' jj --no-pager commit" 2 0
probe "env --chdir=outside-link/.. jj --no-pager commit" 0 0
probe "cd -- '$outside' && cd '@checkout@-link/..' && jj --no-pager commit" 0 0 2

probe "bash -c 'jj --config k=v commit'" 2 0
probe "bash -ce 'jj --no-pager commit'" 2 0
probe "sh -c 'git --no-pager ci'" 2 0
probe "eval 'jj --no-pager describe'" 2 0
probe 'save() { jj --no-pager squash; }; save' 2 0
probe "unused() { cd -- '$outside'; }; jj ci" 2 0
probe "cd -- '$outside' | cat; jj ci" 2 0
probe "cd -- '$outside' & jj ci" 2 0
probe "bash -c \"cd '$outside' && jj ci\"" 0 0

export COMMIT_FORMS_ENGINE="$engine" COMMIT_FORMS_TRACE="$T/protect-command-calls"
cat > "$T/traced-engine" <<'SH'
#!/usr/bin/env bash
if [[ ${1:-} == hook && ${2:-} == protect-command ]]; then
    printf 'protect-command\n' >> "$COMMIT_FORMS_TRACE"
fi
exec "$COMMIT_FORMS_ENGINE" "$@"
SH
chmod +x "$T/traced-engine"
SUBSTRATE_ENGINE_BIN="$T/traced-engine" bun "$KIT_ROOT/test/lib/commit-forms-omp.ts" "$KIT_ROOT" "$T/cases.jsonl" "$one" "$zero"
printf '%s passed\n' "$SUITE"
