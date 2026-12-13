dependency_empty_tree() {
    git hash-object -t tree --stdin </dev/null
}

dependency_ci_base() {
    local base event="${GITHUB_EVENT_PATH:-}"
    [ -n "$event" ] || return 1
    case "${GITHUB_EVENT_NAME:-}" in
        pull_request|pull_request_target)
            base=$(jq -er '.pull_request.base.sha | strings | select(test("^[a-f0-9]{40,64}$"))' "$event") || return 1 ;;
        push)
            base=$(jq -er '.before | strings | select(test("^[a-f0-9]{40,64}$"))' "$event") || return 1 ;;
        *) return 1 ;;
    esac
    if [[ "$base" =~ ^0+$ ]] || { [ "${GITHUB_EVENT_NAME:-}" = push ] && ! git merge-base --is-ancestor "$base" HEAD 2>/dev/null; }; then
        dependency_empty_tree
    else
        printf '%s\n' "$base"
    fi
}

dependency_local_base() {
    local tip="$1" ref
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
    elif [[ "${GITHUB_EVENT_NAME:-}" =~ ^(pull_request|pull_request_target|push)$ ]]; then
        base=$(dependency_ci_base) || die_infra "cannot read the dependency comparison base from the CI event"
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
