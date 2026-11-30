#!/bin/sh
set -eu
umask 077
d=/tmp/vlab-mlo
ap=wm-mlo-ap
sta=wm-mlo-sta
ns() { space=$1; shift; ip netns exec "$space" "$@"; }
mark() { printf '%s uptime=%s utc=%s\n' "$1" "$(cut -d' ' -f1 /proc/uptime)" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" | tee -a "$d/ap-recovery-marks"; }
ns "$ap" ip addr add 198.18.80.1/30 dev br-svc
ns "$sta" ip addr add 198.18.80.2/30 dev mld0
ns "$sta" ip rule add from 198.18.80.2 table 211
ns "$sta" ip route add table 211 198.18.80.0/30 dev mld0
ns "$sta" ip route add table 211 198.18.87.1/32 via 198.18.80.1 dev mld0
ns "$sta" /root/source-tcp 198.18.80.2 198.18.87.1:8080 vlab | tee "$d/ap-recovery-primary-before"
head -c 32 /dev/urandom > "$d/ap-recovery.key"
ns "$sta" env WMESH_BACKHAUL_ROUTE_ADDR=198.18.78.2/30 WMESH_BACKHAUL_ROUTE_GW=198.18.78.1 WMESH_BACKHAUL_ROUTE_METRIC=100 WMESH_BACKHAUL_ROUTE_SCOPE=service WMESH_BACKHAUL_ROUTE_SERVICE=1 WMESH_BACKHAUL_ROUTE_SERVICE_TARGET=198.18.87.1:8080 WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE=198.18.79.2 WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.80.2 WMESH_BACKHAUL_ROUTE_MLO_IF=mld0 WMESH_BACKHAUL_ROUTE_SINGLE_IF=single0 WMESH_BACKHAUL_ROUTE_PRIMARY_CONTROL="$d/sta/mld0" WMESH_BACKHAUL_ROUTE_PRIMARY_SSID=sim-mlo WMESH_BACKHAUL_ROUTE_PRIMARY_MLD_ADDRESS=02:00:00:00:00:00 /tmp/cameshd-ap-guarded agent -net 574d534801020304 -controller-id c0000000000000000000000000000001 -id b0000000000000000000000000000003 -key-file "$d/ap-recovery.key" -manage-aps=false -control-interface single0 -status "$d/ap-recovery-status.json" -duration 60 > "$d/ap-recovery-leaf.log" 2>&1 </dev/null &
agent=$!
sleep 2
kill -0 "$agent"
ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.87.1 -interval 50ms -duration 35s -wait 1s -output "$d/ap-recovery-probe.json" > "$d/ap-recovery-probe.log" 2>&1 &
probe=$!
mark fault
hostapd_cli -p "$d/ctrl0" -i mld0_link0 raw DISABLE | tee "$d/ap-recovery-disable"
for i in $(seq 1 100); do grep -q verified_fallback_held "$d/ap-recovery-leaf.log" && break; sleep .1; done
grep -q verified_fallback_held "$d/ap-recovery-leaf.log"
mark fallback_selected
ns "$sta" /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab | tee "$d/ap-recovery-fallback-service"
ns "$ap" /tmp/cameshd-ap-guarded root-ap mlo-recover -spec "$d/ap-recovery.json" -guard "$d/ap-recovery-watch-$$" -duration 45s > "$d/ap-recovery-root.log" 2>&1 </dev/null &
controller=$!
for i in $(seq 1 50); do
 if grep -q owned_mld_members_reset_verified "$d/ap-recovery-root.log"; then break; fi
 if ! kill -0 "$controller" 2>/dev/null; then break; fi
 sleep .1
done
wait "$controller" || true
mark controller_done
cat "$d/ap-recovery-root.log"
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | tee "$d/ap-recovery-route-after"
ns "$sta" iw dev mld0 link > "$d/ap-recovery-link-after"
phy=$(cat "$d/$sta.phy")
printf 'valid=%s active=%s\n' "$(cat /sys/kernel/debug/ieee80211/$phy/netdev:mld0/valid_links)" "$(cat /sys/kernel/debug/ieee80211/$phy/netdev:mld0/active_links)" | tee "$d/ap-recovery-mask-after"
ns "$sta" /root/source-tcp 198.18.80.2 198.18.87.1:8080 vlab | tee "$d/ap-recovery-primary-after" || true
ns "$sta" /root/source-tcp 198.18.79.2 198.18.87.1:8080 vlab | tee "$d/ap-recovery-standby-after" || true
for i in $(seq 1 250); do grep -q primary_service_verified_after_return "$d/ap-recovery-leaf.log" && break; sleep .1; done
mark final
ns "$sta" ip route get 198.18.87.1 from 198.18.78.2 | tee "$d/ap-recovery-route-final"
ns "$sta" /root/source-tcp 198.18.78.2 198.18.87.1:8080 vlab | tee "$d/ap-recovery-service-final" || true
ns "$sta" ping -q -c 2 -W 1 -I 192.0.2.2 192.0.2.1 | tee "$d/ap-recovery-mgmt-final"
wait "$probe" 2>/dev/null || true
kill "$agent" 2>/dev/null || true
wait "$agent" 2>/dev/null || true
