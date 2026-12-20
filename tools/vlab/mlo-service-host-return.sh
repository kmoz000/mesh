#!/bin/sh
# Run only after mlo-service-fallback.sh up-host and run-host in disposable guest.
# Tests normal agent's cold adoption of the selected fallback, then live return.
set -eu
umask 077
d=/tmp/vlab-mlo
sta=wm-mlo-sta
ap=wm-mlo-ap
ns() { space=$1; shift; ip netns exec "$space" "$@"; }
default_management() {
    ns "$sta" ip -4 route show default | awk '$1 == "default" && $2 == "via" && $3 == "192.0.2.1" && $4 == "dev" && $5 == "mg-sta" { ok++ } END { exit !(ok == 1 && NR == 1) }'
}
mark() { printf '%s uptime=%s utc=%s\n' "$1" "$(cut -d' ' -f1 /proc/uptime)" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >> "$d/host-return-marks.txt"; }
agent=''
probe=''
cleanup() {
    [ -z "$agent" ] || { kill "$agent" 2>/dev/null || true; wait "$agent" 2>/dev/null || true; }
    [ -z "$probe" ] || wait "$probe" 2>/dev/null || true
    rm -f "$d/host-return.key"
    sh /root/mlo-survivor.sh down || true
    rmmod mac80211_hwsim 2>/dev/null || true
}
trap cleanup EXIT INT TERM

[ -d "$d" ]
default_management
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev single0 '
wpa_cli -p "$d/sta" -i mld0 status | grep -qx 'wpa_state=COMPLETED'
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw STATUS | grep -qx 'state=DISABLED'

ns "$ap" ip addr add 198.18.80.1/30 dev br-svc
ns "$sta" ip addr add 198.18.80.2/30 dev mld0
ns "$sta" ip rule add from 198.18.80.2 table 211
ns "$sta" ip route add table 211 198.18.80.0/30 dev mld0
ns "$sta" ip route add table 211 198.18.87.1/32 via 198.18.80.1 dev mld0
ns "$sta" ip route get 198.18.87.1 from 198.18.80.2 | grep -q 'dev mld0 '
head -c 32 /dev/urandom > "$d/host-return.key"

mark agent_start
ns "$sta" env WMESH_BACKHAUL_ROUTE_ADDR=198.18.78.2/30 \
    WMESH_BACKHAUL_ROUTE_GW=198.18.78.1 WMESH_BACKHAUL_ROUTE_METRIC=100 \
    WMESH_BACKHAUL_ROUTE_SCOPE=service WMESH_BACKHAUL_ROUTE_SERVICE=1 \
    WMESH_BACKHAUL_ROUTE_SERVICE_TARGET=198.18.87.1:8080 \
    WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE=198.18.79.2 \
    WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.80.2 \
    WMESH_BACKHAUL_ROUTE_MLO_IF=mld0 WMESH_BACKHAUL_ROUTE_SINGLE_IF=single0 \
    /root/cameshd-final agent -net 574d534801020304 \
    -controller-id c0000000000000000000000000000001 \
    -id b0000000000000000000000000000003 \
    -key-file "$d/host-return.key" -manage-aps=false \
    -control-interface single0 -status "$d/host-return-status.json" \
    -duration 35 > "$d/host-return-agent.log" 2>&1 </dev/null &
agent=$!
sleep 3
kill -0 "$agent"
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev single0 '
default_management
mark fallback_held

ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.87.1 \
    -interval 50ms -duration 28s -wait 1s -output "$d/host-return-probe.json" \
    > "$d/host-return-probe.log" 2>&1 &
probe=$!
sleep 1
mark fault_released
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw ENABLE | grep -qx OK

n=0
until grep -q primary_service_verified_after_return "$d/host-return-agent.log"; do
    kill -0 "$agent" || break
    [ "$n" -lt 250 ] || break
    n=$((n+1)); sleep .1
done
if grep -q primary_service_verified_after_return "$d/host-return-agent.log"; then
    mark return_verified
    ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev mld0 '
else
    mark return_unverified
fi
ns "$sta" ip -4 route show default > "$d/host-return-default.txt"
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 > "$d/host-return-route.txt"
ns "$sta" iw dev mld0 link > "$d/host-return-mld.txt"
phy=$(cat "$d/$sta.phy")
printf 'valid=%s active=%s\n' "$(cat /sys/kernel/debug/ieee80211/$phy/netdev:mld0/valid_links)" \
    "$(cat /sys/kernel/debug/ieee80211/$phy/netdev:mld0/active_links)" > "$d/host-return-masks.txt"
wait "$probe"
probe=''
ns "$sta" ping -q -I 198.18.78.2 -c 3 -W 1 198.18.87.1 > "$d/host-return-ping.txt" 2>&1 || true
ns "$sta" ping -q -I 192.0.2.2 -c 3 -W 1 192.0.2.1 > "$d/host-return-management.txt" 2>&1 || true
cat "$d/host-return-marks.txt" "$d/host-return-agent.log" "$d/host-return-route.txt" "$d/host-return-masks.txt"
