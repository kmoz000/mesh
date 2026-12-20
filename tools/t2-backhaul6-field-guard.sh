#!/bin/sh
# Scoped ordinary-load and 1 KiB echo endpoint on the existing relay backhaul.
set -eu
umask 077
stage=/tmp/ca-bh6-field
binary=/tmp/ca-bh6-field-echo
expected=70a15c2aa49c7c471cf2c4a0929d8429fa78943b6cb7ad7e1a2185e414e7e0fe
up(){ cut -d. -f1 /proc/uptime; }
ticks(){ sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
rule(){ iptables "$1" INPUT -s 10.98.98.1/32 -d 10.98.98.2/32 -i wmbhsta0 -p tcp -m multiport --dports 5202,5203,5204,5205,5206 -m comment --comment ca-bh6-field -j ACCEPT; }
kill_owned(){
 file=$1 exe=$2 arg=$3
 [ -r "$file" ] || return 0
 read -r p t < "$file"
 case "$p:$t" in *[!0-9:]*|'') return 1;; esac
 [ -r "/proc/$p/stat" ] || return 0
 [ "$(ticks "$p")" = "$t" ] || return 0
 [ "$(readlink "/proc/$p/exe")" = "$exe" ] || return 1
 tr '\000' ' ' < "/proc/$p/cmdline" | grep -Fq -- "$arg" || return 1
 kill "$p" 2>/dev/null || true
}
stop(){
 [ -d "$stage" ] || return 0
 mkdir "$stage/stop.lock" 2>/dev/null || return 0
 trap 'rmdir "$stage/stop.lock" 2>/dev/null || true' EXIT
 rule -C >/dev/null 2>&1 && rule -D || true
 kill_owned "$stage/echo.pid" "$binary" "$binary"
 for port in 5202 5203 5204 5205; do kill_owned "$stage/pid.$port" /usr/bin/iperf3 "-s -B 10.98.98.2 -p $port"; done
 : > "$stage/restored"
}
case "${1:-}" in
start)
 [ ! -e "$stage" ] && [ "$(cat /proc/sys/kernel/random/boot_id)" = ca6c9a17-1b59-4e82-9844-dee69d2c5a70 ]
 [ "$(ip -o -4 addr show dev wmbhsta0 | grep -c '10.98.98.2/30')" = 1 ]
 iw dev wmbhsta0 link | grep -q 'Connected to 02:03:7f:12:dd:df'
 [ "$(sha256sum "$binary" | cut -d' ' -f1)" = "$expected" ]
 ! rule -C >/dev/null 2>&1
 for port in 5202 5203 5204 5205 5206; do ! netstat -lnt | grep -q ":$port "; done
 mkdir -m 700 "$stage"
 echo $(( $(up) + 350 )) > "$stage/due"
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
 nohup "$binary" > "$stage/echo.log" 2>&1 </dev/null & p=$!
 echo "$p $(ticks "$p")" > "$stage/echo.pid"
 i=0; until grep -q '^echo listener ready 10.98.98.2:5206$' "$stage/echo.log"; do i=$((i+1)); [ "$i" -lt 5 ] || exit 3; sleep 1; done
 echo "ready=10.98.98.2 echo=5206 load=5202-5205 due=$(cat "$stage/due")";;
watch)
 [ -r "$stage/due" ] || exit 0
 while [ "$(up)" -lt "$(cat "$stage/due")" ] && [ ! -e "$stage/stop" ]; do sleep 1; done
 stop;;
stop) touch "$stage/stop"; stop;;
*) exit 2;;
esac
