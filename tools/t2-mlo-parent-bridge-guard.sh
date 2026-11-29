#!/bin/sh
# Guarded, temporary bridge ownership of a retained MLD parent. Router-local.
set -eu
set +x
umask 077

if [ "${WMESH_MLO_BRIDGE_TEST:-}" = 1 ]; then
    state=$WMESH_MLO_BRIDGE_STATE; sys=$WMESH_MLO_BRIDGE_SYSROOT
    bootfile=$WMESH_MLO_BRIDGE_BOOTFILE; ip=$WMESH_MLO_BRIDGE_IP
else
    state=/etc/aiwifimesh/mlo-parent-bridge-trial
    sys=/sys/class/net
    bootfile=/proc/sys/kernel/random/boot_id
    ip=$(command -v ip || :)
fi
case "$state:$sys:$bootfile:$ip" in *'..'* ) exit 2;; esac

value() { cat "$1" 2>/dev/null || :; }
master() { [ -L "$sys/$1/master" ] || { printf '%s\n' none; return; }; basename "$(readlink "$sys/$1/master")"; }
valid_name() { case "$1" in ''|*[!a-zA-Z0-9_.-]* ) return 1;; esac; [ "${#1}" -le 15 ]; }
valid_index() { case "$1" in ''|*[!0-9]*|0) return 1;; esac; }
identity() {
    [ "$(value "$bootfile")" = "$boot" ] &&
    [ "$(value "$sys/$mld/ifindex")" = "$index" ] &&
    [ "$(value "$sys/$mld/address")" = "$mac" ] &&
    [ -d "$sys/$bridge" ]
}
load() {
    [ -d "$state" ] && [ ! -L "$state" ] || return 1
    boot=$(value "$state/boot"); mld=$(value "$state/mld")
    index=$(value "$state/index"); mac=$(value "$state/mac")
    bridge=$(value "$state/bridge"); deadline=$(value "$state/deadline")
    valid_name "$mld" && valid_name "$bridge" && valid_index "$index" &&
    case "$deadline" in ''|*[!0-9]*) false;; *) true;; esac
}
restore() {
    load || exit 2
    # A reboot discards the transient bridge membership. Do not mutate the
    # new boot, even if the same interface name has been reused.
    if [ "$(value "$bootfile")" != "$boot" ]; then
        rm -f "$state"/receipt.json "$state"/ready "$state"/watchdog.log "$state"/boot "$state"/mld "$state"/index "$state"/mac "$state"/bridge "$state"/deadline
        rmdir "$state"
        return
    fi
    identity || exit 3
    current=$(master "$mld")
    [ "$current" = "$bridge" ] || [ "$current" = none ] || exit 4
    if [ "$current" = "$bridge" ]; then
        "$ip" link set dev "$mld" nomaster || exit 5
        [ "$(master "$mld")" = none ] || exit 6
    fi
    rm -f "$state"/receipt.json "$state"/ready "$state"/watchdog.log "$state"/boot "$state"/mld "$state"/index "$state"/mac "$state"/bridge "$state"/deadline
    rmdir "$state"
}

case "${1:-}" in
start)
    [ "$#" -eq 8 ] || exit 2
    mld=$2; index=$3; mac=$4; bridge=$5; boot=$6; seconds=$7; probe=$8
    valid_name "$mld" && valid_name "$bridge" && valid_index "$index" || exit 2
    case "$mac" in [0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]) :;; *) exit 2;; esac
    case "$seconds" in ''|*[!0-9]*) exit 2;; esac
    [ "$seconds" -ge 5 ] && [ "$seconds" -le 180 ] || exit 2
    [ "${WMESH_MLO_BRIDGE_TEST:-}" = 1 ] || [ "$(id -u)" = 0 ] || exit 2
    [ -x "$ip" ] && [ -f "$probe" ] && [ -x "$probe" ] && [ ! -L "$probe" ] || exit 2
    if [ "${WMESH_MLO_BRIDGE_TEST:-}" != 1 ]; then [ "$(stat -c %u "$probe")" = 0 ] || exit 2; fi
    [ "$(master "$mld")" = none ] && identity && "$probe" || exit 3
    [ ! -e "$state" ] && mkdir -m 700 "$state" || exit 4
    deadline=$(($(date +%s) + seconds))
    printf '%s\n' "$boot" > "$state/boot"
    printf '%s\n' "$mld" > "$state/mld"
    printf '%s\n' "$index" > "$state/index"
    printf '%s\n' "$mac" > "$state/mac"
    printf '%s\n' "$bridge" > "$state/bridge"
    printf '%s\n' "$deadline" > "$state/deadline"
    nohup "$0" watchdog > "$state/watchdog.log" 2>&1 </dev/null &
    watcher=$!
    ready=0
    n=0
    while [ "$n" -lt 20 ]; do
        [ "$(value "$state/ready")" = "$watcher" ] && ready=1 && break
        kill -0 "$watcher" 2>/dev/null || break
        sleep 0.1; n=$((n + 1))
    done
    [ "$ready" = 1 ] || { restore || :; exit 5; }
    identity && [ "$(master "$mld")" = none ] && "$probe" || { restore || :; exit 3; }
    "$ip" link set dev "$mld" master "$bridge" || { restore || :; exit 5; }
    identity && [ "$(master "$mld")" = "$bridge" ] && "$probe" || { restore || :; exit 6; }
    printf '{"boot_id":"%s","mld_interface":"%s","mld_ifindex":%s,"mld_address":"%s","bridge":"%s","watchdog_pid":%s,"deadline_unix":%s}\n' \
        "$boot" "$mld" "$index" "$mac" "$bridge" "$watcher" "$deadline" > "$state/receipt.json"
    echo "$state/receipt.json"
    ;;
watchdog)
    load || exit 2
    printf '%s\n' "$$" > "$state/ready"
    while [ "$(date +%s)" -lt "$deadline" ] && [ -d "$state" ]; do sleep 1; done
    [ -d "$state" ] || exit 0
    while [ -d "$state" ]; do restore && exit 0; sleep 2; done
    ;;
stop|boot-restore)
    [ "$#" -eq 1 ] || exit 2
    [ -d "$state" ] || exit 0
    restore
    ;;
status)
    load && identity && [ "$(master "$mld")" = "$bridge" ] && [ -f "$state/receipt.json" ]
    ;;
*) exit 2;;
esac
