#!/bin/sh
set -eu
D=/tmp/vlab-client-roam
A=$(ip netns exec wr-root cat /sys/class/net/ap0/address)
B=$(ip netns exec wr-relay cat /sys/class/net/ap0/address)
STA=$(ip netns exec wr-client cat /sys/class/net/sta0/address)
: > "$D/managed.out"; : > "$D/managed.err"
ip netns exec wr-client /tmp/ca-t2-probe -source 198.18.40.2 -target 198.18.40.1 -interval 50ms -duration 9s -wait 1s -output "$D/managed-probe.json" > "$D/managed-probe.log" 2>&1 &
P=$!
ip netns exec wr-client /tmp/cameshd-managed-roam managed-roam -socket "$D/sta.ctrl/sta0" -source "$A" -target "$B" -wait 7s > "$D/managed.out" 2> "$D/managed.err" &
M=$!
sleep 1
hostapd_cli -p "$D/wr-root.ctrl" -i ap0 bss_tm_req "$STA" pref=1 abridged=1 "neighbor=$B,0x00000007,81,1,7,0301ff" > "$D/managed-btm.out"
RESULT=0; wait "$M" || RESULT=$?
wait "$P" || true
printf 'managed_exit=%s\n' "$RESULT"
cat "$D/managed.out" "$D/managed.err" "$D/managed-btm.out"
wpa_cli -p "$D/sta.ctrl" -i sta0 status | grep -E '^(bssid|wpa_state|key_mgmt|pmf|id|address)='
wpa_cli -p "$D/sta.ctrl" -i sta0 get_network 0 bssid
exit "$RESULT"
