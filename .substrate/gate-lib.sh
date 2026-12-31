# Sourced by the runner and every check. Provides logging, config access,
# inventory iteration, metric emission, and fail-closed helpers.
# Requires: REPO_ROOT, SUBSTRATE_DIR, CONFIG, LANGMAP, INVENTORY, METRICS exported by the runner.

source "${BASH_SOURCE[0]%/*}/status.sh"

# infra failure: message, then the fail-closed exit the runner treats as "cannot pass blind"
die_infra() {
    printf '%s\n' "$*" >&2
    exit 3
}

config_file_exists() {
    if [ "${2:-file}" = directory ]; then
        [ -d "$1" ] && [ -r "$1" ] && [ -x "$1" ] && return 0
    elif [ -f "$1" ] && [ -r "$1" ]; then
        return 0
    fi
    if [ -e "$1" ] || [ -L "$1" ]; then
        die_infra "$1 must be a readable ${2:-regular file}. Repair the path and rerun the gate."
    fi
    return 1
}

prepare_gitleaks_scan() {
    if config_file_exists .gitleaks.toml && [ ! -s .gitleaks.toml ]; then
        die_infra ".gitleaks.toml is empty. Restore its rules or remove it to use the built-in rules."
    fi

    local tree count=${GIT_CONFIG_COUNT:-0}
    tree=$(git hash-object -t tree /dev/null) \
        || die_infra "Git could not resolve the empty tree. Repair the Git installation."
    if git --attr-source="$tree" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
        export GIT_ATTR_SOURCE="$tree"
    elif git grep --untracked -qE '(^|[[:space:]])(-diff|binary)([[:space:]]|$)' -- .gitattributes '*/.gitattributes' 2>/dev/null; then
        warn "Git hides the files that .gitattributes marks with -diff or binary from the secret scan. Upgrade Git to 2.41 or newer to scan them."
    fi
    [[ $count =~ ^[0-9]+$ ]] || die_infra "GIT_CONFIG_COUNT is invalid. Correct the Git environment."
    count=$((10#$count))
    export "GIT_CONFIG_KEY_$count=color.ui" "GIT_CONFIG_VALUE_$count=false"
    count=$((count + 1))
    export "GIT_CONFIG_KEY_$count=color.diff" "GIT_CONFIG_VALUE_$count=false"
    export GIT_CONFIG_COUNT=$((count + 1))
    if [ -n "${GIT_CONFIG_PARAMETERS:-}" ]; then
        export GIT_CONFIG_PARAMETERS="$GIT_CONFIG_PARAMETERS 'color.ui=false' 'color.diff=false'"
    fi
}

# Render 0x1F (US) bytes as \x1f so error messages are readable.
render_1f() {
    printf '%s' "${1//$'\x1f'/\\x1f}"
}

cfg() {
    jq -r "$1 // empty" "$CONFIG"
}

cfg_json() {
    jq -c "$1" "$CONFIG"
}

# WHY: BSD wc and friends pad their counts, so trim before tonumber; non-numeric input still fails closed.
metric_emit() {
    jq -cn --arg n "$1" --arg v "$2" --arg d "$3" \
        '{name: $n, value: ($v | sub("^\\s+"; "") | sub("\\s+$"; "") | tonumber), dir: $d}' >> "$METRICS"
}

metric() {
    metric_emit "$1" "$2" lo || die_infra "metric emission failed for $1=$2"
}

metric_hi() {
    metric_emit "$1" "$2" hi || die_infra "metric_hi emission failed for $1=$2"
}

cfg_check() {
    jq -r --arg n "${SUBSTRATE_CHECK_NAME:-}" \
        '(.checks.config // {})[$n]'"${1:-}"' // empty' "$CONFIG" 2>/dev/null
}

inventory() {
    cat "$INVENTORY"
}

# inv_glob <glob>... — inventory entries matching any glob (bash case matching, no external tools)
inv_glob() {
    local f g
    while IFS= read -r f; do
        for g in "$@"; do
            # shellcheck disable=SC2254 # globs are the contract here
            case "$f" in
                $g) printf '%s\n' "$f"; break ;;
            esac
        done
    done < "$INVENTORY"
}

# unscanned ledger: scanning checks consult scan_target, never claimed alone —
# a ledgered file is excluded from EVERY scanner, or the ledger is a lie
_UNSCANNED_LOADED=0
declare -A _UNSCANNED_PATHS=()
declare -a _UNSCANNED_GLOBS=()
load_unscanned() {
    [ "$_UNSCANNED_LOADED" -eq 0 ] || return 0
    local entry
    while IFS= read -r entry; do
        case "$entry" in
            '') ;;
            *[\*\?\[\\]*) _UNSCANNED_GLOBS+=("$entry") ;;
            *) _UNSCANNED_PATHS[$entry]=1 ;;
        esac
    done < <(jq -r '(.unscanned // [])[]' "$CONFIG")
    _UNSCANNED_LOADED=1
}

unscanned_match() {
    load_unscanned
    if [ -n "${_UNSCANNED_PATHS[$1]:-}" ]; then
        return 0
    fi
    local g
    for g in ${_UNSCANNED_GLOBS[@]+"${_UNSCANNED_GLOBS[@]}"}; do
        # shellcheck disable=SC2254 # globs are the contract here
        case "$1" in
            $g) return 0 ;;
        esac
    done
    return 1
}

# claims cache: the runner resolves every inventory claim once into CLAIMS;
# standalone check runs (no CLAIMS in the environment) keep per-file resolution.
_CLAIMS_STATE=""
_STRICT_CLAIMS=0
declare -A _CLAIM_PROFILE=() _CLAIM_AST=() _CLAIM_MODE=() _CLAIM_ENTRY=()
load_claims() {
    [ -z "$_CLAIMS_STATE" ] || return 0
    local version_file="${SUBSTRATE_DIR:-${BASH_SOURCE[0]%/*}}/VERSION"
    if [[ -f $version_file && $(<"$version_file") =~ ^0*[1-9][0-9]*([.]|$) ]]; then
        _STRICT_CLAIMS=1
    fi
    if [ -z "${CLAIMS:-}" ] || [ ! -f "$CLAIMS" ]; then
        _CLAIMS_STATE=none
        return 0
    fi
    local p prof ast mode entry
    while IFS=$'\x1f' read -r p prof ast mode entry; do
        [ -n "$p" ] || continue
        _CLAIM_PROFILE[$p]=$prof
        _CLAIM_AST[$p]=$ast
        _CLAIM_MODE[$p]=$mode
        _CLAIM_ENTRY[$p]=$entry
    done < "$CLAIMS"
    _CLAIMS_STATE=table
}

scan_target() {
    scan_claim "$1" target
}

scan_source() {
    scan_claim "$1" source
}

scan_claim() {
    local mode entry
    load_claims
    if [[ $_STRICT_CLAIMS == 0 && $2 == target ]]; then
        claimed "$1" && ! unscanned_match "$1"
        return
    fi
    if [ "$_CLAIMS_STATE" = table ]; then
        [ -n "${_CLAIM_ENTRY[$1]:-}" ] || return 1
        mode=${_CLAIM_MODE[$1]:-}
    else
        entry=$(lang_entry "$1")
        [ -n "$entry" ] || return 1
        mode=$(jq -r '.mode' <<< "$entry") || return 1
    fi
    case "$mode" in
        ast|line) ;;
        exempt) [[ $2 == target ]] || return 1 ;;
        owned) [[ $_STRICT_CLAIMS == 0 || $2 == target ]] || return 1 ;;
        *) [[ $_STRICT_CLAIMS == 0 ]] || return 1 ;;
    esac
    ! unscanned_match "$1"
}

# profile_files <profile> [ast_lang] [predicate=scan_source] — claimed inventory
# entries, one per line; scan_target keeps exempt-mode claims in scope.
profile_files() {
    local want="$1" lang="${2:-}" pred="${3:-scan_source}" f entry
    load_claims
    if [ "$_CLAIMS_STATE" = table ]; then
        while IFS= read -r f; do
            [ "${_CLAIM_PROFILE[$f]:-}" = "$want" ] || continue
            if [ -n "$lang" ]; then
                [ "${_CLAIM_AST[$f]:-}" = "$lang" ] || continue
            fi
            "$pred" "$f" || continue
            printf '%s\n' "$f"
        done < "$INVENTORY"
        return 0
    fi
    while IFS= read -r f; do
        "$pred" "$f" || continue
        entry=$(lang_entry "$f")
        [ -n "$entry" ] || continue
        [ "$(jq -r '.profile' <<< "$entry")" = "$want" ] || continue
        if [ -n "$lang" ]; then
            [ "$(jq -r '.ast_lang // empty' <<< "$entry")" = "$lang" ] || continue
        fi
        printf '%s\n' "$f"
    done < "$INVENTORY"
}

# profile_files_ext <profile> <.ext> — profile_files narrowed to one extension
profile_files_ext() {
    local want="$1" ext="$2" f
    while IFS= read -r f; do
        case "$f" in
            *"$ext") printf '%s\n' "$f" ;;
        esac
    done < <(profile_files "$want")
}

# langmap accessors; empty output = unclaimed. Extension first, then shebang
# fallback so extensionless executables (bin/*, hooks) stay claimed source.
shebang_interp() {
    local first interp
    local -a parts=()
    IFS= read -r first < "$1" || first=""
    case "$first" in
        '#!'*)
            read -r -a parts <<< "${first#\#!}"
            interp=$(basename "${parts[0]:-}")
            [ "$interp" = "env" ] && interp=$(basename "${parts[1]:-}")
            printf '%s\n' "$interp"
            ;;
    esac
    return 0
}

lang_entry_unscoped() {
    local f="$1" ext=".${1##*.}" e interp
    e=$(jq -c --arg e "$ext" '.[$e] // empty' "$LANGMAP")
    if [ -z "$e" ] && [ -f "$f" ]; then
        interp=$(shebang_interp "$f")
        [ -z "$interp" ] || e=$(jq -c --arg i "$interp" \
            'first((.__shebang__ // [])[] | select(.match | index($i)) | .entry) // empty' "$LANGMAP")
    fi
    [ -n "$e" ] && printf '%s\n' "$e"
    return 0
}

lang_entry() {
    load_claims
    if [ "$_CLAIMS_STATE" = table ]; then
        [ -n "${_CLAIM_ENTRY[$1]:-}" ] && printf '%s\n' "${_CLAIM_ENTRY[$1]}"
        return 0
    fi
    local e
    e=$(lang_entry_unscoped "$1")
    if [ -n "$e" ] && ! scope_allows "$1" "$(jq -r '.profile' <<< "$e")"; then
        return 0
    fi
    [ -n "$e" ] && printf '%s\n' "$e"
    return 0
}

scope_allows() {
    local f="$1" profile="$2"
    jq -e '.scopes // empty | length > 0' "$CONFIG" >/dev/null 2>&1 || return 0
    local scope_path profiles_json restricted=0
    while IFS=$'\t' read -r scope_path profiles_json; do
        [ -n "$scope_path" ] || continue
        case "$f" in
            "$scope_path"*)
                restricted=1
                jq -e --arg p "$profile" 'index($p) != null' <<< "$profiles_json" >/dev/null 2>&1 && return 0
                ;;
        esac
    done < <(jq -r '.scopes | to_entries[] | "\(.key)\t\(.value.profiles)"' "$CONFIG" 2>/dev/null)
    [ "$restricted" -eq 0 ]
}

claimed() {
    load_claims
    if [ "$_CLAIMS_STATE" = table ]; then
        [ -n "${_CLAIM_ENTRY[$1]:-}" ]
        return $?
    fi
    [ -n "$(lang_entry "$1")" ]
}

have() {
    command -v "$1" >/dev/null 2>&1
}

require_bin() {
    have "$1" || die_infra "$1 is required but not installed — $2"
}

require_bin_ci() {
    require_bin "$@"
}

protect_dash_paths() {
    local -n _dash_paths=$1
    [ "${#_dash_paths[@]}" -gt 0 ] || return 0
    _dash_paths=("${_dash_paths[@]/#-/./-}")
    _dash_paths=("${_dash_paths[@]/#@/./@}")
}

PATH_ARGUMENT_BYTES=524288

paths_fit_arguments() {
    local -n _fit_paths=$1
    local joined
    printf -v joined '%s\n' "${_fit_paths[@]}"
    [ "${#joined}" -le "$PATH_ARGUMENT_BYTES" ]
}

run_batched() {
    local -n _batch_paths=$1
    shift
    local start=0 end bytes rc worst=0
    while ((start < ${#_batch_paths[@]})); do
        bytes=0
        for ((end = start; end < ${#_batch_paths[@]}; end++)); do
            ((bytes += ${#_batch_paths[end]} + 1))
            ((end == start || bytes <= PATH_ARGUMENT_BYTES)) || break
        done
        rc=0
        "$@" "${_batch_paths[@]:start:end - start}" || rc=$?
        ((rc <= worst)) || worst=$rc
        start=$end
    done
    return "$worst"
}

write_path_list() {
    local -n _list_paths=$1
    printf '%s\n' "${_list_paths[@]}" > "$2" \
        || die_infra "could not write the file list for $3 — the gate cannot pass blind"
    jq -Rr . "$2" | cmp -s - "$2" \
        || die_infra "a source file name is not UTF-8, and $3 cannot read one from a list this long — the gate cannot pass blind"
}

bun_locked() {
    if have flock; then
        flock "${TMPDIR:-/tmp}/substrate-bunx-$(id -u).lock" "$@"
    else
        "$@"
    fi
}

bunx_locked() {
    bun_locked bunx "$@"
}

resolve_sg() {
    local version=""
    if have ast-grep; then
        version=$(ast-grep --version 2>/dev/null) || version=""
    fi
    if [[ "$version" == *"0.45.0"* ]]; then
        SG=(ast-grep)
    elif have bunx; then
        SG=(bunx --yes @ast-grep/cli@0.45.0)
    else
        die_infra "ast-grep 0.45.0 is required — install @ast-grep/cli@0.45.0 or bun"
    fi
}

sg_json() {
    local rc=0 trace line missing="" args=(--inspect summary "$@")
    case "$1" in
        run | scan) args=("$1" --inspect summary "${@:2}") ;;
    esac
    trace=$(mktemp) || die_infra "could not create a file for the ast-grep report: the gate cannot pass blind"
    SG_JSON=$("${SG[@]}" "${args[@]}" 2> "$trace") || rc=$?
    SG_SKIPPED=""
    while IFS= read -r line || [ -n "$line" ]; do
        case "$line" in
            'sg: summary|file: '*) SG_SKIPPED=${line##*skippedFileCount=} ;;
            'sg: '*) ;;
            'ERROR: '*) missing=1; printf '%s\n' "$line" >&2 ;;
            *) printf '%s\n' "$line" >&2 ;;
        esac
    done < "$trace"
    rm -f "$trace"
    (( rc <= 1 )) || die_infra "ast-grep exited $rc${SG_INPUT:+ on the text of $SG_INPUT}: the gate cannot pass blind"
    jq -se 'length == 1 and (.[0] | type == "array")' <<< "$SG_JSON" >/dev/null \
        || die_infra "ast-grep did not return a JSON array: the gate cannot pass blind"
    [ -z "$missing" ] || die_infra "ast-grep could not open every file: the gate cannot pass blind"
}

sg_json_append() {
    local options=("${@:2:$1}") paths=() path line text skipped
    local -A unread=()
    for path in "${@:$1 + 2}"; do
        if [ ! -f "$path" ] || [ -s "$path" ]; then paths+=("$path"); fi
    done
    [ "${#paths[@]}" -gt 0 ] || return 0
    sg_json "${options[@]}" "${paths[@]}"
    SG_BATCHES+=$SG_JSON
    skipped=$SG_SKIPPED
    [[ $skipped =~ ^[0-9]+$ ]] || die_infra "ast-grep did not say how many files it skipped: the gate cannot pass blind"
    ((skipped > 0)) || return 0
    for path in "${paths[@]}"; do
        [ ! -d "$path" ] || return 0
    done
    while IFS= read -r line; do
        [[ $line == 'sg: entity|file|'* ]] || continue
        path=${line#'sg: entity|file|'}
        line=${path##*: language=}
        [[ $line != *,appliedRuleCount=* ]] || line=""
        unread[${path%: language=*}]=$line
    done < <({
        "${SG[@]}" run --inspect entity --config /dev/null --json=compact --lang bash --pattern x -- "${paths[@]}"
        "${SG[@]}" scan --inspect entity --config /dev/null --json=compact --inline-rules 'id: read
language: Bash
rule: {kind: ERROR}' -- "${paths[@]}"
    } 2>&1 >/dev/null)
    [ "${options[-1]}" != -- ] || unset 'options[-1]'
    for path in "${paths[@]}"; do
        line=${unread[${path#./}]:-}
        [ -n "$line" ] || continue
        [ "$line" != Html ] || die_infra "ast-grep could not read $path: the gate cannot pass blind"
        text=$(jq -Rr . < "$path") || die_infra "could not read $path: the gate cannot pass blind"
        SG_INPUT=$path sg_json "${options[@]}" --stdin <<< "$text" || die_infra "could not pass $path to ast-grep: the gate cannot pass blind"
        SG_BATCHES+=$(jq -c --arg path "${path#./}" --arg language "$line" 'map(select(.language == $language) | .file = $path)' <<< "$SG_JSON") \
            || die_infra "could not read the ast-grep matches: the gate cannot pass blind"
        ((skipped -= 1)) || :
    done
    ((skipped == 0)) || die_infra "ast-grep skipped files without a known reason: the gate cannot pass blind"
}

sg_json_batched() {
    SG_BATCHES=""
    run_batched "$1" sg_json_append "$(($# - 1))" "${@:2}"
    SG_JSON=$(jq -sc 'add // []' <<< "$SG_BATCHES") \
        || die_infra "could not join the ast-grep results: the gate cannot pass blind"
}

sg_pattern_batched() {
    sg_json_batched "$1" run --config /dev/null --lang "$2" --pattern "$3" --json=compact
}

sg_scan() {
    local lang="$1" pattern="$2"; shift 2
    resolve_sg
    local sg_paths=("$@") sg_query=(run --lang "$lang" --pattern "$pattern" --json=compact)
    protect_dash_paths sg_paths
    if [ "${#sg_paths[@]}" -eq 0 ]; then
        sg_json "${sg_query[@]}"
    else
        sg_json_batched sg_paths "${sg_query[@]}"
    fi
    jq -e 'length > 0' <<< "$SG_JSON" >/dev/null || return 1
    jq -c '.[]' <<< "$SG_JSON"
}

cfg_check_json() {
    jq -c --arg n "${SUBSTRATE_CHECK_NAME:-}" \
        '(.checks.config // {})[$n] // empty' "$CONFIG" 2>/dev/null
}

go_workspace_dir() {
    local check="$1" config_json directory configured go_dir
    config_json=$(cfg_check_json)
    directory="."
    configured=0
    if [ -n "$config_json" ]; then
        jq -e 'type == "object"' <<< "$config_json" >/dev/null \
            || die_infra "$check configuration must be an object"
        configured=$(jq -r 'if has("directory") then 1 else 0 end' <<< "$config_json")
        directory=$(jq -r '.directory // "."' <<< "$config_json")
    fi
    case "$directory" in
        "" | /* | .. | ../* | */.. | */../*)
            die_infra "$check directory must be relative and cannot contain '..': $directory"
            ;;
    esac
    go_dir="$REPO_ROOT/$directory"
    [ -d "$go_dir" ] || die_infra "$check directory does not exist: $directory"
    if ! config_file_exists "$go_dir/go.mod"; then
        [ "$configured" -eq 0 ] && return 1
        die_infra "$check directory has no go.mod: $directory"
    fi
    printf '%s\n' "$go_dir"
}
