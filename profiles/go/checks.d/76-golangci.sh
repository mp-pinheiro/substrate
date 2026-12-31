#!/usr/bin/env bash
set -uo pipefail
source "$SUBSTRATE_DIR/gate-lib.sh"

go_dir=$(go_workspace_dir "76-golangci.sh")
workspace_rc=$?
if [ "$workspace_rc" -eq 1 ]; then
    warn "no go.mod — golangci-lint inactive"
    exit 0
fi
[ "$workspace_rc" -eq 0 ] || exit "$workspace_rc"
lint_config=""
for config in "$REPO_ROOT"/.golangci.{yml,yaml,toml,json}; do
    if config_file_exists "$config" && [ -z "$lint_config" ]; then
        lint_config="$config"
    fi
done
if [ -z "$lint_config" ]; then
    warn "No golangci-lint configuration was found. Run substrate init to install a template."
    exit 0
fi
require_bin golangci-lint "profile toolchain — see profiles/go/profile.json"
config_json=$(cfg_check_json)
timeout=3m
if [ -n "$config_json" ]; then
    timeout=$(jq -r '.timeout // "3m"' <<< "$config_json")
fi
[[ "$timeout" =~ ^([0-9]+(\.[0-9]+)?(ms|s|m|h))+$ && "$timeout" =~ [1-9] ]] \
    || die_infra "76-golangci.sh timeout must be a positive duration such as 10m or 1m30s: $timeout"

args=(run --allow-serial-runners --issues-exit-code 1 --fix=false --timeout "$timeout" --config "$lint_config")
version=$(golangci-lint --version 2>/dev/null)
if ! [[ "$version" =~ version\ v?1\. ]]; then
    args+=(--output.text.path=stdout)
    for format in json tab html checkstyle code-climate junit-xml teamcity sarif; do
        args+=("--output.$format.path=")
    done
fi
out=$(cd "$go_dir" && golangci-lint "${args[@]}" 2>&1)
rc=$?
if [ "$rc" -eq 0 ]; then
    exit 0
fi
if [ "$rc" -eq 1 ]; then
    printf '%s\n' "$out"
    exit 1
fi
printf '%s\n' "$out"
die_infra "golangci-lint failed with rc=$rc (config or internal error, not findings)"
