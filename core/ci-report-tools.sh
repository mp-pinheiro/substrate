#!/usr/bin/env bash
set -euo pipefail

dest=${RUNNER_TEMP:?}/substrate-report-bin
mkdir -p "$dest"
version=$(jq -er .version .substrate/vendor.json)
[[ $version =~ ^[1-9][0-9]*\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.-]+)?$ ]] || { printf 'invalid report kit version: %s\n' "$version" >&2; exit 2; }
source_kind=$(jq -er .source .substrate/vendor.json)
case "$source_kind" in
    worktree)
        if [[ ! -f go.mod || ! -f cmd/substrate-engine/main.go || ! -f VERSION || $(<VERSION) != "$version" ]] || ! grep -Fxq 'module github.com/mp-pinheiro/substrate' go.mod; then
            printf 'worktree report needs the matching kit checkout\n' >&2
            exit 2
        fi
        go build -trimpath -buildvcs=false -ldflags "-X main.version=$version" -o "$dest/substrate-engine" ./cmd/substrate-engine ;;
    trunk|module|release|nightly)
        ref=v$version
        identity=$version+module
        if [[ $source_kind == trunk ]]; then
            ref=$(jq -er .kitRevision .substrate/vendor.json)
            [[ $ref =~ ^[0-9a-f]{40}$ ]] || { printf 'invalid trunk report revision\n' >&2; exit 2; }
            identity=$version
        fi
        GOBIN="$dest" go install -trimpath -ldflags "-X main.version=$identity" "github.com/mp-pinheiro/substrate/cmd/substrate-engine@$ref" ;;
    *) printf 'unsupported report kit source: %s\n' "$source_kind" >&2; exit 2 ;;
esac
bun install -g --trust @ast-grep/cli@0.45.0 jscpd@5.0.14
printf '%s\n' "$dest" >> "${GITHUB_PATH:?}"
