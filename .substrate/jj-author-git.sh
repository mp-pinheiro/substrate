#!/usr/bin/env bash
set -uo pipefail

git_args=("$@")
while [ "$#" -gt 0 ]; do
    case "$1" in
        -c|--git-dir) shift 2 || exit 2 ;;
        push)
            (cd "$SUBSTRATE_JJ_AUTHOR_ROOT" && "${SUBSTRATE_ENGINE_BIN:-substrate-engine}" author-policy jj-transport "${git_args[@]}") || exit 2
            break ;;
        *) break ;;
    esac
done
exec "$SUBSTRATE_JJ_AUTHOR_GIT" "${git_args[@]}"
