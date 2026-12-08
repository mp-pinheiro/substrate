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
printf '\nRevision: %s\n' "$head_sha" >> "$notes"
cat "$notes"
