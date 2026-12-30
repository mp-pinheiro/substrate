#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=test/lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin completion-test

mkdir -p "$T/bin" "$T/repo/src" "$T/repo/substrate-profiles/house" "$T/zsh" "$T/zsh-autoload/functions"
ln -s "$KIT_ROOT/bin/substrate" "$T/bin/substrate"
export PATH="$T/bin:$PATH" HOME="$T" LOG="$T/log" TERM=xterm
cd "$T/repo" || exit 9
git init -q -b main
git -c user.name=substrate -c user.email=substrate@localhost commit -q --allow-empty -m init
git branch release-line
printf '{}\n' > substrate.json
printf '{"claims":{}}\n' > substrate-profiles/house/profile.json
printf '{"metrics":{"dup_pct":1.5,"comments:src/app.ts":2,"comments:web/(shop)/page.tsx":1}}\n' > substrate-baseline.json
: > src/app.ts

for shell in bash zsh fish; do
    substrate completion "$shell" > "$T/script.$shell" || fail "completion $shell exited $?"
done
substrate completion tcsh > "$T/out" 2>&1 && fail "an unknown shell was accepted"
grep -q 'usage: substrate completion bash|zsh|fish' "$T/out" || fail "an unknown shell printed no usage"

cat > "$T/bashrc" <<'SH'
source <(substrate completion bash)
bind -x '"\C-g": printf "%s\n" "$READLINE_LINE" >> "$LOG"'
PS1='READY>'
SH
cat > "$T/zsh/widgets" <<'SH'
log-line() { print -r -- "$BUFFER" >> "$LOG" }
zle -N log-line
bindkey '^G' log-line
PS1='READY>'
SH
cat > "$T/zsh/.zshrc" <<'SH'
autoload -Uz compinit && compinit -u -d "$HOME/zsh/dump"
source <(substrate completion zsh)
source "$HOME/zsh/widgets"
SH
cp "$T/script.zsh" "$T/zsh-autoload/functions/_substrate"
cat > "$T/zsh-autoload/.zshrc" <<'SH'
fpath=("$HOME/zsh-autoload/functions" $fpath)
autoload -Uz compinit && compinit -u -d "$HOME/zsh-autoload/dump"
source "$HOME/zsh/widgets"
SH
cat > "$T/fishrc" <<'SH'
substrate completion fish | source
bind \cg 'commandline >> $LOG'
function fish_prompt; printf 'READY>'; end
SH

cat > "$T/cases" <<'EOF'
substrate checkp|substrate checkpoint 
substrate init --vcs j|substrate init --vcs jj 
substrate init --profile go,she|substrate init --profile go,shell 
substrate init --profile hou|substrate init --profile house 
substrate gate --dee|substrate gate --deep 
substrate gate --deep --no|substrate gate --deep --no-cache 
substrate checkpoint --acc|substrate checkpoint --accept-regression=
substrate checkpoint --accept-regression=dup|substrate checkpoint --accept-regression=dup_pct 
substrate checkpoint --accept-regression=dup_pct,comments:src/a|substrate checkpoint --accept-regression=dup_pct,comments:src/app.ts 
substrate checkpoint --accept-regression=comments:web/|substrate checkpoint --accept-regression=comments:web/\(shop\)/page.tsx 
substrate checkpoint --message 'fix: a b' --pat|substrate checkpoint --message 'fix: a b' --path 
substrate checkpoint --path src/ap|substrate checkpoint --path src/app.ts 
substrate workspace new x --from rel|substrate workspace new x --from release-line 
substrate upgrade --che|substrate upgrade --check 
substrate nosuch --che|substrate nosuch --che
EOF
cut -d'|' -f1 "$T/cases" > "$T/typed"
cut -d'|' -f2 "$T/cases" > "$T/expected"

press_tab() {
    local name="$1"
    shift
    : > "$LOG"
    python3 "$KIT_ROOT/test/lib/completion-pty.py" "$LOG" "$@" < "$T/typed" || fail "$name session failed"
    diff -u "$T/expected" "$LOG" || fail "$name completed a line differently"
    tested="$tested $name"
}

tested=""
press_tab bash bash --noprofile --rcfile "$T/bashrc" -i
if command -v zsh >/dev/null 2>&1; then
    ZDOTDIR="$T/zsh" press_tab zsh zsh -d -i
    ZDOTDIR="$T/zsh-autoload" press_tab zsh-autoload zsh -d -i
fi
if command -v fish >/dev/null 2>&1; then
    press_tab fish fish --no-config --interactive --init-command "source $T/fishrc"
fi
printf 'completion-test: TAB completes commands, flags, values and paths in%s\n' "$tested"
