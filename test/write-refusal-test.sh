set -euo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
. "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin write-refusal-test
export XDG_CONFIG_HOME="$T/config" GIT_CONFIG_GLOBAL=/dev/null SUBSTRATE_ENGINE_BIN="$T/substrate-engine"
mkdir -p "$XDG_CONFIG_HOME" "$T/repo/.substrate/profiles/base"
cp "$KIT_ROOT/profiles/base/profile.json" "$T/repo/.substrate/profiles/base/profile.json"
unset REPO_ROOT SUBSTRATE_DIR SUBSTRATE_FILE_LIST CI
(cd "$KIT_ROOT" && go build -trimpath -buildvcs=false -ldflags '-X main.version=1.0.0' -o "$SUBSTRATE_ENGINE_BIN" ./cmd/substrate-engine)
cd "$T/repo"
git init -q -b main
printf '1.0.0\n' > .substrate/VERSION
printf '{".yml":{"mode":"line","markers":["#"]},".py":{"mode":"ast","ast_lang":"python","markers":["#"]}}\n' > .substrate/langmap.json
printf '{"comment":{"policy":"directives"},"prose":{"include":["README.md"]}}\n' > substrate.json
printf 'alpha\nbeta\n' > project.yml
printf 'alpha\r\nbeta\r\n' > crlf.yml
printf 'values = [1,\n' > job.py
git -c core.autocrlf=false add .substrate substrate.json project.yml crlf.yml job.py
git -c user.name=fixture -c user.email=fixture@example.net -c core.hooksPath=/dev/null -c commit.gpgSign=false commit -qm fixture
bun "$KIT_ROOT/test/lib/write-refusal-probe.ts" "$KIT_ROOT" "$PWD"
printf '%s passed\n' "$SUITE"
