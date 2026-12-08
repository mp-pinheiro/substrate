#!/usr/bin/env bash
# Per-profile oracle: every kit profile must prove itself in a scratch repo —
# init, green infra, baseline, then the full selftest battery (which injects
# each slop fixture and requires red). A profile no repo has run is a profile
# that does not ship.
# Usage: matrix.sh [profile...]   (default: every profiles/*/)
set -uo pipefail

KIT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
# scratch inits must never touch the live user harness (~/.claude, ~/.omp)
export SUBSTRATE_NO_USER_HARNESS=1
export SUBSTRATE_VENDOR_FROM_WORKTREE=1


PASS=0
FAIL=0
SKIP=0
ok()  { printf '\033[0;32m[ok]\033[0m matrix %s\n' "$*"; PASS=$((PASS + 1)); }
bad() { printf '\033[0;31m[XX]\033[0m matrix %s\n' "$*"; FAIL=$((FAIL + 1)); }
unv() { printf '\033[0;33m[--]\033[0m matrix %s\n' "$*"; SKIP=$((SKIP + 1)); }

profiles=("$@")
if [ ${#profiles[@]} -eq 0 ]; then
    mapfile -t profiles < <(basename -a "$KIT_ROOT"/profiles/*/)
fi

# Profiles are fully isolated (own scratch repo + subshell, no shared state),
# so run them concurrently. On CI (2 cores) 12 at once thrashes; cap to nproc.
max_jobs=${SUBSTRATE_MATRIX_JOBS:-$(nproc 2>/dev/null || echo 4)}
[ "$max_jobs" -lt 1 ] && max_jobs=1
ORDER=()
declare -A PIDS LOGS TMPS
running=0
for name in "${profiles[@]}"; do
    pdir="$KIT_ROOT/profiles/$name"
    [ -d "$pdir" ] || { bad "$name: no such kit profile"; continue; }
    tmp=$(mktemp -d)
    log=$(mktemp)
    ORDER+=("$name")
    TMPS[$name]=$tmp
    LOGS[$name]=$log
    (
        set -uo pipefail
        cd "$tmp" || exit 9
        git init -q -b main
        git config user.email substrate@localhost
        git config user.name substrate

        printf '# substrate matrix scratch repo\n' > README.md
        for s in "$pdir"/fixtures/clean.* "$pdir"/fixtures/clean-*; do
            [ -f "$s" ] || continue
            base=$(basename "$s")
            case "$base" in
                clean-*) dest="${base#clean-}" ;;
                clean.*) dest="sample.${base#clean.}" ;;
                *) continue ;;
            esac
            dest="${dest%.txt}"
            mkdir -p "$(dirname "./$dest")"
            cp "$s" "./$dest"
        done

        git add -A
        git commit -qm seed

        if ! init_out=$("$KIT_ROOT/bin/substrate" init --profile "$name" 2>&1); then
            printf '%s\n' "$init_out"
            case "$init_out" in
                *"infrastructure failure"*) echo "init blocked by a broken profile toolchain"; exit 3 ;;
                *) echo "init failed"; exit 9 ;;
            esac
        fi
        git add -A && git commit -qm init

        out=$(substrate-engine gate --update-baseline 2>&1)
        rc=$?
        if [ "$rc" -ne 0 ]; then
            printf '%s\n' "$out"
            echo "gate --update-baseline failed (rc=$rc)"
            exit 9
        fi
        out=$(.substrate/selftest.sh 2>&1)
        rc=$?
        if [ "$rc" -ne 0 ]; then
            printf '%s\n' "$out"
            echo "selftest failed (rc=$rc)"
            exit 9
        fi

        tool_ok=1
        while IFS= read -r bin; do
            [ -n "$bin" ] || continue
            command -v "$bin" >/dev/null 2>&1 || tool_ok=0
        done < <(jq -r '(.toolchain // [])[].bin' "$pdir/profile.json")

        while IFS=$'\t' read -r bad_rel fails_check bad_dest; do
            [ -n "$bad_rel" ] || continue
            if [ "$tool_ok" -eq 0 ]; then
                if [ -n "${CI:-}" ]; then
                    echo "own-check oracle CANNOT RUN: toolchain missing in CI for $fails_check — install steps are broken"
                    exit 9
                fi
                echo "note: toolchain absent — bad-fixture assertion for $fails_check skipped locally (CI enforces)"
                continue
            fi
            src="$pdir/$bad_rel"
            if [ -z "$bad_dest" ]; then
                bad_dest="substrate-matrix-bad-$(basename "${bad_rel%.txt}")"
            fi
            mkdir -p "$(dirname "./$bad_dest")" 2>/dev/null || true
            if [ -d "$src" ]; then
                cp -R "$src/." "./$bad_dest/" 2>/dev/null || cp -R "$src" "./$bad_dest"
            else
                cp "$src" "./$bad_dest"
            fi
            git add -A && git commit -qm bad-fixture
            out=$(substrate-engine gate 2>&1)
            rc=$?
            if [ "$rc" -ne 0 ] && grep -qF "$fails_check" <<< "$out"; then
                echo "own-check oracle: $fails_check rejected $(basename "$bad_rel")"
            else
                printf '%s\n' "$out"
                echo "own-check oracle FAILED: $fails_check did not reject $bad_rel (rc=$rc)"
                exit 9
            fi
            if [ "$bad_dest" = "." ]; then
                git reset -q --hard HEAD^
            else
                rm -rf "./${bad_dest:?}"
                git add -A && git commit -qm bad-fixture-removed
            fi
        done < <(jq -r '(.check_fixtures // [])[] | "\(.file)\t\(.fails)\t\(.dest // "")"' "$pdir/profile.json")

        while IFS=$'\t' read -r blind_tools blind_fails; do
            [ -n "$blind_tools" ] || continue
            read -r -a blind_tool_list <<< "$blind_tools"
            read -r -a blind_fail_list <<< "$blind_fails"
            shim=$(mktemp -d)
            for tool in "${blind_tool_list[@]}"; do
                printf '#!/usr/bin/env bash\nexit 1\n' > "$shim/$tool"
                chmod +x "$shim/$tool"
            done
            out=$(PATH="$shim:$PATH" substrate-engine gate 2>&1)
            rm -rf "$shim"
            for fails_check in "${blind_fail_list[@]}"; do
                if grep -qF "FAIL $fails_check: infrastructure failure" <<< "$out"; then
                    echo "blind oracle: $fails_check failed closed with broken $blind_tools"
                else
                    printf '%s\n' "$out"
                    echo "blind oracle FAILED: $fails_check did not fail closed with broken $blind_tools"
                    exit 9
                fi
            done
        done < <(jq -r '(.blind_checks // [])[] | "\(.tools | join(" "))\t\(.fails | join(" "))"' "$pdir/profile.json")

        if jq -e '(.checks // []) | length > 0' "$pdir/profile.json" >/dev/null \
            && ! jq -e '(.check_fixtures // []) | length > 0' "$pdir/profile.json" >/dev/null; then
            echo "profile ships checks but no check_fixtures — its checks have no oracle"
            exit 9
        fi
    ) >"$log" 2>&1 &
    PIDS[$name]=$!
    running=$((running + 1))
    if [ "$running" -ge "$max_jobs" ]; then
        wait -n 2>/dev/null || true
        running=$((running - 1))
    fi
done

for name in "${ORDER[@]}"; do
    wait "${PIDS[$name]}"; rc=$?
    cat "${LOGS[$name]}"
    case $rc in
        0) ok "$name: init + baseline + selftest green" ;;
        3) unv "$name: profile toolchain is broken — see output above" ;;
        *) bad "$name: see output above" ;;
    esac
    rm -rf "${LOGS[$name]}" "${TMPS[$name]}"
done

printf '\nmatrix: %d passed, %d failed, %d unverifiable\n' "$PASS" "$FAIL" "$SKIP"
[ "$FAIL" -eq 0 ] || exit 1
[ "$SKIP" -eq 0 ] || exit 3
