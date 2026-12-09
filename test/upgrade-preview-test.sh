#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
scratch_suite upgrade-preview-test
mkdir -p "$T/kit/bin" .pi/plans .forgejo/workflows substrate-profiles/local
cp "$KIT_ROOT/bin/substrate" "$T/kit/bin/"
for dir in core profiles; do ln -s "$KIT_ROOT/$dir" "$T/kit/$dir"; done
cp "$KIT_ROOT/engine.json" "$T/kit/"
printf '0.4.7\n' > .substrate/VERSION
printf '1.0.0\n' > "$T/kit/VERSION"
printf '%s\n' '{"name":"local","claims":{},"verifier":{"ask_paths":["pipeline.ini", "already.ini"]}}' > substrate-profiles/local/profile.json
jq '.profiles += ["python", "local"] | .protected_paths = [{old:"value"}] | .ask_paths = ["already.ini"]' substrate.json > "$T/policy"
cp "$T/policy" substrate.json
cp "$KIT_ROOT/internal/comments/testdata/markers.txt" decisions.yml
printf '%s\n' 'state: active' '' '## Acceptance' '- [x] remote check :: touch preview-executed || exit 3' > .pi/plans/legacy.md
printf '%s\n' 'import pytest' '' '@pytest.mark.skip' 'def test_wait():' '    assert False' > test_server.py
printf 'name: ci\n' > .forgejo/workflows/workflow.yml
touch pipeline.ini already.ini pytest.ini
git add -A
git commit -qm 'test: seed upgrade inputs' --no-verify
preview() { "$T/kit/bin/substrate" update --from-worktree > "$T/preview" 2>&1; }
preview || fail "candidate preview: $(cat "$T/preview")"
for value in '.pi/plans/legacy.md:4' 'decisions.yml:1 (restates-code)' 'test_server.py: 1 counted; lines 3' '  pipeline.ini' '  pytest.ini' '  .forgejo/workflows/workflow.yml' 'protected_paths[0]'; do
    grep -Fq -- "$value" "$T/preview" || fail "preview omitted $value: $(cat "$T/preview")"
done
asks=$(sed -n '/^Tracked paths newly requiring approval:/,/^Verifier paths requiring approval/p' "$T/preview")
[[ "$asks" != *already.ini* ]] || fail 'an existing ask was reported as new'
[ ! -e preview-executed ] || fail 'preview executed a plan oracle'
[ -z "$(git status --porcelain)" ] || fail 'preview changed the consumer'
printf '0.4.8\n' > "$T/kit/VERSION"
preview || fail 'patch update preview failed'
if grep -Fq 'Substrate 1.0 upgrade preview' "$T/preview"; then fail 'patch update printed 1.x semantics'; fi
printf '1.0.0\n' > "$T/kit/VERSION"
printf '%s\n' '{"name":"local","claims":{},"verifier":{"runner":"unknown"}}' > substrate-profiles/local/profile.json
preview && fail 'preview silently omitted a broken verifier'
grep -qF 'upgrade preview failed' "$T/preview" || fail "unexpected preview failure: $(cat "$T/preview")"
[ "$(<.substrate/VERSION)" = 0.4.7 ] || fail 'failed preview modified the kit'
printf 'upgrade-preview-test: candidate profiles and findings, patch preview and read-only failure verified\n'
