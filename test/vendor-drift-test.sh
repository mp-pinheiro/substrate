#!/usr/bin/env bash
# Post-P5a: 80-vendor-drift.sh is deleted — the vendored engine bodies are
# gone, so drift between core/ and .substrate/ is structurally impossible for
# the deleted set. Verify the P5 layout: retained files present, deleted files
# absent.
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$KIT_ROOT" || exit 9

fail() { printf 'vendor-drift-test FAIL: %s\n' "$1" >&2; exit 1; }

for f in gate-lib.sh engine-shim.sh forge.sh install-prereqs.sh install-git.sh gh-app-token.sh VERSION; do
    [ -f ".substrate/$f" ] || fail "retained file .substrate/$f is missing"
done

while IFS= read -r core_file; do
    name=$(basename "$core_file")
    [ -f ".substrate/$name" ] || continue
    cmp -s "$core_file" ".substrate/$name" \
        || fail ".substrate/$name drifted from $core_file — run: substrate update --apply --from-worktree"
done < <(find core -maxdepth 1 -name '*.sh' | LC_ALL=C sort)

while IFS= read -r ref; do
    [ -e "$ref" ] || fail "$ref is referenced by CI but was never vendored"
done < <(grep -rhoE '\.substrate/[A-Za-z0-9._-]+\.sh' .github/workflows core/ci | LC_ALL=C sort -u)

for f in gate.sh checkpoint.sh restructure.sh comment-ratchet.sh \
         maintenance-lib.sh maintenance-cli.sh maintenance-receipt.sh \
         maintenance-sync.sh maintenance-transaction.sh check-comments.sh; do
    [ ! -e ".substrate/$f" ] || fail "deleted file .substrate/$f still vendored"
done

for f in 05-unclaimed-source.sh 10-comments.sh 15-tracking.sh \
         30-budgets.sh 40-data-validity.sh; do
    [ ! -e ".substrate/checks.d/$f" ] \
        || fail "native-only check .substrate/checks.d/$f still vendored"
done

for f in 20-duplication.sh 45-contract-drift.sh 50-gitleaks.sh; do
    [ -f ".substrate/checks.d/$f" ] \
        || fail "retained linter-wrapper check .substrate/checks.d/$f is missing"
done
[ ! -e ".substrate/hooks" ] || fail ".substrate/hooks still vendored"

cmp -s -- core/jj-workflow.md docs/jj-workflow.md \
    || fail 'docs/jj-workflow.md drifted. Copy the source of truth core/jj-workflow.md.'

printf 'vendor-drift-test: P5 layout and workflow documentation mirror verified\n'
