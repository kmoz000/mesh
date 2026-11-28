#!/bin/sh
# Trial-only relay cleanup and activation. The route handoff is disabled for
# this association-only trial so the platform fallback keeps its /30 address.
# Never delete the retained MLD parent; remove only the two trial links.
set -eu
set +x
umask 077

action=${1:-status}
id=${2:-}
dir=/tmp/run/wmeshd-relay-crossband-cleanup-v1
active=$dir/active
ready=$dir/ready
lock=$dir/cleanup.lock
daemon_guard=/root/t2-candidate12-rollback-guard.sh
global=/var/run/wpa_supplicantglobal
expected_boot=ca6c9a17-1b59-4e82-9844-dee69d2c5a70
err() { echo "crossband_cleanup_error=$1" >&2; exit 1; }
base() { readlink "$1" 2>/dev/null | sed 's@.*/@@'; }
field() { sed -n "s/^$1=//p" | head -n 1; }
fallback() {
    s=$(wpa_cli -i wmbhsta0 status 2>/dev/null) || return 1
    [ "$(printf '%s\n' "$s" | field wpa_state)" = COMPLETED ] &&
    [ "$(printf '%s\n' "$s" | field bssid)" = 02:03:7f:12:dd:df ] &&
    [ "$(printf '%s\n' "$s" | field freq)" = 6595 ] &&
    [ "$(ip -o -4 addr show | grep -c '10\.98\.98\.2/30' || :)" = 1 ] &&
    ip -o -4 addr show dev wmbhsta0 | grep -q '10\.98\.98\.2/30' &&
    ip route get 10.98.98.1 | grep -q 'dev wmbhsta0 src 10\.98\.98\.2' &&
    ping -c 1 -W 2 -I 10.98.98.2 10.98.98.1 >/dev/null 2>&1
}
baseline_config() {
    [ "$(uci -q get wmesh.global.backhaul_sta_if)" = wmbhsta0 ] &&
    [ "$(uci -q get wmesh.global.backhaul_radio)" = wifi2 ] &&
    [ "$(uci -q get wmesh.global.backhaul_freq)" = 6595 ] &&
    [ "$(uci -q get wmesh.global.backhaul_mlo_ssid)" = wmesh-mlo ] &&
    [ "$(uci -q get wmesh.global.backhaul_mlo_radios)" = wifi2,wifi3 ] &&
    [ "$(uci -q get wmesh.global.backhaul_mlo_freqs)" = 6595,5955 ] &&
    [ "$(uci -q get wmesh.global.backhaul_route_addr)" = 10.98.98.2/30 ] &&
    [ "$(uci -q get wmesh.global.backhaul_route_gw)" = 10.98.98.1 ] &&
    [ -z "$(uci -q changes wmesh)" ]
}
trial_config() {
    [ "$(uci -q get wmesh.global.backhaul_mlo_radios)" = wifi1,wifi3 ] &&
    [ "$(uci -q get wmesh.global.backhaul_mlo_freqs)" = 5745,5955 ] &&
    [ -z "$(uci -q get wmesh.global.backhaul_route_addr || :)" ] &&
    [ -z "$(uci -q changes wmesh)" ]
}
activate_abort() {
    cause=$1
    sh "$0" stop "$id" || :
    err "$cause"
}
watch_alive() {
    [ -f "$ready" ] || return 1
    watch_pid=$(cat "$ready" 2>/dev/null || :)
    case "$watch_pid" in ''|*[!0-9]*) return 1;; esac
    kill -0 "$watch_pid" 2>/dev/null
}
parent_owned() {
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$expected_boot" ] &&
    [ "$(cat /sys/class/net/wmbhmld0/ifindex)" = 34 ] &&
    [ "$(cat /sys/class/net/wmbhmld0/address)" = 00:03:7f:12:1b:1b ] &&
    [ "$(base /sys/class/net/wmbhmld0/phy80211)" = mld-phy0 ]
}
link_owned() {
    name=$1 phy=$2
    [ ! -e "/sys/class/net/$name" ] && return 0
    [ "$(base "/sys/class/net/$name/phy80211")" = "$phy" ] &&
    [ "$(base "/sys/class/net/$name/master")" = wmbhmld0 ] &&
    iw dev "$name" info | grep -Fq 'mld_addr 00:03:7f:12:1b:1b' &&
    [ -z "$(ip -o -4 addr show dev "$name")" ]
}
cleanup() {
    [ -f "$active" ] || return 0
    [ "$(cat "$active")" = "$id" ] || return 2
    mkdir "$lock" 2>/dev/null || return 1
    trap 'rmdir "$lock" 2>/dev/null || :' EXIT HUP INT TERM
    parent_owned && link_owned wmbhml0 phy2 && link_owned wmbhml1 phy4 || {
        : > "$dir/quarantined"; return 2;
    }
    # Stop the only writer before removing its owned vdevs. The parent's
    # netdev is deliberately retained; QSDK can crash if it is deleted.
    /etc/init.d/wmeshd stop || return 1
    links_ok=1
    for name in wmbhml0 wmbhml1; do
        [ -e "/sys/class/net/$name" ] || continue
        wpa_cli -g "$global" raw "INTERFACE_REMOVE $name" >/dev/null 2>&1 || :
        if [ -e "/sys/class/net/$name" ]; then
            iw dev "$name" del || links_ok=0
        fi
        [ ! -e "/sys/class/net/$name" ] || links_ok=0
    done
    # Restore the exact snapshot even if a link could not be removed; the
    # original daemon/config must return while independent eth0 is available.
    sh "$daemon_guard" rollback relay "$(cat "$dir/daemon-save")" || return 1
    [ "$links_ok" = 1 ] || { : > "$dir/quarantined"; return 1; }
    [ ! -e /sys/class/net/wmbhml0 ] && [ ! -e /sys/class/net/wmbhml1 ] &&
        fallback || return 1
    : > "$dir/restored"
    rm -f "$active"
    echo 'cleanup_result=links_removed_daemon_and_config_restored_fallback_verified'
}
case "$action" in
status)
    echo "active=$(cat "$active" 2>/dev/null || :)"
    echo "restored=$([ -f "$dir/restored" ] && echo yes || echo no)"
    echo "quarantined=$([ -f "$dir/quarantined" ] && echo yes || echo no)";;
stop)
    [ -n "$id" ] || id=$(cat "$active" 2>/dev/null || :)
    [ -n "$id" ] || err no_active
    cleanup;;
activate)
    [ -n "$id" ] && [ -f "$active" ] && [ "$(cat "$active")" = "$id" ] || err no_active
    watch_alive && [ ! -e "$dir/activated" ] || err watchdog_not_ready_or_already_activated
    [ -f "$dir/daemon-save" ] && [ -f "$(cat "$dir/daemon-save")/guard.ready" ] || err daemon_guard_missing
    parent_owned && fallback && baseline_config || err baseline_changed
    [ ! -e /sys/class/net/wmbhml0 ] && [ ! -e /sys/class/net/wmbhml1 ] || err links_already_exist
    uci -q set wmesh.global.backhaul_mlo_radios='wifi1,wifi3' || activate_abort uci_radios
    uci -q set wmesh.global.backhaul_mlo_freqs='5745,5955' || activate_abort uci_freqs
    uci -q delete wmesh.global.backhaul_route_addr || activate_abort uci_route
    uci -q commit wmesh || activate_abort uci_commit
    trial_config || activate_abort trial_config
    /etc/init.d/wmeshd restart || activate_abort daemon_restart
    # In this first association trial no address or route is handed to MLO.
    # A successful daemon join may leave trial link vdevs, but the fallback
    # address must stay unique and live throughout the window.
    fallback || activate_abort fallback_lost
    : > "$dir/activated"
    echo 'association_trial_active=yes route_handoff=disabled';;
watch)
    delay=${3:?}
    [ -f "$active" ] && [ "$(cat "$active")" = "$id" ] || err no_active
    echo "$$" > "$ready"
    sleep "$delay"
    while [ -f "$active" ]; do
        if sh "$0" stop "$id"; then exit 0; else rc=$?; fi
        [ "$rc" -ne 2 ] || exit 2
        sleep 2
    done;;
start)
    case "$0" in /*) :;; *) err absolute_path_required;; esac
    case "$id" in ''|*[!A-Za-z0-9_-]*) err invalid_id;; esac
    save=${3:?set candidate guard save directory}
    delay=${WATCHDOG_SECONDS:-120}
    case "$delay" in ''|*[!0-9]*) err invalid_delay;; esac
    [ "$delay" -ge 30 ] && [ "$delay" -le 150 ] || err invalid_delay
    [ ! -e "$dir" ] && [ ! -L "$dir" ] || err stale_trial
    [ "$(id -u)" = 0 ] && [ "$(uci -q get wmesh.global.role)" = relay ] || err wrong_role
    set -- ${SSH_CONNECTION:-}
    [ "$#" -eq 4 ] && [ "$1" = 192.168.24.250 ] &&
        [ "$3" = 192.168.24.252 ] && [ "$4" = 22 ] || err eth0_ssh_required
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
        ip route get 192.168.24.250 | grep -q 'dev eth0 src 192\.168\.24\.252' || err eth0_missing
    parent_owned && fallback && baseline_config || err fallback_parent_or_config_changed
    [ ! -e /sys/class/net/wmbhml0 ] && [ ! -e /sys/class/net/wmbhml1 ] || err links_already_exist
    [ -f "$save/snapshot.ready" ] && [ -f "$save/guard.ready" ] &&
        [ "$(cat "$save/role")" = relay ] &&
        [ "$(cat /etc/wmeshd-candidate12-rollback.active)" = "relay $save" ] || err daemon_guard_not_armed
    case "$save" in /root/wmeshd-candidate12-*) :;; *) err invalid_save_dir;; esac
    [ -S "$global" ] || err supplicant_global_missing
    if command -v setsid >/dev/null 2>&1; then detach=setsid
    elif command -v nohup >/dev/null 2>&1; then detach=nohup
    else err detach_missing; fi
    mkdir -m 0700 "$dir" || err mkdir
    printf '%s\n' "$save" > "$dir/daemon-save"
    printf '%s\n' "$id" > "$active"
    $detach sh "$0" watch "$id" "$delay" > "$dir/watch.log" 2>&1 </dev/null &
    pid=$!; n=0
    while [ "$n" -lt 5 ]; do
        [ "$(cat "$ready" 2>/dev/null || :)" = "$pid" ] && break
        sleep 1; n=$((n+1))
    done
    [ "$(cat "$ready" 2>/dev/null || :)" = "$pid" ] && kill -0 "$pid" || err watchdog_failed
    echo "cleanup_guard_armed_pid=$pid watchdog_seconds=$delay";;
*) err usage_start_stop_watch_status;;
esac
