#!/bin/sh
set -eu
umask 077
d=/tmp/ca-agent-route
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
fault_on() {
    ns "$ap" nft 'add rule netdev ca_service primary tcp dport 8080 tcp flags & (syn|ack) == syn counter drop'
    ns "$ap" nft 'add rule netdev ca_service primary ip saddr 198.18.78.2 icmp type echo-request counter drop'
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
ns "$ap" nft add table netdev ca_service
ns "$ap" nft 'add chain netdev ca_service primary { type filter hook ingress device "mld0" priority 0; policy accept; }'
ns "$sta" ip route get 198.18.78.1 from 198.18.80.2 | grep -q 'dev mld0'
ns "$sta" ip route get 198.18.78.1 from 198.18.79.2 | grep -q 'dev single0'
selected mld0
ns "$ap" ip neigh show 198.18.78.2 dev br-svc > "$d/neighbors"
start_agent first.log
n=0
until grep -q baseline_verified "$d/first.log"; do
    kill -0 "$agent" && [ "$n" -lt 120 ] || { cat "$d/first.log"; exit 1; }
    n=$((n+1)); sleep .1
done
ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.78.1 -interval 50ms -duration 55s -wait 1s -output "$d/probes.json" > "$d/probe.log" 2>&1 &
observer=$!
sleep 1
mark loss
fault_on
await_path single0 service_verified_on_disjoint_fallback; mark fallback
ns "$ap" ip neigh show 198.18.78.2 dev br-svc >> "$d/neighbors"
sleep .7
ns "$sta" ping -q -I 198.18.78.2 -c3 -W1 198.18.78.1 > "$d/fallback-ping"
stop_agent; mark stopped
start_agent restart.log
for n in $(seq 1 25); do kill -0 "$agent"; selected single0; sleep .2; done
mark held
ns "$ap" nft list table netdev ca_service > "$d/fault-counters"
ns "$ap" nft flush chain netdev ca_service primary
mark restored
await_path mld0 primary_service_verified_after_return; mark returned
ns "$sta" ping -q -I 198.18.78.2 -c3 -W1 198.18.78.1 > "$d/return-ping"
selected mld0
ns "$ap" ip neigh show 198.18.78.2 dev br-svc >> "$d/neighbors"
stop_agent; mark cold_stop
fault_on; mark cold_loss
start_agent cold.log
await_path single0 service_verified_on_disjoint_fallback; mark cold_fallback
ns "$sta" ping -q -I 198.18.78.2 -c3 -W1 198.18.78.1 > "$d/cold-ping"
ns "$ap" nft list table netdev ca_service > "$d/cold-counters"
ns "$ap" nft flush chain netdev ca_service primary
mark cold_restored
await_path mld0 primary_service_verified_after_return; mark cold_returned
wait "$observer"
selected mld0
ns "$sta" iw dev mld0 link > "$d/mld-final"
cp "$d/status.json" "$d/final-status.json"
stop_agent
cat "$d/marks"; cat "$d/first.log" "$d/restart.log" "$d/cold.log" | grep -Ei 'route|service|fallback'
