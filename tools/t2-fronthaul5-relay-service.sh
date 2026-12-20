#!/bin/sh
# Bounded, isolated iperf3 server for the T2 native 5 GHz client capacity trial.
set -eu
umask 077
stage=/tmp/camesh-fronthaul5
ns=caclient88
up() { cut -d. -f1 /proc/uptime; }
ticks() { sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
owned() {
 [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] &&
 [ "$(cat "$stage/bridge")" = "cab88 $(cat /sys/class/net/cab88/address)" ] &&
 [ "$(cat "$stage/bridge-index")" = "$(cat /sys/class/net/cab88/ifindex)" ] &&
 [ "$(ip -n "$ns" -o -4 addr show dev cac88 | grep -c '198.18.88.4/29')" = 1 ]
}
stop() {
 [ -r "$stage/server.pid" ] || return 0
 pid=$(cat "$stage/server.pid")
 case "$pid" in ''|*[!0-9]*) return 1;; esac
 [ -r "/proc/$pid/stat" ] || return 0
 [ "$(ticks "$pid")" = "$(cat "$stage/server.ticks")" ] || return 0
 [ "$(readlink "/proc/$pid/exe")" = /usr/bin/iperf3 ] || return 1
 [ "$(tr '\000' ' ' < "/proc/$pid/cmdline" | grep -c -- '-s -B 198.18.88.4 -p 5202')" = 1 ] || return 1
 kill "$pid" 2>/dev/null || true
}
case "${1:-}" in
start)
 [ "$0" = "$stage/server-guard" ] && owned && [ ! -e "$stage/server.pid" ] || exit 2
 ip netns exec "$ns" iperf3 -s -B 198.18.88.4 -p 5202 -D
 sleep 1
 pids=$(ip netns pids "$ns")
 case "$pids" in ''|*[!0-9\ ]*) exit 2;; esac
 [ "$(printf '%s\n' "$pids" | wc -w)" -eq 1 ] || exit 2
 pid=$pids
 [ "$(readlink "/proc/$pid/exe")" = /usr/bin/iperf3 ] || exit 2
 printf '%s\n' "$pid" > "$stage/server.pid"
 ticks "$pid" > "$stage/server.ticks"
 echo $(( $(up) + 300 )) > "$stage/server.deadline"
 nohup sh "$0" watch > "$stage/server-watch.log" 2>&1 </dev/null &
 echo "$!" > "$stage/server-watch.pid"
 echo "server_ready pid=$pid deadline=$(cat "$stage/server.deadline")"
 ;;
watch)
 while [ "$(up)" -lt "$(cat "$stage/server.deadline")" ]; do sleep 1; done
 stop
 ;;
stop) stop ;;
*) exit 2 ;;
esac
