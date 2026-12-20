#!/bin/sh
# Temporary, exact-flow relay forwarding for the two-radio T2 capacity trial.
set -eu
umask 077
stage=/tmp/ca-fr5-route
tag=camesh-fr5-route
up() { cut -d. -f1 /proc/uptime; }
rule() {
 action=$2
 case "$1" in
 up-tcp) set -- -i cab88 -o wmbhsta0 -s 198.18.88.5/32 -d 10.98.98.1/32 -p tcp --dport 5202 ;;
 down-tcp) set -- -i wmbhsta0 -o cab88 -s 10.98.98.1/32 -d 198.18.88.5/32 -p tcp --sport 5202 ;;
 up-ping) set -- -i cab88 -o wmbhsta0 -s 198.18.88.5/32 -d 10.98.98.1/32 -p icmp --icmp-type echo-request ;;
 down-ping) set -- -i wmbhsta0 -o cab88 -s 10.98.98.1/32 -d 198.18.88.5/32 -p icmp --icmp-type echo-reply ;;
 *) exit 2 ;;
 esac
 iptables -w "$action" FORWARD "$@" -m comment --comment "$tag" -j ACCEPT
}
identity() {
 cat /proc/sys/kernel/random/boot_id
 cat /sys/class/net/cab88/ifindex /sys/class/net/cab88/address
 cat /sys/class/net/wmbhsta0/ifindex /sys/class/net/wmbhsta0/address
}
preflight() {
 [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] && [ ! -L "$stage" ]
 [ "$(cat /proc/sys/net/ipv4/ip_forward)" = 1 ]
 [ "$(cat /proc/sys/net/ipv4/conf/all/rp_filter)" = 0 ]
 [ "$(cat /proc/sys/net/ipv4/conf/wmbhsta0/rp_filter)" = 0 ]
 [ "$(ip route get 10.98.98.1 from 198.18.88.5 iif cab88 | awk '/dev/{print $5;exit}')" = wmbhsta0 ]
 [ "$(ip route get 198.18.88.5 from 10.98.98.1 iif wmbhsta0 | awk '/dev/{print $5;exit}')" = cab88 ]
 [ "$(ip route get 10.98.98.1 from 10.98.98.2 | awk '/dev/{print $5;exit}')" = wmbhsta0 ]
 [ "$(cat /sys/class/net/eth0/carrier)" = 1 ]
 for r in up-tcp down-tcp up-ping down-ping; do
  if rule "$r" -C >/dev/null 2>&1; then return 1; fi
 done
}
cleanup() {
 [ -r "$stage/identity" ] || return 1
 # An independent bridge guard can remove cab88 first. Remove only our
 # commented rules on the same boot and unchanged production backhaul.
 current=$(cat /proc/sys/kernel/random/boot_id /sys/class/net/wmbhsta0/ifindex /sys/class/net/wmbhsta0/address)
 saved=$(sed -n '1p;4p;5p' "$stage/identity")
 [ "$current" = "$saved" ] || return 1
 for r in up-tcp down-tcp up-ping down-ping; do
  if rule "$r" -C >/dev/null 2>&1; then rule "$r" -D; fi
  if rule "$r" -C >/dev/null 2>&1; then return 1; fi
 done
 : > "$stage/restored"
}
case "${1:-}" in
start)
 [ "$0" = "$stage/guard" ] && [ "$(stat -c '%u:%a' "$0")" = 0:700 ] || exit 2
 [ ! -e "$stage/identity" ] && [ ! -e "$stage/restored" ] || exit 2
 preflight
 identity > "$stage/identity"
 echo $(( $(up) + 180 )) > "$stage/deadline"
 nohup sh "$0" watch > "$stage/watch.log" 2>&1 </dev/null & watcher=$!
 echo "$watcher" > "$stage/watch.pid"
 i=0
 until [ -r "$stage/ready" ] && [ "$(cat "$stage/ready")" = "$watcher" ] && kill -0 "$watcher" 2>/dev/null; do
  i=$((i+1)); [ "$i" -lt 8 ] || exit 2; sleep 1
 done
 for r in up-tcp down-tcp up-ping down-ping; do rule "$r" -I; done
 : > "$stage/applied"
 echo "forwarding_armed deadline=$(cat "$stage/deadline")"
 ;;
watch)
 echo "$$" > "$stage/ready"
 while [ "$(up)" -lt "$(cat "$stage/deadline")" ] && [ ! -e "$stage/restored" ]; do sleep 1; done
 i=0
 until cleanup; do i=$((i+1)); [ "$i" -lt 4 ] || exit 1; sleep 1; done
 ;;
restore) cleanup ;;
*) exit 2 ;;
esac
