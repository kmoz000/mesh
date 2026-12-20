#!/bin/sh
# Guarded, temporary bridge ownership of a retained MLD parent. Router-local.
set -eu
set +x
umask 077

if [ "${WMESH_MLO_BRIDGE_TEST:-}" = 1 ]; then
    state=$WMESH_MLO_BRIDGE_STATE; sys=$WMESH_MLO_BRIDGE_SYSROOT
    bootfile=$WMESH_MLO_BRIDGE_BOOTFILE; ip=$WMESH_MLO_BRIDGE_IP
    runner=$WMESH_MLO_BRIDGE_RUNNER
else
    state=/etc/aiwifimesh/mlo-parent-bridge-trial
    sys=/sys/class/net
    bootfile=/proc/sys/kernel/random/boot_id
    ip=$(command -v ip || :)
    runner=/usr/sbin/t2-mlo-bridge-runner
fi
case "$state:$sys:$bootfile:$ip:$runner" in *'..'* ) exit 2;; esac

value() { cat "$1" 2>/dev/null || :; }
uptime() {
    if [ "${WMESH_MLO_BRIDGE_TEST:-}" = 1 ]; then
        if [ -n "${WMESH_MLO_BRIDGE_TEST_UPTIMEFILE:-}" ]; then
            value "$WMESH_MLO_BRIDGE_TEST_UPTIMEFILE"
        else
            python3 -c 'import time; print(int(time.monotonic()))'
        fi
    else
        awk '{split($1,a,"."); print a[1]}' /proc/uptime
    fi
}
pid_start() {
    if [ "${WMESH_MLO_BRIDGE_TEST:-}" = 1 ]; then printf '%s\n' "$1"; return; fi
    [ -r "/proc/$1/stat" ] || return 1
    awk -F ') ' '{split($2,a," "); if (a[1] != "Z") print a[20]}' "/proc/$1/stat"
}
bounded() {
    "$runner" 2000 "$@"
}
lock_state() {
    exec 9> "$state/lock"
    flock -x 9
}
verify_install() {
    [ "$0" = /usr/sbin/t2-mlo-parent-bridge-guard ] || return 1
    manifest=/etc/aiwifimesh/mlo-parent-bridge-install.sha256
    [ -f "$manifest" ] && [ ! -L "$manifest" ] && [ "$(stat -c %u "$manifest")" = 0 ] &&
    [ "$(stat -c %a "$manifest")" = 600 ] && [ "$(wc -l < "$manifest")" -eq 3 ] || return 1
    for file in /usr/sbin/t2-mlo-parent-bridge-guard /usr/sbin/t2-mlo-bridge-runner /etc/init.d/mlo-parent-bridge-restore; do
        [ -f "$file" ] && [ ! -L "$file" ] && [ -x "$file" ] && [ "$(stat -c %u "$file")" = 0 ] || return 1
        grep -F "  $file" "$manifest" >/dev/null || return 1
    done
    sha256sum -c "$manifest" >/dev/null 2>&1
}
master() { [ -L "$sys/$1/master" ] || { printf '%s\n' none; return; }; basename "$(readlink "$sys/$1/master")"; }
valid_name() { case "$1" in ''|*[!a-zA-Z0-9_.-]* ) return 1;; esac; [ "${#1}" -le 15 ]; }
valid_index() { case "$1" in ''|*[!0-9]*|0) return 1;; esac; }
identity() {
    [ "$(value "$bootfile")" = "$boot" ] &&
    [ "$(value "$sys/$mld/ifindex")" = "$index" ] &&
    [ "$(value "$sys/$mld/address")" = "$mac" ] &&
    [ -d "$sys/$bridge" ] &&
    { [ -z "$bridge_index" ] || [ "$(value "$sys/$bridge/ifindex")" = "$bridge_index" ]; }
}
private_ports() {
    [ -n "$bridge_index" ] || return 0
    [ "$bridge" != br-lan ] && [ "$bridge" != "$mld" ] &&
    [ -d "$sys/$bridge/bridge" ] && [ -d "$sys/$bridge/brif" ] &&
    [ ! -L "$sys/$bridge/master" ] || return 1
    ports=$(ls -A "$sys/$bridge/brif") || return 1
    if [ "$(master "$mld")" = none ]; then [ -z "$ports" ]; else [ "$ports" = "$mld" ]; fi
}
load() {
    [ -d "$state" ] && [ ! -L "$state" ] || return 1
    boot=$(value "$state/boot"); mld=$(value "$state/mld")
    index=$(value "$state/index"); mac=$(value "$state/mac")
    bridge=$(value "$state/bridge"); bridge_index=$(value "$state/bridge_index"); deadline=$(value "$state/deadline_uptime")
    valid_name "$mld" && valid_name "$bridge" && valid_index "$index" &&
    case "$deadline" in ''|*[!0-9]*) false;; *) true;; esac
}
restore() {
    load || return 2
    # A reboot discards the transient bridge membership. Do not mutate the
    # new boot, even if the same interface name has been reused.
    if [ "$(value "$bootfile")" != "$boot" ]; then
        rm -f "$state"/receipt.json "$state"/ready1 "$state"/ready2 "$state"/watchdog1.log "$state"/watchdog2.log "$state"/boot "$state"/mld "$state"/index "$state"/mac "$state"/bridge "$state"/bridge_index "$state"/deadline_uptime "$state"/lock
        rmdir "$state"
        return
    fi
    identity || return 3
    current=$(master "$mld")
    [ "$current" = "$bridge" ] || [ "$current" = none ] || return 4
    if [ "$current" = "$bridge" ]; then
        bounded "$ip" link set dev "$mld" nomaster || return 5
        [ "$(master "$mld")" = none ] || return 6
    fi
    rm -f "$state"/receipt.json "$state"/ready1 "$state"/ready2 "$state"/watchdog1.log "$state"/watchdog2.log "$state"/boot "$state"/mld "$state"/index "$state"/mac "$state"/bridge "$state"/bridge_index "$state"/deadline_uptime "$state"/lock
    rmdir "$state"
}

case "${1:-}" in
start|start-private)
    bridge_index=
    if [ "$1" = start-private ]; then
        [ "$#" -eq 9 ] && valid_index "$9" || exit 2
        bridge_index=$9
    else
        [ "$#" -eq 8 ] || exit 2
    fi
    mld=$2; index=$3; mac=$4; bridge=$5; boot=$6; seconds=$7; probe=$8
    valid_name "$mld" && valid_name "$bridge" && valid_index "$index" || exit 2
    case "$mac" in [0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]) :;; *) exit 2;; esac
    case "$seconds" in ''|*[!0-9]*) exit 2;; esac
    [ "$seconds" -ge 5 ] && [ "$seconds" -le 180 ] || exit 2
    [ "${WMESH_MLO_BRIDGE_TEST:-}" = 1 ] || [ "$(id -u)" = 0 ] || exit 2
    [ -x "$ip" ] && [ -x "$runner" ] && command -v flock >/dev/null 2>&1 && [ -f "$probe" ] && [ -x "$probe" ] && [ ! -L "$probe" ] || exit 2
    if [ "${WMESH_MLO_BRIDGE_TEST:-}" != 1 ]; then [ "$(stat -c %u "$probe")" = 0 ] || exit 2; fi
    if [ "${WMESH_MLO_BRIDGE_TEST:-}" != 1 ]; then
        [ -x /etc/init.d/mlo-parent-bridge-restore ] && [ -L /etc/rc.d/S05mlo-parent-bridge-restore ] || exit 2
        hook=$(readlink /etc/rc.d/S05mlo-parent-bridge-restore)
        [ "$hook" = ../init.d/mlo-parent-bridge-restore ] || [ "$hook" = /etc/init.d/mlo-parent-bridge-restore ] || exit 2
        verify_install || exit 2
    fi
    [ "$(master "$mld")" = none ] && identity && private_ports && bounded "$probe" || exit 3
    [ ! -e "$state" ] && mkdir -m 700 "$state" || exit 4
    deadline=$(($(uptime) + seconds))
    printf '%s\n' "$boot" > "$state/boot"
    printf '%s\n' "$mld" > "$state/mld"
    printf '%s\n' "$index" > "$state/index"
    printf '%s\n' "$mac" > "$state/mac"
    printf '%s\n' "$bridge" > "$state/bridge"
    printf '%s\n' "$bridge_index" > "$state/bridge_index"
    printf '%s\n' "$deadline" > "$state/deadline_uptime"
    probe_hash=$(sha256sum < "$probe") || { restore || :; exit 3; }
    nohup "$0" watchdog 1 "$probe" "$probe_hash" > "$state/watchdog1.log" 2>&1 </dev/null &
    watcher=$!
    nohup "$0" watchdog 2 > "$state/watchdog2.log" 2>&1 </dev/null &
    backup=$!
    ready=0
    n=0
    while [ "$n" -lt 20 ]; do
        watcher_start=$(pid_start "$watcher" || :)
        backup_start=$(pid_start "$backup" || :)
        [ -n "$watcher_start" ] && [ -n "$backup_start" ] &&
        [ "$(value "$state/ready1")" = "$watcher:$watcher_start" ] &&
        [ "$(value "$state/ready2")" = "$backup:$backup_start" ] && ready=1 && break
        kill -0 "$watcher" 2>/dev/null && kill -0 "$backup" 2>/dev/null || break
        sleep 1; n=$((n + 1))
    done
    [ "$ready" = 1 ] || { restore || :; exit 5; }
    lock_state
    [ "$(uptime)" -lt "$deadline" ] && identity && private_ports && [ "$(master "$mld")" = none ] && bounded "$probe" || { restore || :; exit 3; }
    [ "$(uptime)" -lt "$deadline" ] && [ -d "$state" ] || { restore || :; exit 4; }
    bounded "$ip" link set dev "$mld" master "$bridge" || { restore || :; exit 5; }
    identity && private_ports && [ "$(master "$mld")" = "$bridge" ] && bounded "$probe" && [ "$(uptime)" -lt "$deadline" ] || { restore || :; exit 6; }
    printf '{"boot_id":"%s","mld_interface":"%s","mld_ifindex":%s,"mld_address":"%s","bridge":"%s","private_bridge_ifindex":%s,"watchdog_pid":%s,"watchdog_start_ticks":%s,"backup_watchdog_pid":%s,"backup_watchdog_start_ticks":%s,"deadline_uptime":%s}\n' \
        "$boot" "$mld" "$index" "$mac" "$bridge" "${bridge_index:-0}" "$watcher" "$watcher_start" "$backup" "$backup_start" "$deadline" > "$state/receipt.json"
    echo "$state/receipt.json"
    ;;
watchdog)
    case "${2:-}" in
        1) [ "$#" -eq 4 ] || exit 2;;
        2) [ "$#" -eq 2 ] || exit 2;;
        *) exit 2;;
    esac
    load || exit 2
    owner="$$:$(pid_start "$$")"
    printf '%s\n' "$owner" > "$state/ready$2"
    while [ "$(uptime)" -lt "$deadline" ]; do
        [ "$(value "$state/ready$2")" = "$owner" ] || exit 0
        if [ "$2" = 1 ] && [ -s "$state/receipt.json" ]; then
            [ -f "$3" ] && [ ! -L "$3" ] && [ "$(sha256sum < "$3")" = "$4" ] && private_ports && bounded "$3" || break
        fi
        sleep 1
    done
    while [ -d "$state" ]; do
        lock_state
        [ "$(value "$state/ready$2")" = "$owner" ] || exit 0
        if restore; then exit 0; fi
        flock -u 9
        sleep 2
    done
    ;;
stop|boot-restore)
    [ "$#" -eq 1 ] || exit 2
    [ -d "$state" ] || exit 0
    lock_state
    restore
    ;;
status)
    load && identity && private_ports && [ "$(master "$mld")" = "$bridge" ] && [ -f "$state/receipt.json" ]
    ;;
*) exit 2;;
esac
