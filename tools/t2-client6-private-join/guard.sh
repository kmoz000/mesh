#!/bin/sh
# Bounded replacement of daemon-owned 6 GHz STA by one private client role.
set -eu
umask 077
stage=/tmp/ca-client6-vif
old_if=wmbhsta0
new_if=csta6
old_mac=00:03:7f:12:1b:1b
native_mac=06:03:7f:12:1b:1b
ap=02:03:7f:12:dd:df
up() { awk '{print int($1)}' /proc/uptime; }
identity() {
    cat /proc/sys/kernel/random/boot_id
    sha256sum /etc/config/wmesh /etc/config/wireless /usr/sbin/wmeshd /etc/init.d/wmeshd
    cat /sys/class/net/eth0/address
    readlink /sys/class/net/wifi2/phy80211
}
wired() {
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
    ip route get 192.168.24.250 | grep -q ' dev eth0 src 192\.168\.24\.252 '
}
original() {
    [ "$(cat /sys/class/net/$old_if/address 2>/dev/null)" = "$old_mac" ] &&
    [ "$(basename "$(readlink /sys/class/net/$old_if/phy80211)")" = phy3 ] &&
    iw dev "$old_if" info | grep -Fq '(6595 MHz), width: 160 MHz' &&
    iw dev "$old_if" link | grep -Fq "Connected to $ap" &&
    ip -o -4 addr show dev "$old_if" | grep -Fq 'inet 10.98.98.2/30 ' &&
    ip route get 10.98.98.1 from 10.98.98.2 | grep -q " dev $old_if " &&
    ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1 >/dev/null
}
preflight() {
    [ "$(id -u)" = 0 ] && [ "$0" = "$stage/guard" ] &&
    [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] &&
    [ "$(stat -c '%u:%a' "$0")" = 0:700 ] &&
    [ ! -L "$stage" ] && [ ! -L "$0" ] &&
    wired && original && [ -n "$(pidof wmeshd)" ] &&
    [ ! -e /sys/class/net/$new_if ] &&
    ! ip -o -4 addr show | grep -Fq '198.18.96.2/30' &&
    [ "$(basename "$(readlink /sys/class/net/wifi2/phy80211)")" = phy3 ]
}
owned_private() {
    [ -r "$stage/new_ifindex" ] &&
    [ "$(cat /sys/class/net/$new_if/ifindex 2>/dev/null)" = "$(cat "$stage/new_ifindex")" ] &&
    [ "$(basename "$(readlink /sys/class/net/$new_if/phy80211)")" = phy3 ]
}
created_without_index() {
    [ -f "$stage/creation_intent" ] && [ ! -f "$stage/new_ifindex" ] &&
    [ -e /sys/class/net/$new_if ] &&
    [ "$(basename "$(readlink /sys/class/net/$new_if/phy80211)")" = phy3 ]
}
remove_private() {
    [ -e /sys/class/net/$new_if ] || return 0
    owned_private || created_without_index || return 2
    # Supplicant may already have dropped the interface on a failed join.
    wpa_cli -g /var/run/wpa_supplicantglobal interface_remove "$new_if" >/dev/null 2>&1 || :
    ip -o -4 addr show dev "$new_if" | grep -Fq 'inet 198.18.96.2/30 ' &&
        ip addr del 198.18.96.2/30 dev "$new_if" || :
    /usr/sbin/wlanconfig "$new_if" destroy >/dev/null 2>&1 || :
    [ ! -e /sys/class/net/$new_if ] || iw dev "$new_if" del || :
    [ ! -e /sys/class/net/$new_if ]
}
wait_original() {
    n=0
    while [ "$n" -lt "$1" ]; do
        original && [ -n "$(pidof wmeshd)" ] && return 0
        n=$((n+1)); sleep 1
    done
    return 1
}
restore() {
    (
    exec 9>"$stage/lock"; flock -x 9
    [ -f "$stage/active" ] || exit 0
    [ "$(identity)" = "$(cat "$stage/identity")" ] || exit 2
    wired || exit 2
    if [ -e "$stage/stop_intent" ]; then
        /etc/init.d/wmeshd stop >/dev/null 2>&1 || :
        remove_private || exit 3
        /etc/init.d/wmeshd start >/dev/null 2>&1 || :
        wait_original 45 || exit 3
    else
        original || exit 3
    fi
    : > "$stage/restored" || exit 3
    rm -f "$stage/active" || exit 3
    ) || return $?
    echo original_service_restored
}
case "${1:-}" in
check)
    preflight && echo preflight_ok
    ;;
arm)
    set -- ${SSH_CONNECTION:-}
    [ "$#" = 4 ] && [ "$1" = 192.168.24.250 ] && [ "$3" = 192.168.24.252 ] && [ "$4" = 22 ] || exit 2
    if [ -e "$stage/active" ] || ! preflight; then exit 2; fi
    identity > "$stage/identity"
    echo "$(cat /sys/class/net/$old_if/ifindex) $old_mac" > "$stage/original_station"
    echo "$(( $(up) + 210 ))" > "$stage/due"
    : > "$stage/active"
    nohup sh "$0" watch </dev/null >"$stage/watch.log" 2>&1 & watcher=$!
    n=0
    until [ -f "$stage/watch.ready" ] && [ "$(cat "$stage/watch.ready")" = "$watcher" ] && kill -0 "$watcher"; do
        n=$((n+1)); [ "$n" -lt 5 ] || exit 2; sleep 1
    done
    echo "armed watchdog=$watcher due=$(cat "$stage/due")"
    ;;
apply)
    set -- ${SSH_CONNECTION:-}
    [ "$#" = 4 ] && [ "$1" = 192.168.24.250 ] && [ "$3" = 192.168.24.252 ] && [ "$4" = 22 ] || exit 2
    if ! { [ -f "$stage/active" ] && [ ! -e "$stage/stop_intent" ] &&
        [ "$(identity)" = "$(cat "$stage/identity")" ] && preflight &&
        [ "$(up)" -lt "$(( $(cat "$stage/due") - 65 ))" ]; }; then exit 2; fi
    : > "$stage/stop_intent"
    /etc/init.d/wmeshd stop || { restore; exit 3; }
    n=0
    while [ -n "$(pidof wmeshd)" ] && [ "$n" -lt 8 ]; do n=$((n+1)); sleep 1; done
    [ -z "$(pidof wmeshd)" ] && wired || { restore; exit 3; }
    # procd stops the agent but normally leaves its VIF. Only the installed
    # backhaul CLI may de-adopt/delete that exact original station identity.
    if [ -e /sys/class/net/$old_if ]; then
        read -r expected_index expected_mac < "$stage/original_station"
        [ "$(cat /sys/class/net/$old_if/ifindex)" = "$expected_index" ] &&
        [ "$(cat /sys/class/net/$old_if/address)" = "$expected_mac" ] &&
        [ "$(basename "$(readlink /sys/class/net/$old_if/phy80211)")" = phy3 ] || { restore; exit 3; }
        /usr/sbin/wmeshd backhaul down -if "$old_if" || { restore; exit 3; }
    fi
    [ ! -e /sys/class/net/$old_if ] && wired || { restore; exit 3; }
    printf 'old_station_absent_uptime=%s\n' "$(up)"
    sleep 3
    [ ! -e /sys/class/net/$old_if ] && [ -z "$(pidof wmeshd)" ] && wired || { restore; exit 3; }
    # The driver may allocate either enrolled lab address. No Linux MAC
    # override is made; the firmware and netdev must independently agree.
    previous_vdev=$(dmesg -s 262144 | grep -F 'VDEV Create' | tail -1)
    previous_private_dev=$(dmesg -s 262144 | grep -F 'dev->name:csta6' | tail -1)
    : > "$stage/creation_intent"
    iw phy phy3 interface add "$new_if" type managed || { restore; exit 3; }
    cat /sys/class/net/$new_if/ifindex > "$stage/new_ifindex" || { restore; exit 3; }
    [ "$(cat "$stage/new_ifindex")" != "$(cut -d' ' -f1 "$stage/original_station")" ] || { restore; exit 3; }
    owned_private || { restore; exit 3; }
    # Require a new firmware VDEV receipt and a new csta6 device receipt;
    # a stale VDEV line or Linux-only MAC alias is insufficient.
    latest_vdev=$(dmesg -s 262144 | grep -F 'VDEV Create' | tail -1)
    latest_private_dev=$(dmesg -s 262144 | grep -F 'dev->name:csta6' | tail -1)
    [ "$latest_vdev" != "$previous_vdev" ] &&
        [ "$latest_private_dev" != "$previous_private_dev" ] || { restore; exit 3; }
    case "$latest_vdev" in
        *"VDEV Create $old_mac") fw_mac=$old_mac ;;
        *"VDEV Create $native_mac") fw_mac=$native_mac ;;
        *) restore; exit 3 ;;
    esac
    linux_mac=$(cat /sys/class/net/$new_if/address)
    [ "$fw_mac" = "$linux_mac" ] || { restore; exit 3; }
    printf 'ifindex=%s firmware_mac=%s linux_mac=%s vdev=%s device=%s\n' \
        "$(cat "$stage/new_ifindex")" "$fw_mac" "$linux_mac" "$latest_vdev" "$latest_private_dev" > "$stage/created_identity"
    printf 'created_identity=%s\n' "$(cat "$stage/created_identity")"
    [ ! -e /sys/class/net/$old_if ] && [ -z "$(pidof wmeshd)" ] || { restore; exit 3; }
    cfg80211tool "$new_if" get_wds | grep -q 'get_wds:0' || { restore; exit 3; }
    ip link set dev "$new_if" up || { restore; exit 3; }
    /tmp/ca-client6-vif/private-join join "$linux_mac" || { restore; exit 3; }
    [ "$(cat /sys/class/net/$new_if/address)" = "$linux_mac" ] && owned_private || { restore; exit 3; }
    ip addr add 198.18.96.2/30 dev "$new_if" || { restore; exit 3; }
    ip route get 198.18.96.1 from 198.18.96.2 | grep -q " dev $new_if " || { restore; exit 3; }
    echo "private_candidate_ready ifindex=$(cat "$stage/new_ifindex") mac=$linux_mac bssid=$ap source=198.18.96.2 due=$(cat "$stage/due")"
    ;;
watch)
    echo "$$" > "$stage/watch.ready"
    while [ -f "$stage/active" ] && [ "$(up)" -lt "$(cat "$stage/due")" ]; do sleep 1; done
    [ -f "$stage/active" ] || exit 0
    n=0; until restore; do n=$((n+1)); [ "$n" -lt 3 ] || exit 3; sleep 2; done
    ;;
restore) restore;;
*) exit 2;;
esac
