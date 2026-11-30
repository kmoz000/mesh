#!/bin/sh
# Disposable OpenWrt hwsim only: run after up-host, .80 source proof, run-host.
set -eu
umask 077
d=/tmp/vlab-mlo
sta=wm-mlo-sta
ap=wm-mlo-ap
ns() { space=$1; shift; ip netns exec "$space" "$@"; }
mark() { printf '%s uptime=%s utc=%s\n' "$1" "$(cut -d' ' -f1 /proc/uptime)" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >> "$d/reassoc-marks.txt"; }
agent=''
probe=''
capture=''
cleanup() {
    [ -z "$agent" ] || { kill "$agent" 2>/dev/null || true; wait "$agent" 2>/dev/null || true; }
    [ -z "$probe" ] || { kill "$probe" 2>/dev/null || true; wait "$probe" 2>/dev/null || true; }
    [ -z "$capture" ] || { kill "$capture" 2>/dev/null || true; wait "$capture" 2>/dev/null || true; }
    rm -f "$d/reassoc.key"
    sh /root/mlo-survivor.sh down || true
    rmmod mac80211_hwsim 2>/dev/null || true
}
trap cleanup EXIT INT TERM

ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev single0 '
ns "$sta" ip route get 198.18.87.1 from 198.18.80.2 | grep -q 'dev mld0 '
wpa_cli -p "$d/sta" -i mld0 status | grep -qx 'wpa_state=COMPLETED'
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw STATUS | grep -qx 'state=DISABLED'
ns "$sta" /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab > "$d/reassoc-fallback-tcp.txt"
head -c 32 /dev/urandom > "$d/reassoc.key"
mark agent_start
ns "$sta" env WMESH_BACKHAUL_ROUTE_ADDR=198.18.78.2/30 \
    WMESH_BACKHAUL_ROUTE_GW=198.18.78.1 WMESH_BACKHAUL_ROUTE_METRIC=100 \
    WMESH_BACKHAUL_ROUTE_SCOPE=service WMESH_BACKHAUL_ROUTE_SERVICE=1 \
    WMESH_BACKHAUL_ROUTE_SERVICE_TARGET=198.18.87.1:8080 \
    WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE=198.18.79.2 \
    WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.80.2 \
    WMESH_BACKHAUL_ROUTE_MLO_IF=mld0 WMESH_BACKHAUL_ROUTE_SINGLE_IF=single0 \
    /root/cameshd agent -net 574d534801020304 \
    -controller-id c0000000000000000000000000000001 \
    -id b0000000000000000000000000000003 \
    -key-file "$d/reassoc.key" -manage-aps=false \
    -control-interface single0 -status "$d/reassoc-agent-status.json" \
    -duration 50 > "$d/reassoc-agent.log" 2>&1 </dev/null &
agent=$!
sleep 3
kill -0 "$agent"
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev single0 '
mark standby_held
ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.87.1 \
    -interval 50ms -duration 35s -wait 1s -output "$d/reassoc-probe.json" \
    > "$d/reassoc-probe.log" 2>&1 &
probe=$!
ns "$ap" tcpdump -i br-svc -n -e -tt -l 'arp or (host 198.18.80.2 and tcp port 8080)' \
    > "$d/reassoc-ap-capture.txt" 2>&1 &
capture=$!
mark member_enable
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw ENABLE | grep -qx OK
sleep 1
wpa_cli -p "$d/sta" -i mld0 status > "$d/reassoc-pre-action-status.txt"
wpa_cli -p "$d/sta" -i mld0 list_networks > "$d/reassoc-pre-action-networks.txt"
ns "$sta" iw dev mld0 link > "$d/reassoc-pre-action-link.txt"
ns "$ap" iw dev mld0 station dump > "$d/reassoc-pre-action-ap-sta.txt"
ns "$ap" ip neigh show 198.18.80.2 > "$d/reassoc-pre-action-neigh.txt"
mark reassociate_command
wpa_cli -p "$d/sta" -i mld0 reassociate > "$d/reassoc-command.txt"
grep -qx OK "$d/reassoc-command.txt"

n=0
while [ "$n" -lt 10 ]; do
    if ns "$sta" /root/source-tcp 198.18.80.2 198.18.87.1:8080 vlab > "$d/reassoc-primary-tcp.txt" 2>&1; then
        mark primary_tcp_success
        break
    fi
    n=$((n+1))
    sleep .1
done
n=0
while [ "$n" -lt 150 ]; do
    if grep -q primary_service_verified_after_return "$d/reassoc-agent.log"; then
        mark agent_return_verified
        break
    fi
    n=$((n+1))
    sleep .1
done
if ! grep -q primary_service_verified_after_return "$d/reassoc-agent.log"; then mark agent_return_unverified; fi
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 > "$d/reassoc-final-route.txt"
ns "$sta" ip -4 route show default > "$d/reassoc-default.txt"
wpa_cli -p "$d/sta" -i mld0 status > "$d/reassoc-final-status.txt"
ns "$sta" iw dev mld0 link > "$d/reassoc-final-link.txt"
ns "$ap" iw dev mld0 station dump > "$d/reassoc-final-ap-sta.txt"
ns "$ap" ip neigh show 198.18.80.2 > "$d/reassoc-final-neigh.txt"
ns "$sta" ping -q -I 192.0.2.2 -c 3 -W 1 192.0.2.1 > "$d/reassoc-management.txt" 2>&1 || true
wait "$probe" || true
probe=''
kill "$capture" 2>/dev/null || true
wait "$capture" 2>/dev/null || true
capture=''
mark finished
cat "$d/reassoc-marks.txt" "$d/reassoc-command.txt" "$d/reassoc-primary-tcp.txt" "$d/reassoc-final-route.txt"
