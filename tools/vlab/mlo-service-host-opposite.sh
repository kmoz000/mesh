#!/bin/sh
# Disposable OpenWrt hwsim: disable AP member 0 while member 1 remains enabled.
set -eu
umask 077
d=/tmp/vlab-mlo
sta=wm-mlo-sta
ap=wm-mlo-ap
ns() { space=$1; shift; ip netns exec "$space" "$@"; }
mark() { printf '%s uptime=%s utc=%s\n' "$1" "$(cut -d' ' -f1 /proc/uptime)" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >> "$d/opposite-marks.txt"; }
agent=''; probe=''; capture=''
cleanup() {
    [ -z "$agent" ] || { kill "$agent" 2>/dev/null || true; wait "$agent" 2>/dev/null || true; }
    [ -z "$probe" ] || { kill "$probe" 2>/dev/null || true; wait "$probe" 2>/dev/null || true; }
    [ -z "$capture" ] || { kill "$capture" 2>/dev/null || true; wait "$capture" 2>/dev/null || true; }
    rm -f "$d/opposite.key"
    sh /root/mlo-survivor.sh down || true
    rmmod mac80211_hwsim 2>/dev/null || true
}
trap cleanup EXIT INT TERM
snap() {
    label=$1
    ns "$sta" iw dev mld0 link > "$d/opposite-$label-link.txt"
    ns "$sta" ip -s link show dev mld0 > "$d/opposite-$label-counters.txt"
    ns "$ap" iw dev mld0 station dump > "$d/opposite-$label-ap-sta.txt"
    ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 > "$d/opposite-$label-route.txt"
    wpa_cli -p "$d/sta" -i mld0 status > "$d/opposite-$label-status.txt"
    phy=$(cat "$d/$sta.phy")
    printf 'valid=%s active=%s\n' \
        "$(cat /sys/kernel/debug/ieee80211/$phy/netdev:mld0/valid_links)" \
        "$(cat /sys/kernel/debug/ieee80211/$phy/netdev:mld0/active_links)" \
        > "$d/opposite-$label-masks.txt"
}

[ -x /root/cameshd-integrated ]
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep -q 'dev mld0 '
ns "$sta" ip route get 198.18.87.1 from 198.18.80.2 | grep -q 'dev mld0 '
wpa_cli -p "$d/sta" -i mld0 status > "$d/opposite-baseline-status.txt"
for row in 'wpa_state=COMPLETED' 'ssid=sim-mlo' 'id=0' 'wifi_generation=7' 'key_mgmt=OWE' 'pmf=2' 'ap_mld_addr=02:00:00:00:00:00'; do
    grep -qx "$row" "$d/opposite-baseline-status.txt"
done
hostapd_cli -p "$d/ctrl0" -i mld0_link0 raw STATUS | grep -qx 'state=ENABLED'
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw STATUS | grep -qx 'state=ENABLED'
ns "$sta" /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab > "$d/opposite-baseline-service.txt"
ns "$sta" /root/source-tcp 198.18.80.2 198.18.87.1:8080 vlab > "$d/opposite-baseline-primary.txt"
snap baseline
printf 'boot=%s\n' "$(cat /proc/sys/kernel/random/boot_id)" > "$d/opposite-boot.txt"
head -c 32 /dev/urandom > "$d/opposite.key"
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
    -key-file "$d/opposite.key" -manage-aps=false \
    -control-interface single0 -status "$d/opposite-agent-status.json" \
    -duration 75 > "$d/opposite-agent.log" 2>&1 </dev/null &
agent=$!
sleep 3
kill -0 "$agent"
mark baseline_held
ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.87.1 \
    -interval 50ms -duration 55s -wait 1s -output "$d/opposite-probe.json" \
    > "$d/opposite-probe.log" 2>&1 &
probe=$!
ns "$ap" tcpdump -i br-svc -n -e -tt -l 'arp or (host 198.18.80.2 and tcp port 8080)' \
    > "$d/opposite-ap-capture.txt" 2>&1 &
capture=$!
sleep 2
mark member0_disable
hostapd_cli -p "$d/ctrl0" -i mld0_link0 raw DISABLE | grep -qx OK
hostapd_cli -p "$d/ctrl1" -i mld0_link1 raw STATUS | grep -qx 'state=ENABLED'
sleep 6
snap fault
if ns "$sta" /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab > "$d/opposite-fault-service.txt" 2>&1; then mark fault_service_ok; else mark fault_service_failed; fi
if ns "$sta" /root/source-tcp 198.18.80.2 198.18.87.1:8080 vlab > "$d/opposite-fault-primary.txt" 2>&1; then mark fault_primary_ok; else mark fault_primary_failed; fi
snap fault_end
mark member0_enable
hostapd_cli -p "$d/ctrl0" -i mld0_link0 raw ENABLE | grep -qx OK
sleep 25
snap after
if ns "$sta" /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab > "$d/opposite-after-service.txt" 2>&1; then mark after_service_ok; else mark after_service_failed; fi
if ns "$sta" /root/source-tcp 198.18.80.2 198.18.87.1:8080 vlab > "$d/opposite-after-primary.txt" 2>&1; then mark after_primary_ok; else mark after_primary_failed; fi
ns "$sta" ip -4 route show default > "$d/opposite-default.txt"
ns "$sta" ping -q -I 192.0.2.2 -c 3 -W 1 192.0.2.1 > "$d/opposite-management.txt" 2>&1 || true
wait "$probe" || true
probe=''
kill "$capture" 2>/dev/null || true
wait "$capture" 2>/dev/null || true
capture=''
mark finished
cat "$d/opposite-marks.txt" "$d/opposite-agent.log" "$d/opposite-after-route.txt"
