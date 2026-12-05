#!/bin/sh
# Source-only readback gate for a future relay .51 eth5 observer trial.
# Makes no interface, route, firewall, offload, service or radio changes.
set -eu
phase=${1:?before or after}
expected_boot=${2:?boot ID}
expected_ifindex=${3:?eth5 ifindex}
endpoint=${4:?endpoint IPv4}
observer_pid=${5:-}
observer_start=${6:-}
[ "$phase" = before ] || [ "$phase" = after ] || exit 2
[ "$(cat /proc/sys/kernel/random/boot_id)" = "$expected_boot" ] || {
    echo boot_changed >&2; exit 2;
}
[ "$(cat /sys/class/net/eth5/ifindex)" = "$expected_ifindex" ] || {
    echo eth5_identity_changed >&2; exit 2;
}
[ "$(cat /sys/class/net/eth5/carrier)" = 1 ] &&
[ ! -e /sys/class/net/eth5/master ] &&
ip -4 -o addr show dev eth5 | grep -q ' inet 192\.168\.24\.245/24 ' || {
    echo eth5_wired_isolation_failed >&2; exit 2;
}
if [ "$phase" = after ]; then
    [ -n "$observer_pid" ] && [ -n "$observer_start" ] || exit 2
    case "$observer_pid:$observer_start" in
        *[!0-9:]*|:*|*:) exit 2 ;;
    esac
    if [ -r "/proc/$observer_pid/stat" ] &&
       [ "$(awk '{print $22}' "/proc/$observer_pid/stat")" = "$observer_start" ]; then
        echo observer_process_still_running >&2; exit 2
    fi
fi
printf 'phase=%s boot=%s eth5_ifindex=%s endpoint=%s\n' \
    "$phase" "$expected_boot" "$expected_ifindex" "$endpoint"
ip -o link show dev eth5
ip -4 -o addr show dev eth5
ip -4 rule show
ip -4 route show default
ip -4 route get "$endpoint"
ip -4 route get "$endpoint" from 192.168.24.245 oif eth5
if command -v ethtool >/dev/null 2>&1; then
    ethtool -k eth5 || printf '%s\n' 'offload_readback=failed'
else
    printf '%s\n' 'offload_readback=unavailable'
fi
if [ "$phase" = after ]; then
    printf '%s\n' 'observer_exact_pid_clear=yes'
else
    printf '%s\n' 'observer_exact_pid_clear=not_checked'
fi
