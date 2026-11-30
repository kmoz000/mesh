#!/bin/sh
# T2 two-node DHCPv4 pool split. Changes only /etc/config/dhcp and dnsmasq.
# A local watchdog and early-boot hook restore the original file until commit.
set -eu
umask 077

action=${1:-}
id=${2:-}
case "$id" in ''|*[!A-Za-z0-9_-]*) echo invalid_id >&2; exit 2;; esac
[ "${#id}" -le 32 ] || exit 2
state=/root/wmesh-dhcp-$id
active=/etc/wmesh-dhcp.active
hook=/etc/init.d/wmesh-dhcp-rollback
bootlink=/etc/rc.d/S14wmesh-dhcp-rollback
config=/etc/config/dhcp
runtime=/var/etc/dnsmasq.conf.cfg01411c
fail() { echo "dhcp_guard_error=$*" >&2; exit 1; }
hash() { sha256sum "$1" | awk '{print $1}'; }
boot() { cat /proc/sys/kernel/random/boot_id; }
role() {
    if ip -o -4 addr show dev br-lan | grep -Fq 'inet 192.168.200.1/24 '; then echo root
    elif ip -o -4 addr show dev br-lan | grep -Fq 'inet 192.168.200.2/24 '; then echo relay
    else fail unexpected_lan; fi
}
values() {
    case "$1" in
        root) old_start=2; old_limit=250; new_start=3; new_limit=124; old_range=192.168.200.2,192.168.200.251; new_range=192.168.200.3,192.168.200.126;;
        relay) old_start=3; old_limit=249; new_start=127; new_limit=125; old_range=192.168.200.3,192.168.200.251; new_range=192.168.200.127,192.168.200.251;;
        *) fail unexpected_role;;
    esac
}
uci_matches() { [ "$(uci -q get dhcp.lan.start)" = "$1" ] && [ "$(uci -q get dhcp.lan.limit)" = "$2" ] && [ "$(uci -q get dhcp.lan.ignore)" = 0 ]; }
runtime_matches() { grep -Fq "dhcp-range=set:lan,$1,255.255.255.0,12h" "$runtime"; }
path_ok() {
    [ "$(boot)" = "$(cat "$state/boot")" ] &&
    [ "$(cat /sys/class/net/br-lan/ifindex)" = "$(cat "$state/bridge.ifindex")" ] &&
    { [ "$(cat "$state/backhaul.ifindex")" = none ] ||
      [ "$(cat /sys/class/net/wmbhsta0/ifindex 2>/dev/null)" = "$(cat "$state/backhaul.ifindex")" ]; } &&
    pidof dnsmasq >/dev/null &&
    ping -c 1 -W 1 10.98.98.1 >/dev/null 2>&1 &&
    ping -c 1 -W 1 10.98.98.2 >/dev/null 2>&1
}
preflight() {
    [ "$(id -u)" = 0 ] || fail root_required
    [ ! -e "$state" ] && [ ! -e "$active" ] && [ ! -e "$bootlink" ] || fail existing_trial
    [ ! -e /etc/wmesh-relay-lan.active ] && [ ! -e /etc/wmeshd-wired-client-v2.active ] || fail other_trial
    [ -f "$config" ] && [ -f "$runtime" ] && [ -x /etc/init.d/dnsmasq ] || fail missing_service
    r=$(role); values "$r"
    uci_matches "$old_start" "$old_limit" && runtime_matches "$old_range" || fail unexpected_pool
    [ -f /tmp/dhcp.leases ] || fail missing_lease_file
    if [ "$r" = root ]; then
        [ ! -s /tmp/dhcp.leases ] || fail root_has_lease
    else
        # The only known lease is the disposable client at .215, which remains in the relay pool.
        awk 'NF && ($3 != "192.168.200.215" || $2 != "66:40:d2:5f:33:5a") {exit 1}' /tmp/dhcp.leases || fail unexpected_relay_lease
    fi
    # Reject an active Wi-Fi client. Empty all_sta output is expected on both boxes.
    for sock in /var/run/hostapd-*/*; do
        [ -S "$sock" ] || continue
        name=${sock##*/}; case "$name" in ath*) ;; *) continue;; esac
        [ -z "$(hostapd_cli -p "${sock%/*}" -i "$name" all_sta 2>/dev/null)" ] || fail active_wifi_client
    done
    ping -c 1 -W 1 10.98.98.1 >/dev/null 2>&1 && ping -c 1 -W 1 10.98.98.2 >/dev/null 2>&1 || fail path_unhealthy
    echo "preflight=ok role=$r old=$old_range new=$new_range"
}
restore() {
    [ -f "$state/dhcp" ] || fail missing_snapshot
    [ "$(hash "$state/dhcp")" = "$(cat "$state/dhcp.sha256")" ] || fail corrupt_snapshot
    [ ! -f "$state/committed" ] || fail committed
    [ -f "$state/restored" ] && exit 0
    mkdir "$state/restore.lock" 2>/dev/null || fail restore_busy
    trap 'rmdir "$state/restore.lock" 2>/dev/null || :' EXIT
    cp -p "$state/dhcp" "$config"
    /etc/init.d/dnsmasq reload || fail restore_reload
    values "$(cat "$state/role")"
    uci_matches "$old_start" "$old_limit" && runtime_matches "$old_range" && [ "$(hash "$config")" = "$(cat "$state/dhcp.sha256")" ] || fail restore_verify
    : > "$state/restored"
    rm -f "$active" "$bootlink" "$hook"
    echo "restored=$id"
}
case "$action" in
preflight) preflight;;
start)
    [ "${WMESH_DHCP_APPLY:-}" = YES ] || fail apply_gate
    case "$0" in /*) ;; *) fail absolute_script_required;; esac
    seconds=${3:-}; case "$seconds" in ''|*[!0-9]*) fail invalid_seconds;; esac
    [ "$seconds" -ge 45 ] && [ "$seconds" -le 180 ] || fail invalid_duration
    preflight
    r=$(role); values "$r"
    mkdir -m 0700 "$state"
    cp -p "$config" "$state/dhcp"; hash "$state/dhcp" > "$state/dhcp.sha256"
    printf '%s\n' "$r" > "$state/role"; boot > "$state/boot"
    done=0
    trap '[ "$done" = 1 ] || /bin/sh "$0" restore "$id" >/dev/null 2>&1 || :' EXIT HUP INT TERM
    cat /sys/class/net/br-lan/ifindex > "$state/bridge.ifindex"
    if [ "$r" = relay ]; then cat /sys/class/net/wmbhsta0/ifindex > "$state/backhaul.ifindex"; else echo none > "$state/backhaul.ifindex"; fi
    printf '%s\n' "$seconds" > "$state/seconds"
    printf '%s\n' "$id" > "$active"
    printf '#!/bin/sh\nexec /bin/sh %s boot_restore %s\n' "$0" "$id" > "$hook"
    chmod 0700 "$hook"; ln -s ../init.d/wmesh-dhcp-rollback "$bootlink"
    start-stop-daemon -S -b -m -p "$state/watch.pid" -x /bin/sh -- "$0" watch "$id" > "$state/watch.log" 2>&1 || fail watchdog_start
    n=0; until [ -f "$state/watch.ready" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null; do
        n=$((n+1)); [ "$n" -le 8 ] || fail watchdog_not_ready; sleep 1
    done
    uci set dhcp.lan.start="$new_start"; uci set dhcp.lan.limit="$new_limit"; uci commit dhcp
    /etc/init.d/dnsmasq reload || fail reload_failed
    uci_matches "$new_start" "$new_limit" && runtime_matches "$new_range" && path_ok || fail apply_verify
    : > "$state/applied"; done=1; trap - EXIT HUP INT TERM
    echo "trial=$id role=$r range=$new_range seconds=$seconds"
    ;;
watch)
    : > "$state/watch.ready"
    start=$(awk '{print int($1)}' /proc/uptime); seconds=$(cat "$state/seconds")
    while [ "$(awk '{print int($1)}' /proc/uptime)" -lt "$((start+seconds))" ]; do
        [ -f "$state/restored" ] && exit 0
        [ -f "$state/committed" ] && exit 0
        if [ -f "$state/applied" ]; then
            values "$(cat "$state/role")"
            if ! uci_matches "$new_start" "$new_limit" || ! runtime_matches "$new_range" || ! path_ok; then
                echo 'watch_abort=drift' >> "$state/events"
                until /bin/sh "$0" restore "$id"; do [ -f "$state/committed" ] && exit 0; sleep 1; done; exit 0
            fi
        fi
        sleep 2
    done
    echo 'watch_abort=deadline' >> "$state/events"
    until /bin/sh "$0" restore "$id"; do [ -f "$state/committed" ] && exit 0; sleep 1; done
    ;;
check)
    [ -f "$state/applied" ] && [ ! -f "$state/restored" ] || fail trial_not_active
    values "$(cat "$state/role")"
    uci_matches "$new_start" "$new_limit" && runtime_matches "$new_range" && path_ok || fail trial_unhealthy
    echo "trial=healthy role=$(cat "$state/role") range=$new_range dnsmasq=$(pidof dnsmasq)"
    ;;
commit)
    [ -f "$state/applied" ] && [ ! -f "$state/restored" ] || fail trial_not_active
    values "$(cat "$state/role")"
    uci_matches "$new_start" "$new_limit" && runtime_matches "$new_range" && path_ok || fail trial_unhealthy
    : > "$state/committed"; rm -f "$active" "$bootlink" "$hook"
    echo "committed=$id role=$(cat "$state/role") range=$new_range"
    ;;
restore) restore;;
boot_restore)
    [ -f "$state/committed" ] && exit 0
    [ -f "$state/dhcp" ] || fail missing_snapshot
    [ "$(hash "$state/dhcp")" = "$(cat "$state/dhcp.sha256")" ] || fail corrupt_snapshot
    cp -p "$state/dhcp" "$config"
    /etc/init.d/dnsmasq reload || :
    values "$(cat "$state/role")"
    uci_matches "$old_start" "$old_limit" && [ "$(hash "$config")" = "$(cat "$state/dhcp.sha256")" ] || fail boot_restore_verify
    pidof dnsmasq >/dev/null && [ -f "$runtime" ] && runtime_matches "$old_range" || fail boot_runtime_pending
    : > "$state/restored"
    rm -f "$active" "$bootlink" "$hook"
    ;;
*) echo 'usage: guard {preflight|start|check|commit|restore|watch|boot_restore} id [seconds]' >&2; exit 2;;
esac
