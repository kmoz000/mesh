#!/bin/sh
# Scoped, bounded iperf3 listeners on the already-active 6 GHz backhaul.
set -eu
umask 077
stage=/tmp/ca-bh6-parallel
up(){ cut -d. -f1 /proc/uptime; }
ticks(){ sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
rule(){ iptables "$1" INPUT -s 10.98.98.1/32 -d 10.98.98.2/32 -i wmbhsta0 -p tcp -m multiport --dports 5202,5203,5204,5205 -m comment --comment ca-bh6-parallel -j ACCEPT; }
stop(){
 [ -d "$stage" ] || return 0
 mkdir "$stage/stop.lock" 2>/dev/null || return 0
 trap 'rmdir "$stage/stop.lock" 2>/dev/null || true' EXIT
 rule -C >/dev/null 2>&1 && rule -D || true
 for port in 5202 5203 5204 5205; do
  [ -r "$stage/pid.$port" ] || continue
  read -r p t < "$stage/pid.$port"
  case "$p:$t" in *[!0-9:]*|'') continue;; esac
  [ -r "/proc/$p/stat" ] && [ "$(ticks "$p")" = "$t" ] || continue
  [ "$(readlink "/proc/$p/exe")" = /usr/bin/iperf3 ] || continue
  tr '\000' ' ' < "/proc/$p/cmdline" | grep -Fq -- "-s -B 10.98.98.2 -p $port" || continue
  kill "$p" 2>/dev/null || true
 done
 : > "$stage/restored"
}
case "${1:-}" in
start)
 [ ! -e "$stage" ]
 [ "$(cat /proc/sys/kernel/random/boot_id)" = ca6c9a17-1b59-4e82-9844-dee69d2c5a70 ]
 [ "$(ip -o -4 addr show dev wmbhsta0 | grep -c '10.98.98.2/30')" = 1 ]
 iw dev wmbhsta0 link | grep -q 'Connected to 02:03:7f:12:dd:df'
 [ "$(cat /sys/class/net/wmbhsta0/mtu)" = 1500 ]
 ! rule -C >/dev/null 2>&1
 for port in 5202 5203 5204 5205; do ! netstat -lnt | grep -q ":$port "; done
 mkdir -m 700 "$stage"
 echo $(( $(up) + 120 )) > "$stage/due"
 nohup sh "$0" watch > "$stage/watch.log" 2>&1 </dev/null & echo $! > "$stage/watch.pid"
 rule -I
 for port in 5202 5203 5204 5205; do
  before="$(pgrep iperf3 | tr '\n' ' ')"
  iperf3 -s -B 10.98.98.2 -p "$port" -D
  sleep 1
  found=''
  for p in $(pgrep iperf3); do case " $before " in *" $p "*) continue;; esac; [ "$(readlink "/proc/$p/exe")" = /usr/bin/iperf3 ] && found=$p; done
  [ -n "$found" ]; echo "$found $(ticks "$found")" > "$stage/pid.$port"
 done
 echo "ready=10.98.98.2 ports=5202-5205 due=$(cat "$stage/due")";;
watch)
 [ -r "$stage/due" ] || exit 0
 while [ "$(up)" -lt "$(cat "$stage/due")" ] && [ ! -f "$stage/stop" ]; do sleep 1; done
 stop;;
stop) touch "$stage/stop"; stop;;
*) exit 2;;
esac
