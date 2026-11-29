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
health_table=2027
health_pref=12025
health_src=198.18.254.3
if [ "$role" = root ]; then
    local_health_src=198.18.254.4
    fault_primary=198.18.254.1
    fault_health=$local_health_src
    fault_dest=198.18.254.2
else
    local_health_src=$health_src
    fault_primary=198.18.254.2
    fault_health=$health_src
    fault_dest=198.18.254.1
fi

uptime_s() { awk '{print int($1)}' /proc/uptime; }
bootid() { cat /proc/sys/kernel/random/boot_id; }
rule_line() { ip -4 rule show | grep "^$pref:" || :; }
route_line() { ip -4 route show table "$table" 2>/dev/null | grep -E "^$dst(/32)? " || :; }
addr_line() { ip -4 -o addr show dev lo | grep "inet $src/32 " || :; }
health_rule() { ip -4 rule show | grep "^$health_pref:" || :; }
health_route() {
    if [ "$role" = relay ]; then target=198.18.254.1; else target=$health_src; fi
    ip -4 route show table "$health_table" 2>/dev/null | grep -E "^$target(/32)? " || :
}
health_addr() { ip -4 -o addr show dev lo | grep "inet $health_src/32 " || :; }
local_health_addr() { ip -4 -o addr show dev lo | grep "inet $local_health_src/32 " || :; }
health_route2() {
    if [ "$role" = relay ]; then target=198.18.254.4; else target=198.18.254.2; fi
    ip -4 route show table "$health_table" 2>/dev/null | grep -E "^$target(/32)? " || :
}
fault_spec() {
    source=$1; tag=$2
    iptables "$3" OUTPUT -s "$source/32" -d "$fault_dest/32" -o eth0 -p tcp --dport 5201 \
        -m comment --comment "wm-$token-$tag" -j DROP
}
fault_present() { fault_spec "$1" "$2" -C >/dev/null 2>&1; }
clear_fault() {
    fault_present "$1" "$2" && fault_spec "$1" "$2" -D || :
}
assert_clean() {
    [ -z "$(rule_line)" ] && [ -z "$(route_line)" ] && [ -z "$(addr_line)" ] &&
    [ -z "$(health_rule)" ] && [ -z "$(health_route)" ] && [ -z "$(health_route2)" ] &&
    [ -z "$(health_addr)" ] && [ -z "$(local_health_addr)" ] &&
    ! fault_present "$fault_primary" primary && ! fault_present "$fault_health" health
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
    clear_fault "$fault_primary" primary
    clear_fault "$fault_health" health
    mode=$(cat "$state/mode" 2>/dev/null || :)
    if [ "$mode" = auto ] || [ "$mode" = local ]; then
        if [ "$role" = relay ]; then target=198.18.254.1; else target=$health_src; fi
        ip -4 route del table "$health_table" "$target/32" 2>/dev/null || :
        ip -4 rule del pref "$health_pref" from "$health_src/32" to 198.18.254.1/32 table "$health_table" 2>/dev/null || :
        if [ "$role" = root ]; then
            ip -4 rule del pref "$health_pref" from 198.18.254.1/32 to "$health_src/32" table "$health_table" 2>/dev/null || :
        fi
        if [ "$role" = relay ]; then ip -4 addr del "$health_src/32" dev lo 2>/dev/null || :; fi
    fi
    if [ "$mode" = local ]; then
        if [ "$role" = relay ]; then
            ip -4 route del table "$health_table" 198.18.254.4/32 2>/dev/null || :
            ip -4 rule del pref "$health_pref" from 198.18.254.2/32 to 198.18.254.4/32 table "$health_table" 2>/dev/null || :
        else
            ip -4 route del table "$health_table" 198.18.254.2/32 2>/dev/null || :
            ip -4 rule del pref "$health_pref" from "$local_health_src/32" to 198.18.254.2/32 table "$health_table" 2>/dev/null || :
            ip -4 addr del "$local_health_src/32" dev lo 2>/dev/null || :
        fi
    fi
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
    [ "$#" -eq 4 ] || [ "$#" -eq 5 ] || exit 2
    [ "$4" -ge 30 ] && [ "$4" -le 180 ] || exit 2
    mode=${5:-manual}
    [ "$mode" = manual ] || [ "$mode" = auto ] || [ "$mode" = local ] || exit 2
    sh "$0" preflight "$role" "$token"
    mkdir -m 700 "$state"
    printf '%s\n' "$role" >"$state/role"
    printf '%s\n' "$token" >"$state/token"
    printf '%s\n' "$mode" >"$state/mode"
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
    if [ "$mode" = auto ] || [ "$mode" = local ]; then
        if [ "$role" = relay ]; then
            ip -4 addr add "$health_src/32" dev lo
            ip -4 rule add pref "$health_pref" from "$health_src/32" to 198.18.254.1/32 table "$health_table"
            ip -4 route add table "$health_table" 198.18.254.1/32 via "$wired_gw" dev eth0
        else
            ip -4 rule add pref "$health_pref" from 198.18.254.1/32 to "$health_src/32" table "$health_table"
            ip -4 route add table "$health_table" "$health_src/32" via "$wired_gw" dev eth0
        fi
        [ -n "$(health_rule)" ] && [ -n "$(health_route)" ] || exit 6
    fi
    if [ "$mode" = local ]; then
        if [ "$role" = root ]; then
            ip -4 addr add "$local_health_src/32" dev lo
            ip -4 rule add pref "$health_pref" from "$local_health_src/32" to 198.18.254.2/32 table "$health_table"
            ip -4 route add table "$health_table" 198.18.254.2/32 via "$wired_gw" dev eth0
        else
            ip -4 rule add pref "$health_pref" from 198.18.254.2/32 to 198.18.254.4/32 table "$health_table"
            ip -4 route add table "$health_table" 198.18.254.4/32 via "$wired_gw" dev eth0
        fi
        [ -n "$(health_route2)" ] || exit 6
    fi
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
fault-on|fault-off)
    [ "$#" -eq 3 ] && owned && [ -f "$state/active" ] || exit 3
    mode=$(cat "$state/mode")
    [ "$mode" = local ] || { [ "$mode" = auto ] && [ "$role" = relay ]; } || exit 3
    exec 9>"$state/lock"
    flock -x 9
    [ -f "$state/active" ] && [ "$(uptime_s)" -lt "$(cat "$state/deadline")" ] || exit 3
    if [ "$action" = fault-on ]; then
        ! fault_present "$fault_primary" primary && ! fault_present "$fault_health" health || exit 4
        fault_spec "$fault_primary" primary -I
        fault_spec "$fault_health" health -I
        fault_present "$fault_primary" primary && fault_present "$fault_health" health || exit 5
    else
        clear_fault "$fault_primary" primary
        clear_fault "$fault_health" health
        ! fault_present "$fault_primary" primary && ! fault_present "$fault_health" health || exit 5
    fi
    echo "$action"
    ;;
status)
    owned && [ -f "$state/active" ] || exit 3
    printf 'rule='; rule_line
    printf 'route='; route_line
    printf 'address='; addr_line
    printf 'selection='; ip -4 route get "$dst" from "$src"
    if [ "$(cat "$state/mode")" = auto ] || [ "$(cat "$state/mode")" = local ]; then
        printf 'health_rule='; health_rule
        printf 'health_route='; health_route
        printf 'primary_fault='; fault_present "$fault_primary" primary && echo yes || echo no
        printf 'health_fault='; fault_present "$fault_health" health && echo yes || echo no
    fi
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
