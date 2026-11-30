#!/bin/sh
# Scope dnsmasq to a network namespace whose only uplink is the owned fixture bridge.
set -eu
umask 077
here=$(pwd -P)
case "$here" in /tmp/camesh-roam-root.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$here")" = 0:700 ]
read -r br bmac < bridge
suffix=${br#crb}
ns=cdns$suffix
v=cdv$suffix
p=cdp$suffix
vm=02:ce:${bmac#*:*:}
pm=02:cd:${bmac#*:*:}
st=dhcp
is_ns(){ [ -e "/var/run/netns/$ns" ]; }
up(){ cut -d. -f1 /proc/uptime; }
clean(){
    exec 9>"$st/lock"; flock -x 9
    [ ! -e "$st/restored" ] || return 0
    if is_ns; then
        [ "$(stat -Lc '%d:%i' "/var/run/netns/$ns")" = "$(cat "$st/ns-id")" ] || return 1
        for process in $(ip netns pids "$ns"); do
            [ "$(readlink "/proc/$process/exe")" = /usr/sbin/dnsmasq ] &&
            [ "$(cat "$st/pid")" = "$process" ] || return 1
            kill "$process" 2>/dev/null || :
        done
    fi
    if [ -e "/sys/class/net/$v" ]; then
        [ "$(cat "/sys/class/net/$v/address")" = "$vm" ] || return 1
        [ ! -s "$st/v-index" ] || [ "$(cat "/sys/class/net/$v/ifindex")" = "$(cat "$st/v-index")" ] || return 1
        ip link del dev "$v"
    fi
    if is_ns; then ip netns del "$ns"; fi
    : > "$st/restored"
}
case "${1:-}" in
start)
    [ ! -e "$st" ] && [ ! -e "/sys/class/net/$v" ] && [ ! -e "/sys/class/net/$p" ] && ! is_ns
    [ "$(cat "/sys/class/net/$br/ifindex")" = "$(cat bridge-index)" ]
    [ "$(cat "/sys/class/net/$br/address")" = "$bmac" ]
    [ -e "/sys/class/net/$br/brif/eth0.4091" ] && [ -e "/sys/class/net/$br/brif/ath4.sta1" ]
    mkdir -m 700 "$st"
    echo "$(( $(up) + 135 ))" > "$st/deadline"
    nohup sh "$0" watch </dev/null > "$st/watch.log" 2>&1 &
    child=$!; i=0
    until [ -e "$st/ready" ] && [ "$(cat "$st/ready")" = "$child" ] && kill -0 "$child"; do i=$((i+1)); [ "$i" -le 3 ]; sleep 1; done
    trap 'clean' EXIT
    ip netns add "$ns"
    stat -Lc '%d:%i' "/var/run/netns/$ns" > "$st/ns-id"
    ip link add name "$v" address "$vm" type veth peer name "$p" address "$pm" netns "$ns"
    cat "/sys/class/net/$v/ifindex" > "$st/v-index"
    ip link set dev "$v" master "$br"
    ip link set dev "$v" up
    ip netns exec "$ns" ip link set lo up
    ip netns exec "$ns" ip addr add 198.18.88.4/29 dev "$p"
    ip netns exec "$ns" ip link set "$p" up
    ip netns exec "$ns" /usr/sbin/dnsmasq --conf-file=/dev/null --port=0 --bind-interfaces --interface="$p" \
        --except-interface=lo --no-resolv --no-hosts --dhcp-authoritative --log-dhcp --log-facility="$here/$st/events" \
        --dhcp-range=198.18.88.0,static,255.255.255.248,2m \
        --dhcp-host=02:ca:fe:88:00:03,198.18.88.3,2m --dhcp-ignore='tag:!known' \
        --dhcp-option=3,198.18.88.1 --pid-file="$here/$st/pid" --dhcp-leasefile="$here/$st/leases"
    pid=$(cat "$st/pid")
    [ "$(readlink "/proc/$pid/ns/net")" = "$(ip netns exec "$ns" readlink /proc/self/ns/net)" ]
    echo "DHCP_READY namespace=$ns server=198.18.88.4/29 bridge=$br veth=$v client=02:ca:fe:88:00:03 reserved=198.18.88.3"
    trap - EXIT;;
watch)
    echo "$$" > "$st/ready"
    while [ ! -e "$st/restored" ] && [ "$(up)" -lt "$(cat "$st/deadline")" ] && [ -e "/sys/class/net/$br" ]; do sleep 1; done
    [ -e "$st/restored" ] || clean;;
cleanup) clean;;
*) exit 2;;
esac
