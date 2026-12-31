#!/usr/bin/env bash
export PYTHONDONTWRITEBYTECODE=1
source "$SUBSTRATE_DIR/import-linter-check.sh" || { printf 'import-linter implementation missing\n' >&2; exit 3; }
