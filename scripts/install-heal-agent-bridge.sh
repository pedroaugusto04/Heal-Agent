#!/bin/sh
set -eu

project_dir=$1
bridge_binary=$2

if ! id heal-bridge >/dev/null 2>&1; then
    useradd --user-group --no-create-home --home-dir /var/lib/heal-agent \
        --shell /usr/sbin/nologin heal-bridge
fi

for ranges in /etc/subuid /etc/subgid; do
    if ! grep -q '^heal-bridge:' "$ranges"; then
        printf '%s\n' "Allocate a free subordinate ID range for heal-bridge in $ranges before deploying." >&2
        exit 1
    fi
done

install -d -m 0755 /usr/local/libexec/heal-agent /etc/heal-agent
install -d -m 0700 -o heal-bridge -g heal-bridge /var/lib/heal-agent
install -m 0755 "$bridge_binary" /usr/local/bin/heal-agent
install -m 0755 "$project_dir/scripts/heal-agent-net-guard.sh" /usr/local/bin/heal-agent-net-guard.sh
install -m 0755 "$project_dir/scripts/heal-agent-bridge-start.sh" /usr/local/libexec/heal-agent/bridge-start
install -m 0644 "$project_dir/deploy/heal-agent-bridge.service" /etc/systemd/system/heal-agent-bridge.service

# The bridge needs provider settings. The server's webhook and GitHub secrets stay in its own env file.
umask 077
config=$(mktemp /etc/heal-agent/bridge.env.XXXXXX)
trap 'rm -f "$config"' EXIT
if [ -f "$project_dir/.env" ]; then
    awk -F= '$1 ~ /^HEAL_AGENT_(PROVIDERS?|CODEX_MODEL|CODEX_EFFORT|AGY_MODEL|AGY_EFFORT|MODEL|EFFORT)$/ { print }' \
        "$project_dir/.env" > "$config"
fi
chgrp heal-bridge "$config"
chmod 0640 "$config"
mv -f "$config" /etc/heal-agent/bridge.env
