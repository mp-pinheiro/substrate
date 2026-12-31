set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin write-refusal-test
export XDG_CONFIG_HOME="$T/config" GIT_CONFIG_GLOBAL=/dev/null SUBSTRATE_ENGINE_BIN="$T/substrate-engine"
mkdir -p "$XDG_CONFIG_HOME" "$T/repo/.substrate/profiles/base"
mkdir -p "$T/claude-scan-cache"
cp "$KIT_ROOT/profiles/base/profile.json" "$T/repo/.substrate/profiles/base/profile.json"
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST CI
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$SUBSTRATE_ENGINE_BIN" ./cmd/substrate-engine)
cd "$T/repo"
git init -q -b main
printf '1.0.0\n' > .substrate/VERSION
mkdir -p scratch unscanned
printf 'scratch/\n' > .gitignore
printf 'alpha\nbeta\n' > scratch/retained.yml
printf '{".yml":{"mode":"line","markers":["#"]},".py":{"mode":"ast","ast_lang":"python","markers":["#"]},".json":{"mode":"exempt"},".go":{"mode":"line","markers":["//"]},".js":{"mode":"line","markers":["//"],"block":[["/*","*/"]]},".ts":{"mode":"ast","ast_lang":"typescript","markers":["//"],"block":[["/*","*/"]]}}\n' > .substrate/langmap.json
printf '{"comment":{"policy":"directives"},"prose":{"include":["README.md"]},"protected_paths":["protected.yml","base#hash.yml","legal notice.md"],"ask_paths":["answer.yml"],"unscanned":["unscanned/**"]}\n' > substrate.json
printf 'alpha\nbeta\n' > project.yml
printf 'alpha\r\nbeta\r\n' > crlf.yml
printf 'values = [1,\n' > job.py
printf 'alpha\nbeta\n%s\n' '# The API retries after a deploy.' > rename-scanned.yml
cp rename-scanned.yml unscanned/rename-hidden.yml
printf '{"metrics":{"comments:rename-scanned.yml":1},"direction":{"comments:rename-scanned.yml":"lo"}}\n' > substrate-baseline.json
git init -q -b main "$T/dep"
printf 'alpha\nbeta\n' > "$T/dep/inside.yml"
git -C "$T/dep" add inside.yml
git -C "$T/dep" -c user.name=fixture -c user.email=fixture@example.net -c core.hooksPath=/dev/null -c commit.gpgSign=false commit -qm dependency
git -c protocol.file.allow=always submodule add -q "$T/dep" vendor/dep
git -c core.autocrlf=false add .gitignore .substrate substrate.json substrate-baseline.json project.yml crlf.yml job.py rename-scanned.yml unscanned/rename-hidden.yml
git add -f scratch/retained.yml
mkdir -p tracked/linter tools/linter
cp project.yml tracked/linter/inside.yml
git add tracked/linter/inside.yml
git -c user.name=fixture -c user.email=fixture@example.net -c core.hooksPath=/dev/null -c commit.gpgSign=false commit -qm fixture
git worktree add -q --detach "$T/legacy"
printf '0.4.7\n' > "$T/legacy/.substrate/VERSION"
git -C "$T/legacy" add .substrate/VERSION
git -C "$T/legacy" -c user.name=fixture -c user.email=fixture@example.net -c core.hooksPath=/dev/null -c commit.gpgSign=false commit -qm legacy
export JJ_CONFIG="$T/jj-config.toml"
printf '[user]\nname = "Fixture"\nemail = "fixture@example.net"\n' > "$JJ_CONFIG"
for nested in tools/linter tracked/linter; do
    git init -q -b main "$nested"
    cp project.yml "$nested/inside.yml"
    git -C "$nested" add inside.yml
    git -C "$nested" -c user.name=fixture -c user.email=fixture@example.net -c core.hooksPath=/dev/null -c commit.gpgSign=false commit -qm nested
done
for probe in write-refusal-probe cross-kit-write-probe outside-write-probe; do
    env -u WSL_INTEROP -u WSL_DISTRO_NAME HOME="$T" bun "$KIT_ROOT/test/lib/$probe.ts" "$KIT_ROOT" "$PWD" "$T/legacy"
done
printf '%s passed\n' "$SUITE"
