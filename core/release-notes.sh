#!/usr/bin/env bash
set -euo pipefail

tag="${RELEASE_TAG:?RELEASE_TAG is required}"
head_sha="${RELEASE_HEAD_SHA:?RELEASE_HEAD_SHA is required}"
notes="${RELEASE_NOTES:-notes.md}"

exclude=(--exclude "$tag")
case "$tag" in
    *-nightly.*) ;;
    *) exclude+=(--exclude '*-nightly.*') ;;
esac

previous=$(git describe --tags --abbrev=0 "${exclude[@]}" "$head_sha" 2>/dev/null) || previous=""
if [ -n "$previous" ]; then
    git log "$previous..$head_sha" --pretty='* %s' > "$notes"
else
    git log -20 --pretty='* %s' "$head_sha" > "$notes"
fi
upgrade=docs/upgrading-to-1.0.md
case "$tag" in
    v1.0.0)
        printf '\n' >> "$notes"
        git show "$head_sha:$upgrade" >> "$notes"
        ;;
    v0.4.*-*) ;;
    v0.4.*)
        if git cat-file -e "$head_sha:$upgrade" 2>/dev/null; then
            printf '\nSubstrate 1.0 changes which edits and commands the hooks block or ask about, which new comments and prose the hooks and the gate refuse, what audit exit codes mean, what the gate checks, and how checkpoints and baseline merges work across jj workspaces and git worktrees. Your repository keeps its 0.4.x rules until you update it. Read the [upgrade and rollback instructions](https://github.com/mp-pinheiro/substrate/blob/%s/%s) for the full list before applying 1.0.\n' "$tag" "$upgrade" >> "$notes"
        fi
        ;;
esac
printf '\nRevision: %s\n' "$head_sha" >> "$notes"
cat "$notes"
