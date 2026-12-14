#!/usr/bin/env bash
set -euo pipefail

"$(dirname "${BASH_SOURCE[0]}")/install-git.sh"

case "$(uname -s):$(uname -m)" in
    Linux:x86_64)
        jj_arch=x86_64-unknown-linux-musl
        sha256=8b9f6a597d9c06a6e12cc4462438ce0b19c8bf493344423f8d66a099601ffd2e
        ;;
    Linux:aarch64)
        jj_arch=aarch64-unknown-linux-musl
        sha256=70e76772b37f5ef6bab8f896958b9bff9c9ace880b7219f7ca22a31887603dd9
        ;;
    *) printf 'install-jj: unsupported platform: %s:%s\n' "$(uname -s)" "$(uname -m)" >&2; exit 1 ;;
esac

version=0.48.0
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
archive="$tmp/jj.tar.gz"
url="https://github.com/jj-vcs/jj/releases/download/v${version}/jj-v${version}-${jj_arch}.tar.gz"

curl -sSfL -o "$archive" "$url"
printf '%s  %s\n' "$sha256" "$archive" | sha256sum -c -
tar -xzf "$archive" -C "$tmp" ./jj

dest=${JJ_INSTALL_DIR:-/usr/local/bin}
if [ -w "$dest" ]; then
    install -m 0755 "$tmp/jj" "$dest/jj"
elif command -v sudo >/dev/null 2>&1; then
    sudo install -m 0755 "$tmp/jj" "$dest/jj"
else
    printf 'install-jj: %s is not writable and sudo is unavailable\n' "$dest" >&2
    exit 1
fi
