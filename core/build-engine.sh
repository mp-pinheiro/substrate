#!/usr/bin/env bash
set -euo pipefail

version="${1:?usage: build-engine.sh <version> <absolute output path>}"
output="${2:?usage: build-engine.sh <version> <absolute output path>}"
cd "$(dirname "${BASH_SOURCE[0]}")/.."
GOTOOLCHAIN=go1.27.1 CGO_ENABLED=1 go build -trimpath -buildvcs=false \
    -ldflags "-X main.version=$version" -o "$output" ./cmd/substrate-engine
