#!/bin/sh
# Temporary, identity-bound RPS trial for the guarded csta6 client role only.
set -eu
umask 077
s=/tmp/ca-client6-rps
r=/tmp/ca-client6-vif
n=csta6
up() { awk '{print int($1)}' /proc/uptime; }
base() {
    cat /proc/sys/kernel/random/boot_id
    sha256sum /etc/config/wmesh /etc/config/wireless /usr/sbin/wmeshd
    cat /sys/class/net/eth0/address
}
wired() {
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
    ip route get 192.168.24.250 | grep -q ' dev eth0 src 192\.168\.24\.252 '
}
ssh_source() {
    set -- ${SSH_CONNECTION:-}
    [ "$#" = 4 ] && [ "$1" = 192.168.24.250 ] &&
    [ "$3" = 192.168.24.252 ] && [ "$4" = 22 ]
}
queue() { printf '/sys/class/net/%s/queues/rx-%s/%s' "$n" "$1" "$2"; }
owned() {
    [ -r "$s/ifindex" ] && [ -r "$s/mac" ] &&
    [ "$(cat /sys/class/net/$n/ifindex 2>/dev/null)" = "$(cat "$s/ifindex")" ] &&
    [ "$(cat /sys/class/net/$n/address 2>/dev/null)" = "$(cat "$s/mac")" ] &&
    [ "$(basename "$(readlink /sys/class/net/$n/phy80211)")" = phy3 ]
}
role() {
    [ -f "$r/active" ] && [ ! -e /sys/class/net/wmbhsta0 ] &&
    [ -z "$(pidof wmeshd)" ] && wired &&
    [ "$(cat /sys/class/net/$n/ifindex 2>/dev/null)" = "$(cat "$r/new_ifindex")" ] &&
    [ -r "$r/created_identity" ] &&
    grep -Fq "ifindex=$(cat "$r/new_ifindex") firmware_mac=$(cat /sys/class/net/$n/address) linux_mac=$(cat /sys/class/net/$n/address) " "$r/created_identity" &&
    iw dev "$n" link | grep -Fq 'Connected to 02:03:7f:12:dd:df' &&
    wpa_cli -i "$n" status | grep -q '^wpa_state=COMPLETED$' &&
    cfg80211tool "$n" get_wds | grep -q 'get_wds:0' &&
    ip -o -4 addr show dev "$n" | grep -Fq 'inet 198.18.96.2/30 ' &&
    ip route get 198.18.96.1 from 198.18.96.2 | grep -q " dev $n "
}
queues_zero() {
    [ "$(cat /sys/devices/system/cpu/online)" = 0-3 ] || return 1
    for i in 0 1 2 3; do
        [ "$(cat "$(queue "$i" rps_cpus)" 2>/dev/null)" = 0 ] || return 1
        [ "$(cat "$(queue "$i" rps_flow_cnt)" 2>/dev/null)" = 0 ] || return 1
    done
}
preflight() {
    [ "$(id -u)" = 0 ] && [ "$0" = "$s/guard" ] &&
    [ "$(stat -c '%u:%a' "$s")" = 0:700 ] &&
    [ "$(stat -c '%u:%a' "$0")" = 0:700 ] &&
    [ ! -L "$s" ] && [ ! -L "$0" ] &&
    role && queues_zero &&
    [ "$(( $(cat "$r/due") - $(up) ))" -ge 155 ]
}
restore() {
    (
        exec 9>"$s/lock"; flock -x 9
        [ -f "$s/active" ] || exit 0
        [ "$(base)" = "$(cat "$s/base")" ] && wired || exit 2
        if [ -e /sys/class/net/$n ]; then
            owned || exit 2
            for i in 0 1 2 3; do
                f=$(queue "$i" rps_cpus)
                [ -f "$f" ] || exit 2
                printf '0\n' > "$f" || :
                [ "$(cat "$f")" = 0 ] || exit 3
            done
        fi
        : > "$s/restored" || exit 3
        rm -f "$s/active" || exit 3
    ) || return $?
    echo rps_restored
}
case "${1:-}" in
check)
    preflight && echo preflight_ok
    ;;
arm)
    ssh_source || exit 2
    if [ -e "$s/active" ] || ! preflight; then exit 2; fi
    base > "$s/base"
    cat /sys/class/net/$n/ifindex > "$s/ifindex"
    cat /sys/class/net/$n/address > "$s/mac"
    echo "$(( $(up) + 145 ))" > "$s/due"
    : > "$s/active"
    nohup sh "$0" watch </dev/null >"$s/watch.log" 2>&1 & watcher=$!
    j=0
    until [ -f "$s/watch.ready" ] && [ "$(cat "$s/watch.ready")" = "$watcher" ] && kill -0 "$watcher"; do
        j=$((j+1)); [ "$j" -lt 5 ] || exit 2; sleep 1
    done
    echo "rps_armed ifindex=$(cat "$s/ifindex") due=$(cat "$s/due")"
    ;;
apply)
    ssh_source || exit 2
    if ! { [ -f "$s/active" ] && [ ! -e "$s/applied" ] &&
        [ "$(base)" = "$(cat "$s/base")" ] && owned && role && queues_zero &&
        [ "$(up)" -lt "$(( $(cat "$s/due") - 20 ))" ]; }; then exit 2; fi
    : > "$s/applied"
    for i in 0 1 2 3; do
        f=$(queue "$i" rps_cpus)
        printf 'b\n' > "$f" || :
        [ "$(cat "$f")" = b ] || { restore || :; exit 3; }
    done
    echo "rps_applied ifindex=$(cat "$s/ifindex") masks=b,b,b,b due=$(cat "$s/due")"
    ;;
watch)
    echo "$$" > "$s/watch.ready"
    while [ -f "$s/active" ] && [ "$(up)" -lt "$(cat "$s/due")" ]; do sleep 1; done
    [ -f "$s/active" ] || exit 0
    j=0; until restore; do j=$((j+1)); [ "$j" -lt 3 ] || exit 3; sleep 2; done
    ;;
restore) restore ;;
*) exit 2 ;;
esac
