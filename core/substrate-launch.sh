#!/usr/bin/env bash
# User-level Claude hook dispatcher (~/.claude/hooks/): resolves the repo from
# the tool's target path (else the session root), walks up to the vendored
# hook, exits 0 where none exists — safe to register machine-globally.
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
    local settings="$1" name="$2" event="${3:-}"
    local engine="substrate-engine hook $name"
    local legacy="bash \"\${CLAUDE_PROJECT_DIR:-.}/.substrate/hooks/$name.sh\""
    jq -e --arg engine "$engine" --arg legacy "$legacy" --arg event "$event" '
        if $event != "" then .hooks[$event] // [] else
        [
            (.hooks.PreToolUse // [])[],
            (.hooks.PostToolUse // [])[],
            (.hooks.SessionStart // [])[],
            (.hooks.Stop // [])[],
            (.hooks.SessionEnd // [])[]
        ] end
        | any(.[] | .hooks[]?;
            (.type == "command")
            and (((.command // "") == $engine)
                 or ((.command // "") | startswith($engine + " "))
                 or ((.command // "") | startswith($legacy))
                 or ($event == "PostToolUseFailure" and ((.command // "") | endswith("then exec " + $engine + "; fi")))))
    ' "$settings" >/dev/null 2>&1
}

failure_scan_enabled() {
    local root="$1" major='^[0-9]*[1-9][0-9]*[.]'
    grep -Eq "$major" "$root/.substrate/VERSION" 2>/dev/null && return 0
    if [ -d "$root/.jj" ]; then
        (cd "$root" && jj --ignore-working-copy file show -r @- .substrate/VERSION) 2>/dev/null | grep -Eq "$major"
    elif [ -e "$root/.git" ]; then
        git -C "$root" show HEAD:.substrate/VERSION 2>/dev/null | grep -Eq "$major"
    else
        return 1
    fi
}


payload=""
[ -t 0 ] || payload=$(cat)

session="$(cd "${CLAUDE_PROJECT_DIR:-$PWD}" 2>/dev/null && pwd -P)" || session=""
[ -n "$session" ] || exit 0
if [ "$hook" = changed-files-scan ] && [ "${1:-}" = --post-failure ]; then
    dir="$session"
    while ! failure_scan_enabled "$dir"; do
        if [ "$dir" = "/" ] || [ -e "$dir/.git" ] || [ -d "$dir/.jj" ]; then
            exit 0
        fi
        dir="$(dirname "$dir")"
    done
    if [ "$dir" = "$session" ] && [ -f "$dir/.claude/settings.json" ] \
        && project_hook_registered "$dir/.claude/settings.json" "$hook" PostToolUseFailure; then
        exit 0
    fi
    cd "$dir" || exit 0
    exec substrate-engine hook "$hook" <<< "$payload"
fi
target=""
if [ -n "$payload" ] && command -v jq >/dev/null 2>&1; then
    target=$(printf '%s' "$payload" | jq -r '.tool_input.file_path // .tool_input.path // empty' 2>/dev/null) || target=""
fi

if [ -n "$target" ]; then
    case "$target" in
        /*) dir=$(normalize_absolute_path "$(dirname "$target")") ;;
        *) dir=$(normalize_absolute_path "$session/$(dirname "$target")") ;;
    esac
else
    dir="$session"
fi

while :; do
    if [ -f "$dir/.substrate/VERSION" ]; then
        # Stand down only for an exact project hook registration at the session root.
        if [ "$dir" = "$session" ] && [ -f "$dir/.claude/settings.json" ] \
            && project_hook_registered "$dir/.claude/settings.json" "$hook"; then
            exit 0
        fi
        cd "$dir" || exit 0
        if [ "$hook" = agent-lifecycle ] \
            && [ "$(jq -r '.hook_event_name // empty' <<< "$payload" 2>/dev/null)" = PreToolUse ]; then
            substrate-engine hook "$hook" "${hook_args[@]}" <<< "$payload" >/dev/null 2>&1
            exit 0
        fi
        exec substrate-engine hook "$hook" "${hook_args[@]}" <<< "$payload"
    fi
    [ "$dir" = "/" ] && exit 0
    dir="$(dirname "$dir")"
done
