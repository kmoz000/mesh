#!/bin/sh
# Scoped Ethernet bridge port for the T2 native WDS fixture. Run inside its private AP stage.
set -eu
umask 077
here=$(pwd -P)
case "$here" in /tmp/camesh-roam-root.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$here")" = 0:700 ]
read -r br bmac < bridge
ap=$(sed -n 's/^NATIVE4 .* iface=\(ath[4-9]\) .*/\1/p' native.log)
[ -n "$ap" ]
port=$ap.sta1
vlan=eth0.4091
st=native-wired
up(){ cut -d. -f1 /proc/uptime; }
master(){ basename "$(readlink "/sys/class/net/$1/master" || :)"; }
guarded(){
    [ "$(cat "/sys/class/net/$br/ifindex")" = "$(cat bridge-index)" ] &&
    [ "$(cat "/sys/class/net/$br/address")" = "$bmac" ] &&
    [ "$(cat "/sys/class/net/$port/ifindex")" = "$(cat "$st/peer-index")" ] &&
    [ "$(master "$port")" = "$br" ] && [ "$(master "$ap")" = "$br" ] &&
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] && [ ! -L /sys/class/net/eth0/master ] &&
    ip -4 route get 192.168.24.252 from 192.168.24.250 | grep -q ' dev eth0 ' &&
    ip -4 route get 10.98.98.2 from 10.98.98.1 | grep -q ' dev br-lan '
}
owned(){
    [ "$(cat /sys/class/net/$vlan/address)" = "$(cat "$st/mac")" ] &&
    [ "$(cat /sys/class/net/$vlan/iflink)" = "$(cat /sys/class/net/eth0/ifindex)" ] &&
    { [ ! -f "$st/index" ] || [ "$(cat /sys/class/net/$vlan/ifindex)" = "$(cat "$st/index")" ]; } &&
    ip -d link show "$vlan" | grep -q 'vlan protocol 802.1Q id 4091 '
}
clean(){
    if [ -e "/sys/class/net/$vlan" ]; then
        owned || return 1
        ip link del dev "$vlan"
    fi
    [ ! -e "/sys/class/net/$vlan" ] || return 1
    # Restore isolated attributes only on the two recorded AP bridge ports.
    for n in "$ap" "$port"; do
        if [ -s "$st/$n.info" ] && [ -f "/sys/class/net/$n/brport/isolated" ]; then
            read -r idx isolated < "$st/$n.info"
            [ "$(cat "/sys/class/net/$n/ifindex")" = "$idx" ] && [ "$(master "$n")" = "$br" ] || return 1
            [ "$isolated" = 1 ] || bridge link set dev "$n" isolated off
        fi
    done
    : > "$st/restored"
}
lock(){ exec 9>"$st/lock"; flock -x 9; }
attach(){
    # Set isolated before enabling forwarding. Detached faults leave link carrier unchanged.
    ip link set dev "$vlan" master "$br" &&
    bridge link set dev "$vlan" isolated on &&
    [ "$(cat "/sys/class/net/$vlan/brport/isolated")" = 1 ]
}
case "${1:-}" in
start)
    [ -n "${SSH_CONNECTION:-}" ] && [ ! -e "$st" ] && [ ! -e "/sys/class/net/$vlan" ]
    ! grep -qE '\|[ ]*4091[ ]*\|' /proc/net/vlan/config || exit 2
    [ "$(ls "/sys/class/net/$br/brif" | xargs)" = "$ap $port" ]
    mkdir -m 700 "$st"
    cat "/sys/class/net/$port/ifindex" > "$st/peer-index"
    guarded
    ping -I 10.98.98.1 -c1 -W1 10.98.98.2 >/dev/null
    mac=$(cut -c1-8 /proc/sys/kernel/random/uuid | sed 's/^\(..\)\(..\)\(..\)\(..\)$/02:bf:\1:\2:\3:\4/')
    if ip -o link show | grep -Fq "$mac"; then exit 2; fi
    echo "$mac" > "$st/mac"
    echo "$(( $(up) + 145 ))" > "$st/deadline"
    nohup sh "$0" watch </dev/null > "$st/watch.log" 2>&1 &
    pid=$!
    i=0
    until [ -f "$st/ready" ] && [ "$(cat "$st/ready")" = "$pid" ] && kill -0 "$pid"; do
        i=$((i+1)); [ "$i" -le 3 ]; sleep 1
    done
    (
        lock
        guarded && [ ! -e "$st/restored" ] || exit 1
        for n in "$ap" "$port"; do
            echo "$(cat "/sys/class/net/$n/ifindex") $(cat "/sys/class/net/$n/brport/isolated")" > "$st/$n.info" || exit 1
            bridge link set dev "$n" isolated on || exit 1
        done
        ip link add link eth0 name "$vlan" address "$mac" type vlan id 4091 || exit 1
        cat "/sys/class/net/$vlan/ifindex" > "$st/index" || exit 1
        owned && attach && ip link set dev "$vlan" up || exit 1
        echo "ready vlan=$vlan index=$(cat "$st/index") wds=$port bridge=$br deadline=$(cat "$st/deadline")"
    ) || { sh "$0" cleanup; exit 1; };;
watch)
    echo "$$" > "$st/ready"
    while [ ! -e "$st/restored" ] && [ "$(up)" -lt "$(cat "$st/deadline")" ] && guarded; do sleep 1; done
    [ -e "$st/restored" ] || { lock; clean; };;
cleanup) lock; clean;;
capture)
    guarded && owned && [ ! -e "$st/restored" ]
    filter='host 198.18.88.3 and host 198.18.88.1 and (icmp or (tcp port 5201 and tcp[tcpflags] & tcp-syn != 0))'
    pids=""
    for n in "$vlan" "$port"; do
        [ "$(master "$n")" = "$br" ] && [ ! -e "$st/$n.syn" ]
        tcpdump -p -tt -n -e -s 100 -l -c 1800 -i "$n" "$filter" > "$st/$n.syn" 2>&1 &
        pids="$pids $!"
    done
    while [ ! -e "$st/restored" ] && [ "$(up)" -lt "$(cat "$st/deadline")" ]; do sleep 1; done
    for p in $pids; do
        if [ "$(readlink "/proc/$p/exe" || :)" = /usr/sbin/tcpdump ] &&
            [ "$(readlink "/proc/$p/cwd" || :)" = "$here" ]; then
            kill -INT "$p" 2>/dev/null || :
        fi
    done
    wait;;
cycle)
    count=${2:-10}
    case "$count" in 1|3|5|10) ;; *) exit 2;; esac
    [ "$(cat "$st/deadline")" -gt "$(( $(up) + count * 6 ))" ] && [ ! -e "$st/restored" ]
    mark(){
        echo "$1 $2 $(cut -d' ' -f1 /proc/uptime) $(cat /sys/class/net/eth0/carrier) $(cat /sys/class/net/$vlan/carrier) $(wc -l < "$st/$vlan.syn") $(wc -l < "$st/$port.syn")"
    }
    for n in "$vlan" "$port"; do [ -s "$st/$n.syn" ]; done
    i=1
    while [ "$i" -le "$count" ]; do
        for action in down up; do
            (
                lock; guarded && owned && [ ! -e "$st/restored" ] || exit 1
                if [ "$action" = down ]; then
                    [ "$(master "$vlan")" = "$br" ] && ip link set dev "$vlan" nomaster &&
                    [ ! -L "/sys/class/net/$vlan/master" ] || exit 1
                else
                    [ ! -L "/sys/class/net/$vlan/master" ] && attach || exit 1
                fi
                mark "$i" "$action"
            )
            if [ "$action" = down ]; then sleep 2; else sleep 3; fi
            mark "$i" "${action}_end"
        done
        i=$((i+1))
    done;;
*) exit 2;;
esac
