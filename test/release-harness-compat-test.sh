#!/usr/bin/env bash
set -uo pipefail

fail() { printf 'release-harness-compat-test: %s\n' "$*" >&2; exit 1; }

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P) || exit 1
if [[ $# == 2 && $1 == /* && $2 == /* ]]; then
    T=$(mktemp -d /tmp/substrate-release-compat.XXXXXXXX) || exit 1
    trap 'rm -rf "$T"' EXIT
    mkdir -p "$T/tmp" || exit 1
    env -i PATH="$PATH" HOME="$T" TMPDIR="$T/tmp" LC_ALL=C GIT_CONFIG_NOSYSTEM=1 \
        bash "$KIT_ROOT/test/release-harness-compat-test.sh" "$@" "$T"
    exit $?
fi
[[ $# == 3 && $3 == /tmp/substrate-release-compat.* && ${HOME:-} == "$3" && ${TMPDIR:-} == "$3/tmp" ]] \
    || fail "usage: $0 /path/to/candidate/substrate /path/to/release-cache"
T=$3

for tool in bun git jj jq locale sha256sum tar; do
    command -v "$tool" >/dev/null || fail "$tool is required"
done
[[ $(locale -a) =~ (^|$'\n')en_US\.(utf8|UTF-8)($'\n'|$) ]] || fail 'en_US.UTF-8 locale is required'
[[ -x $1 ]] || fail "candidate executable is missing: $1"
export JJ_USER=substrate JJ_EMAIL=substrate@localhost
export SUBSTRATE_RELEASE_BASE_URL=offline

release_rev=2b3b215a521d7322acb5a336235cf6284af4494a
case $(uname -m) in
    x86_64) arch=amd64; sum=01ef212fcb675194a02104a4ff91a96c64db3198ca30458a8112ef6602a133d7 ;;
    aarch64) arch=arm64; sum=41d38fa885fceea19dc5449b6cc166d59eba9479204f4df5181835f51b646700 ;;
    *) fail 'no published 0.4.7 distribution for this architecture' ;;
esac
archive="$2/substrate_0.4.7_linux_$arch.tar.gz"
oracle_git="$2/kit-v0.4.7.git"
[[ -f $archive ]] || fail "prefetch the published v0.4.7 asset: $archive"
printf '%s  %s\n' "$sum" "$archive" | sha256sum --check --status || fail "release asset checksum mismatch: $archive"
[[ $(git --git-dir="$oracle_git" rev-parse 'refs/tags/v0.4.7^{commit}') == "$release_rev" ]] \
    || fail "prefetch the pinned v0.4.7 tag into $oracle_git"
git --git-dir="$oracle_git" fsck --strict --no-reflogs "$release_rev" >/dev/null || fail 'invalid frozen oracle Git objects'
mkdir -p "$T/release/bin" "$T/release-dispatch" "$T/candidate/bin" "$T/oracle" || exit 1
git --git-dir="$oracle_git" archive "$release_rev:test/expected/ab-hooks" | tar -x -C "$T/oracle" \
    || fail 'could not extract the frozen v0.4.7 oracles'
tar -xzf "$archive" -C "$T/release/bin" || fail 'could not extract the released distribution'
[[ -x $T/release/bin/substrate && $T/release/bin/substrate-engine -ef $T/release/bin/substrate ]] \
    || fail 'release archive does not contain the expected executable and alias'
install "$1" "$T/candidate/bin/substrate" || fail 'could not copy the candidate executable'
ln -s substrate "$T/candidate/bin/substrate-engine" || fail 'could not link the candidate engine'
release_engine="$T/release/bin/substrate-engine"
candidate_engine="$T/candidate/bin/substrate-engine"
[[ $("$release_engine" version) == '0.4.7+release' ]] || fail 'wrong released engine identity'
candidate_version=$(<"$KIT_ROOT/VERSION")
[[ $("$candidate_engine" version) == "$candidate_version+release" ]] || fail "expected the $candidate_version release candidate binary"
export release_engine
cat > "$T/release-dispatch/substrate-engine" <<'SH'
#!/usr/bin/env bash
if [[ ${1:-} != hook || -z ${COMPAT_ENGINE_LOG:-} ]]; then
    exec "$release_engine" "$@"
fi
"$release_engine" "$@"
rc=$?
printf '%s\t%s\t%s\t%s\n' "${SUBSTRATE_ENGINE_SELECTED:-direct}" "$2" "${3:-}" "$rc" >> "$COMPAT_ENGINE_LOG" || exit 125
exit "$rc"
SH
chmod +x "$T/release-dispatch/substrate-engine" || exit 1

source "$KIT_ROOT/test/lib/ab-diff.sh"
source "$KIT_ROOT/test/lib/ab-hooks-fixtures.sh"
source "$KIT_ROOT/test/lib/ab-hooks-scenarios.sh"
unset -f ab_known_divergence_reason

tools_path=$PATH
for build in release candidate; do
    export HOME="$T/$build/home" PATH="$T/$build/bin:$tools_path"
    mkdir -p "$HOME" "$T/$build/repo" || exit 1
    (
        cd "$T/$build/repo" && git init -q --initial-branch=main && printf 'seed\n' > README.md &&
        "$T/$build/bin/substrate" init --profile shell
    ) > "$T/$build/install.log" 2>&1 || fail "could not install $build: $(cat "$T/$build/install.log")"
    [[ -x $HOME/.claude/hooks/substrate-launch.sh && -f $HOME/.omp/agent/extensions/substrate-quality.ts ]] \
        || fail "$build did not install both user harnesses"
done
TEMPLATE="$T/release/repo"
[[ $(cat "$TEMPLATE/.substrate/VERSION") == 0.4.7 ]] || fail 'wrong released kit version'
jq -e --arg rev "$release_rev" '.source == "release" and .version == "0.4.7" and .kitRevision == $rev' \
    "$TEMPLATE/.substrate/vendor.json" >/dev/null || fail 'repo was not vendored from the exact published 0.4.7 release'
bash "$KIT_ROOT/test/release-claim-compat-test.sh" "$T/release" "$T/candidate" || fail 'claim-mode compatibility'
TEMPLATE_JJ="$T/template-jj"
TEMPLATE_GIT="$T/template-git"
seed_flavour_template "$TEMPLATE_JJ" jj || fail 'could not seed the jj fixture'
seed_flavour_template "$TEMPLATE_GIT" git || fail 'could not seed the Git fixture'

require_release_hook() {
    local identity="$1" action="$2" exit_code="$3" selected=direct
    [[ $build != candidate ]] || selected=1
    awk -F '\t' -v handoff="$selected" -v hook="$identity" -v action="$action" -v status="$exit_code" '
        $1 == handoff && $2 == hook && $3 == action && $4 < 126 && (status == "" || $4 == status) { found = 1 }
        END { exit !found }
    ' "$AB_RAW/release-execs" || ab_fail "no completed v0.4.7 hook $identity $action (handoff=$selected, expected status=${exit_code:-any})"
}

mask_partial_revision() {
    sed -E 's/("observed":\{"revision":")[a-f0-9]+$/\1<PARTIAL-REVISION>/' "$1"
}

launcher_diagnostics() {
    local -a source_lines
    local line n end prefix='<HOME>/.claude/hooks/substrate-launch.sh: line '
    mapfile -t source_lines < "$1" || return 1
    while :; do
        end=0
        IFS= read -r line || end=1
        if [[ "$line" == "$prefix"* && ${line#"$prefix"} =~ ^([1-9][0-9]*):\ (warning:.*)$ ]]; then
            n=${BASH_REMATCH[1]}
            if (( n <= ${#source_lines[@]} )); then
                line="<HOME>/.claude/hooks/substrate-launch.sh: ${source_lines[n-1]}: ${BASH_REMATCH[2]}"
            fi
        fi
        printf '%s' "$line"
        (( end == 0 )) || break
        printf '\n'
    done < "$2"
}

ab_compare() {
    local artifact
    if [[ $lane == claude ]] && ! cmp -s "$1/stderr.txt" "$2/stderr.txt"; then
        diff -ru --exclude=stderr.txt "$1" "$2" || return 1
        launcher_diagnostics "$T/release/home/.claude/hooks/substrate-launch.sh" "$1/stderr.txt" > "$AB_RAW/release-launcher-stderr" || return 1
        launcher_diagnostics "$HOME/.claude/hooks/substrate-launch.sh" "$2/stderr.txt" > "$AB_RAW/candidate-launcher-stderr" || return 1
        diff -u "$AB_RAW/release-launcher-stderr" "$AB_RAW/candidate-launcher-stderr"
        return $?
    fi
    if [[ $lane != engine || $AB_SCENARIO != lc-stop-ledger-truncated ]]; then
        diff -ru "$1" "$2"
        return $?
    fi
    for artifact in stdout stderr exit; do
        diff -u "$1/$artifact.txt" "$2/$artifact.txt" || return 1
    done
    diff -u <(mask_partial_revision "$1/state.txt") <(mask_partial_revision "$2/state.txt")
}

claude_registration() {
    local event="$1" tool="$2" expected="bash \"\$HOME/.claude/hooks/substrate-launch.sh\" $3"
    jq -er --arg event "$event" --arg tool "$tool" --arg command "$expected" '
        [.hooks[$event][] | select(.matcher == "*" or (.matcher | split("|") | any(. == $tool)))
            | .hooks[] | select(.type == "command" and .command == $command) | .command]
        | select(length == 1) | .[]
    ' "$HOME/.claude/settings.json"
}

hook_scenario() {
    local event=PreToolUse matcher=Bash
    case "$lane:$2:${6:-}" in
        engine:*) ;;
        claude:hooks/protect-paths.sh:) matcher=Write ;;
        claude:hooks/protect-command.sh:|claude:hooks/enforce-*.sh:|claude:hooks/gate-before-push.sh:) ;;
        claude:hooks/changed-files-scan.sh:|claude:hooks/agent-lifecycle.sh:observe) event=PostToolUse ;;
        claude:hooks/agent-lifecycle.sh:start) event=SessionStart; matcher='*' ;;
        claude:hooks/agent-lifecycle.sh:stop) event=Stop; matcher='*' ;;
        claude:hooks/agent-lifecycle.sh:end) event=SessionEnd; matcher='*' ;;
        omp:hooks/protect-paths.sh:|omp:hooks/protect-command.sh:|omp:hooks/changed-files-scan.sh:) ;;
        *) return 0 ;;
    esac
    ab_hook_scenario "$@"
}

run_hook() {
    local repo="$1" payload="$2" identity="$3" command exit_code='' ledger=''
    : > "$AB_RAW/release-execs" || return 1
    ab_env "COMPAT_ENGINE_LOG=$AB_RAW/release-execs"
    ab_mask "$HOME" '<HOME>'
    if [[ $AB_SCENARIO == lc-stop-ledger-truncated ]]; then
        ledger="$repo/.git/substrate/agent-sessions/ab-hooks-session.json"
        cp "$ledger" "$AB_RAW/ledger-before" || { ab_fail 'could not save the malformed ledger'; return 1; }
    fi
    shift 3
    case "$lane" in
        engine) ab_run "$repo" "$payload" "$candidate_engine" hook "$identity" "$@" ;;
        claude)
            command=$(claude_registration "$event" "$matcher" "$identity.sh${*:+ $*}") \
                || { ab_fail "missing or duplicate $event/$matcher registration for $identity $*"; return 1; }
            ab_env "CLAUDE_PROJECT_DIR=$repo"
            ab_run "$repo" "$payload" bash -c "$command"
            ;;
        omp)
            ab_run "$repo" "$payload" bun "$KIT_ROOT/test/lib/release-harness-omp.ts" "$identity"
            [[ $(< "$AB_LIVE/exit.txt") == 0 ]] || ab_fail 'installed omp extension probe failed'
            [[ $AB_SCENARIO != pp-nopath ]] || return 0
            ;;
    esac
    if [[ -n $ledger ]]; then
        cmp -s "$ledger" "$AB_RAW/ledger-before" || ab_fail 'stop rewrote the malformed ledger'
    fi
    [[ $lane == omp ]] || exit_code=$(< "$AB_LIVE/exit.txt")
    require_release_hook "$identity" "${1:-}" "$exit_code"
}

run_matrix() {
    local build="$1" lane="$2" AB_MODE="$3" AB_EXPECTED_ROOT="$4" AB_WORK="$T/w${2:0:1}${LC_ALL:0:1}"
    export HOME="$T/$build/home-$lane-$LC_ALL"
    cp -R "$T/$build/home" "$HOME" || exit 1
    export PATH="$T/release-dispatch:$tools_path"
    [[ $build != candidate ]] || export PATH="$T/candidate/bin:$PATH"
    ab_init "release-harness-compat ($build $lane $LC_ALL)" || exit 1
    matrix
    ab_report || overall_rc=1
}

jobs=() logs=()
for locale in C en_US.UTF-8; do
    for lane in engine claude omp; do
        log="$T/$lane-$locale.log"
        (
            export LC_ALL="$locale"
            overall_rc=0
            if [[ $lane == engine ]]; then
                run_matrix candidate engine verify "$T/oracle/$LC_ALL"
            else
                run_matrix release "$lane" capture "$T/$lane/$LC_ALL"
                run_matrix candidate "$lane" verify "$T/$lane/$LC_ALL"
            fi
            exit "$overall_rc"
        ) > "$log" 2>&1 &
        jobs+=("$!")
        logs+=("$log")
    done
done
overall_rc=0
for i in "${!jobs[@]}"; do
    wait "${jobs[i]}" || overall_rc=1
    cat "${logs[i]}"
done
[[ $overall_rc == 0 ]] || exit 1
printf 'release-harness-compat-test: frozen v0.4.7 results and released Claude/omp behavior preserved by the %s candidate\n' "$candidate_version"
