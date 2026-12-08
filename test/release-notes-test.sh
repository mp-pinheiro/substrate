#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin release-notes-test

mkdir -p "$T/repo"
cd "$T/repo" || fail "cannot enter the scratch repo"
git init -q -b main . || fail "git init"
git config user.email notes@localhost
git config user.name notes

step() {
    printf '%s\n' "$1" >> history
    git add history
    git commit -qm "$1" || fail "commit failed: $1"
}

subjects() {
    env RELEASE_TAG="$1" RELEASE_HEAD_SHA="$(git rev-parse HEAD)" RELEASE_NOTES="$T/notes.md" \
        bash "$KIT_ROOT/core/release-notes.sh" > "$T/notes.out" 2>&1 \
        || fail "notes for $1 failed: $(cat "$T/notes.out")"
    sed -n 's/^\* //p' "$T/notes.md" | paste -sd'|'
}

step "feat: first"
[ "$(subjects v0.2.0)" = "feat: first" ] || fail "a first release did not list the history: $(cat "$T/notes.md")"
git tag v0.2.0
step "fix: after stable"
step "feat: before nightly"
git tag v0.3.0-nightly.20260101
step "fix: after nightly"
step "chore(release): v0.2.1"

since_stable="chore(release): v0.2.1|fix: after nightly|feat: before nightly|fix: after stable"
[ "$(subjects v0.2.1)" = "$since_stable" ] \
    || fail "a stable cut after a nightly did not list every commit since the previous stable: $(cat "$T/notes.md")"
grep -qx "Revision: $(git rev-parse HEAD)" "$T/notes.md" || fail "the notes lost their revision line: $(cat "$T/notes.md")"

[ "$(subjects v0.3.0-nightly.20260102)" = "chore(release): v0.2.1|fix: after nightly" ] \
    || fail "a nightly did not start at the nearest tag: $(cat "$T/notes.md")"

git tag v0.2.1
[ "$(subjects v0.2.1)" = "$since_stable" ] \
    || fail "a resumed stable cut lost its notes once its own tag existed: $(cat "$T/notes.md")"

printf 'release-notes-test: stable notes span nightlies, nightly notes start at the nearest tag, resumed cut keeps its notes\n'
