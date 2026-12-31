# shellcheck shell=bash
dbt_parse() {
    local work="$1" out rc
    shift
    require_bin dbt "install dbt-core with dbt-duckdb before running the gate"
    out=$(dbt parse --no-version-check --no-send-anonymous-usage-stats --no-partial-parse \
        --profiles-dir "$SUBSTRATE_DIR/profiles/dbt/profiles" \
        --target-path "$work/target" --log-path "$work/logs" "$@" 2>&1)
    rc=$?
    [ "$rc" -eq 0 ] && return 0
    printf '%s\n' "$out"
    if [ "$rc" -eq 1 ] || grep -qE 'Compilation Error|Parsing Error' <<< "$out"; then
        exit 1
    fi
    die_infra "dbt parse failed (exit $rc). Fix the dbt installation or project configuration."
}
