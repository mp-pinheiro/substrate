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

mkdir docs
cp "$KIT_ROOT/docs/upgrading-to-1.0.md" docs/
git add docs
git commit -qm 'docs: prepare the upgrade instructions' || fail 'track upgrade instructions'
subjects v0.4.8 >/dev/null || fail 'patch notes failed'
grep -Fq '/blob/v0.4.8/docs/upgrading-to-1.0.md' "$T/notes.md" || fail 'patch notes omitted advance notice'
subjects v0.5.0-nightly.20260102 >/dev/null || fail 'nightly notes failed'
if grep -Fq 'upgrade and rollback instructions' "$T/notes.md"; then fail 'nightly carried the patch announcement'; fi
subjects v1.0.0 >/dev/null || fail '1.0 notes failed'
grep -Fq '## Rollback to 0.4.7' "$T/notes.md" || fail '1.0 notes omitted the rollback'
grep -Fq 'without a UI' "$T/notes.md" || fail '1.0 notes omitted headless sessions'

printf 'release-notes-test: stable notes span nightlies, nightly notes start at the nearest tag, resumed cut keeps its notes\n'
