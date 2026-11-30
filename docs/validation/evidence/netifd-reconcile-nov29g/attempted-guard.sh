#!/bin/sh
# One-shot, router-local guard for reconciling the relay LAN's UCI and netifd
# state after its address-only migration. Never changes UCI or another port.
set -eu
set +x
umask 077

action=${1:-}
trial=${2:-}
case "$trial" in ''|*[!A-Za-z0-9_-]*) echo invalid_trial >&2; exit 2;; esac
base=/root/wmesh-lan-netifd-$trial
active=/root/wmesh-lan-netifd.active
self=/root/t2-relay-netifd-reconcile-guard.sh
expected_daemon=921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647

die() { echo "reconcile_error=$1" >&2; exit 1; }
boot() { cat /proc/sys/kernel/random/boot_id; }
netifd_addr() { ubus call network.interface.lan status | jsonfilter -e '@["ipv4-address"][0].address'; }
lan_addr() { ip -o -4 addr show dev br-lan | awk '$3 == "inet" {print $4}'; }
radio_route() { ip -4 route get 10.98.98.1 from 10.98.98.2; }
management_route() { ip -4 route get 10.255.255.38 from 10.255.255.39; }
invariant() {
    [ "$(boot)" = "$(cat "$base/boot")" ] &&
    [ "$(sha256sum /usr/sbin/wmeshd | awk '{print $1}')" = "$expected_daemon" ] &&
    [ "$(uci -q get network.lan.ipaddr)" = 192.168.200.2 ] &&
    [ "$(sha256sum /etc/config/network | awk '{print $1}')" = "$(cat "$base/network.sha256")" ] &&
    [ "$(sha256sum /etc/config/dhcp | awk '{print $1}')" = "$(cat "$base/dhcp.sha256")" ] &&
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
    [ "$(cat /sys/class/net/eth0/ifindex)" = "$(cat "$base/eth0.ifindex")" ] &&
    [ "$(cat /sys/class/net/wmbhsta0/ifindex)" = "$(cat "$base/sta.ifindex")" ] &&
    radio_route | grep -q 'dev wmbhsta0' &&
    management_route | grep -q 'dev wantastic0'
}
preflight() {
    [ ! -e "$active" ] && [ ! -e "$base" ] || die active_trial
    [ "$(uci -q get network.lan.ipaddr)" = 192.168.200.2 ] || die uci_address
    [ "$(lan_addr)" = 192.168.200.2/24 ] || die runtime_address
    [ "$(netifd_addr)" = 192.168.200.1 ] || die no_stale_state
    [ "$(uci -q get dhcp.lan.start)" = 3 ] &&
    [ "$(uci -q get dhcp.lan.limit)" = 249 ] || die dhcp_range
    [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || die management_carrier
    [ "$(cat /sys/class/net/eth5/carrier 2>/dev/null || :)" = 0 ] || die client_carrier
    [ "$(iw dev ath3 station dump | wc -l)" = 0 ] || die client_present
    radio_route | grep -q 'dev wmbhsta0' || die radio_route
    management_route | grep -q 'dev wantastic0' || die management_route
    [ "$(sha256sum /usr/sbin/wmeshd | awk '{print $1}')" = "$expected_daemon" ] || die daemon_hash
}
restore_runtime() {
    # The desired UCI and pre-trial runtime address is .2. If netifd leaves
    # an old .1 address behind, delete it before asserting the unique .2.
    ip -4 addr show dev br-lan | grep -q 'inet 192.168.200.1/24' &&
        ip -4 addr del 192.168.200.1/24 dev br-lan || :
    ip -4 addr show dev br-lan | grep -q 'inet 192.168.200.2/24' ||
        ip -4 addr add 192.168.200.2/24 dev br-lan
}
disarm() {
    rm -f "$active"
    if [ -f "$base/watch.pid" ]; then
        pid=$(cat "$base/watch.pid")
        case "$pid" in ''|*[!0-9]*) ;; *) [ "$pid" = "$$" ] || kill "$pid" 2>/dev/null || :;; esac
    fi
    rm -f "$base/watch.ready" "$base/watch.pid"
}
case "$action" in
start)
    preflight
    mkdir "$base"
    boot > "$base/boot"
    sha256sum /etc/config/network | awk '{print $1}' > "$base/network.sha256"
    sha256sum /etc/config/dhcp | awk '{print $1}' > "$base/dhcp.sha256"
    cat /sys/class/net/eth0/ifindex > "$base/eth0.ifindex"
    cat /sys/class/net/wmbhsta0/ifindex > "$base/sta.ifindex"
    ip -o -4 addr show > "$base/addresses.before"
    ip -4 route show > "$base/routes.before"
    ubus call network.interface.lan status > "$base/netifd.before"
    cp -p /etc/config/network "$base/network"
    cp -p /etc/config/dhcp "$base/dhcp"
    echo "$trial" > "$active"
    start-stop-daemon -S -b -m -p "$base/watch.pid" -x /bin/sh -- "$self" watch "$trial" > "$base/watch.log" 2>&1 || die watcher
    n=0
    until [ -f "$base/watch.ready" ] && kill -0 "$(cat "$base/watch.pid")" 2>/dev/null; do
        n=$((n+1)); [ "$n" -le 20 ] || die watcher_not_ready
        sleep 0.1
    done
    echo "trial_started=$trial deadline_seconds=90"
    ;;
watch)
    [ -f "$active" ] && [ "$(cat "$active")" = "$trial" ] || exit 0
    : > "$base/watch.ready"
    n=0
    while [ "$n" -lt 90 ]; do
        [ -f "$active" ] || exit 0
        invariant || { echo invariant_failed >> "$base/events"; "$self" rollback "$trial"; exit 0; }
        n=$((n+1))
        sleep 1
    done
    echo deadline >> "$base/events"
    "$self" rollback "$trial"
    ;;
apply)
    [ -f "$active" ] && [ "$(cat "$active")" = "$trial" ] || die inactive
    invariant || die baseline_drift
    ifdown lan
    ifup lan
    : > "$base/applied"
    echo "trial_applied=$trial"
    ;;
verify)
    [ -f "$active" ] && [ "$(cat "$active")" = "$trial" ] || die inactive
    [ -f "$base/applied" ] || die unapplied
    invariant || die invariant
    [ "$(lan_addr)" = 192.168.200.2/24 ] || die runtime_address
    [ "$(netifd_addr)" = 192.168.200.2 ] || die netifd_address
    ip -4 route show | cmp -s "$base/routes.before" || die route_drift
    [ "$(uci -q get dhcp.lan.ignore)" = 0 ] || die dhcp_disabled
    echo "trial_verified=$trial"
    ;;
commit)
    "$self" verify "$trial" || die verify
    : > "$base/committed"
    disarm
    echo "trial_committed=$trial"
    ;;
rollback)
    [ -f "$active" ] && [ "$(cat "$active")" = "$trial" ] || exit 0
    # Restore the only address this trial could perturb. No UCI or unrelated
    # interface changes are permitted by this guard.
    restore_runtime
    echo "rollback_runtime_address=$(lan_addr)" >> "$base/events"
    disarm
    ;;
status)
    printf 'boot=%s uci=%s runtime=%s netifd=%s radio=%s management=%s\n' "$(boot)" "$(uci -q get network.lan.ipaddr)" "$(lan_addr)" "$(netifd_addr)" "$(radio_route)" "$(management_route)"
    ;;
*) die usage;;
esac
