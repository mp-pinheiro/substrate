#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
scanner=$root/profiles/docs/helpers/docs-scan.ts
scratch=$(mktemp -d)
server_pid=
cleanup() {
    if [ -n "$server_pid" ]; then
        kill "$server_pid" 2>/dev/null || true
        wait "$server_pid" 2>/dev/null || true
    fi
    rm -rf "$scratch"
}
trap cleanup EXIT
export HOME="$scratch/home" GIT_CONFIG_NOSYSTEM=1
mkdir -p "$HOME" "$scratch/bin"
mkdir "$scratch/substrate"
ln -s "$root/profiles" "$scratch/substrate/profiles"
ln -s "$root/core/gate-lib.sh" "$scratch/substrate/gate-lib.sh"
ln -s "$root/core/status.sh" "$scratch/substrate/status.sh"
export PATH="$scratch/bin:$PATH" SCAN_SENTINEL="$scratch/called"
for tool in curl wget rumdl vale lychee knip python python3 node; do
    printf '#!/bin/sh\nprintf "%%s\\n" "$0" >> "$SCAN_SENTINEL"\nexit 88\n' > "$scratch/bin/$tool"
    chmod +x "$scratch/bin/$tool"
done
export NO_PROXY=127.0.0.1 no_proxy=127.0.0.1
SCAN_PORT_FILE="$scratch/port" bun --config=/dev/null --no-env-file -e '
    const server = Bun.serve({hostname: "127.0.0.1", port: 0, async fetch() {
        await Bun.write(process.env.SCAN_SENTINEL, "HTTP request received");
        return new Response("network sentinel", {status: 500});
    }});
    await Bun.write(process.env.SCAN_PORT_FILE, String(server.port));
' &
server_pid=$!
for _ in {1..100}; do
    if [ -s "$scratch/port" ]; then break; fi
    sleep .02
done
[ -s "$scratch/port" ] || { printf 'network sentinel did not start\n' >&2; exit 1; }
network_port=$(<"$scratch/port")

config=$scratch/config.json
cat > "$config" <<'JSON'
{
  "unscanned": ["*.md", "**/*.md"],
  "docs": {
    "dialect": "gfm-v1",
    "include": ["README.md", "docs/**/*.md"],
    "directory_links": "index",
    "entrypoints": ["README.md"],
    "standalone": [{"path":"docs/standalone.md","reason":"Linked by the host"}],
    "exceptions": [{"glob":"fixtures/**","checks":["links","navigation"],"reason":"Intentional fixtures"}]
  }
}
JSON
repo=$scratch/first
mkdir -p "$repo/docs/index" "$repo/fixtures"
git -C "$repo" init -q
printf 'preload = ["./not-a-scanner.ts"]\n' > "$repo/bunfig.toml"
printf '# Main page\n\n' > "$repo/README.md"
cat >> "$repo/README.md" <<'MD'
[good](docs/reader.md#café--start)
[duplicate](docs/reader.md#café--start-1)

[image]: <docs/image with space.svg> 'optional title'

![reference image][image]
![inline image](docs/image%20with%20space.svg)
[dir](docs/index/)
[symlink](docs/alias.md#café--start)
[absolute root](/docs/reader.md#café--start)
[email](mailto:someone@example.org)

```sh
[ignored](fenced.md)
```
~~~md
[ignored](tilde.md)
~~~~

- ```text
  [ignored](list-fenced.md)
  ```
- - ```text
    [ignored](nested-list-fenced.md)
    ```
> ~~~text
> [ignored](quote-fenced.md)
> ~~~

`[ignored](single-tick.md)` and `` `[ignored](double-tick.md)` ``
`multiline
[ignored](across-lines.md)`
[an inline `]` in the label](docs/reader.md)

`multiline code
[hidden-reference]: inline-code-only.md
closing tick`

[hidden-reference]

<a href="[bogus](html-false-positive.md)" id="custom">example</a>
[[wiki-false-positive.md]]
<Widget to="[name](jsx-false-positive.md)" />
{{< include example.md >}}
<div>
[ignored inside raw HTML](raw-block.md)
</div>

<iframe>
[ignored inside an iframe block](iframe-only.md)
</iframe>

<![CDATA[
[ignored inside CDATA](cdata-only.md)
]]>

<a id="anchor">
[ignored inside an anchor block](anchor-block-only.md)
</a>
MD
printf '\n[web](http://127.0.0.1:%s/network-sentinel)\n[scheme-relative](//127.0.0.1:%s/network-sentinel)\n' \
    "$network_port" "$network_port" >> "$repo/README.md"
printf '# Café & Start\n\n## Café & Start\n\n[fragment](#caf%%C3%%A9--start-1)\n' > "$repo/docs/reader.md"
printf '# Index\n' > "$repo/docs/index/README.md"
printf '<svg/>\n' > "$repo/docs/image with space.svg"
printf '# Orphan\n\n[backlink](../README.md)\n[cycle](cycle.md)\n' > "$repo/docs/orphan.md"
printf '# Cycle\n\n[orphan](orphan.md)\n' > "$repo/docs/cycle.md"
printf '# Host page\n\n[child](standalone-child.md)\n' > "$repo/docs/standalone.md"
printf '# Child\n' > "$repo/docs/standalone-child.md"
printf '[bad by design](omitted.md)\n' > "$repo/fixtures/negative.md"
ln -s reader.md "$repo/docs/alias.md"
git -C "$repo" add .

scan() {
    local expected=$1 mode=$2 actual=0
    (cd "$repo" && REPO_ROOT="$repo" CONFIG="$config" INVENTORY="$scratch/inventory" \
        bun --config=/dev/null --no-env-file "$scanner" "$mode") > "$scratch/output" 2>&1 || actual=$?
    if [ "$actual" -ne "$expected" ]; then
        printf '%s: expected exit %s; got %s\n' "$mode" "$expected" "$actual" >&2
        cat "$scratch/output" >&2
        exit 1
    fi
}
gate_check() {
    local expected=$1 check=$2 actual=0
    (cd "$repo" && REPO_ROOT="$repo" CONFIG="$config" INVENTORY="$scratch/inventory" SUBSTRATE_DIR="$scratch/substrate" \
        bash "$root/profiles/docs/checks.d/$check") > "$scratch/output" 2>&1 || actual=$?
    if [ "$actual" -ne "$expected" ]; then
        printf '%s: expected exit %s; got %s\n' "$check" "$expected" "$actual" >&2
        cat "$scratch/output" >&2
        exit 1
    fi
}
contains() {
    if grep -Fq -- "$1" "$scratch/output"; then return; fi
    printf 'missing diagnostic: %s\n' "$1" >&2
    cat "$scratch/output" >&2
    exit 1
}
excludes() {
    if ! grep -Fq -- "$1" "$scratch/output"; then return; fi
    printf 'unexpected diagnostic: %s\n' "$1" >&2
    cat "$scratch/output" >&2
    exit 1
}

refresh() { git -C "$repo" -c core.quotePath=false ls-files | tr -d '\r' > "$scratch/inventory"; }
refresh
scan 0 inventory
scan 0 links
contains 'raw HTML link, image or anchor not validated'
contains 'wiki link not validated'
contains 'raw HTML block not validated'
contains 'MDX or JSX not validated'
contains 'renderer include directive not validated'
scan 0 report
contains 'docs/orphan.md - unreachable under the supported navigation graph rooted at README.md'
contains 'docs/cycle.md - unreachable under the supported navigation graph rooted at README.md'
contains 'disconnected island under the supported navigation graph: docs/cycle.md, docs/orphan.md'
contains 'docs/standalone.md - standalone: Linked by the host'
contains 'docs/standalone-child.md - unreachable under the supported navigation graph'
excludes 'docs/standalone.md - unreachable'
excludes 'docs/index/README.md - unreachable'
excludes 'docs/reader.md - unreachable'

METRICS="$scratch/metrics" scan 0 links
[ ! -e "$scratch/metrics" ]
cp "$config" "$scratch/advisory.json"
jq '.docs.navigation.mode="ratcheted"' "$scratch/advisory.json" > "$config"
METRICS="$scratch/metrics" scan 0 links
jq -se '. == [{"name":"docs_unreachable_candidates","value":3,"dir":"lo"}]' "$scratch/metrics" >/dev/null
rm "$scratch/metrics"
jq '.docs.exceptions += [{glob:"docs/cycle.md",checks:["navigation"],reason:"Reviewed private page"}]' \
    "$config" > "$scratch/ratcheted.json"
cp "$scratch/ratcheted.json" "$config"
METRICS="$scratch/metrics" scan 0 links
jq -se '. == [{"name":"docs_unreachable_candidates","value":2,"dir":"lo"}]' "$scratch/metrics" >/dev/null
cp "$scratch/advisory.json" "$config"

cp "$scratch/inventory" "$scratch/full-inventory"
printf 'README.md\n' > "$scratch/inventory"
SUBSTRATE_FULL_INVENTORY="$scratch/full-inventory" gate_check 0 61-docs-local-links.sh
cp "$scratch/ratcheted.json" "$config"
rm "$scratch/metrics"
SUBSTRATE_FULL_INVENTORY="$scratch/full-inventory" METRICS="$scratch/metrics" gate_check 0 61-docs-local-links.sh
jq -se '. == [{"name":"docs_unreachable_candidates","value":2,"dir":"lo"}]' "$scratch/metrics" >/dev/null
cp "$scratch/advisory.json" "$config"
mv "$scratch/full-inventory" "$scratch/inventory"

printf '# Unknown\n' > "$repo/unclassified.md"
git -C "$repo" add unclassified.md
refresh
scan 1 inventory
contains 'unclassified.md - tracked Markdown has no docs policy'
gate_check 1 60-docs-inventory.sh
contains 'unclassified.md - tracked Markdown has no docs policy'

cp "$config" "$scratch/ok.json"
for mutation in \
    '.docs.exceptions[0].reason=" "' \
    '.docs.exceptions[0].glob="absent/**"' \
    '.docs.exceptions += [.docs.exceptions[0]]' \
    '.docs.exceptions += [{glob:"README.md", checks:["navigation"], reason:"conflict"}]' \
    '.docs.standalone[0].path="../outside.md"' \
    'del(.docs.standalone[0].reason)'; do
    jq "$mutation" "$scratch/ok.json" > "$config"
    scan 2 inventory
done
jq '.docs.dialect="other-renderer"' "$scratch/ok.json" > "$config"
scan 0 links
contains 'unknown docs dialect other-renderer; links and fragments not validated'
jq 'del(.docs.directory_links)' "$scratch/ok.json" > "$config"
scan 1 links
contains 'local directory target docs/index requires docs.directory_links=index'
cp "$scratch/ok.json" "$config"

printf '# Outside\n' > "$scratch/outside.md"
printf '# Untracked\n' > "$repo/docs/untracked.md"
ln -s ../../outside.md "$repo/docs/outside.md"
ln -s untracked.md "$repo/docs/hidden.md"
mkdir -p "$scratch/host"
printf '# Secret\n' > "$scratch/host/target.md"
ln -s "$scratch/host" "$repo/host-dir"
cat >> "$repo/README.md" <<'MD'

<Widget
  to="[ref](jsx-only.md)"
/>

[inline missing](docs/missing.md)
[reference missing][miss]

[miss]: docs/reference-missing.md

[wrong case](DOCS/Reader.md)
[untracked](docs/untracked.md)
[outside](docs/outside.md)
[untracked alias](docs/hidden.md)
[![missing image](docs/missing-badge.svg)](docs/reader.md)
[cross missing](docs/reader.md#absent-cross-file)
[escape](%2e%2e/outside.md)
[symlink directory escape](host-dir/target.md)
MD
printf '\n[missing](#absent-on-reader)\n' >> "$repo/docs/reader.md"
git -C "$repo" add docs/outside.md docs/hidden.md
refresh
printf 'host-dir/target.md\n' >> "$scratch/inventory"
scan 1 links
contains 'local target docs/missing.md is not tracked'
contains 'local target docs/reference-missing.md is not tracked'
contains 'local target docs/missing-badge.svg is not tracked'
contains 'target DOCS/Reader.md exists as docs/reader.md; path casing differs'
contains 'local target docs/untracked.md is not tracked'
contains 'target docs/outside.md escapes the repository through a symlink'
contains 'target docs/hidden.md resolves to untracked path docs/untracked.md'
contains 'fragment #absent-on-reader does not exist in docs/reader.md'
contains 'fragment #absent-cross-file does not exist in docs/reader.md'
contains 'local target escapes the repository'
contains 'target host-dir/target.md escapes the repository through a symlink'
excludes "$scratch"
cp "$scratch/output" "$scratch/first-output"
cp -a "$repo" "$scratch/second"
repo=$scratch/second
LC_ALL=C TZ=Pacific/Auckland scan 1 links
cmp "$scratch/first-output" "$scratch/output"
gate_check 1 61-docs-local-links.sh
contains 'local target docs/missing.md is not tracked'
cp "$scratch/inventory" "$scratch/full-inventory"
printf 'README.md\n' > "$scratch/inventory"
SUBSTRATE_FULL_INVENTORY="$scratch/full-inventory" gate_check 0 60-docs-inventory.sh
SUBSTRATE_FULL_INVENTORY="$scratch/full-inventory" gate_check 1 61-docs-local-links.sh
contains 'fragment #absent-cross-file does not exist in docs/reader.md'
excludes 'fragment #absent-on-reader does not exist in docs/reader.md'
mv "$scratch/full-inventory" "$scratch/inventory"
printf '#!/bin/sh\nexit 1\n' > "$scratch/bin/bun"
chmod +x "$scratch/bin/bun"
gate_check 3 60-docs-inventory.sh
contains 'docs inventory scanner failed'
gate_check 3 61-docs-local-links.sh
contains 'docs link scanner failed'
[ ! -e "$SCAN_SENTINEL" ]
printf 'docs scanner: ok\n'
