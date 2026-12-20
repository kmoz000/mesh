#!/bin/sh
# Relay LAN maintenance guard. It guards an external, separately reviewed
# operation; this script never calls ifdown, ifup, wifi, or changes UCI.
set -eu
set +x
umask 077

action=${1:-}
trial=${2:-}
case "$trial" in ''|*[!A-Za-z0-9_-]*) echo invalid_trial >&2; exit 2;; esac
[ "${#trial}" -le 32 ] || exit 2
router_root=${WMESH_LAN_TEST_ROOT:-}
case "$router_root" in ''|/*) ;; *) exit 2;; esac
state="$router_root/root/wmesh-netifd-$trial"
active="$router_root/root/wmesh-netifd.active"
pending="$router_root/root/wmesh-netifd.pending"
hook="$router_root/etc/init.d/wmesh-netifd-rollback"
bootlink="$router_root/etc/rc.d/S14wmesh-netifd-rollback"
network="$router_root/etc/config/network"
dhcp="$router_root/etc/config/dhcp"
daemon="$router_root/usr/sbin/wmeshd"
sys="$router_root/sys"
self=${WMESH_LAN_GUARD_SELF:-$0}
desired=192.168.200.2/24
old=192.168.200.1/24

fail() { echo "netifd_guard_error=$1" >&2; exit 1; }
hash() { sha256sum "$1" | awk '{print $1}'; }
event() { printf '%s\n' "$1" >> "$state/events"; }
owner() { [ -f "$1" ] && [ "$(cat "$1")" = "$trial" ]; }
lan_rows() { ip -o -4 addr show dev br-lan 2>/dev/null; }
lan_has() { lan_rows | grep -Fq "inet $1 "; }
lan_unique() {
    rows=$(lan_rows) || return 1
    [ "$(printf '%s\n' "$rows" | grep -c ' inet ' || :)" = 1 ] &&
    printf '%s\n' "$rows" | grep -Fq "inet $desired "
}
routes_ready() {
    ip -4 route get 10.98.98.1 from 10.98.98.2 2>/dev/null | grep -q 'dev wmbhsta0' &&
    ip -4 route get 10.255.255.38 from 10.255.255.39 2>/dev/null | grep -q 'dev wantastic0'
}
snapshot_ok() {
    [ "$(hash "$network")" = "$(cat "$state/network.sha256")" ] &&
    [ "$(hash "$dhcp")" = "$(cat "$state/dhcp.sha256")" ] &&
    [ "$(hash "$daemon")" = "$(cat "$state/daemon.sha256")" ] &&
    [ "$(uci -q get network.lan.ipaddr)" = 192.168.200.2 ]
}
baseline() {
    snapshot_ok && lan_unique && routes_ready &&
    [ "$(cat "$sys/class/net/eth0/carrier")" = 1 ] &&
    [ "$(cat "$sys/class/net/eth0/ifindex")" = "$(cat "$state/eth0.ifindex")" ] &&
    [ "$(cat "$sys/class/net/wmbhsta0/ifindex")" = "$(cat "$state/sta.ifindex")" ] &&
    [ "$(cat "$router_root/proc/sys/kernel/random/boot_id")" = "$(cat "$state/boot")" ]
}
cleanup() {
    rm -f "$active" "$pending" "$bootlink" "$hook" "$state/watch.ready"
    if [ -f "$state/watch.pid" ]; then
        pid=$(cat "$state/watch.pid")
        case "$pid" in ''|*[!0-9]*) ;; *) [ "$pid" = "$$" ] || kill "$pid" 2>/dev/null || :;; esac
    fi
    rm -f "$state/watch.pid"
}
start_watcher() {
    [ -f "$state/watch.pid" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null && return 0
    rm -f "$state/watch.pid" "$state/watch.ready"
    start-stop-daemon -S -b -m -p "$state/watch.pid" -x /bin/sh -- "$self" watch "$trial" \
        > "$state/watch.log" 2>&1 || return 1
    n=0
    until [ -f "$state/watch.ready" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null; do
        n=$((n+1)); [ "$n" -le 8 ] || return 1
        sleep 1
    done
}
begin_rollback() {
    owner "$active" && mv "$active" "$pending" || :
    owner "$pending" || return 0
    event rollback_pending
}
try_restore() (
    owner "$pending" || return 1
    mkdir "$state/restore.lock" 2>/dev/null || return 1
    trap 'rmdir "$state/restore.lock" 2>/dev/null || :' EXIT
    # The bridge can be absent while QSDK recreates VIFs. Keep the pending
    # record and boot hook, then retry; an absent interface is not terminal.
    [ -e "$sys/class/net/br-lan" ] || { event bridge_absent; return 1; }
    rows=$(lan_rows) || { event bridge_unreadable; return 1; }
    unexpected=$(printf '%s\n' "$rows" | awk -v old="$old" -v desired="$desired" \
        '$3 == "inet" && $4 != old && $4 != desired {print $4}')
    [ -z "$unexpected" ] || { event address_drift; return 1; }
    if lan_has "$old"; then
        ip -4 addr del "$old" dev br-lan || { event delete_old_failed; return 1; }
    fi
    # Deleting a primary same-prefix address can also delete secondary .2.
    if ! lan_has "$desired"; then
        ip -4 addr add "$desired" dev br-lan || { event add_desired_failed; return 1; }
    fi
    lan_unique || { event address_unverified; return 1; }
    snapshot_ok || { event config_drift; return 1; }
    routes_ready || { event route_unready; return 1; }
    : > "$state/restored"
    event restored
    cleanup
    return 0
)

case "$action" in
arm)
    [ -n "$router_root" ] || [ "$(id -u)" = 0 ] || fail root_required
    case "$self" in /*) ;; *) fail absolute_script_required;; esac
    seconds=${3:-}
    case "$seconds" in ''|*[!0-9]*) fail invalid_seconds;; esac
    [ "$seconds" -ge 30 ] && [ "$seconds" -le 180 ] || fail duration_bounds
    [ ! -e "$state" ] && [ ! -e "$active" ] && [ ! -e "$pending" ] &&
        [ ! -e "$bootlink" ] || fail existing_trial
    [ "$(uci -q get network.lan.ipaddr)" = 192.168.200.2 ] || fail uci_address
    [ -e "$sys/class/net/br-lan" ] && lan_unique && routes_ready || fail baseline_path
    mkdir -m 0700 "$state"
    hash "$network" > "$state/network.sha256"
    hash "$dhcp" > "$state/dhcp.sha256"
    hash "$daemon" > "$state/daemon.sha256"
    cat "$sys/class/net/eth0/ifindex" > "$state/eth0.ifindex"
    cat "$sys/class/net/wmbhsta0/ifindex" > "$state/sta.ifindex"
    cat "$router_root/proc/sys/kernel/random/boot_id" > "$state/boot"
    printf '%s\n' "$seconds" > "$state/seconds"
    printf '%s\n' "$trial" > "$active"
    printf '#!/bin/sh\nexec /bin/sh %s boot %s\n' "$self" "$trial" > "$hook"
    chmod 0700 "$hook"
    ln -s ../init.d/wmesh-netifd-rollback "$bootlink"
    if ! start_watcher; then begin_rollback; try_restore || :; fail watcher_start; fi
    printf 'guard_armed=%s seconds=%s\n' "$trial" "$seconds"
    ;;
watch)
    owner "$active" || owner "$pending" || exit 0
    : > "$state/watch.ready"
    n=0
    limit=$(cat "$state/seconds")
    while [ "$n" -lt "$limit" ]; do
        if owner "$active"; then
            baseline || { event invariant_failed; begin_rollback; }
        elif owner "$pending"; then
            try_restore && exit 0
        else
            exit 0
        fi
        n=$((n+1))
        sleep 1
    done
    if owner "$active"; then event deadline; begin_rollback; fi
    n=0
    while owner "$pending" && [ "$n" -lt 180 ]; do
        try_restore && exit 0
        n=$((n+1))
        sleep 1
    done
    owner "$pending" && event restore_deferred_to_boot || :
    ;;
rollback)
    owner "$active" || owner "$pending" || exit 0
    begin_rollback
    if try_restore; then echo "rollback=restored trial=$trial"; else echo "rollback=pending trial=$trial"; fi
    ;;
verify)
    owner "$active" || fail inactive
    baseline || fail invariant
    [ "$(ubus call network.interface.lan status | jsonfilter -e '@["ipv4-address"][0].address')" = 192.168.200.2 ] || fail netifd_address
    echo "guard_verified=$trial"
    ;;
commit)
    /bin/sh "$self" verify "$trial" || fail verify
    : > "$state/committed"
    cleanup
    echo "guard_committed=$trial"
    ;;
boot)
    owner "$active" || owner "$pending" || exit 0
    begin_rollback
    # A PID from the previous boot could have been reused by another service.
    rm -f "$state/watch.pid" "$state/watch.ready"
    start_watcher || { event boot_watcher_failed; exit 1; }
    echo "boot_rollback_pending=$trial"
    ;;
status)
    if owner "$active"; then phase=active
    elif owner "$pending"; then phase=pending
    elif [ -f "$state/restored" ]; then phase=restored
    elif [ -f "$state/committed" ]; then phase=committed
    else phase=absent; fi
    echo "phase=$phase trial=$trial"
    ;;
*) fail usage;;
esac
