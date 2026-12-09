future_profile_checks() {
    local major=${1%%.*}
    shift
    [[ $major =~ ^(0|[1-9][0-9]*)$ ]] || { printf 'invalid kit major: %s\n' "$major" >&2; return 2; }
    jq -r --argjson major "$major" '. as $profile | (.check_min_kit_major // {}) | to_entries[] |
        if (.value | type) != "number" or .value < 0 or .value != (.value | floor) or (.key as $check | $profile.checks | index($check)) == null then
            error("invalid check_min_kit_major entry for \(.key)")
        else select(.value > $major) | .key end' "$@"
}
