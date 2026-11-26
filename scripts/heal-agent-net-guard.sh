#!/bin/sh
set -eu

# heal-agent-net-guard.sh
# slirp4netns opens outbound sockets in the bridge cgroup on the host.
# Apply these rules together so a bridge restart never leaves a partial filter.

PATH="/usr/sbin:/usr/bin:/sbin:/bin"
CGROUP_PATH="system.slice/heal-agent-bridge.service"

nft -f - <<EOF
add table inet heal_guard
flush table inet heal_guard
add chain inet heal_guard output { type filter hook output priority 0 ; }
add rule inet heal_guard output socket cgroupv2 level 2 "$CGROUP_PATH" ip daddr 127.0.0.53 udp dport 53 accept
add rule inet heal_guard output socket cgroupv2 level 2 "$CGROUP_PATH" ip daddr 127.0.0.53 tcp dport 53 accept
add rule inet heal_guard output socket cgroupv2 level 2 "$CGROUP_PATH" fib daddr type local reject
add rule inet heal_guard output socket cgroupv2 level 2 "$CGROUP_PATH" ip daddr { 127.0.0.0/8, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 } reject
EOF
