#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
export HOME="$T/home"
export SUBSTRATE_NO_USER_HARNESS=1
mkdir -p "$HOME"

fail() { printf 'gitleaks-scope-test FAIL: %s\n' "$1" >&2; exit 1; }
scan_red() {
    local label="$1" expected="$2" out
    if out=$(.substrate/checks.d/50-gitleaks.sh 2>&1); then
        fail "$label was not detected"
    fi
    grep -Fq "$expected" <<< "$out" || fail "$label report did not name $expected"
}
scan_green() {
    local label="$1" out
    if ! out=$(.substrate/checks.d/50-gitleaks.sh 2>&1); then
        fail "$label: $out"
    fi
}

command -v gitleaks >/dev/null 2>&1 || fail "gitleaks is not installed"
canary='ghp_'
canary+='A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8'

mkdir -p "$T/git-repo"
cd "$T/git-repo" || exit 9
export SUBSTRATE_DIR="$PWD/.substrate"
git init -q --initial-branch=main
git config user.name substrate
git config user.email substrate@localhost
printf 'safe\n' > tracked.txt
"$KIT_ROOT/bin/substrate" init --profile base --vcs git >/dev/null 2>&1 || fail "Git init failed"
git add -A
git commit -qm 'chore: initialize'
scan_green "clean Git tree failed"

printf '%s\n' "$canary" > tracked.txt
scan_red "Git tracked modification" tracked.txt
for setting in color.ui color.diff; do
    git config "$setting" always
    scan_red "Git tracked modification with $setting" tracked.txt
    git config --unset "$setting"
done
printf 'tracked.txt -diff\n' > .gitattributes
GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=color.diff GIT_CONFIG_VALUE_0=always \
    scan_red "Git tracked modification with attributes and config from the environment" tracked.txt
(
    source "$SUBSTRATE_DIR/gate-lib.sh"
    export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=substrate.probe GIT_CONFIG_VALUE_0=retained
    export GIT_CONFIG_KEY_1=color.diff GIT_CONFIG_VALUE_1=always
    export GIT_CONFIG_PARAMETERS="'color.ui=always' 'substrate.parameters=retained'"
    prepare_gitleaks_scan
    [ "$(git config --get substrate.probe)" = retained ] && [ "$(git config --get substrate.parameters)" = retained ] \
        && [ "$(git config --get color.diff)" = false ] && [ "$(git config --get color.ui)" = false ]
) || fail "Git runtime config was lost or a color override remained active"
rm .gitattributes
git restore -- tracked.txt
mkdir "$T/old-git"
cat > "$T/old-git/git" <<SH
#!/usr/bin/env bash
case "\$1" in --attr-source*) printf 'unknown option: %s\n' "\$1" >&2; exit 129 ;; esac
exec "$(type -P git)" "\$@"
SH
chmod +x "$T/old-git/git"
printf '*.sh text eol=lf\n' > .gitattributes
out=$(PATH="$T/old-git:$PATH" .substrate/checks.d/50-gitleaks.sh 2>&1) || fail "old Git failed a clean tree: $out"
[ -z "$out" ] || fail "old Git warned without a hiding attribute: $out"
printf '*.png binary\n' > .gitattributes
out=$(PATH="$T/old-git:$PATH" .substrate/checks.d/50-gitleaks.sh 2>&1) || fail "old Git failed on a binary attribute: $out"
[[ "$out" == *'Upgrade Git to 2.41 or newer'* ]] || fail "old Git did not warn about hidden files: $out"
rm .gitattributes
printf '%s\n' "$canary" > tracked.txt
: > .gitleaks.toml
out=$(.substrate/checks.d/50-gitleaks.sh 2>&1)
rc=$?
[ "$rc" -eq 3 ] && [[ "$out" == *'.gitleaks.toml is empty'* ]] || fail "empty gitleaks config exited $rc: $out"
rm .gitleaks.toml
git restore -- tracked.txt

printf '%s\n' "$canary" > staged.txt
git add staged.txt
scan_red "Git staged addition" staged.txt
git reset -q -- staged.txt
rm -f staged.txt

printf '%s\n' "$canary" > untracked.txt
scan_red "Git untracked addition" untracked.txt
[ -z "$(git diff --cached --name-only)" ] || fail "pending scan staged untracked.txt in the real index"
rm -f untracked.txt

printf 'forced.txt\n' >> .git/info/exclude
printf '%s\n' "$canary" > forced.txt
git add -f forced.txt
scan_red "Git force-added ignored file" forced.txt
git rm -q --cached forced.txt
rm -f forced.txt

printf '%s\n' "$canary" > committed.txt
git add committed.txt
git commit -q --no-verify -m 'test: commit canary'
scan_red "Git unpublished commit" committed.txt
git reset -q --hard HEAD~1
scan_green "clean Git tree did not recover"

mkdir -p "$T/unborn-git"
cd "$T/unborn-git" || exit 9
export SUBSTRATE_DIR="$PWD/.substrate"
git init -q --initial-branch=main
"$KIT_ROOT/bin/substrate" init --profile base --vcs git >/dev/null 2>&1 || fail "Git init without commits failed"
scan_green "Git repository without commits"
printf '%s\n' "$canary" > fresh.txt
scan_red "Git repository without commits" fresh.txt
rm -f fresh.txt

mkdir -p "$T/jj-repo"
cd "$T/jj-repo" || exit 9
export SUBSTRATE_DIR="$PWD/.substrate"
jj config set --user user.name substrate >/dev/null 2>&1
jj config set --user user.email substrate@localhost >/dev/null 2>&1
git init -q --initial-branch=main
jj git init --colocate . >/dev/null 2>&1 || fail "Jujutsu init failed"
printf 'safe\n' > tracked.txt
"$KIT_ROOT/bin/substrate" init --profile base --vcs jj >/dev/null 2>&1 || fail "Jujutsu substrate init failed"
jj commit -m 'chore: initialize' >/dev/null 2>&1 || fail "Jujutsu seed commit failed"
scan_green "clean Jujutsu tree failed"

printf '%s\n' "$canary" > tracked.txt
scan_red "Jujutsu tracked modification" tracked.txt
jj restore tracked.txt >/dev/null 2>&1

printf '%s\n' "$canary" > untracked.txt
scan_red "Jujutsu untracked addition" untracked.txt
jj restore untracked.txt >/dev/null 2>&1
scan_green "clean Jujutsu tree did not recover"

mkdir -p "$T/maintenance-git" "$T/maintenance-origin.git"
git init -q --bare "$T/maintenance-origin.git"
git -C "$T/maintenance-git" init -q --initial-branch=main
cd "$T/maintenance-git" || exit 9
git config user.name substrate
git config user.email substrate@localhost
"$KIT_ROOT/bin/substrate" init --profile base --vcs git >/dev/null 2>&1 \
    || fail "maintenance fixture initialization failed"
printf '%s\n' "$canary" > legacy.txt
git add -A
git commit -qm 'chore: seed legacy canary'
git remote add origin "$T/maintenance-origin.git"
git push -q --no-verify -u origin main || fail "maintenance fixture push failed"
git fetch -q origin || fail "maintenance fixture fetch failed"
git show-ref --verify --quiet refs/remotes/origin/main \
    || fail "maintenance fixture origin ref missing"
export SUBSTRATE_DIR="$PWD/.substrate"
scan_green "pushed Git canary was rescanned as pending work"
if ! out=$("$KIT_ROOT/bin/substrate" bootstrap --profile base --vcs git --checkpoint --accept-baseline --repo-only 2>&1); then
    fail "maintenance candidate rejected the unchanged seed: $out"
fi
if grep -Fq 'legacy.txt' <<< "$out"; then
    fail "maintenance candidate reported unchanged legacy.txt"
fi
dirty_canary='ghp_'
dirty_canary+='Z9y8X7w6V5u4T3s2R1q0P9o8N7m6L5k4J3i2'
jq --arg canary "$dirty_canary" '.maintenanceProbe = $canary' substrate.json > "$T/substrate.json" \
    || fail "dirty substrate.json rewrite failed"
mv "$T/substrate.json" substrate.json
if out=$("$KIT_ROOT/bin/substrate" bootstrap --repo-only 2>&1); then
    fail "maintenance candidate missed dirty substrate.json secret"
fi
grep -Fq 'substrate.json' <<< "$out" \
    || fail "dirty substrate.json finding was not reported"
grep -Fq 'potential secrets in pending work' <<< "$out" \
    || fail "pending secret failure was not reported"

printf 'gitleaks-scope-test: Git tracked, staged, force-added, untracked, unpublished, unborn, published and Jujutsu pending coverage green\n'
