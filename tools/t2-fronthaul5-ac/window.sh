#!/bin/sh
# Run one six-second treatment on the already-admitted, guarded T2 STA.
set -eu
umask 077
phase=$1
direction=$2
case "$phase" in A1|B|A2) ;; *) exit 2;; esac
case "$direction" in up) reverse=;; down) reverse=-R;; *) exit 2;; esac
src=198.18.88.5
dst=198.18.88.2
[ "$(cat /sys/class/net/csta5/mtu)" = 1500 ]
[ "$(cat /sys/class/net/csta5/ifindex)" = "$(cat air/ifindex)" ]
[ ! -e restored ] && [ -f applied ]
[ ! -f /tmp/ca-fr5-ac1-cap/trial/restored ]
for q in /sys/class/net/csta5/queues/rx-*; do [ "$(cat "$q/rps_cpus")" = d ]; done
ip route get "$dst" from "$src" | grep -Fq ' dev csta5 '
iw dev csta5 link | grep -iq '^Connected to 06:03:7f:12:46:46'
./mtuprobe 1500 > /dev/null
k="bench/$phase-$direction"
mkdir -p -m700 bench
[ ! -e "$k.window" ]
./mtuprobe >"$k.latency" & delay=$!
pids=''
cut -d' ' -f1 /proc/uptime >"$k.window"
for port in 5202 5203 5204 5205; do
	tos=0
	case "$phase/$port" in B/5204|B/5205) tos=128;; esac
	iperf3 -B "$src" -c "$dst" -p "$port" -P 2 -t 6 $reverse -S "$tos" -J >"$k-$port.json" 2>"$k-$port.stderr" &
	pids="$pids $!"
done
( sleep 12
  for p in $pids; do
    [ "$(readlink "/proc/$p/exe" || :)" = /usr/bin/iperf3 ] &&
    [ "$(readlink "/proc/$p/cwd" || :)" = "$PWD" ] &&
    tr '\0' '\n' <"/proc/$p/cmdline" | grep -Fxq "$dst" && kill "$p" 2>/dev/null || :
  done
) & guard=$!
rc=0
for p in $pids; do wait "$p" || rc=1; done
cut -d' ' -f1 /proc/uptime >>"$k.window"
kill "$guard" 2>/dev/null || :; wait "$guard" 2>/dev/null || :
wait "$delay"
[ "$rc" = 0 ] && [ ! -e restored ] && [ ! -e /tmp/ca-fr5-ac1-cap/trial/restored ]
