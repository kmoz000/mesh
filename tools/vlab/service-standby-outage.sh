#!/bin/sh
# Run in a disposable OpenWrt guest after mlo-service-fallback.sh up-host.
# Cold-start from a preconfigured standby route and drop its service traffic.
set -eu
d=/tmp/vlab-mlo
sta=wm-mlo-sta
ap=wm-mlo-ap
node() { space=$1; shift; ip netns exec "$space" "$@"; }
agent=''
cleanup() {
    [ -z "$agent" ] || { kill "$agent" 2>/dev/null || true; wait "$agent" 2>/dev/null || true; }
    rm -f "$d/standby.key"
    sh /root/mlo-survivor.sh down
}
trap cleanup EXIT
umask 077
node "$ap" ip addr add 198.18.80.1/30 dev br-svc
node "$sta" ip addr add 198.18.80.2/30 dev mld0
node "$sta" ip rule add from 198.18.80.2 table 211
node "$sta" ip route add table 211 198.18.80.0/30 dev mld0
node "$sta" ip route add table 211 198.18.87.1/32 via 198.18.80.1 dev mld0
node "$sta" ip addr del 198.18.78.2/30 dev mld0
node "$sta" ip addr add 198.18.78.2/30 dev single0
node "$sta" ip route replace 198.18.87.1/32 via 198.18.78.1 dev single0 metric 100
node "$sta" arping -U -I single0 -c 2 198.18.78.2 >/dev/null 2>&1 || true
# The fixture bridge initially learned this IP on mld0. Forget only its test entry.
node "$ap" ip neigh del 198.18.78.2 dev br-svc 2>/dev/null || true
service() { node "$sta" /root/source-tcp "$1" 198.18.87.1:8080 vlab; }
service 198.18.78.2
service 198.18.80.2
case ${2:-tcp} in
    tcp)
        standby_mac=$(node "$sta" cat /sys/class/net/single0/address)
        node "$ap" nft add table inet standbytest
        node "$ap" nft 'add chain inet standbytest input { type filter hook input priority -5; policy accept; }'
        node "$ap" nft add rule inet standbytest input ether saddr "$standby_mac" ip daddr 198.18.87.1 tcp dport 8080 counter drop
        node "$ap" nft list chain inet standbytest input
        ;;
    disconnect)
        wpa_cli -p "$d/backup-sta" -i single0 disconnect | grep -qx OK
        node "$sta" iw dev single0 link | grep -Fx 'Not connected.'
        node "$sta" ip route get 198.18.87.1 from 198.18.78.2 | grep 'dev single0'
        ;;
    *) exit 2 ;;
esac
if service 198.18.78.2; then echo "standby fault ineffective"; exit 1; fi
service 198.18.80.2
head -c 32 /dev/urandom > "$d/standby.key"
node "$sta" env WMESH_BACKHAUL_ROUTE_ADDR=198.18.78.2/30 WMESH_BACKHAUL_ROUTE_GW=198.18.78.1 \
    WMESH_BACKHAUL_ROUTE_SCOPE=service WMESH_BACKHAUL_ROUTE_SERVICE=1 WMESH_BACKHAUL_ROUTE_METRIC=100 \
    WMESH_BACKHAUL_ROUTE_SERVICE_TARGET=198.18.87.1:8080 WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE=198.18.79.2 \
    WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.80.2 WMESH_BACKHAUL_ROUTE_MLO_IF=mld0 \
    WMESH_BACKHAUL_ROUTE_SINGLE_IF=single0 "$1" agent -net 574d534801020304 \
    -controller-id c0000000000000000000000000000001 -id b0000000000000000000000000000003 \
    -key-file "$d/standby.key" -manage-aps=false -control-interface single0 -status "$d/standby-status.json" \
    -duration 15 > "$d/standby-agent.log" 2>&1 &
agent=$!
wait "$agent"
agent=''
cat "$d/standby-agent.log"
node "$sta" ip route get 198.18.87.1 from 198.18.78.2
node "$sta" ip route show default
node "$sta" ping -q -I 192.0.2.2 -c 3 -W 1 192.0.2.1
service 198.18.78.2
