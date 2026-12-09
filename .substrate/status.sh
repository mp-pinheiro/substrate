status_line() {
    local code=$1 label=$2
    shift 2
    if [[ -t 1 && -z ${NO_COLOR:-} ]]; then
        printf '\033[0;%sm[%s]\033[0m %s\n' "$code" "$label" "$*"
    else
        printf '[%s] %s\n' "$label" "$*"
    fi
}

info()    { status_line 34 '+' "$@"; }
success() { status_line 32 ok "$@"; }
warn()    { status_line 33 '!' "$@"; }
