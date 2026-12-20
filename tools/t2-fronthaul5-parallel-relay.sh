#!/bin/sh
# Private 5 GHz client server fixture, four independent iperf3 processes.
set -eu
umask 077
stage=/tmp/ca-fr5-parallel
ns=caclient88
br=cab88
up(){ cut -d. -f1 /proc/uptime; }
ticks(){ sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
owned(){
 [ -f "$stage/boot" ] && [ "$(cat "$stage/boot")" = "$(cat /proc/sys/kernel/random/boot_id)" ] &&
 [ -r "$stage/br-ifindex" ] && [ -e /sys/class/net/$br ] &&
 [ "$(cat "$stage/br-ifindex")" = "$(cat /sys/class/net/$br/ifindex)" ] &&
 [ "$(cat "$stage/br-mac")" = "$(cat /sys/class/net/$br/address)" ];
}
stop(){
 [ -d "$stage" ] || return 0
 mkdir "$stage/stop.lock" 2>/dev/null || return 0
 trap 'rmdir "$stage/stop.lock" 2>/dev/null || true' EXIT
 touch "$stage/stop-native"
 i=0
 while [ "$i" -lt 8 ] && [ -d /sys/class/net/$br/brif ] && [ "$(ls /sys/class/net/$br/brif)" != car88 ]; do sleep 1; i=$((i+1)); done
 for port in 5202 5203 5204 5205; do
  f="$stage/pid.$port"
  [ -r "$f" ] || continue
  read -r p t < "$f"
  case "$p:$t" in *[!0-9:]*|'') continue;; esac
  [ -r "/proc/$p/stat" ] || continue
  [ "$(ticks "$p")" = "$t" ] || continue
  [ "$(readlink "/proc/$p/exe")" = /usr/bin/iperf3 ] || continue
  tr '\000' ' ' < "/proc/$p/cmdline" | grep -Fq -- "-s -B 198.18.88.4 -p $port" || continue
  kill "$p" 2>/dev/null || true
 done
 sleep 1
 if owned && [ "$(ls /sys/class/net/$br/brif)" = car88 ]; then
  ip netns del "$ns" 2>/dev/null || true
  ip link del car88 2>/dev/null || true
  ip link del "$br" 2>/dev/null || true
 fi
 [ ! -e /sys/class/net/$br ] && echo restored > "$stage/restore.receipt"
}
case "${1:-}" in
start)
 [ ! -e "$stage" ] && [ ! -e /sys/class/net/$br ] && [ ! -e /var/run/netns/$ns ] && [ ! -e /sys/class/net/car88 ]
 [ "$(cat /sys/class/net/eth0/carrier)" = 1 ]
 [ "$(ip -4 route get 10.98.98.1 from 10.98.98.2 | awk '/dev/{print $5;exit}')" = wmbhsta0 ]
 [ "$(cat /sys/class/net/ath1/mtu)" = 1500 ]
 mkdir -m 700 "$stage"
 cat /proc/sys/kernel/random/boot_id > "$stage/boot"
 echo $(( $(up) + 270 )) > "$stage/due"
 nohup sh "$0" watch > "$stage/watch.log" 2>&1 </dev/null & echo $! > "$stage/watch.pid"
 ip link add "$br" type bridge
 ip link set "$br" mtu 1500
 ip link set "$br" up
 ip addr add 198.18.88.2/29 dev "$br"
 cat /sys/class/net/$br/ifindex > "$stage/br-ifindex"
 ip link add car88 type veth peer name cac88
 ip netns add "$ns"
 ip link set cac88 netns "$ns"
 ip link set car88 master "$br"
 ip link set car88 up
 ip -n "$ns" link set lo up
 ip -n "$ns" link set cac88 up
 ip -n "$ns" addr add 198.18.88.4/29 dev cac88
 # The bridge inherits its first port MAC on this QSDK kernel. Snapshot identity afterward.
 cat /sys/class/net/$br/address > "$stage/br-mac"
 printf '%s %s\n' "$br" "$(cat "$stage/br-mac")" > "$stage/bridge"
 cp "$stage/br-ifindex" "$stage/bridge-index"
 for port in 5202 5203 5204 5205; do
  before="$(ip netns pids "$ns" | tr '\n' ' ')"
  ip netns exec "$ns" iperf3 -s -B 198.18.88.4 -p "$port" -D
  sleep 1
  found=''
  for p in $(ip netns pids "$ns"); do
   case " $before " in *" $p "*) continue;; esac
   [ "$(readlink "/proc/$p/exe")" = /usr/bin/iperf3 ] || continue
   found=$p
  done
  [ -n "$found" ]
  echo "$found $(ticks "$found")" > "$stage/pid.$port"
 done
 echo "ready bridge=$br addr=198.18.88.2/29 server=198.18.88.4 ports=5202-5205 due=$(cat "$stage/due")";;
watch)
 [ -r "$stage/due" ] || exit 0
 while [ "$(up)" -lt "$(cat "$stage/due")" ] && [ ! -e "$stage/stop-native" ]; do sleep 1; done
 stop;;
stop) stop;;
*) exit 2;;
esac
