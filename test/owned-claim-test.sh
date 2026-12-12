#!/usr/bin/env bash
set -euo pipefail

KIT_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
source "$KIT_ROOT/test/lib/docs-kit.sh"
T=$(mktemp -d)
trap 'rm -rf -- "$T"' EXIT
mkdir -p "$T/home" "$T/config"
export HOME="$T/home" XDG_CONFIG_HOME="$T/config"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export SUBSTRATE_NO_USER_HARNESS=1 SUBSTRATE_VENDOR_FROM_WORKTREE=1
export SUBSTRATE_MAINTENANCE_RENDER=1 SUBSTRATE_RENDER_VCS=git
kit="$T/kit"
docs_kit_sources "$KIT_ROOT" "$kit"

fail() { printf 'owned-claim-test: %s\n' "$*" >&2; exit 1; }
render() { "$kit/bin/substrate" __maintenance-render init --profile "$1" --from-worktree; }

for version in 0.4.7 1.0.0; do
    printf '%s\n' "$version" > "$kit/VERSION"
    mkdir -p "$T/$version"
    (
        cd "$T/$version"
        git init -q -b main --template=
        printf '# README\n' > README.md
        printf 'name: fixture\n' > source.yml
        printf '{}\n' > exempt.json
        git add -A
        if [ "$version" = 0.4.7 ]; then
            if out=$(render docs 2>&1) || ! grep -qF 'requires kit 1.x' <<< "$out"; then
                fail "old kit accepted docs activation: $out"
            fi
            [ ! -d .substrate ] || fail 'failed old activation published vendor files'
            rm -f substrate.json
            render base > /dev/null
            jq -e '(.unscanned | index("*.md")) != null and (has("docs") | not)' substrate.json > /dev/null \
                || fail 'old init did not preserve the Markdown ledger'
        else
            mkdir -p substrate-profiles/probe
            printf '%s\n' '{"name":"probe","claims":{".note":{"mode":"owned","owner":"publication"}},"shebang":[{"interpreters":["note"],"as":".note"}]}' \
                > substrate-profiles/probe/profile.json
            render docs,probe > /dev/null
            jq -e '.[".md"] | .profile == "docs" and .mode == "owned" and .owner == "docs"' .substrate/langmap.json > /dev/null \
                || fail 'activation lost explicit docs ownership'
            jq -e '.[".note"].owner == "publication" and any(.__shebang__[]; .match == ["note"] and .entry.owner == "publication")' \
                .substrate/langmap.json > /dev/null || fail 'activation replaced a custom owner with the profile name'
            jq -e '(.unscanned | all(. != "*.md" and . != "**/*.md")) and .docs.entrypoints == ["README.md"]' \
                substrate.json > /dev/null || fail 'new init did not seed docs ownership'
        fi
        export REPO_ROOT="$PWD" SUBSTRATE_DIR="$PWD/.substrate" CONFIG="$PWD/substrate.json" LANGMAP="$PWD/.substrate/langmap.json"
        unset CLAIMS
        source "$SUBSTRATE_DIR/gate-lib.sh"
        scan_source source.yml && scan_target source.yml || fail 'line source lost its scanners'
        ! scan_source exempt.json && scan_target exempt.json || fail 'exempt mode lost profile-only scanning'
        if [ "$version" = 0.4.7 ]; then
            ! claimed README.md && ! scan_target README.md || fail 'old repo gained Markdown ownership'
        else
            claimed README.md && scan_target README.md && ! scan_source README.md || fail 'owned Markdown did not reach docs only'
        fi
    )
    mkdir -p "$T/bad-$version/substrate-profiles/probe"
    (
        cd "$T/bad-$version"
        git init -q -b main --template=
        printf '%s\n' '{"name":"probe","claims":{".untouched":{"mode":"ownd"},".note":{"mode":"owned"}},"shebang":[{"interpreters":["custom"],"as":".untouched"}]}' > substrate-profiles/probe/profile.json
        if [ "$version" = 0.4.7 ]; then
            render probe >/dev/null
            export SUBSTRATE_DIR="$PWD/.substrate" CONFIG="$PWD/substrate.json" LANGMAP="$PWD/.substrate/langmap.json"
            jq -e '.[".untouched"].mode == "ownd" and .[".note"].mode == "owned" and any(.__shebang__[]; .match == ["custom"] and .entry.mode == "ownd")' "$LANGMAP" >/dev/null
            printf '#!/usr/bin/env custom\n' > script
            for lookup in fallback table; do
                unset CLAIMS
                if [ "$lookup" = table ]; then
                    export CLAIMS="$T/claims"
                    printf 'script\037probe\037\037ownd\037{}\nfile.note\037probe\037\037owned\037{}\n' > "$CLAIMS"
                fi
                source "$SUBSTRATE_DIR/gate-lib.sh"
                for path in script file.note; do
                    scan_target "$path" && scan_source "$path" || fail "$lookup lost the 0.x claim for $path"
                done
                ! scan_source absent.xyz || fail "$lookup treated an unclaimed file as source"
            done
        else
            if out=$(render probe 2>&1) || ! grep -qF 'invalid claim mode ownd' <<< "$out"; then
                fail "$version installer did not reject invalid unused claim: $out"
            fi
            [ ! -d .substrate ] || fail 'invalid profile published vendor files'
        fi
    )
done

mkdir -p "$T/cutover/misc"
(
    cd "$T/cutover"
    git init -q -b main --template=
    printf '# Repo\n' > README.md
    printf '# Notes\n' > misc/notes.md
    git add README.md misc/notes.md
    if out=$(render docs 2>&1); then
        fail 'docs cutover succeeded with unclassified Markdown'
    fi
    grep -Fq 'misc/notes.md - tracked Markdown has no docs policy' <<< "$out" \
        && grep -Fq 'Add these paths to docs.include' <<< "$out" \
        || fail "docs cutover did not explain the classification needed: $out"
    jq -e '.unscanned | index("*.md") != null and index("**/*.md") != null' substrate.json >/dev/null \
        || fail 'docs cutover stripped Markdown patterns before classification'

    jq '.docs.include += ["misc/notes.md"]' substrate.json > config.tmp
    mv config.tmp substrate.json
    out=$(render docs 2>&1) || fail "docs cutover rejected classified Markdown: $out"
    jq -e '.unscanned | all(. != "*.md" and . != "**/*.md")' substrate.json >/dev/null \
        || fail 'docs cutover kept the Markdown patterns after classification'
)
printf 'owned-claim-test: old/new activation and fallback scan modes passed\n'
