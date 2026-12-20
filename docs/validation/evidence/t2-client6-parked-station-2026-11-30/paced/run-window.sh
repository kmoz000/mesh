#!/bin/sh
set -eu
umask 077
[ "$(id -u)" = 0 ] && [ "$(stat -c '%u:%a' "$PWD")" = 0:700 ]
src=198.18.96.2
dst=198.18.96.1
dev=csta6
mac=$(cat /sys/class/net/csta6/address)
case "$mac" in 00:03:7f:12:1b:1b|06:03:7f:12:1b:1b) :;; *) exit 2;; esac
peer=02:03:7f:12:dd:df
case "$1" in up) rev=;; down) rev=-R;; *) exit 2;; esac
verify() {
 [ ! -e /sys/class/net/wmbhsta0 ] && [ ! -e /sys/class/net/csta6/master ]
 if pidof wmeshd >/dev/null; then return 1; fi
 cfg80211tool "$dev" get_wds 2>&1 | grep -Eq 'get_wds:[[:space:]]*0([[:space:]]|$)' 
 [ "$(cat "/sys/class/net/$dev/address")" = "$mac" ]
 [ "$(cat "/sys/class/net/$dev/mtu")" = 1500 ]
 ip route get "$dst" from "$src" | grep -Fq "dev $dev"
 iw dev "$dev" link | grep -Fiq "Connected to $peer"
 iw dev "$dev" info | grep -Fq 'channel 129 (6595 MHz), width: 160 MHz'
 [ "$(cat /sys/class/net/eth0/carrier)" = 1 ]
 ip route get 192.168.24.250 | grep -Fq ' dev eth0 '
}
snapshot(){
 cat /proc/uptime; cat /proc/sys/kernel/random/boot_id; cat /sys/class/net/csta6/ifindex
 ip route get "$dst" from "$src"; iw dev "$dev" info; iw dev "$dev" link
 cfg80211tool "$dev" get_wds || true; iw dev "$dev" station get "$peer" || true; ip -s link show "$dev"
 apstats -s -m "$peer" || true; head -5 /proc/stat; cat /sys/kernel/debug/tdma_radio/wifi2/cfg
}
verify; test ! -e "$1.window"; snapshot > "$1.before"
./mtuprobe > "$1.latency" & latency=$!
case "${PWD##*/}" in
 B) set -- "$1" -b 265M --pacing-timer 1000;;
 A1|A2) set -- "$1";;
 *) exit 2;;
esac
direction=$1; shift
pids=''; cut -d' ' -f1 /proc/uptime > "$direction.window"
for port in 5202 5203 5204 5205; do
 iperf3 -c "$dst" -B "$src" -p "$port" -P 2 -t 8 $rev -J --get-server-output "$@" >"$direction.$port.json" 2>"$direction.$port.stderr" & pids="$pids $!"
done
(sleep 14; for p in $pids; do
 [ "$(readlink "/proc/$p/exe" || true)" = /usr/bin/iperf3 ] &&
 [ "$(readlink "/proc/$p/cwd" || true)" = "$PWD" ] &&
 tr '\0' '\n' <"/proc/$p/cmdline" | grep -Fxq "$dst" && kill "$p" 2>/dev/null || true
done) & watcher=$!
rc=0; for p in $pids; do wait "$p" || rc=1; done
cut -d' ' -f1 /proc/uptime >> "$direction.window"
kill "$watcher" 2>/dev/null || true; wait "$watcher" 2>/dev/null || true
wait "$latency"; verify; snapshot >"$direction.after"; exit "$rc"
