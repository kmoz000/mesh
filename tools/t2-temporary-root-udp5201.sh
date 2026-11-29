#!/bin/sh
# Open root UDP iperf3 port 5201 only from the relay's backhaul address, with
# router-local 180-second cleanup. Run on the root only.
set -eu
set +x
umask 077
id=${2:-}
case "$id" in ''|*[!A-Za-z0-9_-]*) echo invalid_id >&2; exit 2;; esac
[ "${#id}" -le 32 ] || exit 2
state=/tmp/wmesh-root-udp5201-$id
comment=wmesh-root-udp5201-$id
rule() { iptables "$1" INPUT ${2:+$2} -s 10.98.98.2/32 -d 10.98.98.1/32 -i br-lan -p udp --dport 5201 -m comment --comment "$comment" -j ACCEPT; }
boot() { cat /proc/sys/kernel/random/boot_id; }
owned() { [ -d "$state" ] && [ ! -L "$state" ] && [ "$(cat "$state/boot" 2>/dev/null)" = "$(boot)" ]; }
cleanup() {
    rule -D '' 2>/dev/null || :
    rm -f "$state/ready" "$state/watch.pid"
    : > "$state/done"
}
case "${1:-}" in
arm)
    [ "$(id -u)" = 0 ] || exit 2
    ip -o -4 addr show dev br-lan | grep -q '10.98.98.1/30' || { echo wrong_address >&2; exit 1; }
    hostapd_cli -p /var/run/hostapd-wifi2 -i wmbh0 sta 00:03:7f:12:1b:1b 2>/dev/null | grep -Fq '[AUTHORIZED]' || { echo station_not_authorized >&2; exit 1; }
    if rule -C '' 2>/dev/null; then echo rule_already_present >&2; exit 1; fi
    [ ! -e "$state" ] && [ ! -L "$state" ] || { echo stale_state >&2; exit 1; }
    mkdir -m 0700 "$state"
    boot > "$state/boot"
    start-stop-daemon -S -b -m -p "$state/watch.pid" -x /bin/sh -- "$0" watch "$id" > "$state/watch.log" 2>&1 || exit 1
    n=0
    while [ "$n" -lt 5 ] && [ ! -f "$state/ready" ]; do sleep 1; n=$((n+1)); done
    owned && [ -f "$state/ready" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null && rule -C '' || { echo watcher_failed >&2; exit 1; }
    echo "ready=$id pid=$(cat "$state/watch.pid") boot=$(boot)"
    ;;
watch)
    owned || exit 1
    trap cleanup EXIT HUP INT TERM
    rule -I 1
    : > "$state/ready"
    start=$(awk '{print $1}' /proc/uptime)
    while awk -v now="$(awk '{print $1}' /proc/uptime)" -v start="$start" 'BEGIN { exit !(now-start<180) }'; do
        [ ! -f "$state/stop" ] || break
        sleep 1
    done
    ;;
status)
    owned || exit 1
    [ -f "$state/ready" ] && [ ! -f "$state/done" ] && kill -0 "$(cat "$state/watch.pid")" 2>/dev/null && rule -C '' || exit 1
    echo "active=$id pid=$(cat "$state/watch.pid") boot=$(boot)"
    ;;
stop)
    owned || exit 1
    : > "$state/stop"
    kill "$(cat "$state/watch.pid")" 2>/dev/null || :
    n=0
    while [ "$n" -lt 5 ] && [ ! -f "$state/done" ]; do sleep 1; n=$((n+1)); done
    [ -f "$state/done" ] && ! rule -C '' 2>/dev/null || { echo cleanup_failed >&2; exit 1; }
    echo "stopped=$id"
    ;;
*) echo 'usage: script arm|watch|status|stop ID' >&2; exit 2;;
esac
