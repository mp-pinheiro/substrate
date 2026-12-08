#!/usr/bin/env bash
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# shellcheck source=lib/scratch-repo-fixture.sh
source "$KIT_ROOT/test/lib/scratch-repo-fixture.sh"
suite_begin bunx-lock-test

command -v flock >/dev/null 2>&1 || fail "flock is required to prove the lock"
mkdir -p "$T/bin" "$T/tmp"
printf '#!/usr/bin/env bash\nmkdir "$BUNX_BUSY" 2>/dev/null || exit 7\nsleep 0.2\nrmdir "$BUNX_BUSY"\n' > "$T/bin/bunx"
chmod +x "$T/bin/bunx"

pids=()
for _ in 1 2 3 4 5 6; do
    env PATH="$T/bin:$PATH" TMPDIR="$T/tmp" BUNX_BUSY="$T/busy" SUBSTRATE_DIR="$KIT_ROOT/core" \
        bash -c 'source "$SUBSTRATE_DIR/gate-lib.sh"; bunx_locked --version' &
    pids+=($!)
done
overlapped=0
for pid in "${pids[@]}"; do
    wait "$pid" || overlapped=$((overlapped + 1))
done
[ "$overlapped" -eq 0 ] || fail "$overlapped of 6 concurrent bunx runs overlapped"

printf 'bunx-lock-test: concurrent bunx runs take turns\n'
