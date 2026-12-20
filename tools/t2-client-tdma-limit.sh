#!/bin/sh
# Change only the rate field of the T2 test radio and restore the exact tuple.
set -eu
umask 077
root=/tmp/camesh-5g-limit
dir=$root/trial
cfg=/sys/kernel/debug/tdma_radio/wifi1/cfg
base='1 0 30 64 0 1000'
trial='1 0 5000 64 0 1000'
up(){ cut -d. -f1 /proc/uptime; }
tuple(){
    awk -F: '
        /^tdma switch\[/  {s=$2+0;n++}
        /^group policy\[/ {p=$2+0;n++}
        /^limit speed\[/  {v=$2+0;n++}
        /^time slot\[/    {t=$2+0;n++}
        /^guard\[/        {g=$2+0;n++}
        /^time slot cnt\[/{c=$2+0;n++}
        END {if(n!=6)exit 1;print s,p,v,t,g,c}' "$cfg"
}
identity(){ cat /proc/sys/kernel/random/boot_id /sys/class/net/wifi1/ifindex /sys/class/net/wifi1/address; readlink /sys/class/net/wifi1/phy80211; sha256sum /etc/config/wireless; }
no_clients(){
    for iface in ath1 wmbh1 wmml1; do
        [ -d "/sys/class/net/$iface" ] || continue
        phy=$(readlink "/sys/class/net/$iface/phy80211") || return 1
        [ "${phy##*/}" = phy2 ] || continue
        stations=$(iw dev "$iface" station dump) && [ -z "$stations" ] || return 1
        table=$(wlanconfig "$iface" list sta) || return 1
        printf '%s\n' "$table" | awk 'NF{if(++n!=1||$1!="ADDR"||$2!="AID")bad=1}END{exit(n!=1||bad)}' || return 1
    done
}
guarded(){
    [ "$(identity)" = "$(cat "$dir/identity")" ] &&
    [ "$(uci -q get wireless.wifi1.tdma)" = "$base" ] &&
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
    ip route get "$(cat "$dir/wired_peer")" | grep -q ' dev eth0 ' &&
    no_clients
}
restore(){
    (
    exec 9>"$dir/lock"; flock -x 9
    [ "$(identity)" = "$(cat "$dir/identity")" ] || exit 1
    now=$(tuple)
    if [ "$now" = "$trial" ]; then printf '%s\n' "$base" > "$cfg" || :; fi
    [ "$(tuple)" = "$base" ] || { echo 'restore readback mismatch' >&2; exit 1; }
    : > "$dir/restored"
    )
}
case "${1:-}" in
start)
    [ "$0" = "$root/guard" ] && [ "$(stat -c '%u:%a' "$root")" = 0:700 ] && [ ! -L "$root" ] && [ "$(stat -c '%u:%a' "$0")" = 0:700 ] && [ ! -L "$0" ] || exit 2
    [ "$(basename "$(readlink /sys/class/net/wifi1/phy80211)")" = phy2 ] || exit 2
    case "$(ip -o -4 addr show dev eth0)" in
        *'192.168.24.250/'*) wired_peer=192.168.24.252;;
        *'192.168.24.252/'*) wired_peer=192.168.24.250;;
        *) exit 2;;
    esac
    [ -n "${SSH_CONNECTION:-}" ] && [ "$(tuple)" = "$base" ] && no_clients || exit 2
    mkdir -m 700 "$dir"
    identity > "$dir/identity"; echo "$wired_peer" > "$dir/wired_peer"
    due=$(( $(up) + 100 )); echo "$due" > "$dir/due"
    nohup sh "$0" watch </dev/null >"$dir/watch.log" 2>&1 & watcher=$!
    i=0; until [ -e "$dir/ready" ] && [ "$(cat "$dir/ready")" = "$watcher" ] && kill -0 "$watcher"; do i=$((i+1)); [ "$i" -lt 5 ] || exit 2; sleep 1; done
    (
        exec 9>"$dir/lock"; flock -x 9
        guarded && [ "$(tuple)" = "$base" ] && kill -0 "$watcher" && [ "$(up)" -lt "$((due - 5))" ] && [ ! -f "$dir/restored" ] || exit 2
        : > "$dir/attempted"
        printf '%s\n' "$trial" > "$cfg" || echo setter_reported_error
        current=$(tuple)
        printf 'readback=%s\n' "$current"
        [ "$current" = "$trial" ] || exit 3
        : > "$dir/applied"
    ) || { restore; exit 3; }
    echo "applied watchdog=$watcher deadline=$due";;
watch)
    echo "$$" > "$dir/ready"; due=$(cat "$dir/due")
    while [ "$(up)" -lt "$due" ] && [ ! -f "$dir/restored" ]; do
        if [ -e "$dir/applied" ]; then guarded && [ "$(tuple)" = "$trial" ] || break; fi
        sleep 1
    done
    for n in 1 2 3; do restore && exit 0; sleep 1; done; exit 1;;
restore) restore;;
*) exit 2;;
esac
