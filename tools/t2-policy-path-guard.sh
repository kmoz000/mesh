#!/bin/sh
# Temporary source-policy test path. Never changes main/default routes or links.
set -eu
umask 077

action=${1:-}; role=${2:-}; token=${3:-}
case "$token" in ''|*[!0-9a-f]*) exit 2;; esac
[ "${#token}" -eq 16 ] || exit 2
case "$role" in
root) src=198.18.254.1; dst=198.18.254.2; wired_gw=192.168.24.252; radio_gw=10.98.98.2; radio=br-lan;;
relay) src=198.18.254.2; dst=198.18.254.1; wired_gw=192.168.24.250; radio_gw=10.98.98.1; radio=wmbhsta0;;
*) exit 2;;
esac
base=/tmp/wmesh-policy-$token
state=$base/state
table=2026
pref=12026

uptime_s() { awk '{print int($1)}' /proc/uptime; }
bootid() { cat /proc/sys/kernel/random/boot_id; }
rule_line() { ip -4 rule show | grep "^$pref:" || :; }
route_line() { ip -4 route show table "$table" 2>/dev/null | grep -E "^$dst(/32)? " || :; }
addr_line() { ip -4 -o addr show dev lo | grep "inet $src/32 " || :; }
assert_clean() {
    [ -z "$(rule_line)" ] && [ -z "$(route_line)" ] && [ -z "$(addr_line)" ]
}
owned() {
    [ -d "$state" ] && [ ! -L "$state" ] &&
    [ "$(cat "$state/role" 2>/dev/null || :)" = "$role" ] &&
    [ "$(cat "$state/token" 2>/dev/null || :)" = "$token" ] &&
    [ "$(cat "$state/boot" 2>/dev/null || :)" = "$(bootid)" ]
}
cleanup() {
    owned || exit 3
    exec 9>"$state/lock"
    flock -x 9
    ip -4 route del table "$table" "$dst/32" 2>/dev/null || :
    ip -4 rule del pref "$pref" from "$src/32" to "$dst/32" table "$table" 2>/dev/null || :
    ip -4 addr del "$src/32" dev lo 2>/dev/null || :
    assert_clean || exit 4
    rm -f "$state/active" "$state/ready1" "$state/ready2"
    # Keep the private state files until the host verifies clean readback.
    echo cleaned
}

case "$action" in
preflight)
    [ -d "$base" ] && [ ! -L "$base" ] && [ ! -e "$state" ] && assert_clean
    [ "$(ip -4 route get "$wired_gw" | sed -n '1p')" != '' ]
    ;;
arm)
    [ "$#" -eq 4 ] && [ "$4" -ge 30 ] && [ "$4" -le 180 ] || exit 2
    sh "$0" preflight "$role" "$token"
    mkdir -m 700 "$state"
    printf '%s\n' "$role" >"$state/role"
    printf '%s\n' "$token" >"$state/token"
    bootid >"$state/boot"
    printf '%s\n' "$(($(uptime_s) + $4))" >"$state/deadline"
    : >"$state/active"
    trap 'sh "$0" cleanup "$role" "$token" >/dev/null 2>&1 || :' EXIT
    sync
    nohup sh "$0" watch "$role" "$token" 1 </dev/null >"$base/watch1.log" 2>&1 &
    nohup sh "$0" watch "$role" "$token" 2 </dev/null >"$base/watch2.log" 2>&1 &
    n=0
    until [ -f "$state/ready1" ] && [ -f "$state/ready2" ]; do
        n=$((n+1)); [ "$n" -lt 10 ] || exit 5
        sleep 1
    done
    ip -4 addr add "$src/32" dev lo
    ip -4 rule add pref "$pref" from "$src/32" to "$dst/32" table "$table"
    ip -4 route add table "$table" "$dst/32" via "$wired_gw" dev eth0
    [ -n "$(addr_line)" ] && [ -n "$(rule_line)" ] && [ -n "$(route_line)" ] || exit 6
    trap - EXIT
    echo armed
    ;;
switch)
    [ "$#" -eq 4 ] && owned && [ -f "$state/active" ] || exit 3
    [ "$(uptime_s)" -lt "$(cat "$state/deadline")" ] || exit 3
    exec 9>"$state/lock"
    flock -x 9
    [ -f "$state/active" ] && [ "$(uptime_s)" -lt "$(cat "$state/deadline")" ] || exit 3
    case "$4" in
    wired) gw=$wired_gw; dev=eth0;;
    radio) gw=$radio_gw; dev=$radio;;
    *) exit 2;;
    esac
    [ -n "$(addr_line)" ] && [ -n "$(rule_line)" ] && [ -n "$(route_line)" ] || exit 4
    ip -4 route replace table "$table" "$dst/32" via "$gw" dev "$dev"
    ip -4 route get "$dst" from "$src" | grep " dev $dev "
    ;;
status)
    owned && [ -f "$state/active" ] || exit 3
    printf 'rule='; rule_line
    printf 'route='; route_line
    printf 'address='; addr_line
    printf 'selection='; ip -4 route get "$dst" from "$src"
    ;;
cleanup)
    cleanup
    ;;
watch)
    [ "$#" -eq 4 ] && owned && [ "$4" = 1 -o "$4" = 2 ] || exit 3
    : >"$state/ready$4"
    while [ -f "$state/active" ] && [ "$(uptime_s)" -lt "$(cat "$state/deadline")" ]; do sleep 1; done
    [ -f "$state/active" ] || exit 0
    while [ -f "$state/active" ]; do sh "$0" cleanup "$role" "$token" && exit 0; sleep 1; done
    ;;
*) exit 2;;
esac
