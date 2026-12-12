#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
HELPER="$KIT_ROOT/profiles/docs/helpers/docs-extras.ts"
CHECK="$KIT_ROOT/profiles/docs/checks.d/62-docs-examples.sh"
T=$(mktemp -d)
BUN=$(command -v bun)
trap 'rm -rf "$T"' EXIT
export HOME="$T/home" XDG_CONFIG_HOME="$T/home/config" GIT_CONFIG_NOSYSTEM=1
export REPO_ROOT="$T/repo" CONFIG="$T/substrate.json" INVENTORY="$T/inventory" METRICS="$T/metrics"
export SUBSTRATE_DIR="$T/kit" DOCS_SENTINEL="$T/sentinel"
mkdir -p "$HOME" "$T/bin" "$SUBSTRATE_DIR/profiles/docs" "$REPO_ROOT/scripts" "$REPO_ROOT/.github/workflows"
cp "$KIT_ROOT/core/"{gate-lib.sh,status.sh} "$SUBSTRATE_DIR/"
ln -s "$KIT_ROOT/profiles/docs/helpers" "$SUBSTRATE_DIR/profiles/docs/helpers"
export PATH="$T/bin:$PATH"

fail() { printf 'docs-extras-test: %s\n%s\n' "$*" "${output:-}" >&2; exit 1; }
expect() {
    local expected=$1 rc=0
    shift
    output=$("$@" 2>&1) || rc=$?
    [[ "$expected" == "$rc" ]] || fail "expected rc=$expected; got rc=$rc"
}
refresh() { git ls-files > "$INVENTORY"; }
verify() { "$BUN" --config=/dev/null --no-env-file "$HELPER" verify "$REPO_ROOT" "$CONFIG" "$INVENTORY"; }
report() { "$BUN" --config=/dev/null --no-env-file "$HELPER" report "$REPO_ROOT" "$CONFIG" "$INVENTORY"; }
config() { printf '%s\n' "$1" > "$CONFIG"; }

cd "$REPO_ROOT"
git init -q
printf '%s\n' 'preload = ["./unbound-preload.ts"]' > bunfig.toml
printf '%s\n' 'import { writeFileSync } from "node:fs"; writeFileSync(process.env.DOCS_SENTINEL, "preload ran");' > unbound-preload.ts
printf '%s\n' '# Examples' '[Script](scripts/from-docs.sh)' '```sh' 'touch "$DOCS_SENTINEL"' '```' > README.md
cp "$KIT_ROOT/profiles/docs/fixtures/bad-example.sh" .
cat > bound.sh <<'EOF'
[[ ! -e untracked.txt && ! -d .git ]] || exit 2
printf 'changed in scratch\n' > README.md
EOF
printf 'untracked\n' > untracked.txt
printf 'touch "$DOCS_SENTINEL"\n' > untracked.sh
printf '%s\n' '#!/nonexistent-substrate-docs-runtime' 'exit 0' > unavailable.sh
chmod +x unavailable.sh
cat > "$T/bin/rumdl" <<'EOF'
#!/usr/bin/env bash
[[ $# == 2 && $1 == --config && -f $2 && ! -f untracked.txt ]] || exit 2
printf 'candidate: first\ncandidate: second\n'
exit 1
EOF
cat > "$T/bin/lychee" <<'EOF'
#!/usr/bin/env bash
printf 'network adapter invoked\n'
exit 0
EOF
chmod +x "$T/bin/rumdl" "$T/bin/lychee"
git add README.md bad-example.sh bound.sh unavailable.sh
refresh

config '{}'
expect 0 verify
[[ -z "$output" && ! -e "$DOCS_SENTINEL" ]] || fail 'ambient adapters or unbound fence ran'
expect 0 report
[[ -z "$output" ]] || fail 'unconfigured extras changed the report'
config '{"docs":{"verifiers":[{"name":"scratch","mode":"required","run":"bash bound.sh"}]}}'
expect 0 verify
grep -Fq '[Script](scripts/from-docs.sh)' README.md || fail 'verifier modified live tracked file'

config '{"docs":{"verifiers":[{"name":"bad","mode":"required","run":"bash bad-example.sh"}]}}'
expect 1 verify
[[ "$output" == *"assertion failed"* ]] || fail 'assertion was not reported'
printf '0.4.7\n' > "$SUBSTRATE_DIR/VERSION"
expect 0 bash "$CHECK"
[[ -z "$output" ]] || fail 'legacy kit ran new example check'
printf '1.0.0\n' > "$SUBSTRATE_DIR/VERSION"
expect 1 bash "$CHECK"
printf 'README.md\n' > "$T/scope"
full_inventory="$INVENTORY"
SUBSTRATE_FULL_INVENTORY="$full_inventory" INVENTORY="$T/scope" expect 1 bash "$CHECK"
[[ "$output" == *"assertion failed"* ]] || fail 'scoped gate did not run the bound verifier from the tracked tree'

for run in './untracked.sh' 'bash untracked.sh' './unavailable.sh' 'substrate-docs-no-such-runtime'; do
    config "{\"docs\":{\"verifiers\":[{\"name\":\"missing\",\"mode\":\"required\",\"run\":\"$run\"}]}}"
    expect 2 verify
    [[ "$output" == *'UNVERIFIABLE'* && ! -e "$DOCS_SENTINEL" ]] || fail 'unavailable verifier misclassified or ran'
done
config '{"docs":{"verifiers":[{"name":"same","mode":"required","run":"bash bound.sh"},{"name":"same","mode":"required","run":"bash bad-example.sh"}]}}'
expect 2 verify
[[ "$output" == *'ambiguous verifier name'* ]] || fail 'duplicate verifier selected'
config '{"docs":{"verifiers":[{"name":"glob","mode":"required","run":"bash *.sh"}]}}'
expect 2 verify

printf '. ./scripts/b.sh\n' > scripts/a.sh
printf '. ./scripts/a.sh\n' > scripts/b.sh
printf '%s\n' 'jobs:' '  test:' '    steps:' '      - run: bash from-workflow.sh' '        working-directory: scripts' > .github/workflows/ci.yml
printf 'demo:\n    @bash scripts/from-just.sh\n' > justfile
printf '%s\n' '{"description":"scripts/mention.sh","scripts":{"test":"bash scripts/from-package.sh","echo":"echo scripts/mention.sh"}}' > package.json
touch .rumdl.toml .lychee.toml scripts/{from-docs,from-just,from-workflow,from-package,mention}.sh
git add .github justfile package.json scripts .rumdl.toml .lychee.toml
refresh
config '{"docs":{"dialect":"gfm-v1","include":["README.md"],"entrypoints":["README.md"]},"scripts":{"include":["scripts/**"],"roots":[],"providers":["github-workflows","justfile","package-json","literal-shell-source","docs-local-links"]}}'
expect 0 report
for candidate in a b mention; do
    [[ "$output" == *"scripts/$candidate.sh - no supported inbound reference observed"* ]] || fail "$candidate not reported as a candidate"
done
for reached in from-docs from-just from-workflow from-package; do
    [[ "$output" != *"scripts/$reached.sh - no supported inbound reference observed"* ]] || fail "$reached not reached by its configured provider"
done
jq '.scripts.roots=[{"path":"scripts/a.sh","reason":"Invoked by deployment"}]' "$CONFIG" > "$CONFIG.new" && mv "$CONFIG.new" "$CONFIG"
expect 0 report
[[ "$output" != *'scripts/a.sh - '* && "$output" != *'scripts/b.sh - '* && "$output" == *'scripts/mention.sh - '* ]] || fail 'root did not clear exactly the modeled cycle'

config '{"docs":{"adapters":{"rumdl":{"mode":"advisory","config":".rumdl.toml","run":"rumdl --config {config}"}}}}'
expect 0 verify
[[ -z "$output" ]] || fail 'advisory adapter affected the gate'
expect 0 report
[[ "$output" == *'candidate: second'* ]] || fail 'explicit advisory adapter did not run'
config '{"docs":{"adapters":{"vale":{"mode":"advisory","config":"untracked.txt","run":"vale --config {config}"}}}}'
expect 0 report
[[ "$output" == *'UNVERIFIABLE'* ]] || fail 'advisory input failure was not reported'
config '{"docs":{"adapters":{"rumdl":{"mode":"required","config":".rumdl.toml","run":"rumdl --config {config}"}}}}'
expect 1 verify
mv "$T/bin/rumdl" "$T/bin/rumdl.disabled"
saved_path=$PATH
export PATH="$T/bin"
expect 2 verify
[[ "$output" == *"required executable 'rumdl' is unavailable"* ]] || fail 'required adapter was not recognized as unavailable'
export PATH="$saved_path"
mv "$T/bin/rumdl.disabled" "$T/bin/rumdl"
config '{"docs":{"adapters":{"rumdl":{"mode":"ratcheted","config":".rumdl.toml","run":"rumdl --config {config}","finding_pattern":"^candidate:"}}}}'
expect 0 verify
jq -e '. == {name:"docs_rumdl_candidates",value:2,dir:"lo"}' "$METRICS" >/dev/null || fail 'wrong shared adapter metric'
config '{"docs":{"adapters":{"lychee":{"mode":"advisory","network":true,"config":".lychee.toml","run":"lychee --config {config}"}}}}'
expect 0 verify
[[ -z "$output" ]] || fail 'offline gate ran network adapter'
expect 0 report
[[ "$output" == *'network adapter invoked'* ]] || fail 'opt-in network report did not invoke adapter'

config '{"docs":{"include":["README.md"],"surface_budget":{"mode":"review","max_files":1,"max_file_lines":1}}}'
expect 0 verify
expect 0 report
[[ "$output" == *'beyond the reviewed line budget'* && "$output" == *'explicitly approve a new budget'* ]] || fail 'surface review did not request approval'

printf '%s\n' 'stale reference' > generated.md
printf '%s\n' 'printf "%s\n" "fresh reference" > generated.md' > regenerate.sh
git add generated.md regenerate.sh
refresh
config '{"contracts":[{"name":"example-reference","regen":"bash regenerate.sh","paths":["generated.md"]}]}'
expect 0 verify
[[ -z "$output" ]] || fail 'docs extras duplicated contract parity'
expect 1 bash "$KIT_ROOT/core/checks.d/45-contract-drift.sh"
[[ "$(grep -c 'drifted from its source' <<< "$output")" == 1 && "$(cat generated.md)" == 'stale reference' ]] || fail 'generated parity needs one scratch-based contract finding'

[[ ! -e "$DOCS_SENTINEL" ]] || fail 'unbound code executed'
printf 'docs-extras-test: examples, reachability, adapters and surface review green\n'
