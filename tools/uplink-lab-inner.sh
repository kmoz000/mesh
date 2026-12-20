#!/bin/sh
# Runs only inside the isolated privileged Docker lab container.
set -eu
apk add --no-cache iproute2 iputils-ping coreutils >/dev/null
mkdir -p /run/netns
ip netns add root
ip netns add relay
ip netns add client

ip link add rw0 type veth peer name ew0
ip link set rw0 netns root
ip link set ew0 netns relay
ip link add rm0 type veth peer name em0
ip link set rm0 netns root
ip link set em0 netns relay
ip link add ec0 type veth peer name c0
ip link set ec0 netns relay
ip link set c0 netns client

ip -n root link add br-root type bridge
ip -n root link set rw0 master br-root
ip -n root link set rm0 master br-root
# The two root-side lab ports terminate at the root itself. Prevent an ARP
# preflight sent on one path from looping back through the other path.
ip -n root link set rw0 type bridge_slave isolated on
ip -n root link set rm0 type bridge_slave isolated on
ip -n root link set rw0 up
ip -n root link set rm0 up
ip -n root link set br-root up
ip -n root addr add 10.77.0.1/24 dev br-root

ip -n relay link add br-relay type bridge
ip -n relay link set ew0 master br-relay
ip -n relay link set ec0 master br-relay
ip -n relay link set ew0 up
ip -n relay link set em0 up
ip -n relay link set ec0 up
ip -n relay link set br-relay up

ip -n client link set c0 up
ip -n client addr add 10.77.0.2/24 dev c0

echo 'CASE local-only negative control: client reaches relay, but not root'
ip -n relay addr add 10.77.0.254/24 dev br-relay
ip -n root link set rw0 down
ip -n root link set rm0 down
ip netns exec client ping -c 2 -W 1 10.77.0.254
if ip netns exec client ping -c 1 -W 1 10.77.0.1 >/tmp/uplink-local-only-root.log 2>&1; then
	echo 'FAIL: root reachable in isolated local-only negative control' >&2
	exit 1
fi
echo 'local_relay_reachable=true root_forwarding=false'
ip -n relay addr del 10.77.0.254/24 dev br-relay
ip -n root link set rw0 up
ip -n root link set rm0 up
ip -n client neigh flush dev c0

echo 'CASE baseline: wired path forwards client-to-root traffic'
ip netns exec client ping -c 2 -W 1 10.77.0.1

ip netns exec relay /uplink-lab -bridge br-relay -wired ew0 -mesh em0 -duration 20s > /tmp/uplink-manager.log 2>&1 &
manager=$!
sleep 1
ip netns exec client ping -D -i 0.1 -c 120 -W 1 10.77.0.1 > /tmp/uplink-traffic.log 2>&1 &
traffic=$!
sleep 1

echo 'CASE fault: root wired port down; mesh path must take over'
date -u '+fault_at=%Y-%m-%dT%H:%M:%S.%NZ'
ip -n root link set rw0 down
sleep 2
ip netns exec client ping -c 2 -W 1 10.77.0.1
echo 'BRIDGE PORTS AFTER FAILOVER'
ip -n relay -o link show ew0
ip -n relay -o link show em0
ip -n relay -o link show em0 | grep -q 'master br-relay'
if ip -n relay -o link show ew0 | grep -q 'master br-relay'; then
	echo 'FAIL: both uplinks bridged after wired loss' >&2
	exit 1
fi

echo 'CASE restore: wired port returns and is stable for four ticks'
date -u '+restore_at=%Y-%m-%dT%H:%M:%S.%NZ'
ip -n root link set rw0 up
sleep 3
ip netns exec client ping -c 2 -W 1 10.77.0.1

wait "$traffic" || true
echo 'CONTINUOUS TRAFFIC SUMMARY (100 ms probes across both transitions)'
tail -n 4 /tmp/uplink-traffic.log
awk '/^\[/ {gsub(/\[/, "", $1); gsub(/\]/, "", $1); if (prev > 0 && $1 - prev > maxgap) maxgap = $1 - prev; prev = $1; replies++} END {printf "replies=%d max_reply_gap_s=%.3f\n", replies, maxgap; if (replies < 100 || maxgap > 3) exit 1}' /tmp/uplink-traffic.log

kill "$manager"
wait "$manager" || true
echo 'MANAGER TRANSITIONS'
cat /tmp/uplink-manager.log
grep -q 'selected=em0' /tmp/uplink-manager.log
grep -q 'selected=ew0' /tmp/uplink-manager.log
if grep -q '^reconcile:' /tmp/uplink-manager.log; then
	echo 'FAIL: selector reported a bridge error' >&2
	exit 1
fi
echo 'BRIDGE PORTS AFTER RESTORE'
ip -n relay -o link show ew0
ip -n relay -o link show em0
ip -n relay -o link show ew0 | grep -q 'master br-relay'
if ip -n relay -o link show em0 | grep -q 'master br-relay'; then
	echo 'FAIL: mesh remained bridged after wired restoration' >&2
	exit 1
fi

echo 'CASE duplicate fourth relay LAN address: preflight must refuse mesh bridge handoff'
for address in 10.77.0.250 10.77.0.251 10.77.0.252 10.77.0.1; do
	ip -n relay addr add "$address/24" dev br-relay
done
ip -n root link set rw0 down
ip netns exec relay /uplink-lab -bridge br-relay -wired ew0 -mesh em0 -duration 4s > /tmp/uplink-conflict.log 2>&1
grep -q 'mesh address preflight found duplicate bridge IPv4 address' /tmp/uplink-conflict.log
ip -n relay -o link show ew0 | grep -q 'master br-relay'
if ip -n relay -o link show em0 | grep -q 'master br-relay'; then
	echo 'FAIL: duplicate LAN address was bridged into upstream mesh' >&2
	exit 1
fi
ip -n root link set rw0 up
for address in 10.77.0.1 10.77.0.252 10.77.0.251 10.77.0.250; do
	ip -n relay addr del "$address/24" dev br-relay
done
echo 'DUPLICATE PREFLIGHT'
head -n 2 /tmp/uplink-conflict.log

echo 'CASE carrier-up wired forwarding loss: production target health selects mesh'
ip -n relay addr add 10.77.0.253/24 dev br-relay
echo 'CASE target reply ingress attribution: reject a reply from a client bridge port'
health_base=$(ip netns exec relay /uplink-lab -bridge br-relay -wired ew0 -mesh em0 -health-target 10.77.0.1 -health-once)
echo "health_baseline=$health_base"
echo "$health_base" | grep -q 'wired_health=true err=<nil>'
ip -n root link set rw0 nomaster
ip netns exec root sysctl -q -w net.ipv4.conf.rw0.arp_ignore=2
ip -n client addr add 10.77.0.1/24 dev c0
health_spoof=$(ip netns exec relay /uplink-lab -bridge br-relay -wired ew0 -mesh em0 -health-target 10.77.0.1 -health-once)
echo "health_non_wired_reply=$health_spoof"
echo "$health_spoof" | grep -q 'wired_health=false err=<nil>'
ip -n client addr del 10.77.0.1/24 dev c0
ip -n root link set rw0 master br-root
ip -n root link set rw0 type bridge_slave isolated on
ip netns exec root sysctl -q -w net.ipv4.conf.rw0.arp_ignore=0
echo 'non_wired_reply_rejected=true'
ip netns exec relay /uplink-lab -bridge br-relay -wired ew0 -mesh em0 -health-target 10.77.0.1 -log-health -duration 22s > /tmp/uplink-health-manager1.log 2>&1 &
health_manager=$!
sleep 1
ip netns exec client ping -D -i 0.1 -c 160 -W 1 10.77.0.1 > /tmp/uplink-health-traffic.log 2>&1 &
health_traffic=$!
sleep 1
echo "wired_carrier_before=$(ip netns exec relay cat /sys/class/net/ew0/carrier)"
[ "$(ip netns exec relay cat /sys/class/net/ew0/carrier)" = 1 ]
# Keep both veth endpoints UP/carrier=1. Detaching only the remote wired
# bridge port removes the target's ARP replies and client forwarding.
ip -n root link set rw0 nomaster
ip netns exec root sysctl -q -w net.ipv4.conf.rw0.arp_ignore=2
ip -n client neigh flush dev c0
echo "wired_carrier_during_fault=$(ip netns exec relay cat /sys/class/net/ew0/carrier)"
[ "$(ip netns exec relay cat /sys/class/net/ew0/carrier)" = 1 ]
sleep 2
if ! ip -n relay -o link show em0 | grep -q 'master br-relay'; then
	echo 'FAIL: no mesh failover after remote ARP loss' >&2
	cat /tmp/uplink-health-manager1.log >&2
	exit 1
fi
if ip -n relay -o link show ew0 | grep -q 'master br-relay'; then
	echo 'FAIL: carrier-up fault left two uplinks in bridge' >&2
	exit 1
fi
echo 'carrier_up_fault_selected=em0'

echo 'CASE daemon stop during wired target outage: keep mesh forwarding'
kill "$health_manager"
wait "$health_manager" || true
ip -n relay -o link show em0 | grep -q 'master br-relay'
if ip -n relay -o link show ew0 | grep -q 'master br-relay'; then
	echo 'FAIL: stop restored degraded wired port' >&2
	exit 1
fi
ip netns exec client ping -c 2 -W 1 10.77.0.1 >/dev/null
echo 'stop_preserved_mesh=true'

echo 'CASE restart during outage and restore target: four healthy samples return wired'
ip netns exec relay /uplink-lab -bridge br-relay -wired ew0 -mesh em0 -health-target 10.77.0.1 -log-health -duration 30s > /tmp/uplink-health-manager2.log 2>&1 &
health_manager2=$!
sleep 1
ip -n relay -o link show em0 | grep -q 'master br-relay'
ip -n root link set rw0 master br-root
ip -n root link set rw0 type bridge_slave isolated on
ip netns exec root sysctl -q -w net.ipv4.conf.rw0.arp_ignore=0
sleep 3
ip -n relay -o link show ew0 | grep -q 'master br-relay'
if ip -n relay -o link show em0 | grep -q 'master br-relay'; then
	echo 'FAIL: mesh remained bridged after target recovery' >&2
	exit 1
fi
wait "$health_traffic" || true
echo 'HEALTH CONTINUOUS TRAFFIC SUMMARY (100 ms probes across fault, restart, and recovery)'
tail -n 4 /tmp/uplink-health-traffic.log
awk '/^\[/ {gsub(/\[/,"",$1); gsub(/\]/,"",$1); if (prev > 0 && $1-prev > maxgap) maxgap=$1-prev; prev=$1; replies++} END {printf "replies=%d max_reply_gap_s=%.3f\n",replies,maxgap; if (replies < 125 || maxgap > 3) exit 1}' /tmp/uplink-health-traffic.log
kill "$health_manager2"
wait "$health_manager2" || true
if grep -q '^reconcile:' /tmp/uplink-health-manager1.log /tmp/uplink-health-manager2.log; then
	echo 'FAIL: health manager reported reconcile error' >&2
	cat /tmp/uplink-health-manager1.log /tmp/uplink-health-manager2.log >&2
	exit 1
fi
grep -q 'selected=em0' /tmp/uplink-health-manager1.log
grep -q 'selected=ew0' /tmp/uplink-health-manager2.log
if grep -q 'selected=em0' /tmp/uplink-health-manager2.log || [ "$(grep -c 'selected=ew0' /tmp/uplink-health-manager2.log)" -ne 1 ]; then
	echo 'FAIL: manager flapped after wired target restoration' >&2
	cat /tmp/uplink-health-manager1.log /tmp/uplink-health-manager2.log >&2
	exit 1
fi
echo 'HEALTH MANAGER TRANSITIONS'
grep 'selected=' /tmp/uplink-health-manager1.log /tmp/uplink-health-manager2.log
echo "wired_carrier_after=$(ip netns exec relay cat /sys/class/net/ew0/carrier)"
[ "$(ip netns exec relay cat /sys/class/net/ew0/carrier)" = 1 ]
ip -n relay -o link show ew0
ip -n relay -o link show em0

echo 'CASE local wired admin-down and restore while mesh remains associated'
ip netns exec relay /uplink-lab -bridge br-relay -wired ew0 -mesh em0 -health-target 10.77.0.1 -duration 12s >/tmp/uplink-admin.log 2>&1 &
admin_manager=$!
ip -n relay link set ew0 down
sleep 2
ip -n relay -o link show em0 | grep -q 'master br-relay'
! ip -n relay -o link show ew0 | grep -q 'master br-relay' || exit 1
ip netns exec client ping -c 2 -W 1 10.77.0.1 >/dev/null
ip -n relay link set ew0 up
sleep 3
ip -n relay -o link show ew0 | grep -q 'master br-relay'
! ip -n relay -o link show em0 | grep -q 'master br-relay' || exit 1
ip netns exec client ping -c 2 -W 1 10.77.0.1 >/dev/null
kill "$admin_manager"
wait "$admin_manager" || :
cat /tmp/uplink-admin.log
! grep -q '^reconcile:' /tmp/uplink-admin.log || exit 1
