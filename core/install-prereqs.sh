#!/usr/bin/env bash
set -euo pipefail

[ "$(id -u)" -eq 0 ] || exit 0

have_prereqs() {
    local tool
    for tool in sudo jq unzip file curl openssl git localedef; do
        command -v "$tool" >/dev/null 2>&1 || return 1
    done
    [ -s /etc/ssl/certs/ca-certificates.crt ] && [ -f /usr/share/i18n/locales/en_US ]
}

if ! have_prereqs; then
    apt-get update -qq
    apt-get install -y -qq --no-install-recommends \
        sudo jq unzip file locales curl ca-certificates openssl git
fi

localedef -i en_US -f UTF-8 en_US.UTF-8
