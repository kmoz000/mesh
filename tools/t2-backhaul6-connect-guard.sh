#!/bin/sh
# Private bounded TCP connect target on the existing relay 6 GHz underlay.
set -eu
umask 077
stage=/tmp/ca-bh6-connect
binary=/tmp/ca-bh6-tcp-accept
expected=19ba9234c40a512286af279bcd4072a53a6ac120f042169d49065aea674343ef
up(){ cut -d. -f1 /proc/uptime; }
ticks(){ sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
rule(){ iptables "$1" INPUT -s 10.98.98.1/32 -d 10.98.98.2/32 -i wmbhsta0 -p tcp --dport 5206 -m comment --comment ca-bh6-connect -j ACCEPT; }
stop(){
 [ -d "$stage" ] || return 0
 mkdir "$stage/stop.lock" 2>/dev/null || return 0
 trap 'rmdir "$stage/stop.lock" 2>/dev/null || true' EXIT
 rule -C >/dev/null 2>&1 && rule -D || true
 if [ -r "$stage/pid" ]; then
  read -r p t < "$stage/pid"
  case "$p:$t" in *[!0-9:]*|'') return 1;; esac
  if [ -r "/proc/$p/stat" ] && [ "$(ticks "$p")" = "$t" ] &&
   [ "$(readlink "/proc/$p/exe")" = "$binary" ]; then kill "$p" 2>/dev/null || true; fi
 fi
 : > "$stage/restored"
}
case "${1:-}" in
start)
 [ ! -e "$stage" ] && [ "$(cat /proc/sys/kernel/random/boot_id)" = ca6c9a17-1b59-4e82-9844-dee69d2c5a70 ]
 [ "$(ip -o -4 addr show dev wmbhsta0 | grep -c '10.98.98.2/30')" = 1 ]
 iw dev wmbhsta0 link | grep -q 'Connected to 02:03:7f:12:dd:df'
 [ "$(sha256sum "$binary" | cut -d' ' -f1)" = "$expected" ]
 ! rule -C >/dev/null 2>&1
 ! netstat -lnt | grep -q ':5206 '
 mkdir -m 700 "$stage"
 echo $(( $(up) + 180 )) > "$stage/due"
 nohup sh "$0" watch > "$stage/watch.log" 2>&1 </dev/null & echo $! > "$stage/watch.pid"
 rule -I
 nohup "$binary" -listen 10.98.98.2:5206 -duration 160s > "$stage/server.log" 2>&1 </dev/null & p=$!
 echo "$p $(ticks "$p")" > "$stage/pid"
 i=0; until grep -q '^ready=10.98.98.2:5206 duration=2m40s$' "$stage/server.log"; do i=$((i+1)); [ "$i" -lt 5 ] || exit 3; sleep 1; done
 echo "ready=10.98.98.2:5206 due=$(cat "$stage/due") pid=$p";;
watch)
 [ -r "$stage/due" ] || exit 0
 while [ "$(up)" -lt "$(cat "$stage/due")" ] && [ ! -e "$stage/stop" ]; do sleep 1; done
 stop;;
stop) touch "$stage/stop"; stop;;
*) exit 2;;
esac
