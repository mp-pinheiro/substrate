scratch_repo_init() {
    local dir="$1" profile="${2:-shell}"
    mkdir -p "$dir" || { printf 'scratch_repo_init: cannot create %s\n' "$dir" >&2; return 1; }
    cd "$dir" || return 1
    git init -q -b main
    git config user.name substrate
    git config user.email substrate@localhost
    export SUBSTRATE_VENDOR_FROM_WORKTREE=1
    export SUBSTRATE_NO_USER_HARNESS=1
    "$KIT_ROOT/bin/substrate" init --profile "$profile" --vcs git >/dev/null 2>&1 \
        || { printf 'scratch_repo_init: substrate init failed\n' >&2; return 1; }
    [ "${3:-}" != legacy ] || scratch_repo_legacy_kit
}

scratch_repo_legacy_kit() {
    printf '0.4.7\n' > .substrate/VERSION || return 1
    jq 'del(.comment.policy) | .comment.allow_tags = ["SAFETY:", "WHY:", "PERF:", "HACK:"]' substrate.json > .substrate/legacy-config.json \
        && mv .substrate/legacy-config.json substrate.json
}

suite_begin() {
    SUITE="$1"
    fail() { printf '%s FAIL: %s\n' "$SUITE" "$1" >&2; exit 1; }
    T=$(mktemp -d) || fail "scratch dir"
    trap 'rm -rf "$T"' EXIT
}

scratch_suite() {
    suite_begin "$1"
    scratch_repo_init "$T/repo" "${2:-shell}" "${3:-}" || fail "init failed"
}
