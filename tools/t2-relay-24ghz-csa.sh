#!/bin/sh
# Temporary channel alignment on the T2 relay. The staging path selects the approved profile.
set -eu
umask 077
case "$0" in
/tmp/camesh-relay-24ghz-csa/guard)
    stock=ath0; stock_phy=phy0; sock=/var/run/hostapd-wifi0
    base=2462; target=2417; width=20; offset=0; mode=ht
    ;;
/tmp/camesh-relay-5ghz-csa/guard)
    stock=ath1; stock_phy=phy2; sock=/var/run/hostapd-wifi1
    base=5580; target=5745; width=80; offset=1; mode=vht
    ;;
*) exit 2;;
esac
dir=${0%/guard}
state=$dir/trial
center(){ echo "$(( $1 + offset * 30 ))"; }
stock_only(){
    [ "$width" = 80 ] || return 0
    # hostapd can report ENABLED on the restored DFS channel before driver CAC finishes.
    cfg80211tool "$stock" get_cac_state | grep -Eq 'get_cac_state:0$' || return 1
    for link in /sys/class/net/*/phy80211; do
        [ "$(basename "$(readlink "$link")")" = "$stock_phy" ] || continue
        name=$(basename "$(dirname "$link")")
        case "$name" in ath1|wifi1) ;; *) return 1;; esac
    done
}
hap(){ hostapd_cli -p "$sock" -i "$stock" "$@"; }
read_state(){ hap status; }
field(){ sed -n "s/^$1=//p"; }
uptime_s(){ awk '{print int($1)}' /proc/uptime; }
ident(){ cat /proc/sys/kernel/random/boot_id /sys/class/net/$stock/ifindex /sys/class/net/$stock/address; readlink /sys/class/net/$stock/phy80211; readlink /sys/class/net/$stock/master; sha256sum /etc/config/wireless; }
matches(){
    s=$(read_state) || return 1
    [ "$(printf '%s\n' "$s" | field state)" = ENABLED ] &&
    [ "$(printf '%s\n' "$s" | field freq)" = "$1" ] &&
    [ "$(printf '%s\n' "$s" | field secondary_channel)" = "$offset" ] &&
    [ "$(printf '%s\n' "$s" | field beacon_int)" = 100 ] &&
    [ "$(printf '%s\n' "$s" | field ieee80211n)" = 1 ] &&
    [ "$(printf '%s\n' "$s" | field ieee80211ax)" = 1 ] &&
    [ "$(printf '%s\n' "$s" | field ieee80211be)" = 1 ] &&
    [ "$(printf '%s\n' "$s" | field 'bssid\[0\]')" = "$(cat /sys/class/net/$stock/address)" ] &&
    iw dev "$stock" info | grep -Fq "($1 MHz), width: $width MHz, center1: $(center "$1") MHz"
}
vendor_idle(){
    [ "$width" = 80 ] || return 0
    table=$(wlanconfig "$stock" list sta) || return 1
    # QSDK can return an empty nl80211 station dump even when a VAP has peers.
    printf '%s\n' "$table" | awk 'NF { if (++rows != 1 || $1 != "ADDR" || $2 != "AID") bad=1 } END {exit (rows != 1 || bad)}'
}
idle(){
    vendor_idle &&
    [ "$(read_state | field 'num_sta\[0\]')" = 0 ] &&
    stations=$(hap all_sta) && [ -z "$stations" ] &&
    stations=$(iw dev "$stock" station dump) && [ -z "$stations" ]
}
fallback(){
    ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0' &&
    iw dev wmbhsta0 link | grep -q 'Connected to 02:03:7f:12:dd:df' &&
    ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1 >/dev/null
}
switch_to(){
    answer=$(hap chan_switch 5 "$1" "sec_channel_offset=$offset" "center_freq1=$(center "$1")" "bandwidth=$width" "$mode") || return 1
    [ "$answer" = OK ]
}
wait_at(){
    i=0
    until matches "$1"; do i=$((i+1)); [ "$i" -lt "${2:-8}" ] || return 1; sleep 1; done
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
        if ! matches "$base"; then switch_to "$base" && wait_at "$base" 95 || exit 1; fi
    fi
    matches "$base" && fallback || exit 1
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
    case "$seconds" in
        8|75) ;;
        125) marker=/tmp/camesh-split-wds-ap/front-service
             [ ! -L "${marker%/*}" ] && [ "$(stat -c '%u:%a' "${marker%/*}")" = 0:700 ] &&
             [ ! -L "$marker" ] && [ -f "$marker" ] && [ "$(stat -c '%u:%a' "$marker")" = 0:600 ] &&
             [ "$(cat "$marker")" = 1 ] && [ "$(wc -c <"$marker")" -eq 2 ] || exit 2;;
        *) exit 2;;
    esac
    [ "$(id -u)" = 0 ] && [ "$0" = "$dir/guard" ] || exit 2
    set -- ${SSH_CONNECTION:-}
    [ "$#" = 4 ] && [ "$1" = 192.168.24.250 ] && [ "$3" = 192.168.24.252 ] && [ "$4" = 22 ] || { echo ethernet_ssh_required; exit 2; }
    [ "$(stat -c '%u:%a' "$dir")" = 0:700 ] && [ "$(stat -c '%u:%a' "$0")" = 0:700 ] && [ ! -L "$dir" ] && [ ! -L "$0" ] || exit 2
    [ "$(basename "$(readlink /sys/class/net/$stock/phy80211)")" = "$stock_phy" ] &&
    [ "$(basename "$(readlink /sys/class/net/wmbhsta0/phy80211)")" = phy3 ] &&
    [ "$(basename "$(readlink /sys/class/net/$stock/master)")" = br-service ] || exit 2
    hap driver_flags | grep -qx AP_CSA || exit 2
    stock_only && matches "$base" && idle && fallback || { echo baseline_failed; exit 2; }
    mkdir -m 700 "$state" || exit 2
    ident > "$state/identity"
    due=$(( $(uptime_s) + seconds + 8 )); echo "$due" > "$state/deadline"
    nohup sh "$0" watch </dev/null >"$state/watch.log" 2>&1 &
    watcher=$!; i=0
    until [ -f "$state/ready" ] && [ "$(cat "$state/ready")" = "$watcher" ] && kill -0 "$watcher"; do i=$((i+1)); [ "$i" -lt 4 ] || exit 2; sleep 1; done
    echo "watchdog=$watcher deadline=$due"
    (
        exec 9>"$state/lock"; lock_for 3 || exit 1
        kill -0 "$watcher" && [ ! -e "$state/closing" ] && [ "$(uptime_s)" -lt "$((due - 5))" ] && [ "$(ident)" = "$(cat "$state/identity")" ] && stock_only && matches "$base" && idle && fallback || exit 1
        : > "$state/sent"
        switch_to "$target"
    ) || { echo switch_rejected; restore; exit 3; }
    if ! wait_at "$target"; then echo target_unverified; restore; exit 3; fi
    echo "aligned freq=$target width=$width"
    while [ "$(uptime_s)" -lt "$((due - 5))" ]; do
        if ! idle || ! fallback || ! matches "$target"; then echo predicate_changed; restore; exit 3; fi
        sleep 1
    done
    restore || exit 4
    echo "restored freq=$base width=$width"
    ;;
*) exit 2;;
esac
