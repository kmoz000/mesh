#!/bin/sh
# Short-lived direct bridge endpoint for the isolated 5 GHz client trial.
set -eu
umask 077
stage=/tmp/ca-fr5-direct
br=cab88
ip=198.18.88.2
peer=198.18.88.5
up(){ cut -d. -f1 /proc/uptime; }
ticks(){ sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
rule(){ iptables "$1" INPUT -i "$br" -s "$peer/32" -d "$ip/32" -p tcp -m multiport --dports 5202,5203,5204,5205 -m comment --comment ca-fr5-direct -j ACCEPT; }
pingrule(){ iptables "$1" INPUT -i "$br" -s "$peer/32" -d "$ip/32" -p icmp --icmp-type echo-request -m comment --comment ca-fr5-direct-ping -j ACCEPT; }
owned(){
 [ -r "$stage/boot" ] && [ "$(cat "$stage/boot")" = "$(cat /proc/sys/kernel/random/boot_id)" ] &&
 [ -e "/sys/class/net/$br/ifindex" ] && [ "$(cat "$stage/ifindex")" = "$(cat "/sys/class/net/$br/ifindex")" ] &&
 [ "$(cat "$stage/mac")" = "$(cat "/sys/class/net/$br/address")" ];
}
stop(){
 [ -d "$stage" ] || return 0
 mkdir "$stage/stop.lock" 2>/dev/null || return 0
 trap 'rmdir "$stage/stop.lock" 2>/dev/null || true' EXIT
 rule -C >/dev/null 2>&1 && rule -D || true
 pingrule -C >/dev/null 2>&1 && pingrule -D || true
 for port in 5202 5203 5204 5205; do
  [ -r "$stage/pid.$port" ] || continue
  read -r pid birth < "$stage/pid.$port"
  case "$pid:$birth" in *[!0-9:]*|'') continue;; esac
  [ -r "/proc/$pid/stat" ] && [ "$(ticks "$pid")" = "$birth" ] || continue
  [ "$(readlink "/proc/$pid/exe")" = /usr/bin/iperf3 ] || continue
  tr '\000' ' ' < "/proc/$pid/cmdline" | grep -Fq -- "-s -B $ip -p $port" || continue
  kill "$pid" 2>/dev/null || true
 done
 echo restored > "$stage/restored"
}
case "${1:-}" in
start)
 [ ! -e "$stage" ] && [ -e "/sys/class/net/$br/ifindex" ]
 [ "$(cat "/sys/class/net/$br/mtu")" = 1500 ]
 [ "$(ip -o -4 addr show dev "$br" | grep -c "$ip/29")" = 1 ]
 [ "$(ip route get "$peer" from "$ip" | awk '/dev/{print $5;exit}')" = "$br" ]
 [ "$(ip -4 route get 10.98.98.1 from 10.98.98.2 | awk '/dev/{print $5;exit}')" = wmbhsta0 ]
 [ "$(ls "/sys/class/net/$br/brif" | wc -l)" -le 2 ]
 ! rule -C >/dev/null 2>&1
 ! pingrule -C >/dev/null 2>&1
 for port in 5202 5203 5204 5205; do ! netstat -lnt | grep -q "$ip:$port "; done
 mkdir -m 700 "$stage"
 cat /proc/sys/kernel/random/boot_id > "$stage/boot"
 cat "/sys/class/net/$br/ifindex" > "$stage/ifindex"
 cat "/sys/class/net/$br/address" > "$stage/mac"
 echo $(( $(up) + 200 )) > "$stage/due"
 nohup sh "$0" watch > "$stage/watch.log" 2>&1 </dev/null & echo $! > "$stage/watch.pid"
 owned
 rule -I
 pingrule -I
 for port in 5202 5203 5204 5205; do
  before="$(pgrep iperf3 | tr '\n' ' ')"
  iperf3 -s -B "$ip" -p "$port" -D
  sleep 1
  found=''
  for pid in $(pgrep iperf3); do
   case " $before " in *" $pid "*) continue;; esac
   [ "$(readlink "/proc/$pid/exe")" = /usr/bin/iperf3 ] && found=$pid
  done
  [ -n "$found" ]
  echo "$found $(ticks "$found")" > "$stage/pid.$port"
 done
 echo "ready=$ip ports=5202-5205 due=$(cat "$stage/due")";;
watch)
 [ -r "$stage/due" ] || exit 0
 while [ "$(up)" -lt "$(cat "$stage/due")" ] && [ ! -f "$stage/stop" ]; do sleep 1; done
 stop;;
stop) touch "$stage/stop"; stop;;
*) exit 2;;
esac
