#!/bin/sh
# Private client-bound echo service with a router-local process deadline.
set -eu
umask 077
stage=/tmp/camesh-ai5
ns=caclient88
up() { cut -d. -f1 /proc/uptime; }
ticks() { sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
stop() {
 [ -r "$stage/server.pid" ] || return 0
 pid=$(cat "$stage/server.pid")
 case "$pid" in ''|*[!0-9]*) return 1;; esac
 [ -r "/proc/$pid/stat" ] || return 0
 [ "$(ticks "$pid")" = "$(cat "$stage/server.ticks")" ] || return 0
 [ "$(readlink "/proc/$pid/exe")" = "$stage/fieldprobe" ] || return 1
 tr '\000' '\n' < "/proc/$pid/cmdline" | grep -Fxq server || return 1
 kill "$pid" 2>/dev/null || true
}
case "${1:-}" in
start)
 [ "$0" = "$stage/server-guard" ] && [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] || exit 2
 [ ! -e "$stage/server.pid" ] && [ "$(cat /sys/class/net/cab88/mtu)" = 1500 ] || exit 2
 [ "$(ip -n "$ns" -o -4 addr show dev cac88 | grep -c '198.18.88.4/29')" = 1 ] || exit 2
 nohup ip netns exec "$ns" "$stage/fieldprobe" server > "$stage/server.log" 2>&1 </dev/null &
 i=0
 while [ "$i" -lt 10 ]; do
  pids=$(ip netns pids "$ns")
  [ "$(printf '%s\n' "$pids" | wc -w)" = 1 ] && break
  i=$((i+1)); usleep 100000
 done
 [ "$(printf '%s\n' "$pids" | wc -w)" = 1 ] || exit 2
 pid=$pids
 [ "$(readlink "/proc/$pid/exe")" = "$stage/fieldprobe" ] || exit 2
 echo "$pid" > "$stage/server.pid"
 ticks "$pid" > "$stage/server.ticks"
 echo $(( $(up) + 280 )) > "$stage/server.deadline"
 nohup sh "$0" watch > "$stage/server-watch.log" 2>&1 </dev/null & echo "$!" > "$stage/server-watch.pid"
 grep -qx 'echo listener ready 198.18.88.4:5202' "$stage/server.log"
 echo "echo_server_ready pid=$pid deadline=$(cat "$stage/server.deadline")"
 ;;
watch)
 while [ "$(up)" -lt "$(cat "$stage/server.deadline")" ]; do sleep 1; done
 stop
 ;;
stop) stop ;;
*) exit 2 ;;
esac
