dependency_empty_tree() {
    git hash-object -t tree --stdin </dev/null
}

dependency_require_common_base() {
    git merge-base HEAD "$1" >/dev/null 2>&1 \
        || die_infra "cannot find a common ancestor with $1; set actions/checkout fetch-depth: 0"
}

dependency_ci_base() {
    local base branch ref shallow rc event="${GITHUB_EVENT_PATH:-}"
    [ -n "$event" ] || die_infra "cannot read the dependency comparison base: missing CI event path"
    case "${GITHUB_EVENT_NAME:-}" in
        pull_request|pull_request_target)
            base=$(jq -er '.pull_request.base.sha | strings | select(test("^([a-f0-9]{40}|[a-f0-9]{64})$"))' "$event") \
                || die_infra "cannot read the dependency comparison base from the pull request event"
            dependency_require_common_base "$base"
            printf '%s\n' "$base"
            return ;;
        push)
            base=$(jq -er '.before | strings | select(test("^([a-f0-9]{40}|[a-f0-9]{64})$"))' "$event") \
                || die_infra "cannot read the dependency comparison base from the push event" ;;
    esac
    if [[ "$base" =~ ^0+$ ]]; then
        branch=$(jq -er '.repository.default_branch | strings | select(length > 0)' "$event") \
            || die_infra "push event is missing repository.default_branch"
        ref=$(jq -er '.ref | strings | select(length > 0)' "$event") || die_infra "push event is missing ref"
        if [ "$ref" != "refs/heads/$branch" ]; then
            dependency_require_common_base "refs/remotes/origin/$branch"
        fi
        dependency_empty_tree
        return
    fi
    git rev-parse --quiet --verify --end-of-options "$base^{commit}" >/dev/null
    rc=$?
    case "$rc" in
        0)
            git merge-base --is-ancestor "$base" HEAD
            rc=$?
            case "$rc" in
                0) printf '%s\n' "$base"; return ;;
                1) ;;
                *) die_infra "cannot determine whether the push's previous tip is an ancestor: $base" ;;
            esac ;;
        1) ;;
        *) die_infra "cannot resolve the push's previous tip: $base" ;;
    esac
    shallow=$(git rev-parse --is-shallow-repository) || die_infra "cannot inspect the dependency comparison history"
    if [ "$shallow" = true ]; then
        die_infra "the push's previous tip is unavailable or not a known ancestor in a shallow checkout; set actions/checkout fetch-depth: 0"
    fi
    branch=$(jq -er '.repository.default_branch | strings | select(length > 0)' "$event") \
        || die_infra "push event is missing repository.default_branch"
    ref=$(jq -er '.ref | strings | select(length > 0)' "$event") || die_infra "push event is missing ref"
    if [ "$ref" = "refs/heads/$branch" ]; then
        die_infra "the rewritten push to the default branch $ref has no comparable previous tip ($base)"
    fi
    dependency_require_common_base "refs/remotes/origin/$branch"
    dependency_empty_tree
}

dependency_local_base() {
    local tip="$1" ref
    if [ -d .jj ] && [ ! -e .git ]; then
        ref=$(jj log --ignore-working-copy --no-graph \
            -r 'coalesce(trunk() & remote_bookmarks(remote="origin"), present(main@origin), present(master@origin))' \
            -T 'commit_id ++ "\n"') || die_infra "cannot resolve the Jujutsu origin bookmark"
        if [ -n "$ref" ]; then
            git merge-base "$tip" "$ref"
            return
        fi
    fi
    for ref in refs/remotes/origin/HEAD refs/remotes/origin/main refs/remotes/origin/master '@{upstream}'; do
        if git rev-parse --quiet --verify "$ref^{commit}" >/dev/null; then
            git merge-base "$tip" "$ref"
            return
        fi
    done
    printf '%s\n' "$tip"
}

dependency_compare_paths() {
    local file previous status scoped="${SUBSTRATE_FILE_LIST:-}"
    local -A scope=()
    if [ -n "$scoped" ]; then
        while IFS= read -r file; do
            [ -n "$file" ] && scope["${file#./}"]=1
        done < "$INVENTORY"
    fi
    while IFS= read -r -d '' status; do
        IFS= read -r -d '' previous || return 2
        file=$previous
        if [[ "$status" == R* ]]; then
            IFS= read -r -d '' file || return 2
        fi
        if [ -z "$scoped" ] || [ -n "${scope[$file]:-}" ]; then
            printf '%s\0%s\0' "$previous" "$file"
        fi
    done < "$1"
}

dependency_lock_check() {
    local manifest="$1" runtime="$2" helper="$3"
    shift 3
    local base tip lock_ref="${SUBSTRATE_DEPENDENCY_TREE:-}" paths worktree rc resolved_base
    local -a diff_target=()
    if [ -z "$lock_ref" ] || [ -n "${SUBSTRATE_FILE_LIST:-}" ]; then
        awk -F / -v name="$manifest" '$1 != ".substrate" && $NF == name { found = 1; exit } END { exit !found }' "$INVENTORY"
        rc=$?
        case "$rc" in
            0) ;;
            1) return 0 ;;
            *) die_infra "cannot read the gate inventory for $manifest" ;;
        esac
    fi

    if [ ! -d .jj ]; then
        worktree=$(git rev-parse --show-toplevel 2>/dev/null) || worktree=
        if [ "$worktree" != "$(pwd -P)" ]; then
            die_infra "$manifest: dependency-lock consistency requires a Git worktree"
        fi
    fi

    if [ -d .jj ]; then
        lock_ref=$(jj log -r @ --no-graph -T commit_id) || die_infra "cannot resolve the Jujutsu working-copy revision"
        [ -n "$lock_ref" ] || die_infra "cannot resolve the Jujutsu working-copy revision"
        if [ ! -e .git ]; then
            local -x GIT_DIR
            GIT_DIR=$(jj git root) || die_infra "cannot resolve the Jujutsu Git directory"
        fi
    fi
    if [ -n "$lock_ref" ]; then
        diff_target=("$lock_ref")
    fi

    if [ -n "${SUBSTRATE_DEPENDENCY_BASE:-}" ]; then
        base=$SUBSTRATE_DEPENDENCY_BASE
    elif [ "${SUBSTRATE_CHECKPOINT_CANDIDATE:-}" = 1 ]; then
        base=$(dependency_empty_tree) || die_infra "cannot compute the empty dependency comparison tree"
    elif [[ "${GITHUB_EVENT_NAME:-}" =~ ^(pull_request|pull_request_target|push)$ ]]; then
        base=$(dependency_ci_base) || exit "$?"
    else
        if [ -n "$lock_ref" ]; then
            tip=$(git log -1 --format=%P "$lock_ref") || die_infra "cannot resolve the Jujutsu parent revision"
            tip=${tip%% *}
        else
            tip=$(git rev-parse --quiet --verify HEAD) || tip=
        fi
        if [ -n "$tip" ]; then
            base=$(dependency_local_base "$tip") || die_infra "cannot find a common ancestor for the dependency comparison"
        else
            base=$(dependency_empty_tree) || die_infra "cannot compute the empty dependency comparison tree"
        fi
    fi
    resolved_base=$(git rev-parse --quiet --verify --end-of-options "$base^{tree}") \
        || die_infra "dependency comparison base is unavailable locally: $base"

    paths=$(mktemp) || die_infra "cannot create the changed-manifest listing"
    if ! git diff --no-ext-diff --find-renames --diff-filter=ACMRT --name-status -z "$resolved_base" "${diff_target[@]}" -- \
        ":(glob)**/$manifest" ':(exclude,top,glob).substrate/**' > "$paths"; then
        rm -f -- "$paths"
        die_infra "cannot find changed $manifest files"
    fi
    if [ ! -s "$paths" ]; then
        rm -f -- "$paths"
        return 0
    fi

    trap 'rm -f -- "$paths"' EXIT
    require_bin "$runtime" "profile toolchain — see .substrate/profiles"
    dependency_compare_paths "$paths" | "$runtime" "$@" "$helper" "$resolved_base" "$lock_ref"
    rc=$?
    rm -f -- "$paths"
    trap - EXIT
    return "$rc"
}
