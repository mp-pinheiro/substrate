source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
source "$KIT_ROOT/core/status.sh"
source "$KIT_ROOT/core/install-lib.sh"

export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 JJ_USER=substrate JJ_EMAIL=substrate@localhost
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST SUBSTRATE_DEPENDENCY_BASE SUBSTRATE_DEPENDENCY_TREE SUBSTRATE_CHECKPOINT_CANDIDATE SUBSTRATE_CHECKPOINT_PATHS SUBSTRATE_SLOP_SOURCE_ROOT GIT_INDEX_FILE GIT_DIR GIT_WORK_TREE JJ_CONFIG CI GITHUB_EVENT_NAME GITHUB_EVENT_PATH

artifact=oaicite
export comment_finding='source.sh:1: authored-comment:'
export prose_finding='guide.md:1: prose/artifacts: chat-citation:'

expect() {
    local want="$1" needle="$2" rc=0
    shift 2
    "$@" > "$T/out" 2>&1 || rc=$?
    [ "$rc" -eq "$want" ] || fail "$*: exit $rc, want $want: $(<"$T/out")"
    [ -z "$needle" ] || grep -Fq -- "$needle" "$T/out" || fail "$*: missing '$needle': $(<"$T/out")"
}

fixture() {
    local dir="$1" version="${2:-1.0.0}" policy="${3:-directives}" engine_version engine_hash
    git init -q -b main --template= "$dir"
    cd "$dir" || return 1
    git config user.name substrate
    git config user.email substrate@localhost
    git config core.hooksPath .git/hooks
    mkdir -p .substrate/checks.d .substrate/profiles/base
    cp "$KIT_ROOT/profiles/base/profile.json" .substrate/profiles/base/
    cp "$KIT_ROOT"/core/{engine-shim,push-gate,receipt-lib,status}.sh .substrate/
    printf 'test -f substrate.json\n' > .substrate/checks.d/99-fixture.sh
    printf '%s\n' "$version" > .substrate/VERSION
    engine_version=$(substrate-engine version)
    engine_hash=$(sha256sum "$(command -v substrate-engine)" | cut -d ' ' -f 1)
    jq -n --arg v "$engine_version" '{source:"worktree",version:$v}' > .substrate/vendor.json
    jq -n --arg v "$engine_version" --arg sha "$engine_hash" '{version:$v,binary_sha256:$sha}' > .substrate/engine.json
    printf '%s\n' '{".json":{"profile":"base","mode":"exempt"},".sh":{"profile":"base","mode":"line","markers":["#"]},".md":{"profile":"docs","mode":"owned","owner":"docs"}}' > .substrate/langmap.json
    jq -cn --arg policy "$policy" '{profiles:["base"],comment:{policy:$policy},prose:{include:["guide.md"]},unscanned:[".substrate/**"]}' > substrate.json
    printf '%s\n' '{"metrics":{"comments:source.sh":1,"comments:imported.sh":1,"prose:guide.md":1},"direction":{"comments:source.sh":"lo","comments:imported.sh":"lo","prose:guide.md":"lo"}}' > substrate-baseline.json
    printf '# Driver timeout is in milliseconds.\nprintf "seed\\n"\n' > source.sh
    printf 'The source shows %s in the log.\n' "$artifact" > guide.md
    printf 'printf "seed\\n"\n' > imported.sh
    printf 'printf "seed\\n"\n' > target.sh
    install_vcs_hooks > "$T/install" 2>&1 || fail "install hooks: $(<"$T/install")"
    git add -A
    git commit -qm 'chore: seed fixture'
}

swap_findings() {
    printf '# Use the alternate timeout during export.\nprintf "seed\\n"\n' > source.sh
    printf 'The output contains %s after the label.\n' "$artifact" > guide.md
}

push_event() {
    jq -n --arg old "$1" --arg new "${2:-}" --arg ref "${3:-refs/heads/main}" --arg trunk "${4:-main}" \
        '{before:$old,after:$new,ref:$ref,repository:{default_branch:$trunk}}' > "$T/event.json"
}

pr_event() {
    jq -n --arg base "$1" --arg head "$2" '{pull_request:{base:{sha:$base},head:{sha:$head}}}' > "$T/event.json"
}

ci() {
    local event="$1"
    shift
    env CI=true GITHUB_EVENT_NAME="$event" GITHUB_EVENT_PATH="$T/event.json" "$@"
}

checkpoint() {
    substrate-engine checkpoint --message 'fix: checkpoint fixture' "$@"
}
