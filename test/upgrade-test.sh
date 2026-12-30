#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=test/lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin upgrade-test

unset SUBSTRATE_VENDOR_FROM_WORKTREE SUBSTRATE_ENGINE_BIN
export SUBSTRATE_NO_USER_HARNESS=1 SUBSTRATE_KIT_CACHE="$T/kits" SUBSTRATE_ENGINE_CACHE="$T/engines"
old=$(<"$KIT_ROOT/VERSION")
new="${old%.*}.$((${old##*.} + 1))"
arch=$(go env GOARCH)

build_release() {
    local version="$1" kit="$T/kit-$1" out="$T/release-$1"
    mkdir -p "$kit" "$out" || return
    (
        cd "$KIT_ROOT" && git ls-files --cached --others --exclude-standard -z -- . ':!.workspaces' \
            | while IFS= read -r -d '' path; do [ ! -e "$path" ] || printf '%s\0' "$path"; done \
            | tar --null --no-recursion -T - -cf -
    ) | tar -xf - -C "$kit" || return
    printf '%s\n' "$version" > "$kit/VERSION"
    (cd "$kit" && CGO_ENABLED=0 go build -trimpath -buildvcs=false \
        -ldflags "-X main.version=$version -X main.channel=release -X main.kitRevision=$(printf '%040d' 1)" \
        -o "$out/substrate" ./cmd/substrate) || return
    ln -s substrate "$out/substrate-engine"
}

build_release "$old" || fail "building $old"
build_release "$new" || fail "building $new"
asset="substrate_${new}_linux_$arch.tar.gz"
mkdir -p "$T/www/download/v$new" "$T/bin"
tar -czf "$T/www/download/v$new/$asset" -C "$T/release-$new" substrate substrate-engine
(cd "$T/www/download/v$new" && sha256sum "$asset" > SHA256SUMS)
cp -a "$T/release-$old/." "$T/bin/"

cat > "$T/server.py" <<'PY'
import http.server
import sys


class Releases(http.server.SimpleHTTPRequestHandler):
    def do_HEAD(self):
        if self.path != "/latest":
            return super().do_HEAD()
        self.send_response(302)
        self.send_header("Location", f"/tag/v{sys.argv[2]}")
        self.end_headers()

    def log_message(self, *_):
        pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Releases)
with open(sys.argv[1], "w", encoding="utf-8") as port:
    port.write(f"{server.server_port}\n")
server.serve_forever()
PY
(cd "$T/www" && exec python3 "$T/server.py" "$T/port" "$new") &
trap 'kill %1 2>/dev/null; rm -rf "$T"' EXIT
for _ in $(seq 100); do [ ! -s "$T/port" ] || break; sleep 0.1; done
[ -s "$T/port" ] || fail "the release server did not start"
SUBSTRATE_RELEASE_BASE_URL="http://127.0.0.1:$(<"$T/port")/download"
bare_path=$PATH
export SUBSTRATE_RELEASE_BASE_URL PATH="$T/bin:$PATH"

vendored() { jq -r '"\(.source) \(.version)"' .substrate/vendor.json; }

mkdir -p "$T/repo/src" && cd "$T/repo" || fail "consumer directory"
git init -q -b main
git config user.name substrate
git config user.email substrate@localhost
printf '#!/usr/bin/env bash\nprintf "hello\\n"\n' > src/hello.sh
git add -A && git commit -q -m 'feat: add hello'
substrate bootstrap --profile shell --repo-only --checkpoint --accept-baseline > "$T/out" 2>&1 \
    || fail "installing $old: $(tail -20 "$T/out")"
[ "$(vendored)" = "release $old" ] || fail "the consumer vendors $(vendored), expected release $old"
cp -a "$T/repo" "$T/clone-user" || fail "copying the consumer with its hooks"
printf 'notes in progress\n' > notes.txt
printf 'printf "bye\\n"\n' >> src/hello.sh
before=$(git rev-parse HEAD)

cd src || fail "consumer subdirectory"
substrate upgrade --check > "$T/out" 2>&1
[ $? -eq 1 ] && grep -q "$new is available" "$T/out" || fail "--check missed $new: $(<"$T/out")"
[ "$(substrate version)" = "$old+release" ] || fail "--check replaced the command"

substrate upgrade > "$T/out" 2>&1 || fail "upgrade: $(tail -20 "$T/out")"
cd .. || fail "consumer root"
[ "$(substrate version)" = "$new+release" ] || fail "the command reports $(substrate version)"
[ "$(substrate-engine version)" = "$new+release" ] || fail "the engine reports $(substrate-engine version)"
[ "$(vendored)" = "release $new" ] && [ "$(<.substrate/VERSION)" = "$new" ] || fail "the consumer vendors $(vendored)"
[ "$(git log --format=%s "$before..HEAD")" = "chore(substrate): kit $new" ] || fail "unexpected commits: $(git log --oneline "$before..HEAD")"
[ "$(git status --porcelain)" = $' M src/hello.sh\n?? notes.txt' ] || fail "user work changed: $(git status --porcelain)"
substrate gate > "$T/out" 2>&1 || fail "the upgraded consumer's gate: $(tail -20 "$T/out")"

after=$(git rev-parse HEAD)
substrate upgrade --check > "$T/out" 2>&1 || fail "--check after the upgrade: $(<"$T/out")"
substrate upgrade > "$T/out" 2>&1 || fail "a repeated upgrade: $(<"$T/out")"
[ "$(git rev-parse HEAD)" = "$after" ] || fail "a repeated upgrade committed again"

kit="$T/kit-$new"
git -C "$kit" init -q -b main
git -C "$kit" config user.name substrate
git -C "$kit" config user.email substrate@localhost
git -C "$kit" add -A && git -C "$kit" commit -q -m 'chore: publish the kit'
git clone -q --bare "$kit" "$T/kit.git"
git -C "$kit" remote add origin "$T/kit.git" && git -C "$kit" fetch -q origin
"$kit/core/build-engine.sh" "$new" "$kit/build/substrate-engine" || fail "building the clone's engine"
cd "$T/clone-user/src" || fail "second consumer"
git config user.name substrate
git config user.email substrate@localhost
SUBSTRATE_ENGINE_CACHE=.cache PATH="$kit/bin:$kit/build:$bare_path" substrate upgrade --repo-only > "$T/out" 2>&1 \
    || fail "upgrade with a command built from a clone: $(tail -20 "$T/out")"
cd .. || fail "second consumer root"
[ "$(git status --porcelain)" = "?? src/.cache/" ] || fail "a relative engine cache left more than one folder: $(git status --porcelain)"
[ "$(vendored)" = "release $new" ] || fail "a command built from a clone moved a release consumer to $(vendored)"
substrate gate > "$T/out" 2>&1 || fail "the published engine rejects that consumer: $(tail -20 "$T/out")"
printf 'upgrade-test: %s to %s replaced the command, moved the consumer in one commit, kept its pending work and kept a release consumer on the release from a clone\n' "$old" "$new"
