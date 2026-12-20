#!/bin/sh
# Root side of the T2 isolated Ethernet and radio-encapsulated Manager trial.
set -eu
umask 077
root=/tmp/camesh-wired-root90
state=$root/state
names='eth0.4091 cag90 cab90'
up(){ cut -d. -f1 /proc/uptime; }
base_identity(){
    cat /proc/sys/kernel/random/boot_id /sys/class/net/eth0/ifindex /sys/class/net/br-lan/ifindex /sys/class/net/wmbh0/ifindex
    readlink /sys/class/net/wmbh0/master
    sha256sum /etc/config/wireless /etc/config/network
}
guarded(){
    [ "$(base_identity)" = "$(cat "$state/baseline")" ] &&
    [ ! -L /sys/class/net/eth0/master ] &&
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
    ip -4 route get 192.168.24.252 from 192.168.24.250 | grep -q ' dev eth0 ' &&
    ip -4 route get 10.98.98.2 from 10.98.98.1 | grep -q ' dev br-lan '
}
owned(){
    name=$1
    [ -e "/sys/class/net/$name" ] &&
    [ "$(cat "/sys/class/net/$name/address")" = "$(cat "$state/$name.mac")" ] &&
    { [ ! -f "$state/$name.index" ] || [ "$(cat "/sys/class/net/$name/ifindex")" = "$(cat "$state/$name.index")" ]; }
}
clean(){
    exec 9>"$state/lock"; flock -x 9
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(head -n 1 "$state/baseline")" ] || exit 1
    for name in $names; do
        [ -e "/sys/class/net/$name" ] || continue
        owned "$name" || exit 1
    done
    if [ -e /sys/class/net/cab90/bridge ]; then
        for p in /sys/class/net/cab90/brif/*; do
            [ -e "$p" ] || continue
            case "${p##*/}" in eth0.4091|cag90) ;; *) exit 1;; esac
        done
    fi
    for name in $names; do
        [ ! -e "/sys/class/net/$name" ] || ip link del dev "$name"
    done
    for name in $names; do [ ! -e "/sys/class/net/$name" ]; done
    : > "$state/restored"
}
isolate(){
    ip link set dev "$1" master cab90 || return 1
    bridge link set dev "$1" isolated on || return 1
    [ "$(cat "/sys/class/net/$1/brport/isolated")" = 1 ]
}
case "${1:-}" in
watch)
    echo "$$" > "$state/ready"
    until [ "$(up)" -ge "$(cat "$state/deadline")" ] || [ -e "$state/restored" ]; do
        if [ -e "$state/active" ]; then guarded || break; fi
        sleep 1
    done
    [ -e "$state/restored" ] || clean;;
start)
    seconds=${2:-180}
    case "$seconds" in 180|300) ;; *) exit 2;; esac
    [ "$0" = "$root/guard" ] && [ "$(stat -c '%u:%a' "$root")" = 0:700 ] && [ ! -L "$root" ] || exit 2
    [ "$(stat -c '%u:%a' "$0")" = 0:700 ] && [ ! -L "$0" ] || exit 2
    for name in $names; do [ ! -e "/sys/class/net/$name" ]; done
    [ ! -e "$state" ] && [ -n "${SSH_CONNECTION:-}" ] || exit 2
    ! grep -qE '\|[ ]*4091[ ]*\|' /proc/net/vlan/config || exit 2
    # Reject covering prefixes and host routes in any table before allocation.
    routes=$(ip -4 route show table all)
    printf '%s\n' "$routes" | awk '
        function addr(s,  v){split(s,v,"."); return ((v[1]*256+v[2])*256+v[3])*256+v[4]}
        BEGIN {want=addr("198.18.90.0")}
        {dst=$1; if(dst !~ /^[0-9]/)dst=$2; if(dst !~ /^[0-9.]+(\/[0-9]+)?$/)next;
         n=split(dst,v,"/"); bits=(n==2?v[2]:32); if(!bits)next;
         size=2^(32-bits); low=int(addr(v[1])/size)*size; if(low<=want+7 && want<low+size)hit=1}
        END {exit hit ? 1 : 0}' || exit 2
    mkdir -m 700 "$state"
    base_identity > "$state/baseline"; guarded
    ping -I 10.98.98.1 -c1 -W1 10.98.98.2 >/dev/null
    for name in $names; do
        mac=$(cut -c1-8 /proc/sys/kernel/random/uuid | sed 's/^\(..\)\(..\)\(..\)\(..\)$/02:bf:\1:\2:\3:\4/')
        if ip -o link | grep -Fq "$mac"; then exit 2; fi
        echo "$mac" > "$state/$name.mac"
    done
    echo "$(( $(up) + seconds ))" > "$state/deadline"
    nohup sh "$0" watch </dev/null >"$state/watch.log" 2>&1 &
    pid=$!; i=0
    until [ -e "$state/ready" ] && [ "$(cat "$state/ready")" = "$pid" ] && kill -0 "$pid"; do i=$((i+1)); [ "$i" -lt 4 ]; sleep 1; done
    (
        exec 9>"$state/lock"; flock -x 9 || exit 1
        guarded && [ ! -e "$state/restored" ] || exit 1
        ip link add name cab90 address "$(cat "$state/cab90.mac")" type bridge || exit 1
        cat /sys/class/net/cab90/ifindex > "$state/cab90.index" || exit 1
        ip link add link eth0 name eth0.4091 address "$(cat "$state/eth0.4091.mac")" type vlan id 4091 || exit 1
        cat /sys/class/net/eth0.4091/ifindex > "$state/eth0.4091.index" || exit 1
        ip link add name cag90 address "$(cat "$state/cag90.mac")" type gretap local 10.98.98.1 remote 10.98.98.2 dev br-lan ttl 1 || exit 1
        cat /sys/class/net/cag90/ifindex > "$state/cag90.index" || exit 1
        for n in $names; do owned "$n" && ip link set dev "$n" mtu 1400 || exit 1; done
        for n in eth0.4091 cag90; do isolate "$n" || exit 1; done
        for n in $names; do ip link set dev "$n" up || exit 1; done
        ip -4 addr add 198.18.90.1/29 dev cab90 || exit 1
        ip -4 route get 198.18.90.2 from 198.18.90.1 | grep -q ' dev cab90 ' || exit 1
        guarded || exit 1
        : > "$state/active"
    ) || { sh "$0" cleanup; exit 3; }
    echo "root endpoint $(cat "$state/cab90.mac") deadline=$(cat "$state/deadline") uptime=$(up)"
    ip -d link show dev cag90 | head -3
    ip -d link show dev eth0.4091 | head -3
    bridge link show master cab90;;
fault|return)
    exec 9>"$state/lock"; flock -x 9
    [ -e "$state/active" ] && [ ! -e "$state/restored" ] && guarded && owned cab90 && owned eth0.4091 || exit 2
    if [ "$1" = fault ]; then
        [ "$(basename "$(readlink /sys/class/net/eth0.4091/master)")" = cab90 ]
        ip link set dev eth0.4091 nomaster
        [ ! -L /sys/class/net/eth0.4091/master ]
    else
        [ ! -L /sys/class/net/eth0.4091/master ]
        isolate eth0.4091
    fi
    echo "$1 uptime=$(up) eth0_carrier=$(cat /sys/class/net/eth0/carrier) vlan_carrier=$(cat /sys/class/net/eth0.4091/carrier)";;
cleanup) clean;;
*) exit 2;;
esac
