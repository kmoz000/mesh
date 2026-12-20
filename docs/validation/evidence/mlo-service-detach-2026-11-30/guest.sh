#!/bin/sh
set -eu
umask 077
d=/tmp/ca-mld-drop
fault=${1:-disconnect}
ap=wm-mlo-ap
sta=wm-mlo-sta
ns() { space=$1; shift; ip netns exec "$space" "$@"; }
mark() { printf '%s %s\n' "$1" "$(cut -d' ' -f1 /proc/uptime)" >> "$d/marks"; }
selected() { ns "$sta" ip -4 route get 198.18.78.1 from 198.18.78.2 | grep -q "dev $1 "; }
await_path() {
    n=0
    while ! selected "$1" || ! grep -q "$2" "$d/$log"; do
        kill -0 "$agent" || { cat "$d/$log"; return 1; }
        [ "$n" -lt 200 ] || { cat "$d/$log"; return 1; }
        n=$((n+1)); sleep .1
    done
}
start_agent() {
    log=$1
    ip netns exec "$sta" env WMESH_BACKHAUL_ROUTE_ADDR=198.18.78.2/30 WMESH_BACKHAUL_ROUTE_GW=198.18.78.1 WMESH_BACKHAUL_ROUTE_METRIC=100 \
        WMESH_BACKHAUL_ROUTE_SERVICE=1 WMESH_BACKHAUL_ROUTE_SERVICE_TARGET=198.18.78.1:8080 WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE=198.18.79.2 WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.80.2 \
        WMESH_BACKHAUL_ROUTE_MLO_IF=mld0 WMESH_BACKHAUL_ROUTE_SINGLE_IF=single0 \
        /tmp/ca-route-agent agent -net 574d534801020304 -controller-id c0000000000000000000000000000001 -id b0000000000000000000000000000003 \
        -key-file "$d/key" -manage-aps=false -control-interface single0 -status "$d/status.json" >"$d/$log" 2>&1 </dev/null &
    agent=$!
}
stop_agent() { kill "$agent"; wait "$agent" || true; }
trap 'sh /root/mlo-survivor.sh down; rm -f "$d/key"' EXIT
mkdir -p "$d"; chmod 700 "$d"
: >"$d/marks"; head -c32 /dev/urandom >"$d/key"
sh /root/mlo-service-fallback.sh up > "$d/setup"
ns "$ap" ip addr add 198.18.80.1/30 dev br-svc
ns "$sta" ip addr add 198.18.80.2/30 dev mld0
ns "$sta" ip rule add from 198.18.80.2 table 211
ns "$sta" ip route add table 211 198.18.80.0/30 dev mld0
ns "$sta" ip route add table 211 198.18.78.1/32 via 198.18.80.1 dev mld0
ns "$sta" ip route get 198.18.78.1 from 198.18.80.2 | grep -q 'dev mld0'
ns "$sta" ip route get 198.18.78.1 from 198.18.79.2 | grep -q 'dev single0'
selected mld0
ns "$ap" ip neigh show 198.18.78.2 dev br-svc > "$d/neighbors"
case "$fault" in
 cold) ns "$sta" wpa_cli -p /tmp/vlab-mlo/sta -i mld0 disconnect | grep -qx OK;;
esac
ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.78.1 -interval 50ms -duration 17s -wait 1s -output "$d/probes.json" > "$d/probe.log" 2>&1 &
observer=$!
ns "$sta" iw dev mld0 link > "$d/before"
start_agent first.log
if [ "$fault" != cold ]; then
    n=0
    until grep -q baseline_verified "$d/first.log"; do
        kill -0 "$agent" && [ "$n" -lt 120 ] || { cat "$d/first.log"; exit 1; }
        n=$((n+1)); sleep .1
    done
    sleep 1
fi
mark fault
case "$fault" in
 disconnect) ns "$sta" wpa_cli -p /tmp/vlab-mlo/sta -i mld0 disconnect | grep -qx OK ;;
 disable0|disable1) id=${fault#disable}; sock=mld0; [ ! -S "/tmp/vlab-mlo/ctrl$id/mld0_link$id" ] || sock=mld0_link$id
    ns "$ap" hostapd_cli -p "/tmp/vlab-mlo/ctrl$id" -i "$sock" raw DISABLE | grep -qx OK ;;
esac
sleep 1
ns "$sta" iw dev mld0 link > "$d/during"
for n in $(seq 1 100); do
    if selected single0 && grep -q service_verified_on_disjoint_fallback "$d/first.log"; then mark fallback; break; fi
    sleep .1
done
ns "$sta" ip route get 198.18.78.1 from 198.18.78.2 > "$d/result"
ns "$sta" iw dev mld0 link > "$d/after"
wait "$observer"; stop_agent; cat "$d/marks" "$d/result"
