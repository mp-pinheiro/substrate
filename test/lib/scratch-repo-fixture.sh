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
}

suite_begin() {
    SUITE="$1"
    fail() { printf '%s FAIL: %s\n' "$SUITE" "$1" >&2; exit 1; }
    T=$(mktemp -d) || fail "scratch dir"
    trap 'rm -rf "$T"' EXIT
}

scratch_suite() {
    suite_begin "$1"
    scratch_repo_init "$T/repo" "${2:-shell}" || fail "init failed"
}
