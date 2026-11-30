#!/bin/sh
# Guarded L3 endpoint for a second ordinary client of the existing wmbh0 AP.
# This never changes an AP, channel, radio setting, or production address.
set -eu
umask 077
stage=/tmp/ca-3addr-root96
iface=br-lan
addr=198.18.96.1/30
peer=198.18.96.2
up(){ cut -d. -f1 /proc/uptime; }
birth(){ sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
tcp_rule(){ iptables "$1" INPUT -i "$iface" -s "$peer/32" -d 198.18.96.1/32 -p tcp --dport 5202 -m comment --comment ca-3addr-root96 -j ACCEPT; }
ping_rule(){ iptables "$1" INPUT -i "$iface" -s "$peer/32" -d 198.18.96.1/32 -p icmp --icmp-type echo-request -m comment --comment ca-3addr-root96-ping -j ACCEPT; }
identity(){ cat /proc/sys/kernel/random/boot_id "/sys/class/net/$iface/ifindex" "/sys/class/net/$iface/address"; }
baseline(){
 [ -e /sys/class/net/wmbh0 ] && [ "$(basename "$(readlink /sys/class/net/wmbh0/master)")" = "$iface" ] &&
 [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
 iw dev wmbh0 info | grep -Fq 'channel 129 (6595 MHz), width: 160 MHz, center1: 6665 MHz' &&
 hostapd_cli -p /var/run/hostapd-wifi2 -i wmbh0 status | grep -qx state=ENABLED &&
 ip route get 10.98.98.2 from 10.98.98.1 | grep -q 'dev br-lan' &&
 ping -I 10.98.98.1 -c1 -W1 10.98.98.2 >/dev/null
}
preflight(){
 [ ! -e "$stage" ] && [ "$(id -u)" = 0 ] || return 1
 baseline || return 1
 if ip -4 route show table all | grep -q '198.18.96.'; then return 1; fi
 if tcp_rule -C >/dev/null 2>&1; then return 1; fi
 if ping_rule -C >/dev/null 2>&1; then return 1; fi
 if netstat -lnt | grep -q ':5202 '; then return 1; fi
}
stop(){
 [ -d "$stage" ] || return 0
 exec 9>"$stage/lock"; flock -x 9
 [ -r "$stage/identity" ] && [ "$(identity)" = "$(cat "$stage/identity")" ] || return 2
 : > "$stage/stopping"
 # A daemon may have bound successfully before start records its PID.
 # The address and port were absent at preflight and are owned by this stage.
 for pid in $(pgrep iperf3 || true); do
  [ -r "/proc/$pid/stat" ] || continue
  [ "$(readlink "/proc/$pid/exe")" = /usr/bin/iperf3 ] || continue
  tr '\000' ' ' < "/proc/$pid/cmdline" | grep -Fq -- '-s -B 198.18.96.1 -p 5202' || continue
  if [ -r "$stage/server" ]; then
   read -r owned_pid owned_tick < "$stage/server"
   [ "$pid" = "$owned_pid" ] && [ "$(birth "$pid")" = "$owned_tick" ] || continue
  fi
  kill "$pid" 2>/dev/null || true
 done
 tcp_rule -C >/dev/null 2>&1 && tcp_rule -D || true
 ping_rule -C >/dev/null 2>&1 && ping_rule -D || true
 if ip -o -4 addr show dev "$iface" | grep -q " $addr "; then ip -4 addr del "$addr" dev "$iface"; fi
 [ "$(ip -o -4 addr show dev "$iface" | grep -c " $addr " || true)" = 0 ]
 : > "$stage/restored"
}
case "${1:-}" in
check) preflight; echo preflight_ok;;
start)
 preflight
 mkdir -m 700 "$stage"
 trap 'exec 9>&-; stop' EXIT
 identity > "$stage/identity"
 echo $(( $(up) + 210 )) > "$stage/due"
 nohup sh "$0" watch > "$stage/watch.log" 2>&1 </dev/null & echo $! > "$stage/watch.pid"
 exec 9>"$stage/lock"; flock -x 9
 [ "$(up)" -lt "$(( $(cat "$stage/due") - 15 ))" ] && [ ! -e "$stage/stopping" ]
 ip -4 addr add "$addr" dev "$iface"
 tcp_rule -I
 ping_rule -I
 before="$(pgrep iperf3 | tr '\n' ' ')"
 iperf3 -s -B 198.18.96.1 -p 5202 -D 9>&-
 sleep 1
 found=''
 for pid in $(pgrep iperf3); do
  case " $before " in *" $pid "*) continue;; esac
  [ "$(readlink "/proc/$pid/exe")" = /usr/bin/iperf3 ] || continue
  tr '\000' ' ' < "/proc/$pid/cmdline" | grep -Fq -- '-s -B 198.18.96.1 -p 5202' && found=$pid
 done
 [ -n "$found" ] && [ "$(up)" -lt "$(( $(cat "$stage/due") - 15 ))" ]
 echo "$found $(birth "$found")" > "$stage/server"
 trap - EXIT
 echo "ready=198.18.96.1:5202 due=$(cat "$stage/due")";;
watch)
 [ -r "$stage/due" ] || exit 0
 while [ "$(up)" -lt "$(cat "$stage/due")" ] && [ ! -e "$stage/stopping" ]; do sleep 1; done
 if [ ! -e "$stage/stopping" ]; then
  for attempt in 1 2 3 4; do stop && exit 0; sleep 1; done
  exit 1
 fi;;
stop) stop;;
*) exit 2;;
esac
