#!/bin/sh
# Temporary ath0 channel alignment on these T2s, using only hostapd CSA.
set -eu
umask 077
dir=/tmp/camesh-relay-24ghz-csa
state=$dir/trial
sock=/var/run/hostapd-wifi0
hap(){ hostapd_cli -p "$sock" -i ath0 "$@"; }
read_state(){ hap status; }
field(){ sed -n "s/^$1=//p"; }
uptime_s(){ awk '{print int($1)}' /proc/uptime; }
ident(){ cat /proc/sys/kernel/random/boot_id /sys/class/net/ath0/ifindex /sys/class/net/ath0/address; readlink /sys/class/net/ath0/phy80211; readlink /sys/class/net/ath0/master; sha256sum /etc/config/wireless; }
matches(){
    s=$(read_state) || return 1
    [ "$(printf '%s\n' "$s" | field state)" = ENABLED ] &&
    [ "$(printf '%s\n' "$s" | field freq)" = "$1" ] &&
    [ "$(printf '%s\n' "$s" | field secondary_channel)" = 0 ] &&
    [ "$(printf '%s\n' "$s" | field beacon_int)" = 100 ] &&
    [ "$(printf '%s\n' "$s" | field ieee80211n)" = 1 ] &&
    [ "$(printf '%s\n' "$s" | field ieee80211ax)" = 1 ] &&
    [ "$(printf '%s\n' "$s" | field ieee80211be)" = 1 ] &&
    [ "$(printf '%s\n' "$s" | field 'bssid\[0\]')" = "$(cat /sys/class/net/ath0/address)" ] &&
    iw dev ath0 info | grep -Fq "($1 MHz), width: 20 MHz, center1: $1 MHz"
}
idle(){
    [ "$(read_state | field 'num_sta\[0\]')" = 0 ] &&
    stations=$(hap all_sta) && [ -z "$stations" ] &&
    stations=$(iw dev ath0 station dump) && [ -z "$stations" ]
}
fallback(){
    ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0' &&
    iw dev wmbhsta0 link | grep -q 'Connected to 02:03:7f:12:dd:df' &&
    ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1 >/dev/null
}
switch_to(){
    answer=$(hap chan_switch 5 "$1" sec_channel_offset=0 "center_freq1=$1" bandwidth=20 ht) || return 1
    [ "$answer" = OK ]
}
wait_at(){
    i=0
    until matches "$1"; do i=$((i+1)); [ "$i" -lt 8 ] || return 1; sleep 1; done
}
lock_for(){
    remaining=$1
    until flock -n 9; do remaining=$((remaining-1)); [ "$remaining" -gt 0 ] || return 1; sleep 1; done
}
restore(){
    (
    exec 9>"$state/lock"; lock_for 10 || exit 1
    [ "$(ident)" = "$(cat "$state/identity")" ] || exit 1
    : > "$state/closing"
    if [ -e "$state/sent" ]; then
        # Observe any in-flight CSA (five 100-TU beacons) before accepting the original channel.
        sleep 2
        if ! matches 2462; then switch_to 2462 && wait_at 2462 || exit 1; fi
    fi
    matches 2462 && fallback || exit 1
    : > "$state/restored"
    )
}
case "${1:-}" in
watch)
    [ -f "$state/deadline" ] || exit 2
    echo "$$" > "$state/ready"
    while [ "$(uptime_s)" -lt "$(cat "$state/deadline")" ] && [ ! -e "$state/restored" ]; do sleep 1; done
    [ ! -e "$state/restored" ] || exit 0
    # Only touch the same boot/ifindex/BSSID/config. Retain state on a failed restore.
    for attempt in 1 2 3 4; do restore && exit 0; sleep 1; done
    exit 1;;
start)
    seconds=${2:-8}
    case "$seconds" in 8|75) ;; *) exit 2;; esac
    [ "$(id -u)" = 0 ] && [ "$0" = "$dir/guard" ] || exit 2
    set -- ${SSH_CONNECTION:-}
    [ "$#" = 4 ] && [ "$1" = 192.168.24.250 ] && [ "$3" = 192.168.24.252 ] && [ "$4" = 22 ] || { echo ethernet_ssh_required; exit 2; }
    [ "$(stat -c '%u:%a' "$dir")" = 0:700 ] && [ "$(stat -c '%u:%a' "$0")" = 0:700 ] && [ ! -L "$dir" ] && [ ! -L "$0" ] || exit 2
    [ "$(basename "$(readlink /sys/class/net/ath0/phy80211)")" = phy0 ] &&
    [ "$(basename "$(readlink /sys/class/net/wmbhsta0/phy80211)")" = phy3 ] &&
    [ "$(basename "$(readlink /sys/class/net/ath0/master)")" = br-service ] || exit 2
    hap driver_flags | grep -qx AP_CSA || exit 2
    matches 2462 && idle && fallback || { echo baseline_failed; exit 2; }
    mkdir -m 700 "$state" || exit 2
    ident > "$state/identity"
    due=$(( $(uptime_s) + seconds + 8 )); echo "$due" > "$state/deadline"
    nohup sh "$0" watch </dev/null >"$state/watch.log" 2>&1 &
    watcher=$!; i=0
    until [ -f "$state/ready" ] && [ "$(cat "$state/ready")" = "$watcher" ] && kill -0 "$watcher"; do i=$((i+1)); [ "$i" -lt 4 ] || exit 2; sleep 1; done
    echo "watchdog=$watcher deadline=$due"
    (
        exec 9>"$state/lock"; lock_for 3 || exit 1
        kill -0 "$watcher" && [ ! -e "$state/closing" ] && [ "$(uptime_s)" -lt "$((due - 5))" ] && [ "$(ident)" = "$(cat "$state/identity")" ] && matches 2462 && idle && fallback || exit 1
        : > "$state/sent"
        switch_to 2417
    ) || { echo switch_rejected; restore; exit 3; }
    if ! wait_at 2417; then echo target_unverified; restore; exit 3; fi
    echo "aligned freq=2417 width=20"
    while [ "$(uptime_s)" -lt "$((due - 5))" ]; do
        if ! idle || ! fallback || ! matches 2417; then echo predicate_changed; restore; exit 3; fi
        sleep 1
    done
    restore || exit 4
    echo "restored freq=2462 width=20"
    ;;
*) exit 2;;
esac
