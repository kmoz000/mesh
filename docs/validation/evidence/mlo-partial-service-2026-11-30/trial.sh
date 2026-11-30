#!/bin/sh
set -eu
ap=wm-mlo-ap
sta=wm-mlo-sta
ns() { space=$1; shift; ip netns exec "$space" "$@"; }
run=$1
d=/tmp/vlab-mlo
trap 'sh /root/mlo-survivor.sh down' EXIT
sh /root/mlo-service-fallback.sh up
# Build the rule before starting the monitors, install it only after baseline.
ns "$ap" nft add table netdev service_loss
ns "$ap" nft 'add chain netdev service_loss receive { type filter hook ingress device "mld0" priority 0; policy accept; }'
ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.78.1 -interval 50ms -duration 16s -wait 1s -output "/tmp/ca-packet-$run.json" &
stream=$!
ns "$sta" "/root/ca-$run" backhaul service-fallback -mlo mld0 -single single0 -address 198.18.78.2/30 -gateway 198.18.78.1 -standby-source 198.18.79.2 -service 198.18.78.1:8080 -duration 12s >"/tmp/ca-guard-$run.log" 2>&1 &
guard=$!
for n in $(seq 1 30); do grep -q baseline_verified "/tmp/ca-guard-$run.log" && break; sleep .1; done
grep -q baseline_verified "/tmp/ca-guard-$run.log"
sleep 1
echo "fault_uptime $(cut -d' ' -f1 /proc/uptime)"
ns "$ap" nft 'add rule netdev service_loss receive ip saddr 198.18.78.2 tcp dport 8080 tcp flags & (syn|ack) == syn numgen inc mod 3 != 2 counter drop'
ns "$ap" nft 'add rule netdev service_loss receive ip saddr 198.18.78.2 icmp type echo-request numgen inc mod 3 != 2 counter drop'
result=0
wait "$guard" || result=$?
echo "guard_return $result uptime $(cut -d' ' -f1 /proc/uptime)"
cat "/tmp/ca-guard-$run.log"
wait "$stream"
ns "$ap" nft list table netdev service_loss
ns "$sta" ip route get 198.18.78.1 from 198.18.78.2
ns "$sta" iw dev mld0 link
