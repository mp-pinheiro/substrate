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
if [ ! -f "$REPO_ROOT/.golangci.yml" ]; then
    warn "no .golangci.yml — golangci-lint inactive (substrate init installs a template)"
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

out=$(cd "$go_dir" && golangci-lint run --allow-serial-runners --timeout "$timeout" --config "$REPO_ROOT/.golangci.yml" 2>&1)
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
