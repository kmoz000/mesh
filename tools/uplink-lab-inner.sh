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

echo 'CASE duplicate relay LAN address: preflight must refuse mesh bridge handoff'
ip -n relay addr add 10.77.0.1/24 dev br-relay
ip -n root link set rw0 down
ip netns exec relay /uplink-lab -bridge br-relay -wired ew0 -mesh em0 -duration 4s > /tmp/uplink-conflict.log 2>&1
grep -q 'mesh address preflight found duplicate bridge IPv4 address' /tmp/uplink-conflict.log
ip -n relay -o link show ew0 | grep -q 'master br-relay'
if ip -n relay -o link show em0 | grep -q 'master br-relay'; then
	echo 'FAIL: duplicate LAN address was bridged into upstream mesh' >&2
	exit 1
fi
ip -n root link set rw0 up
ip -n relay addr del 10.77.0.1/24 dev br-relay
echo 'DUPLICATE PREFLIGHT'
head -n 2 /tmp/uplink-conflict.log
