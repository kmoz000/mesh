#!/bin/sh
# Exact-root, bounded ADD/REMOVE of retained MLO BSSes. No VIF creation or relay changes.
set -eu
set +x
umask 077

action=${1:-status}; id=${2:-}
guard=/root/t2-root-bss-only-guard.sh
dir=/tmp/run/wmeshd-root-bss-only
prior=/tmp/run/wmeshd-root-crossband-ap
active=$dir/active; ready=$dir/watch.ready; lock=$dir/stop.lock
global=/var/run/hostapd/global
boot=f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35
die() { echo "bss_only_error=$1" >&2; exit 1; }
base() { readlink "$1" 2>/dev/null | sed 's@.*/@@'; }
mac() { cat "/sys/class/net/$1/address" 2>/dev/null; }
idx() { cat "/sys/class/net/$1/ifindex" 2>/dev/null; }
state() { hostapd_cli -p "/var/run/hostapd-$2" -i "$1" status 2>/dev/null | sed -n 's/^state=//p' | head -1; }
freq() { hostapd_cli -p "/var/run/hostapd-$2" -i "$1" status 2>/dev/null | sed -n 's/^freq=//p' | head -1; }
hash() { sha256sum "$1" 2>/dev/null | awk '{print $1}'; }
identity_ok() {
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] &&
        [ "$(idx wmmld0)" = 37 ] && [ "$(mac wmmld0)" = 02:03:7f:12:dd:d0 ] &&
        [ "$(base /sys/class/net/wmmld0/phy80211)" = mld-phy0 ] &&
        [ "$(idx wmml1)" = 52 ] && [ "$(mac wmml1)" = 0a:03:7f:12:41:41 ] &&
        [ "$(base /sys/class/net/wmml1/phy80211)" = phy2 ] &&
        [ "$(base /sys/class/net/wmml1/master)" = wmmld0 ] &&
        [ "$(idx wmml3)" = 53 ] && [ "$(mac wmml3)" = 02:03:7f:12:43:44 ] &&
        [ "$(base /sys/class/net/wmml3/phy80211)" = phy4 ] &&
        [ "$(base /sys/class/net/wmml3/master)" = wmmld0 ]
}
inert_ok() {
    ip -o link show dev wmml1 | grep -q 'state DOWN' &&
        ip -o link show dev wmml3 | grep -q 'state DOWN' &&
        [ -z "$(ip -o -4 addr show dev wmml1)" ] &&
        [ -z "$(ip -o -4 addr show dev wmml3)" ] &&
        [ -z "$(state wmml1 wifi1)" ] && [ -z "$(state wmml3 wifi3)" ]
}
service_ok() {
    [ "$(cat /sys/class/net/eth0/carrier 2>/dev/null)" = 1 ] &&
        ip route show default | grep -q 'dev eth0' &&
        [ "$(state wmbh0 wifi2)" = ENABLED ] && [ "$(freq wmbh0 wifi2)" = 6595 ] &&
        [ "$(mac wmbh0)" = 02:03:7f:12:dd:df ] &&
        [ "$(base /sys/class/net/wmbh0/master)" = br-lan ] &&
        [ "$(state wmbh1 wifi1)" = ENABLED ] && [ "$(freq wmbh1 wifi1)" = 5745 ] &&
        [ "$(state ath1 wifi1)" = ENABLED ] && [ "$(freq ath1 wifi1)" = 5745 ] &&
        [ "$(state ath3 wifi3)" = ENABLED ] && [ "$(freq ath3 wifi3)" = 5955 ] &&
        [ "$(hash /tmp/run/wmeshd-root-ap-wmbh1/hostapd.conf)" = 24ed26d2ba1ca57319ff45f08483b1825ff3cd44261d0fa2ffb60735fd977b15 ] &&
        [ "$(hash /tmp/run/wmeshd-root-ap/hostapd.conf)" = 9597e7f8864448d6751fed337a5b21e67b61b3a40378587dd383e1ff52942d10 ] &&
        ip -4 addr show dev br-lan | grep -q 'inet 10\.98\.98\.1/30 ' &&
        ping -c 1 -W 2 -I 10.98.98.1 10.98.98.2 >/dev/null 2>&1
}
config_ok() {
    [ "$(hash "$prior/wmml1.conf")" = 37c063bb492292f531d29df80a55a435ec7942ad217da3821b26bef9eed62ebc ] &&
        [ "$(hash "$prior/wmml3.conf")" = 8f46401092c04fe5c3db9dd1231fa94f07dc85fd2f7363db9b0e98b620d69695 ]
}
remove_bss() {
    name=$1; radio=$2
    wpa_cli -g "$global" raw REMOVE "$name" > "$dir/remove-$name.reply" 2>&1 || :
    n=0
    while [ "$n" -lt 4 ]; do
        [ -z "$(state "$name" "$radio")" ] && return 0
        sleep 1; n=$((n+1))
    done
    return 1
}
stop_trial() {
    [ -f "$active" ] || return 0
    [ "$(cat "$active")" = "$id" ] || return 2
    mkdir "$lock" 2>/dev/null || return 1
    trap 'rmdir "$lock" 2>/dev/null || :' EXIT HUP INT TERM
    identity_ok || { : > "$dir/quarantined"; return 2; }
    current=$(base /sys/class/net/wmmld0/master)
    case "$current" in br-lan) [ -f "$dir/attached" ] || { : > "$dir/quarantined"; return 2; };; '') :;; *) : > "$dir/quarantined"; return 2;; esac
    bad=0
    remove_bss wmml3 wifi3 || bad=1
    remove_bss wmml1 wifi1 || bad=1
    if [ "$current" = br-lan ]; then ip link set wmmld0 nomaster || bad=1; fi
    [ "$bad" -eq 0 ] || return 1
    [ -z "$(base /sys/class/net/wmmld0/master)" ] && inert_ok && service_ok || return 1
    : > "$dir/stopped"; rm -f "$active"
    echo 'bss_only_stop=restored'
}
add_bss() {
    name=$1; radio=$2
    wpa_cli -g "$global" raw ADD "bss_config=$name:$dir/$name.conf" > "$dir/add-$name.reply" 2>&1 || return 1
    [ "$(cat "$dir/add-$name.reply")" = OK ] || return 1
    n=0
    while [ "$n" -lt 8 ]; do
        [ "$(state "$name" "$radio")" = ENABLED ] && return 0
        sleep 1; n=$((n+1))
    done
    return 1
}
case "$action" in
status) echo "active=$(cat "$active" 2>/dev/null || :)"; echo "parent_master=$(base /sys/class/net/wmmld0/master)"; echo "wmml1=$(state wmml1 wifi1)"; echo "wmml3=$(state wmml3 wifi3)";;
stop) [ -n "$id" ] || id=$(cat "$active" 2>/dev/null || :); [ -n "$id" ] || die no_active; stop_trial;;
watch)
    delay=${3:?}; [ -f "$active" ] && [ "$(cat "$active")" = "$id" ] || die no_active
    echo "$$" > "$ready"; sleep "$delay"
    while [ -f "$active" ]; do
        if sh "$guard" stop "$id"; then exit 0; else rc=$?; fi
        [ "$rc" -ne 2 ] || exit 2
        sleep 2
    done;;
start)
    [ "$0" = "$guard" ] || die exact_staged_path_required
    [ "$(id -u)" = 0 ] && [ "$(uci -q get wmesh.global.role)" = root ] || die root_role_required
    case "$id" in ''|*[!A-Za-z0-9_-]*) die invalid_id;; esac
    set -- ${SSH_CONNECTION:-}
    [ "$#" -eq 4 ] && [ "$1" = 192.168.24.252 ] && [ "$3" = 192.168.24.250 ] && [ "$4" = 22 ] || die relay_eth0_ssh_required
    [ ! -e "$dir" ] && [ ! -L "$dir" ] || die stale_trial
    [ -e "$global" ] && config_ok && [ -z "$(base /sys/class/net/wmmld0/master)" ] && identity_ok && inert_ok && service_ok || die baseline_changed
    delay=${WATCHDOG_SECONDS:-45}
    case "$delay" in ''|*[!0-9]*) die invalid_delay;; esac
    [ "$delay" -ge 30 ] && [ "$delay" -le 60 ] || die invalid_delay
    if command -v setsid >/dev/null 2>&1; then detach=setsid
    elif command -v nohup >/dev/null 2>&1; then detach=nohup
    else die no_detach_tool; fi
    mkdir -m 0700 "$dir" || die mkdir_failed
    awk '/^eht_oper_chwidth=1$/ { print "ht_capab=[HT40+]" } { print }' "$prior/wmml1.conf" > "$dir/wmml1.conf"
    cp "$prior/wmml3.conf" "$dir/wmml3.conf"
    chmod 0600 "$dir/wmml1.conf" "$dir/wmml3.conf"
    [ "$(grep -c '^ht_capab=\[HT40+\]$' "$dir/wmml1.conf")" = 1 ] || die config_render_failed
    printf '%s\n' "$id" > "$active"
    $detach sh "$guard" watch "$id" "$delay" > "$dir/watch.log" 2>&1 </dev/null &
    pid=$!; n=0
    while [ "$n" -lt 5 ]; do
        [ "$(cat "$ready" 2>/dev/null || :)" = "$pid" ] && break
        sleep 1; n=$((n+1))
    done
    [ "$(cat "$ready" 2>/dev/null || :)" = "$pid" ] && kill -0 "$pid" || die watchdog_not_ready
    : > "$dir/attached"
    ip link set wmmld0 master br-lan || { sh "$guard" stop "$id" || :; die attach_failed; }
    [ "$(base /sys/class/net/wmmld0/master)" = br-lan ] && identity_ok && inert_ok && service_ok || { sh "$guard" stop "$id" || :; die post_attach_failed; }
    add_bss wmml1 wifi1 || { sh "$guard" stop "$id" || :; die link1_add_failed; }
    service_ok || { sh "$guard" stop "$id" || :; die link1_service_failed; }
    add_bss wmml3 wifi3 || { sh "$guard" stop "$id" || :; die link3_add_failed; }
    service_ok && [ -f "$active" ] && [ "$(base /sys/class/net/wmmld0/master)" = br-lan ] || { sh "$guard" stop "$id" || :; die post_add_failed; }
    echo "bss_only_start=enabled watchdog_pid=$pid trial_id=$id";;
*) die invalid_action;;
esac
