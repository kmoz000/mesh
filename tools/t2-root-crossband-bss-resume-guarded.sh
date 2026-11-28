#!/bin/sh
# One-shot root-only BSS resume for the exact retained cross-band MLD VIFs.
# Never creates/deletes/downs netdevs or changes a stock AP.
set -eu
set +x
umask 077

action=${1:-status}; id=${2:-}
prior=/tmp/run/wmeshd-root-crossband-ap
dir=/tmp/run/wmeshd-root-crossband-resume
active=$dir/active; ready=$dir/ready; lock=$dir/stop.lock
global=/var/run/hostapd/global
boot=f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35
err() { echo "crossband_resume_error=$1" >&2; exit 1; }
mac() { cat "/sys/class/net/$1/address" 2>/dev/null; }
base() { basename "$(readlink "$1" 2>/dev/null)" 2>/dev/null; }
hash() { sha256sum "$1" 2>/dev/null | awk '{print $1}'; }
state() { hostapd_cli -p "/var/run/hostapd-$2" -i "$1" status 2>/dev/null | sed -n 's/^state=//p' | head -n 1; }
freq() { hostapd_cli -p "/var/run/hostapd-$2" -i "$1" status 2>/dev/null | sed -n 's/^freq=//p' | head -n 1; }
link() { iw dev "$1" info 2>/dev/null | grep -F "$2" >/dev/null; }
owned() {
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] &&
    [ "$(stat -c '%u:%a' "$prior")" = 0:700 ] &&
    [ -f "$prior/stopped" ] && [ ! -e "$prior/active" ] &&
    [ "$(hash "$prior/wmml1.conf")" = 37c063bb492292f531d29df80a55a435ec7942ad217da3821b26bef9eed62ebc ] &&
    [ "$(hash "$prior/wmml3.conf")" = 8f46401092c04fe5c3db9dd1231fa94f07dc85fd2f7363db9b0e98b620d69695 ] &&
    [ "$(hash /etc/wmeshd/backhaul.sae)" = d79cfcc2368a31d831d9954d751e6a76bf6c92152d89a1bc9320275850c60229 ] &&
    [ "$(stat -c '%u:%a' "$prior/wmml1.conf")" = 0:600 ] &&
    [ "$(stat -c '%u:%a' "$prior/wmml3.conf")" = 0:600 ] &&
    [ "$(mac wmmld0) $(mac wmml1) $(mac wmml3)" = '02:03:7f:12:dd:d0 0a:03:7f:12:41:41 02:03:7f:12:43:44' ] &&
    [ "$(cat /sys/class/net/wmmld0/ifindex)" = 37 ] &&
    [ "$(cat /sys/class/net/wmml1/ifindex)" = 42 ] &&
    [ "$(cat /sys/class/net/wmml3/ifindex)" = 39 ] &&
    [ "$(base /sys/class/net/wmmld0/master)" = br-lan ] &&
    [ "$(base /sys/class/net/wmml1/master)" = wmmld0 ] &&
    [ "$(base /sys/class/net/wmml3/master)" = wmmld0 ] &&
    [ "$(base /sys/class/net/wmml1/phy80211)" = phy2 ] &&
    [ "$(base /sys/class/net/wmml3/phy80211)" = phy4 ] &&
    [ "$(cat /sys/class/net/wifi1/mldphy_name)" = mld-phy0 ] &&
    [ "$(cat /sys/class/net/wifi3/mldphy_name)" = mld-phy0 ] &&
    ip -o link show wmml1 | grep -q 'state DOWN' &&
    ip -o link show wmml3 | grep -q 'state DOWN' &&
    link wmml1 'mld_addr 02:03:7f:12:dd:d0' &&
    link wmml1 'channel 149 (5745 MHz), width: 80 MHz' &&
    link wmml3 'channel 1 (5955 MHz), width: 160 MHz' &&
    [ -z "$(state wmml1 wifi1)" ] && [ -z "$(state wmml3 wifi3)" ]
}
service() {
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
    ip route show default | grep -q 'dev eth0' &&
    [ "$(state ath1 wifi1)" = ENABLED ] && [ "$(freq ath1 wifi1)" = 5745 ] &&
    [ "$(state wmbh1 wifi1)" = ENABLED ] && [ "$(freq wmbh1 wifi1)" = 5745 ] &&
    [ "$(state ath3 wifi3)" = ENABLED ] && [ "$(freq ath3 wifi3)" = 5955 ] &&
    [ "$(state wmbh0 wifi2)" = ENABLED ] && [ "$(freq wmbh0 wifi2)" = 6595 ] &&
    [ "$(hash /tmp/run/wmeshd-root-ap-wmbh1/hostapd.conf)" = 24ed26d2ba1ca57319ff45f08483b1825ff3cd44261d0fa2ffb60735fd977b15 ] &&
    [ "$(hash /tmp/run/wmeshd-root-ap/hostapd.conf)" = 9597e7f8864448d6751fed337a5b21e67b61b3a40378587dd383e1ff52942d10 ] &&
    ip -4 addr show dev br-lan | grep -q 'inet 10\.98\.98\.1/30 ' &&
    ping -c 1 -W 2 -I 10.98.98.1 10.98.98.2 >/dev/null 2>&1
}
remove() {
    wpa_cli -g "$global" raw REMOVE "$1" > "$dir/remove-$1.reply" 2>&1 || :
    n=0
    while [ "$n" -lt 5 ]; do
        [ -z "$(state "$1" "$2")" ] && return 0
        sleep 1; n=$((n+1))
    done
    return 1
}
stop() {
    [ -f "$active" ] || return 0
    [ "$(cat "$active")" = "$id" ] || return 2
    mkdir "$lock" 2>/dev/null || return 1
    trap 'rmdir "$lock" 2>/dev/null || :' EXIT HUP INT TERM
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$boot" ] || return 2
    [ "$(mac wmml1) $(mac wmml3)" = '0a:03:7f:12:41:41 02:03:7f:12:43:44' ] || return 2
    bad=0
    remove wmml3 wifi3 || bad=1
    remove wmml1 wifi1 || bad=1
    [ "$bad" -eq 0 ] || return 1
    : > "$dir/stopped"; rm -f "$active"
    echo 'stop_result=bsses_removed_netdevs_retained'
}
add() {
    wpa_cli -g "$global" raw ADD "bss_config=$1:$dir/$1.conf" > "$dir/add-$1.reply" 2>&1 || return 1
    [ "$(cat "$dir/add-$1.reply")" = OK ] || return 1
    n=0
    while [ "$n" -lt 20 ]; do
        [ "$(state "$1" "$2")" = ENABLED ] && return 0
        sleep 1; n=$((n+1))
    done
    return 1
}
case "$action" in
status) echo "active=$(cat "$active" 2>/dev/null || :)"; echo "wmml1=$(state wmml1 wifi1)"; echo "wmml3=$(state wmml3 wifi3)";;
stop) [ -n "$id" ] || id=$(cat "$active" 2>/dev/null || :); [ -n "$id" ] || err no_active; stop;;
watch)
    delay=${3:?}; [ -f "$active" ] && [ "$(cat "$active")" = "$id" ] || err no_active
    echo "$$" > "$ready"; sleep "$delay"
    [ -f "$active" ] || exit 0
    while ! sh "$0" stop "$id"; do sleep 2; done;;
start)
    [ "$(id -u)" = 0 ] || err root_required
    case "$id" in ''|*[!A-Za-z0-9_-]*) err invalid_id;; esac
    [ "$(uci -q get wmesh.global.role)" = root ] || err wrong_role
    set -- ${SSH_CONNECTION:-}
    [ "$#" -eq 4 ] && [ "$1" = 192.168.24.252 ] && [ "$3" = 192.168.24.250 ] && [ "$4" = 22 ] || err underlay_ssh_required
    [ ! -e "$dir" ] && [ ! -L "$dir" ] || err stale_trial
    [ -e "$global" ] || err hostapd_global_missing
    owned && service || err baseline_changed
    delay=${WATCHDOG_SECONDS:-90}
    case "$delay" in ''|*[!0-9]*) err invalid_delay;; esac
    [ "$delay" -ge 30 ] && [ "$delay" -le 180 ] || err invalid_delay
    if command -v setsid >/dev/null 2>&1; then detach=setsid
    elif command -v nohup >/dev/null 2>&1; then detach=nohup
    else err detach_missing; fi
    mkdir -m 0700 "$dir" || err mkdir
    armed=0
    trap 'rc=$?; trap - EXIT; if [ "$rc" -ne 0 ]; then if [ "$armed" -eq 1 ]; then sh "$0" stop "$id" || :; else rm -rf "$dir"; fi; fi' EXIT
    # Copy the exact failed config and add the HT40 secondary-channel offset.
    awk '/^eht_oper_chwidth=1$/ { print "ht_capab=[HT40+]" } { print }' "$prior/wmml1.conf" > "$dir/wmml1.conf"
    cp "$prior/wmml3.conf" "$dir/wmml3.conf"
    chmod 0600 "$dir/wmml1.conf" "$dir/wmml3.conf"
    [ "$(grep -c '^ht_capab=\[HT40+\]$' "$dir/wmml1.conf")" = 1 ] || err config_render
    printf '%s\n' "$id" > "$active"; armed=1
    $detach sh "$0" watch "$id" "$delay" > "$dir/watch.log" 2>&1 </dev/null &
    pid=$!; n=0
    while [ "$n" -lt 5 ]; do
        [ "$(cat "$ready" 2>/dev/null || :)" = "$pid" ] && break
        sleep 1; n=$((n+1))
    done
    [ "$(cat "$ready" 2>/dev/null || :)" = "$pid" ] && kill -0 "$pid" || err watchdog_failed
    owned && service || err pre_add_state_changed
    add wmml1 wifi1 || err link1_bss
    service || err post_link1_service_changed
    add wmml3 wifi3 || err link3_bss
    service || err post_link3_service_changed
    trap - EXIT
    echo 'result=both_bsses_enabled_association_unverified'
    echo "watchdog_pid=$pid trial_id=$id";;
*) err invalid_action;;
esac
