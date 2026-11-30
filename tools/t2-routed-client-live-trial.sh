#!/bin/sh
# Disposable T2 routed-client L3 trial. Never writes UCI, bridge, radio or daemon.
# Copy to /tmp on both routers. A detached local watcher removes only this trial.
set -eu
set +x
umask 077

action=${1:-}
role=${2:-}
trial=${3:-}
case "$role" in root|relay) ;; *) echo invalid_role >&2; exit 2;; esac
case "$trial" in ''|*[!a-zA-Z0-9]*) echo invalid_trial >&2; exit 2;; esac
[ "${#trial}" -le 8 ] || exit 2
state="/tmp/wmesh-routed-$role-$trial"
case "$0" in /*) self=$0 ;; *) echo absolute_script_path_required >&2; exit 2 ;; esac
root_prefix=192.168.201.0/24
root_via=10.98.98.2
client_ip=192.168.201.2
relay_gw=192.168.201.1
relay_if="wr$trial"
client_if="wc$trial"
client_ns="wn$trial"

fail() { echo "routed_trial_error=$1" >&2; exit 1; }
hash() { sha256sum "$1" | awk '{print $1}'; }
event() { printf '%s\n' "$1" >> "$state/events"; }
route_root() { ip -4 route show "$root_prefix" | grep -F 'via 10.98.98.2 dev br-lan'; }
rule_out() { iptables -C FORWARD -i "$relay_if" -o wmbhsta0 -s "$client_ip/32" -d 10.98.98.1/32 -j ACCEPT 2>/dev/null; }
rule_back() { iptables -C FORWARD -i wmbhsta0 -o "$relay_if" -s 10.98.98.1/32 -d "$client_ip/32" -j ACCEPT 2>/dev/null; }
ns_exists() { ip netns list | grep -q "^$client_ns[[:space:]]"; }
link_exists() { ip link show "$relay_if" >/dev/null 2>&1; }

base_ok() {
    [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$state/boot")" ] &&
    [ "$(hash /etc/config/network)" = "$(cat "$state/network.sha")" ] &&
    [ "$(hash /etc/config/dhcp)" = "$(cat "$state/dhcp.sha")" ] &&
    [ "$(hash /usr/sbin/wmeshd)" = "$(cat "$state/daemon.sha")" ] || return 1
    if [ "$role" = root ]; then
        ip -4 route get 10.255.255.39 from 10.255.255.38 2>/dev/null | grep -q 'dev wantastic0'
    else
        ip -4 route get 10.255.255.38 from 10.255.255.39 2>/dev/null | grep -q 'dev wantastic0'
    fi
}
radio_ok() {
    if [ "$role" = root ]; then
        ip -4 addr show dev br-lan | grep -q 'inet 10.98.98.1/30' &&
        ip -4 route get 10.98.98.2 from 10.98.98.1 | grep -q 'dev br-lan'
    else
        ip -4 addr show dev wmbhsta0 | grep -q 'inet 10.98.98.2/30' &&
        ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0' &&
        wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status | grep -q '^bssid=02:03:7f:12:dd:df$'
    fi
}
preflight() {
    [ "$(id -u)" = 0 ] || return 1
    [ -f /usr/sbin/wmeshd ] && [ -f /etc/config/network ] && [ -f /etc/config/dhcp ] || return 1
    if [ "$role" = root ]; then
        ip -4 addr show dev br-lan | grep -q 'inet 192.168.200.1/24' || return 1
        [ -z "$(ip -4 route show "$root_prefix")" ] || return 1
        ip -4 route get 10.98.98.2 from 10.98.98.1 | grep -q 'dev br-lan' || return 1
    else
        ip -4 addr show dev br-lan | grep -q 'inet 192.168.200.2/24' || return 1
        ip link show "$relay_if" >/dev/null 2>&1 && return 1
        ns_exists && return 1
        [ "$(cat /proc/sys/net/ipv4/ip_forward)" = 1 ] || return 1
        ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0' || return 1
    fi
}
verify_applied() {
    [ -f "$state/active" ] && [ -f "$state/applied" ] && base_ok && radio_ok || return 1
    if [ "$role" = root ]; then
        route_root >/dev/null && ip -4 route get "$client_ip" from 10.98.98.1 | grep -q 'via 10.98.98.2 dev br-lan'
    else
        ns_exists && link_exists && rule_out && rule_back &&
        ip -4 addr show dev "$relay_if" | grep -q "inet $relay_gw/24" &&
        ip netns exec "$client_ns" ip -4 addr show dev "$client_if" | grep -q "inet $client_ip/24"
    fi
}
cleanup() {
    [ -d "$state" ] || return 0
    : > "$state/cleaning"
    if [ "$role" = root ]; then
        route_root >/dev/null 2>&1 && ip -4 route del "$root_prefix" via "$root_via" dev br-lan || :
        route_root >/dev/null 2>&1 && return 1
    else
        rule_back && iptables -D FORWARD -i wmbhsta0 -o "$relay_if" -s 10.98.98.1/32 -d "$client_ip/32" -j ACCEPT || :
        rule_out && iptables -D FORWARD -i "$relay_if" -o wmbhsta0 -s "$client_ip/32" -d 10.98.98.1/32 -j ACCEPT || :
        ns_exists && ip netns del "$client_ns" || :
        link_exists && ip link del "$relay_if" || :
        rule_out && return 1
        rule_back && return 1
        ns_exists && return 1
        link_exists && return 1
    fi
    event cleaned
    rm -f "$state/active" "$state/applied" "$state/cleaning"
}

case "$action" in
arm)
    [ ! -e "$state" ] || fail existing_state
    preflight || fail preflight
    mkdir -m 0700 "$state"
    cat /proc/sys/kernel/random/boot_id > "$state/boot"
    hash /etc/config/network > "$state/network.sha"
    hash /etc/config/dhcp > "$state/dhcp.sha"
    hash /usr/sbin/wmeshd > "$state/daemon.sha"
    : > "$state/active"
    start-stop-daemon -S -b -m -p "$state/watch.pid" -x /bin/sh -- "$self" watch "$role" "$trial" > "$state/watch.log" 2>&1 || { cleanup; fail watcher_start; }
    n=0
    until [ -f "$state/watch.ready" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null; do
        n=$((n+1)); [ "$n" -le 5 ] || { cleanup; fail watcher_unready; }
        sleep 1
    done
    echo "armed=$role:$trial"
    ;;
apply)
    [ -f "$state/active" ] && [ ! -f "$state/applied" ] || fail not_armed
    base_ok && radio_ok || fail baseline_changed
    if [ "$role" = root ]; then
        [ -z "$(ip -4 route show "$root_prefix")" ] || fail route_owned
        ip -4 route add "$root_prefix" via "$root_via" dev br-lan || fail route_add
    else
        ns_exists && fail namespace_owned
        link_exists && fail interface_owned
        ip netns add "$client_ns" || fail namespace_add
        ip link add "$relay_if" type veth peer name "$client_if" || fail veth_add
        ip link set "$client_if" netns "$client_ns" || fail veth_move
        ip addr add "$relay_gw/24" dev "$relay_if" || fail relay_addr
        ip link set "$relay_if" up || fail relay_up
        ip netns exec "$client_ns" ip addr add "$client_ip/24" dev "$client_if" || fail client_addr
        ip netns exec "$client_ns" ip link set lo up || fail loopback_up
        ip netns exec "$client_ns" ip link set "$client_if" up || fail client_up
        ip netns exec "$client_ns" ip route add default via "$relay_gw" dev "$client_if" || fail default_route
        iptables -I FORWARD 1 -i "$relay_if" -o wmbhsta0 -s "$client_ip/32" -d 10.98.98.1/32 -j ACCEPT || fail forward_rule
        iptables -I FORWARD 1 -i wmbhsta0 -o "$relay_if" -s 10.98.98.1/32 -d "$client_ip/32" -j ACCEPT || fail return_rule
    fi
    : > "$state/applied"
    verify_applied || fail apply_readback
    echo "applied=$role:$trial"
    ;;
verify)
    verify_applied || fail verify
    echo "verified=$role:$trial"
    ;;
cleanup)
    cleanup || fail cleanup_pending
    echo "cleaned=$role:$trial"
    ;;
watch)
    [ -f "$state/active" ] || exit 0
    : > "$state/watch.ready"
    n=0
    while [ "$n" -lt 180 ] && [ -f "$state/active" ]; do
        if ! base_ok || ! radio_ok; then event invariant_failed; break; fi
        if [ -f "$state/applied" ] && [ ! -f "$state/cleaning" ] && ! verify_applied; then event apply_drift; break; fi
        n=$((n+1)); sleep 1
    done
    [ -f "$state/active" ] && event watchdog_cleanup || :
    n=0
    while [ -f "$state/active" ] && [ "$n" -lt 30 ]; do
        cleanup && exit 0
        n=$((n+1)); sleep 1
    done
    [ -f "$state/active" ] && event cleanup_pending || :
    ;;
status)
    if [ -f "$state/active" ]; then phase=active; else phase=cleaned; fi
    echo "phase=$phase role=$role trial=$trial"
    ;;
*) fail usage;;
esac
