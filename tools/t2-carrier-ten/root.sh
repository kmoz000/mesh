#!/bin/sh
set -eu
d=${0%/*}; [ "$d" = /tmp/ca-service-wired-38 ] || exit 2
umask 077
svc=wr3svc; wired=wr3gw; air=wr3air
gwv=wr3v; gwa=wr3a; dst=198.18.213.1
s() { ip netns exec "$svc" "$@"; }
w() { ip netns exec "$wired" "$@"; }
a() { ip netns exec "$air" "$@"; }
upt() { cut -d' ' -f1 /proc/uptime; }
baseline() {
    cat /proc/sys/kernel/random/boot_id
    ip -4 route show default
    ip route get 192.168.24.252 | head -1
    ip -4 -o addr show dev eth0
    ip -4 -o addr show dev br-lan
    cat /sys/class/net/eth0/ifindex; cat /sys/class/net/wmbh0/ifindex
    cat /sys/class/net/eth0/carrier
    sha256sum /etc/config/wireless
    test "$(pidof cameshd)" = 19472; pidof cameshd; cat /etc/wmeshd/parent-controller-transition/committed
}
pre() {
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ]
    [ -z "$(ip -o link show | grep -i '02:ca:fe:73:90:38' || true)" ]
    hostapd_cli -p /var/run/hostapd-wifi2 -i wmbh0 sta 00:03:7f:12:1b:1b | grep '^flags=' | grep -q AUTHORIZED
    [ "$(basename "$(readlink /sys/class/net/wmbh0/master)")" = br-lan ]
    [ ! -e /sys/class/net/eth0/master ]
    for n in "$svc" "$wired" "$air"; do [ ! -e /var/run/netns/$n ]; done
    for n in "$gwv" "$gwa"; do [ ! -e /sys/class/net/$n ]; done
    if ip -d -o link show type vlan | grep -q 'id 4087 '; then return 1; fi
    [ -z "$(ip -4 route show table all | grep '198.18.21[0-4]\.' || true)" ]
    for n in "$svc" "$wired" "$air"; do [ ! -e "$d/$n.owned" ]; done
}
clean() {
    [ ! -e "$d/clean" ] || return 0
    if [ -f "$d/observer.pid" ]; then
        observer=$(cat "$d/observer.pid")
        if [ "$(cat /proc/"$observer"/comm 2>/dev/null || true)" = tcpdump ] && tr '\0' ' ' < /proc/"$observer"/cmdline | grep -q -- 'src net 198.18.210.0/22 and tcp dst port 54209'; then kill "$observer" 2>/dev/null || true; fi
    fi
    for n in "$svc" "$wired" "$air"; do
        [ -e "$d/$n.owned" ] || continue
        if [ -e /var/run/netns/$n ]; then
            for pid in $(ip netns pids "$n"); do kill "$pid" 2>/dev/null || true; done
            ip netns del "$n"
        fi
    done
    for n in "$gwv" "$gwa"; do
        if [ -e "$d/$n.owned" ] && [ -e /sys/class/net/$n ]; then ip link del "$n"; fi
    done
    baseline > "$d/after"
    cmp "$d/before" "$d/after"
    touch "$d/clean"
}
edge() {
    ns=$1; down=$2; u=$3; other=$4; src=$5
    ip netns exec "$ns" sh -eu -c '
        down=$1; u=$2; other=$3; src=$4
        ip link set lo up
        ip link set "$down" up; ip link set up dev backend
        ip addr add 198.18.210.1/30 dev "$down"
        ip addr add "198.18.$src.1/30" dev "$down"
        ip addr add "198.18.214.$u/30" dev backend
        ip route add 198.18.213.1/32 via "198.18.214.$other" dev backend
        iptables -P FORWARD DROP
        for net in 198.18.210.2 "198.18.$src.2"; do
            iptables -A FORWARD -i "$down" -o backend -s "$net" -d 198.18.213.1 -p tcp --dport 54209:54210 -j ACCEPT
            iptables -A FORWARD -i backend -o "$down" -d "$net" -s 198.18.213.1 -p tcp --sport 54209:54210 -m conntrack --ctstate ESTABLISHED -j ACCEPT
        done
        echo 1 > /proc/sys/net/ipv4/ip_forward
    ' sh "$down" "$u" "$other" "$src"
}
start() {
    pre; baseline > "$d/before"
    nohup sh "$0" watchdog </dev/null > "$d/watch.log" 2>&1 & echo $! > "$d/watch.pid"
    trap 'rc=$?; if test "$rc" != 0; then clean; fi' EXIT
    for n in "$svc" "$wired" "$air"; do ip netns add "$n"; touch "$d/$n.owned"; done
    ip link add link eth0 name "$gwv" type vlan id 4087; touch "$d/$gwv.owned"; ip link set "$gwv" netns "$wired"
    ip link add link br-lan name "$gwa" type macvlan mode private; touch "$d/$gwa.owned"; ip link set "$gwa" netns "$air"
    for n in "$wired" "$air"; do s ip link add "$n" type veth peer name backend; s ip link set backend netns "$n"; s ip link set "$n" up; done
    s ip link set lo up; s ip addr add "$dst/32" dev lo
    s ip addr add 198.18.214.2/30 dev "$wired"; s ip addr add 198.18.214.6/30 dev "$air"
    # Within the isolated service namespace only: keep each TCP tuple and
    # send replies through the edge that last delivered that connection.
    s ip route add 198.18.211.2/32 via 198.18.214.1 dev "$wired"
    s ip route add 198.18.212.2/32 via 198.18.214.5 dev "$air"
    s ip route add 198.18.210.2/32 via 198.18.214.1 dev "$wired"
    s sh -c 'for i in all default wr3gw wr3air; do echo 0 > /proc/sys/net/ipv4/conf/$i/rp_filter; done'
    for spec in "$wired:1:201" "$air:5:202"; do
        IFS=:; set -- $spec; unset IFS
        s ip route add "198.18.214.$((($2 / 4) * 4))/30" dev "$1" table "$3"
        s ip route add 198.18.210.2/32 via "198.18.214.$2" dev "$1" table "$3"
        s ip rule add priority "$3" fwmark "$3" to 198.18.210.2/32 table "$3"
        s iptables -t mangle -A PREROUTING -i "$1" -p tcp -s 198.18.210.2 -d "$dst" --dport 54209:54210 -j CONNMARK --set-mark "$3"
        s iptables -t mangle -A OUTPUT -p tcp -s "$dst" -d 198.18.210.2 --sport 54209:54210 -m connmark --mark "$3" -j CONNMARK --restore-mark
        s ip route get 198.18.210.2 from "$dst" mark "$3" | grep -q "dev $1 "
        s tcpdump -p -l -tt -nn -S -i "$1" 'tcp port 54210' </dev/null > "$d/$1.frames" 2> "$d/$1.capture" &
    done
    edge "$wired" "$gwv" 1 2 211
    a ip link set "$gwa" address 02:ca:fe:73:90:38
    edge "$air" "$gwa" 5 6 212
    for addr in 198.18.210.2 198.18.212.2; do a ip neigh replace "$addr" lladdr 00:03:7f:12:1b:1b dev "$gwa" nud permanent; done
    a tcpdump -p -l -nn -i "$gwa" 'tcp dst port 54209' </dev/null > "$d/edge.packets" 2>"$d/edge.capture" &
    mkdir "$d/www"; echo 'camesh-wired-tcp-service-v1' > "$d/www/index.html"; chmod 755 "$d/www"; chmod 644 "$d/www/index.html"
    s uhttpd -f -p "$dst:54209" -h "$d/www" > "$d/http.log" 2>&1 </dev/null &
    sleep 1; s netstat -ltn | grep -q '198.18.213.1:54209'
    tcpdump -p -l -nn -i wmbh0 'src net 198.18.210.0/22 and tcp dst port 54209' </dev/null > "$d/air.packets" 2>"$d/air.capture" & echo $! > "$d/observer.pid"
    echo "READY $(upt)"
}
case $1 in
check) pre;;
start) start;;
watchdog) end=$((${2:-240} + $(cut -d. -f1 /proc/uptime))); while [ ! -f "$d/clean" ] && [ "$(cut -d. -f1 /proc/uptime)" -lt "$end" ]; do sleep 1; done; clean;;
flow) s "$d/stream" -listen -endpoint "$dst:54210" -count 420 >"$d/server.csv" 2>"$d/server.err" </dev/null & ;;
fault|recover)
    if [ "$1" = fault ]; then op=-I; else op=-D; fi
    echo "before_$1 $("$d/stream" -clock)"
    w iptables "$op" FORWARD -i "$gwv" -o backend -s 198.18.210.0/23 -d "$dst" -p tcp --dport 54209:54210 -j DROP
    w iptables "$op" FORWARD -i backend -o "$gwv" -d 198.18.210.0/23 -s "$dst" -p tcp --sport 54209:54210 -j DROP
    echo "after_$1 $("$d/stream" -clock)"
    echo "$1 $(upt)"
    ;;
stats) for n in "$wired" "$air"; do echo "$n"; ip netns exec "$n" iptables -nvxL FORWARD; done;;
stop) clean; echo "RESTORED $(upt)";;
esac
