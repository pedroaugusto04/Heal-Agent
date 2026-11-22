#!/bin/sh
set -eu

# heal-agent-net-guard.sh
# Isolates the heal-agent-bridge cgroup network using nftables.
# - Allows local DNS stub resolver (127.0.0.53:53)
# - Rejects loopback connections (127.0.0.0/8) to protect host services (Ollama, Postgres, n8n, etc.)
# - Rejects cloud metadata service (169.254.169.254)
# - Rejects private LAN addresses (RFC 1918)
# - Allows all public outbound traffic (npm, Go modules, LLM APIs)

PATH="/usr/sbin:/usr/bin:/sbin:/bin"
CGROUP_PATH="system.slice/heal-agent-bridge.service"

nft "flush table inet heal_guard" 2>/dev/null || nft "add table inet heal_guard"
nft "add chain inet heal_guard output { type filter hook output priority 0 ; }"
nft "flush chain inet heal_guard output"
nft "add rule inet heal_guard output socket cgroupv2 level 2 \"$CGROUP_PATH\" ip daddr 127.0.0.53 udp dport 53 accept"
nft "add rule inet heal_guard output socket cgroupv2 level 2 \"$CGROUP_PATH\" ip daddr 127.0.0.53 tcp dport 53 accept"
nft "add rule inet heal_guard output socket cgroupv2 level 2 \"$CGROUP_PATH\" ip daddr 127.0.0.0/8 reject with icmp port-unreachable"
nft "add rule inet heal_guard output socket cgroupv2 level 2 \"$CGROUP_PATH\" ip daddr 169.254.169.254 reject with icmp host-unreachable"
nft "add rule inet heal_guard output socket cgroupv2 level 2 \"$CGROUP_PATH\" ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } reject with icmp net-unreachable"
