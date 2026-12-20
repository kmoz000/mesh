#!/bin/sh
# Disposable OpenWrt hwsim only. Run after mlo-service-fallback.sh up-host.
# The daemon sees service failures through its own probes; it receives no fault hint.
set -eu
umask 077
d=/tmp/vlab-mlo
sta=wm-mlo-sta
ap=wm-mlo-ap
ns() { space=$1; shift; ip netns exec "$space" "$@"; }
mark() { printf '%s uptime=%s utc=%s\n' "$1" "$(cut -d' ' -f1 /proc/uptime)" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >> "$d/integrated-marks.txt"; }
agent=''
probe=''
capture=''
cleanup() {
    [ -z "$agent" ] || { kill "$agent" 2>/dev/null || true; wait "$agent" 2>/dev/null || true; }
    [ -z "$probe" ] || { kill "$probe" 2>/dev/null || true; wait "$probe" 2>/dev/null || true; }
    [ -z "$capture" ] || { kill "$capture" 2>/dev/null || true; wait "$capture" 2>/dev/null || true; }
    rm -f "$d/integrated.key"
    sh /root/mlo-survivor.sh down || true
    rmmod mac80211_hwsim 2>/dev/null || true
}
trap cleanup EXIT INT TERM

[ -x /root/cameshd-integrated ]
[ -d "$d" ]
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev mld0 '
ns "$sta" ip route get 198.18.87.1 from 198.18.80.2 | grep -q 'dev mld0 '
ns "$sta" ip -4 route show default | awk '$1 == "default" && $2 == "via" && $3 == "192.0.2.1" && $4 == "dev" && $5 == "mg-sta" { ok++ } END { exit !(ok == 1 && NR == 1) }'
wpa_cli -p "$d/sta" -i mld0 status > "$d/integrated-before-status.txt"
for row in 'wpa_state=COMPLETED' 'ssid=sim-mlo' 'id=0' 'wifi_generation=7' 'key_mgmt=OWE' 'pmf=2' 'ap_mld_addr=02:00:00:00:00:00'; do
    grep -qx "$row" "$d/integrated-before-status.txt"
done
wpa_cli -p "$d/sta" -i mld0 list_networks > "$d/integrated-before-networks.txt"
[ "$(wc -l < "$d/integrated-before-networks.txt")" -eq 2 ]
grep -q 'sim-mlo.*any.*\[CURRENT\]' "$d/integrated-before-networks.txt"
ns "$sta" iw dev mld0 link > "$d/integrated-before-link.txt"
ns "$ap" iw dev mld0 station dump > "$d/integrated-before-ap-sta.txt"
ns "$sta" /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab > "$d/integrated-before-service-tcp.txt"
ns "$sta" /root/source-tcp 198.18.80.2 198.18.87.1:8080 vlab > "$d/integrated-before-primary-tcp.txt"
ns "$ap" ip neigh show 198.18.80.2 > "$d/integrated-before-neigh.txt"
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw STATUS | grep -qx 'state=ENABLED'
ls -ld "$d" "$d/sta" "$d/sta/mld0" > "$d/integrated-socket-identity.txt"
printf 'boot=%s\n' "$(cat /proc/sys/kernel/random/boot_id)" > "$d/integrated-boot.txt"
head -c 32 /dev/urandom > "$d/integrated.key"

mark agent_start
ns "$sta" env WMESH_BACKHAUL_ROUTE_ADDR=198.18.78.2/30 \
    WMESH_BACKHAUL_ROUTE_GW=198.18.78.1 WMESH_BACKHAUL_ROUTE_METRIC=100 \
    WMESH_BACKHAUL_ROUTE_SCOPE=service WMESH_BACKHAUL_ROUTE_SERVICE=1 \
    WMESH_BACKHAUL_ROUTE_SERVICE_TARGET=198.18.87.1:8080 \
    WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE=198.18.79.2 \
    WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.80.2 \
    WMESH_BACKHAUL_ROUTE_MLO_IF=mld0 WMESH_BACKHAUL_ROUTE_SINGLE_IF=single0 \
    WMESH_BACKHAUL_ROUTE_PRIMARY_CONTROL="$d/sta/mld0" \
    WMESH_BACKHAUL_ROUTE_PRIMARY_SSID=sim-mlo \
    WMESH_BACKHAUL_ROUTE_PRIMARY_MLD_ADDRESS=02:00:00:00:00:00 \
    /root/cameshd-integrated agent -net 574d534801020304 \
    -controller-id c0000000000000000000000000000001 \
    -id b0000000000000000000000000000003 \
    -key-file "$d/integrated.key" -manage-aps=false \
    -control-interface single0 -status "$d/integrated-agent-status.json" \
    -duration 80 > "$d/integrated-agent.log" 2>&1 </dev/null &
agent=$!
sleep 3
kill -0 "$agent"
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev mld0 '
mark baseline_held
ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.87.1 \
    -interval 50ms -duration 65s -wait 1s -output "$d/integrated-probe.json" \
    > "$d/integrated-probe.log" 2>&1 &
probe=$!
ns "$ap" tcpdump -i br-svc -n -e -tt -l 'arp or (host 198.18.80.2 and tcp port 8080)' \
    > "$d/integrated-ap-capture.txt" 2>&1 &
capture=$!
sleep 2
mark member_disable
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw DISABLE | grep -qx OK
n=0
while [ "$n" -lt 100 ]; do
    if ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev single0 '; then
        if ns "$sta" /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab > "$d/integrated-fallback-tcp.txt" 2>&1; then
            mark fallback_service_verified
            break
        fi
    fi
    n=$((n+1)); sleep .1
done
grep -q fallback_service_verified "$d/integrated-marks.txt"
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 > "$d/integrated-fallback-route.txt"
wpa_cli -p "$d/sta" -i mld0 status > "$d/integrated-fallback-status.txt"
ns "$sta" iw dev mld0 link > "$d/integrated-fallback-link.txt"
ns "$ap" iw dev mld0 station dump > "$d/integrated-fallback-ap-sta.txt"
mark member_enable
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw ENABLE | grep -qx OK

n=0
while [ "$n" -lt 350 ]; do
    if grep -q primary_service_verified_after_return "$d/integrated-agent.log"; then
        mark automatic_return_verified
        break
    fi
    kill -0 "$agent" 2>/dev/null || break
    n=$((n+1)); sleep .1
done
if ! grep -q automatic_return_verified "$d/integrated-marks.txt"; then mark automatic_return_unverified; fi
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 > "$d/integrated-final-route.txt"
wpa_cli -p "$d/sta" -i mld0 status > "$d/integrated-final-status.txt"
ns "$sta" iw dev mld0 link > "$d/integrated-final-link.txt"
ns "$ap" iw dev mld0 station dump > "$d/integrated-final-ap-sta.txt"
ns "$ap" ip neigh show 198.18.80.2 > "$d/integrated-final-neigh.txt"
ns "$sta" ip -4 route show default > "$d/integrated-default.txt"
ns "$sta" ping -q -I 192.0.2.2 -c 3 -W 1 192.0.2.1 > "$d/integrated-management.txt" 2>&1 || true
if ns "$sta" /root/source-tcp 198.18.80.2 198.18.87.1:8080 vlab > "$d/integrated-after-primary-tcp.txt" 2>&1; then mark after_primary_tcp_success; fi
wait "$probe" || true
probe=''
kill "$capture" 2>/dev/null || true
wait "$capture" 2>/dev/null || true
capture=''
mark finished
cat "$d/integrated-marks.txt" "$d/integrated-final-route.txt"
