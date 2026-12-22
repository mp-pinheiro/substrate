#!/usr/bin/env bash
# Usage: substrate-launch.sh <hook-name> [hook-args...]  (stdin payload passes through)
set -uo pipefail

hook="${1:-}"
shift || true
hook_args=("$@")
[ -n "$hook" ] || exit 0
case "$hook" in
    */* | .*) exit 0 ;;
esac
hook="${hook%.sh}"
normalize_absolute_path() {
    local input="$1" part out="" i n=0
    local stack=()
    IFS='/' read -r -a parts <<< "$input"
    for part in ${parts[@]+"${parts[@]}"}; do
        case "$part" in
            "" | .) continue ;;
            ..)
                if [ "$n" -gt 0 ]; then
                    n=$((n - 1))
                    unset 'stack[n]'
                fi
                ;;
            *)
                stack[n]="$part"
                n=$((n + 1))
                ;;
        esac
    done
    for ((i = 0; i < n; i++)); do
        out="$out/${stack[$i]}"
    done
    printf '%s\n' "${out:-/}"
}

project_hook_registered() {
    local settings="$1" name="$2" event="${3:-}" routed="${4:-false}" tool="${5:-}"
    local engine="substrate-engine hook $name"
    local legacy="bash \"\${CLAUDE_PROJECT_DIR:-.}/.substrate/hooks/$name.sh\""
    jq -e --arg engine "$engine" --arg legacy "$legacy" --arg event "$event" --arg tool "$tool" --argjson routed "$routed" '
        if $event != "" then .hooks[$event] // [] else
        [
            (.hooks.PreToolUse // [])[],
            (.hooks.PostToolUse // [])[],
            (.hooks.SessionStart // [])[],
            (.hooks.Stop // [])[],
            (.hooks.SessionEnd // [])[]
        ] end
        | any(.[] | select($tool == "" or ((.matcher // "") as $m |
            $m == "" or $m == "*" or
            (($m | test("^[A-Za-z0-9_,| -]+$")) and
             ($m | gsub(","; "|") | split("|") | any(gsub("^ +| +$"; "") == $tool))))) | .hooks[]?;
            (.type == "command")
            and ($tool == "" or (.if // "") == "")
            and (((.command // "") == $engine)
                 or ((.command // "") | startswith($engine + " "))
                 or (($routed | not) and ((.command // "") | startswith($legacy)))
                 or ($event == "PostToolUseFailure" and ((.command // "") | endswith("then exec " + $engine + "; fi")))))
    ' "$settings" >/dev/null 2>&1
}

kit_v1() {
    local version=""
    IFS= read -r version 2>/dev/null < "$1/.substrate/VERSION" || true
    [[ "$version" =~ ^[0-9]*[1-9][0-9]*([.]|$) ]]
}

read_note_checkout_enabled() {
    local root="$1" version="" revision
    kit_v1 "$root" && return 0
    if [ -d "$root/.jj" ] && command -v jj >/dev/null; then
        revision=$(cd "$root" && jj --ignore-working-copy --no-pager log -r @ --no-graph -T 'parents.first().commit_id()' 2>/dev/null) || return 1
        [ -n "$revision" ] || return 1
        version=$(cd "$root" && jj --ignore-working-copy --no-pager file show -r "$revision" .substrate/VERSION 2>/dev/null) || return 1
    elif [ -e "$root/.git" ]; then
        version=$(git -C "$root" cat-file blob HEAD:.substrate/VERSION 2>/dev/null) || return 1
    fi
    [[ "$version" =~ ^[0-9]*[1-9][0-9]*([.]|$) ]]
}

failure_scan_enabled() {
    local root="$1" major='^[0-9]*[1-9][0-9]*[.]'
    kit_v1 "$root" && return 0
    if [ -d "$root/.jj" ]; then
        grep -Eq "$major" < <(cd "$root" && jj --ignore-working-copy file show -r @- .substrate/VERSION 2>/dev/null)
    elif [ -e "$root/.git" ]; then
        grep -Eq "$major" < <(git -C "$root" show HEAD:.substrate/VERSION 2>/dev/null)
    else
        return 1
    fi
}

nearest_checkout() (
    local dir="$1" mode="$2"
    while :; do
        if [ "$mode" = failure ]; then
            if failure_scan_enabled "$dir"; then
                printf '%s\n' "$dir"
                return 0
            fi
            if [ -e "$dir/.git" ] || [ -d "$dir/.jj" ]; then
                return 1
            fi
        elif [ "$mode" = read-note ]; then
            if read_note_checkout_enabled "$dir"; then
                printf '%s\n' "$dir"
                return 0
            fi
            [ ! -f "$dir/.substrate/VERSION" ] || return 1
        elif [ -f "$dir/.substrate/VERSION" ]; then
            if [ "$mode" = legacy ] || kit_v1 "$dir"; then
                printf '%s\n' "$dir"
                return 0
            fi
            return 1
        fi
        [ "$dir" = "/" ] && return 1
        dir="${dir%/*}"
        dir="${dir:-/}"
    done
)

target_parent() {
    if [[ "$2" = /* ]]; then
        normalize_absolute_path "${2%/*}"
    elif [[ "$2" = */* ]]; then
        normalize_absolute_path "$1/${2%/*}"
    else
        printf '%s\n' "$1"
    fi
}
payload=""
[ -t 0 ] || payload=$(cat)

session="$(cd "${CLAUDE_PROJECT_DIR:-$PWD}" 2>/dev/null && pwd -P)" || session=""
[ -n "$session" ] || exit 0
cwd="" event="" modern_target="" tool=""
if [ -n "$payload" ] && command -v jq >/dev/null 2>&1; then
    mapfile -d '' -t fields < <(jq -j '
        [(try (.tool_input.file_path // .tool_input.path // "") catch ""), (.cwd // ""), (.hook_event_name // ""),
         (try (.tool_input.path // .tool_input.notebook_path // "") catch ""), (.tool_name // "")][] | tostring | explode | map(select(. != 0)) | implode, "\u0000"
    ' <<< "$payload" 2>/dev/null)
    cwd="${fields[1]:-}"
    event="${fields[2]:-}"
    modern_target="${fields[0]:-${fields[3]:-}}"
    tool="${fields[4]:-}"
fi

candidate=""
if [[ "$cwd" = /* ]]; then
    candidate=$(normalize_absolute_path "$cwd")
fi
if [ -n "$modern_target" ]; then
    candidate=$(target_parent "${candidate:-$session}" "$modern_target")
fi
if [ -n "$candidate" ]; then
    physical="$candidate"
    while ! [ -d "$physical" ] && [ "$physical" != "/" ]; do
        physical="${physical%/*}"
        physical="${physical:-/}"
    done
    candidate=$(cd -- "$physical" 2>/dev/null && pwd -P) || candidate=""
fi

settings="$session/.claude/settings.json"
bash_action=""
legacy_bash_session=false
case "$hook" in
    protect-command | enforce-jj | enforce-conventional-commits | gate-before-push) bash_action="$hook" ;;
    agent-lifecycle)
        if [ "$tool" = Bash ] && [ "${1:-}" = observe ]; then bash_action=--observe; fi
        ;;
    changed-files-scan)
        if [ "$tool" = Bash ]; then bash_action=--scan; fi
        ;;
esac
if [ -n "$bash_action" ] && command -v substrate-engine >/dev/null 2>&1; then
    caps=$(substrate-engine capabilities) || exit 2
    if grep -Fx 'hook.bash-policy' <<< "$caps" >/dev/null; then
        bash_args=("$bash_action")
        if [ -f "$settings" ] && project_hook_registered "$settings" "$hook" "$event" true Bash; then
            if [[ "$bash_action" != --observe && "$bash_action" != --scan ]] || read_note_checkout_enabled "$session"; then
                bash_args+=(--project-hook)
            fi
        fi
        rc=0
        if [ "$bash_action" = --observe ] && [ "$event" = PreToolUse ]; then
            (cd "$session" && substrate-engine hook bash-policy "${bash_args[@]}" <<< "$payload") >/dev/null 2>&1 || rc=$?
            [ "$rc" -eq 3 ] || exit 0
        else
            (cd "$session" && substrate-engine hook bash-policy "${bash_args[@]}" <<< "$payload") || rc=$?
            [ "$rc" -eq 3 ] || exit "$rc"
        fi
    else
        legacy_bash_session=true
    fi
fi

if [ "$hook" = changed-files-scan ] && [ "${1:-}" = --post-failure ]; then
    dir=""
    if [ -n "$candidate" ]; then
        dir=$(nearest_checkout "$candidate" failure) || dir=""
    fi
    if [ -z "$dir" ]; then
        dir=$(nearest_checkout "$session" failure) || exit 0
    fi
    if [ -f "$settings" ]; then
        if [ "$dir" = "$session" ] && project_hook_registered "$settings" "$hook" PostToolUseFailure; then
            exit 0
        fi
        if failure_scan_enabled "$session" && project_hook_registered "$settings" "$hook" PostToolUseFailure true; then
            exit 0
        fi
    fi
    cd "$dir" || exit 0
    exec substrate-engine hook "$hook" <<< "$payload"
fi

target=""
if [ -n "$payload" ] && command -v jq >/dev/null 2>&1; then
    target=$(printf '%s' "$payload" | jq -r '.tool_input.file_path // .tool_input.path // empty' 2>/dev/null) || target=""
fi

dir="" checkout_mode=v1
[ "$hook" != read-note ] || checkout_mode=read-note
if [ -n "$candidate" ]; then
    dir=$(nearest_checkout "$candidate" "$checkout_mode") || dir=""
    if "$legacy_bash_session" && [ -n "$dir" ]; then
        dir=$(nearest_checkout "$session" legacy) || exit 0
    fi
fi
path_routed=false
if [[ "$modern_target" = */../* || "$modern_target" = */./* || ( -z "$dir" && -n "$modern_target" && "$modern_target" != /* ) ]]; then
    case "$hook" in
        protect-paths | read-note)
            if resolved_dir=$(cd "$session" && SUBSTRATE_ENGINE_SELECTED=1 substrate-engine hook path-checkout "$hook" <<< "$payload" 2>/dev/null); then
                dir="$resolved_dir"
                path_routed=true
            fi
            ;;
    esac
fi
if [ "$hook" = read-note ]; then
    [ -n "$dir" ] || exit 0
elif [ -z "$dir" ]; then
    start="$session"
    if [ -n "$target" ]; then
        start=$(target_parent "$session" "$target")
    fi
    if ! dir=$(nearest_checkout "$start" legacy); then
        [ "$hook" = protect-paths ] || exit 0
        dir=$(nearest_checkout "$session" read-note) || exit 0
    fi
fi

if [ -f "$settings" ]; then
    if [ "$dir" = "$session" ] && project_hook_registered "$settings" "$hook"; then
        exit 0
    fi
    if { [ "$hook" = read-note ] || "$path_routed" || kit_v1 "$dir"; } && project_hook_registered "$settings" "$hook" "$event" true; then
        exit 0
    fi
fi
cd "$dir" || exit 0
if [ "$hook" = agent-lifecycle ] && [ "$event" = PreToolUse ]; then
    substrate-engine hook "$hook" "${hook_args[@]}" <<< "$payload" >/dev/null 2>&1
    exit 0
fi
exec substrate-engine hook "$hook" "${hook_args[@]}" <<< "$payload"
