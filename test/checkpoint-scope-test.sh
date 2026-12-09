#!/usr/bin/env bash
set -euo pipefail
KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin checkpoint-scope-test
engine="${SUBSTRATE_ENGINE_BIN:?set SUBSTRATE_ENGINE_BIN to a temporary candidate engine}"
engine="$(realpath "$engine")"
engine_version=$("$engine" version)
engine_sha=$(sha256sum "$engine" | cut -d ' ' -f 1)
export SUBSTRATE_ENGINE_BIN="$engine" HOME="$T/home" XDG_CONFIG_HOME="$T/home/.config"
export CHECKPOINT_SCOPE_GATE_CALLS="$T/gate-calls" SUBSTRATE_NO_USER_HARNESS=1
unset GIT_DIR GIT_WORK_TREE SUBSTRATE_DIR REPO_ROOT SUBSTRATE_FILE_LIST
mkdir -p "$HOME"

fixture() {
    local backend=$1 kit_version=$2
    mkdir -p "$T/$backend-$kit_version"
    cd "$T/$backend-$kit_version"
    git init -q -b main
    git config user.name substrate
    git config user.email substrate@localhost
    mkdir -p .substrate/{checks.d,profiles/base} src docs tests 'legacy misc' 'old folder'
    printf '%s\n' "$kit_version" > .substrate/VERSION
    printf '{}\n' > .substrate/langmap.json
    printf '{}\n' > .substrate/profiles/base/profile.json
    jq -n --arg v "$engine_version" '{source:"worktree",version:$v}' > .substrate/vendor.json
    jq -n --arg v "$engine_version" --arg sha "$engine_sha" '{version:$v,binary_sha256:$sha}' > .substrate/engine.json
    cat > .substrate/checks.d/80-checkpoint-probe.sh <<'SH'
printf '%s\n' gate >> "$CHECKPOINT_SCOPE_GATE_CALLS"
printf '%s\n' '{"name":"probe","value":1,"dir":"lo"}' > "$METRICS"
SH
    printf '{"profiles":["base"],"unscanned":["*","**/*"],"scopes":{"src/":{"profiles":["base"]},"tests/":{"profiles":["base"]}}}\n' > substrate.json
    if [ "$backend" = jj ]; then
        jq '.scopes = {"wrong/": {profiles: ["base"]}} | .source_roots = ["src/", "tests"]' substrate.json > cfg.tmp
        mv cfg.tmp substrate.json
    fi
    printf 'old\n' > src/main.data
    printf 'old\n' > README.md
    printf 'obsolete\n' > docs/obsolete.rst
    printf 'unchanged\n' > 'old folder/move data.txt'
    printf 'legacy\n' > 'legacy misc/existing.data'
    git add -A
    git commit -qm 'chore: seed checkpoint fixture'
    "$engine" gate --update-baseline > "$T/setup.log" 2>&1 || fail "baseline: $(cat "$T/setup.log")"
    git add substrate-baseline.json
    git commit -qm 'chore: establish baseline'
    if [ "$backend" = jj ]; then
        jj git init --colocate >/dev/null 2>&1 || fail "jj init"
        jj config set --repo user.name substrate
        jj config set --repo user.email substrate@localhost
    fi
}

checkpoint() {
    : > "$CHECKPOINT_SCOPE_GATE_CALLS"
    "$engine" checkpoint --message 'fix: exercise checkpoint scope' "$@" > "$T/stdout" 2> "$T/stderr" \
        || fail "checkpoint: $(cat "$T/stdout" "$T/stderr")"
}

receipt() {
    jq -eRn '[inputs | fromjson? | objects | select(.source == "checkpoint" and .status == "passed" and (.commit | type == "string"))] | select(length == 1) | .[0]' < "$T/stdout"
}

for backend in git jj; do
    fixture "$backend" 1.0.0
    printf 'new\n' > src/main.data
    printf 'declared\n' > 'src/inside root.txt'
    printf 'test\n' > tests/unit.txt
    printf 'readme changed\n' > README.md
    printf 'another area\n' >> 'legacy misc/existing.data'
    printf 'print(42)\n' > reproduce.py
    printf '\0\1\n' > 'new binary.dat'
    mv 'old folder/move data.txt' 'src/move data.txt'
    rm docs/obsolete.rst
    checkpoint --json --path src/main.data --path 'src/inside root.txt' --path tests/unit.txt --path README.md \
        --path 'legacy misc/existing.data' --path reproduce.py --path 'new binary.dat' \
        --path 'old folder/move data.txt' --path 'src/move data.txt' --path docs/obsolete.rst
    [ "$(wc -l < "$CHECKPOINT_SCOPE_GATE_CALLS")" = 2 ] || fail "$backend full checkpoint reran the gate"
    result=$(receipt) || fail "$backend full checkpoint has no final JSON receipt: $(cat "$T/stdout" "$T/stderr")"
    jq -e --arg vcs "$backend" '.vcs == $vcs and (.patchScope == {
        source:{added:4,deleted:1}, tests:{added:1,deleted:0}, docs:{added:1,deleted:2},
        topLevelDirectories:["docs","legacy misc","old folder","src","tests"],
        rootFiles:["README.md","new binary.dat","reproduce.py"], newFilesOutsideRoots:["new binary.dat","reproduce.py"]
    })' <<< "$result" >/dev/null || fail "$backend full patch scope: $result $(cat "$T/stderr")"

    printf 'user line one\nuser line two\n' >> 'legacy misc/existing.data'
    mkdir -p 'unrelated new'
    printf 'user scratch\n' > 'unrelated new/scratch.py'
    jq '.source_roots = ["."]' substrate.json > cfg.tmp
    mv cfg.tmp substrate.json
    if [ "$backend" = git ]; then
        git add 'legacy misc/existing.data'
    fi
    printf 'print("scoped")\n' > 'scope scratch.py'
    checkpoint --json --path 'scope scratch.py'
    [ "$(wc -l < "$CHECKPOINT_SCOPE_GATE_CALLS")" = 1 ] || fail "$backend scoped checkpoint reran the gate"
    result=$(receipt) || fail "$backend scoped checkpoint has no final JSON receipt: $(cat "$T/stdout" "$T/stderr")"
    jq -e '.reusable == false and (.patchScope == {
        source:{added:1,deleted:0}, tests:{added:0,deleted:0}, docs:{added:0,deleted:0},
        topLevelDirectories:[], rootFiles:["scope scratch.py"], newFilesOutsideRoots:["scope scratch.py"]
    })' <<< "$result" >/dev/null || fail "$backend counted files or roots outside the scoped commit: $result $(cat "$T/stderr")"
    if [ "$backend" = git ]; then
        [ "$(git diff --cached --name-only)" = 'legacy misc/existing.data' ] || fail "scoped checkpoint altered the user's index"
        printf 'print("human")\n' > 'human scratch.py'
        checkpoint --path 'human scratch.py'
        grep -F 'checkpoint patch scope: source +1/-0, tests +0/-0, docs +0/-0' "$T/stdout" >/dev/null \
            && grep -F 'new files outside source roots: ["human scratch.py"]' "$T/stdout" >/dev/null \
            || fail "Git CLI did not show the advisory: $(cat "$T/stdout" "$T/stderr")"
    fi
    [ -f 'unrelated new/scratch.py' ] && grep -q 'user line two' 'legacy misc/existing.data' || fail "$backend discarded unrelated work"
done

fixture git 0.4.7
printf 'print("legacy")\n' > 'legacy scratch.py'
checkpoint --json --path 'legacy scratch.py'
result=$(receipt) || fail "0.x checkpoint has no final JSON receipt: $(cat "$T/stdout" "$T/stderr")"
jq -e 'has("patchScope") | not' <<< "$result" >/dev/null || fail "0.x receipt gained a patch scope"
if grep -qi 'checkpoint patch scope' "$T/stdout" "$T/stderr"; then
    fail "0.x CLI emitted a patch scope"
fi

cat > "$T/omp-checkpoint.ts" <<'TS'
import { writeFileSync } from "node:fs";
const { bootProbe } = await import(process.argv[2]);
const probe = await bootProbe(process.argv[3]);
const root = process.cwd();
const ctx = probe.context(root);
await probe.callAll("session_start", {}, ctx);
const file = `${root}/omp scratch.py`;
await probe.runTool(probe.writeEvent("scope-write", file), ctx, () => writeFileSync(file, "print(42)\n"));
const out = await probe.tools.substrate_checkpoint.execute(
    "checkpoint", { message: "fix: checkpoint through omp" }, undefined, undefined, ctx,
);
console.log(JSON.stringify(out));
TS
for version in 0.4.7 1.0.0; do
    cd "$T/git-$version"
    result=$(bun "$T/omp-checkpoint.ts" "$KIT_ROOT/test/lib/pi-probe.ts" "$KIT_ROOT/core/omp/substrate-quality.ts") \
        || fail "OMP checkpoint on $version failed"
    jq -e '.details.status == "passed" and (.isError // false | not)' <<< "$result" >/dev/null \
        || fail "OMP result on $version: $result"
    if [ "$version" = 1.0.0 ]; then
        jq -e '.details.patchScope.newFilesOutsideRoots == ["omp scratch.py"] and
            (.content[0].text | contains("Checkpoint patch scope: source +1/-0, tests +0/-0, docs +0/-0")) and
            (.content[0].text | contains("New files outside source roots: \"omp scratch.py\""))' \
            <<< "$result" >/dev/null || fail "OMP did not show the advisory: $result"
    else
        jq -e '(.details | has("patchScope") | not) and (.content[0].text | contains("Checkpoint patch scope:") | not)' \
            <<< "$result" >/dev/null || fail "OMP added 1.x behavior to a 0.x kit: $result"
    fi
done
printf '[ok] checkpoint-scope-test: exact Git and jj patch scope, CLI and OMP, 0.x compatibility\n'
