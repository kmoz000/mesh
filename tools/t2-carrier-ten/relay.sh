#!/bin/sh
set -eu
umask 077
d=${0%/*}; [ "$d" = /tmp/ca-service-wired-39 ] || exit 2
wire=wr3v; sta=wmbhsta0; ctrl=wr3ctrl; dst=198.18.213.1
upt() { cut -d' ' -f1 /proc/uptime; }
base() {
    cat /proc/sys/kernel/random/boot_id; cat /sys/class/net/eth0/carrier
    cat /sys/class/net/eth0/ifindex; cat /sys/class/net/"$sta"/ifindex
    ip -4 route show default; ip -4 route get 192.168.24.250 | head -1
    ip -4 route get 10.98.98.1 from 10.98.98.2 | head -1
    ip -4 -o addr show dev "$sta" | grep -F '10.98.98.2/30'; ip -4 rule show; sha256sum /etc/config/wireless
    iw dev "$sta" link | grep -E '^Connected to |freq:'
    pidof wmeshd
}
pre() {
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ]; [ ! -e /sys/class/net/eth0/master ]; [ ! -e /sys/class/net/"$sta"/master ]
    [ ! -e /sys/class/net/$wire ]; [ ! -e /sys/class/net/$ctrl ]; [ ! -e /sys/class/net/wr3ctlpeer ]; [ ! -e "$d/vlan.owned" ]
    [ -z "$(ip -4 route show table all | grep '198.18.21[0-4]\.' || true)" ]
    [ -z "$(ip -4 rule show | grep -E '^24(17|18):|lookup (2417|2418)' || true)" ]
    for tab in 2417 2418; do [ -z "$(ip -4 route show table "$tab" 2>/dev/null || true)" ]; done
    if ip -d -o link show type vlan | grep -q 'id 4087 '; then return 1; fi
    [ "$(cat /sys/class/net/$sta/address)" = 00:03:7f:12:1b:1b ]
    for addr in 198.18.210.1 198.18.212.1; do
        [ -z "$(ip neigh show "$addr" dev "$sta" | grep lladdr || true)" ]
    done
    ip route get 10.98.98.1 from 10.98.98.2 | grep -q "dev $sta"
    ping -q -I 10.98.98.2 -c 1 -W 2 10.98.98.1 >/dev/null
    sha256sum -c "$d/SHA256SUMS" >/dev/null
}
clean() {
    [ ! -e "$d/clean" ] || return 0
    # Diagnostics use a tuple-filtered "any" socket to survive VLAN link-down.
    for side in in out; do
        pidfile="$d/diag-$side.pid"
        if [ -s "$pidfile" ]; then
            p=$(cat "$pidfile")
            if [ "$(cat /proc/"$p"/comm 2>/dev/null || true)" = tcpdump ] &&
               [ "$(readlink /proc/"$p"/fd/1 2>/dev/null || true)" = "$d/diag-$side.frames" ]; then
                kill "$p" 2>/dev/null || true
            fi
        fi
    done
    for dev in "$wire" "$sta"; do
        if [ -s "$d/$dev.pid" ]; then
            pid=$(cat "$d/$dev.pid")
            if [ "$(cat /proc/"$pid"/comm 2>/dev/null || true)" = tcpdump ] && tr '\0' ' ' < /proc/"$pid"/cmdline | grep -q -- "-i $dev tcp port 54210 and host 198.18.213.1"; then
                kill "$pid" 2>/dev/null || true
            fi
        fi
    done
    if [ -f "$d/stream.pid" ]; then
        pid=$(cat "$d/stream.pid")
        if [ "$(readlink /proc/"$pid"/exe || true)" = "$d/stream" ]; then kill "$pid" 2>/dev/null || true; fi
    fi
    if [ -f "$d/agent.pid" ]; then
        pid=$(cat "$d/agent.pid")
        if [ "$(readlink /proc/"$pid"/exe || true)" = "$d/cameshd" ]; then
            kill "$pid" 2>/dev/null || true
            n=0; while [ "$(readlink /proc/"$pid"/exe || true)" = "$d/cameshd" ]; do n=$((n+1)); [ "$n" -lt 20 ] || { kill -KILL "$pid"; break; }; usleep 100000; done
        fi
    fi
    for addr in 198.18.210.1 198.18.212.1; do
        ip neigh del "$addr" dev "$sta" 2>/dev/null || true
    done
    for nic in "$wire" "$sta"; do
        ip -4 route del "$dst/32" via 198.18.210.1 dev "$nic" metric 173 2>/dev/null || true
        ip -4 addr del 198.18.210.2/30 dev "$nic" 2>/dev/null || true
    done
    for spec in "$wire:211:2417" "$sta:212:2418"; do
        IFS=:; set -- $spec; unset IFS
        ip -4 rule del from "198.18.$2.2/32" priority "$3" table "$3" 2>/dev/null || true
        ip -4 route del table "$3" "$dst/32" via "198.18.$2.1" dev "$1" 2>/dev/null || true
        ip -4 route del table "$3" "198.18.$2.0/30" dev "$1" 2>/dev/null || true
        ip -4 addr del "198.18.$2.2/30" dev "$1" 2>/dev/null || true
    done
    [ ! -e "$d/ctrl.owned" ] || [ ! -e /sys/class/net/$ctrl ] || ip link del "$ctrl"
    [ ! -e "$d/vlan.owned" ] || [ ! -e /sys/class/net/$wire ] || ip link del "$wire"
    base > "$d/after"; cmp "$d/before" "$d/after"
    [ -z "$(ip -4 route show table all | grep '198.18.21[0-4]\.' || true)" ]
    [ -z "$(ip -4 -o addr show | grep '198.18.21[0-4]\.' || true)" ]
    touch "$d/clean"
}
http() {
    curl --noproxy '*' -4 -fsS --connect-timeout 2 --max-time 3 --interface "$1" "http://$dst:54209/index.html"
}
start() {
    pre; base > "$d/before"; head -c32 /dev/urandom > "$d/key"
    nohup sh "$0" watchdog </dev/null > "$d/watch.log" 2>&1 & echo $! > "$d/watch.pid"
    trap 'rc=$?; if test "$rc" != 0; then clean; fi' EXIT
    ip link add link eth0 name "$wire" type vlan id 4087; touch "$d/vlan.owned"; ip link set "$wire" up
    ip link add "$ctrl" type veth peer name wr3ctlpeer; touch "$d/ctrl.owned"; ip link set "$ctrl" up; ip link set wr3ctlpeer up
    for spec in "$wire:211:2417" "$sta:212:2418"; do
        IFS=:; set -- $spec; unset IFS
        ip -4 addr add "198.18.$2.2/30" dev "$1"
        ip -4 route add table "$3" "198.18.$2.0/30" dev "$1"
        ip -4 route add table "$3" "$dst/32" via "198.18.$2.1" dev "$1"
        ip -4 rule add from "198.18.$2.2/32" priority "$3" table "$3"
        ip -4 route get "$dst" from "198.18.$2.2" | grep "dev $1 "
        if [ "$1" = "$sta" ]; then
            for addr in 198.18.210.1 198.18.212.1; do ip neigh replace "$addr" lladdr 02:ca:fe:73:90:38 dev "$sta" nud permanent; done
        fi
        ok=0; for attempt in 1 2 3; do
            if [ "$(http "198.18.$2.2")" = camesh-wired-tcp-service-v1 ]; then ok=1; break; fi
        done
        [ "$ok" = 1 ]
        echo "smoke passed: $1"
    done
    ip addr add 198.18.210.2/30 dev "$wire"
    ip route add "$dst/32" via 198.18.210.1 dev "$wire" metric 173
    [ "$(http 198.18.210.2)" = camesh-wired-tcp-service-v1 ]
    env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin WMESH_BACKHAUL_ROUTE_MARKED_RETURN=1 WMESH_BACKHAUL_ROUTE_SERVICE=1 WMESH_BACKHAUL_ROUTE_SCOPE=service WMESH_BACKHAUL_ROUTE_METRIC=173 WMESH_BACKHAUL_ROUTE_WIRED_IF="$wire" WMESH_BACKHAUL_ROUTE_SINGLE_IF="$sta" \
        WMESH_BACKHAUL_ROUTE_ADDR=198.18.210.2/30 WMESH_BACKHAUL_ROUTE_GW=198.18.210.1 WMESH_BACKHAUL_ROUTE_STANDBY_SOURCE=198.18.212.2 WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.211.2 WMESH_BACKHAUL_ROUTE_SERVICE_TARGET=$dst:54209 \
        "$d/cameshd" agent -net 574d524f55544533 -controller-id c0000000000000000000000000000001 -id b0000000000000000000000000000003 -key-file "$d/key" -manage-aps=false -control-interface "$ctrl" -status "$d/status.json" > "$d/agent.log" 2>&1 </dev/null &
    echo $! > "$d/agent.pid"
    for n in $(seq 1 45); do grep -q 'baseline_verified' "$d/agent.log" && break; usleep 200000; done
    grep -Fx wired_return_probe_path_pinned "$d/agent.log"; grep 'baseline_verified' "$d/agent.log"; echo "READY $(upt)"
}
case $1 in
check) pre;;
start) start;;
watchdog) end=$((180 + $(cut -d. -f1 /proc/uptime))); while [ ! -f "$d/clean" ] && [ "$(cut -d. -f1 /proc/uptime)" -lt "$end" ]; do sleep 1; done; clean;;
flow)
    case "${2:-}" in 5311[89]|5312[0-7]) ;; *) exit 2 ;; esac
    for dev in "$wire" "$sta"; do
        tcpdump -p -l -tt -nn -S -i "$dev" 'tcp port 54210 and host 198.18.213.1' </dev/null > "$d/$dev.frames" 2> "$d/$dev.capture" & echo $! > "$d/$dev.pid"
    done
    sleep 1
    "$d/stream" -endpoint "$dst:54210" -source 198.18.210.2:"$2" -count 420 > "$d/client.csv" 2> "$d/client.err" </dev/null & echo $! > "$d/stream.pid"
    ;;
test)
    ip route get "$dst" from 198.18.210.2
    [ "$(http 198.18.210.2)" = camesh-wired-tcp-service-v1 ]; echo "dedicated-source HTTP payload verified $(upt)"
    cat /sys/class/net/"$wire"/carrier; ping -q -I 10.98.98.2 -c1 -W1 10.98.98.1
    ;;
arp) ip neigh del 198.18.211.1 dev "$wire" 2>/dev/null || true; ping -I 198.18.211.2 -q -c1 -W1 198.18.211.1; ip neigh show 198.18.211.1 dev "$wire";;
stop) clean; echo "RESTORED $(upt)";;
esac
