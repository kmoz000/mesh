#!/bin/sh
# Bounded MTU comparison on one disposable 5 GHz AP and its private bridge.
set -eu
umask 077
stage=/tmp/ca-fr5-mtu-guard
bridge=cab88
server=car88
namespace=caclient88
uptime(){ cut -d. -f1 /proc/uptime; }
identity(){
 [ -r "$stage/boot" ] && [ "$(cat "$stage/boot")" = "$(cat /proc/sys/kernel/random/boot_id)" ] &&
 [ -r "$stage/ap" ] && [ -r "$stage/ap-index" ] && [ -r "$stage/ap-mac" ] &&
 [ -r "$stage/bridge-index" ] && [ -r "$stage/bridge-mac" ] &&
 [ -e "/sys/class/net/$(cat "$stage/ap")" ] &&
 [ "$(cat "/sys/class/net/$(cat "$stage/ap")/ifindex")" = "$(cat "$stage/ap-index")" ] &&
 [ "$(cat "/sys/class/net/$(cat "$stage/ap")/address")" = "$(cat "$stage/ap-mac")" ] &&
 [ "$(cat /sys/class/net/$bridge/ifindex)" = "$(cat "$stage/bridge-index")" ] &&
 [ "$(cat /sys/class/net/$bridge/address)" = "$(cat "$stage/bridge-mac")" ] &&
 [ "$(readlink "/sys/class/net/$(cat "$stage/ap")/master")" = "../$bridge" ] &&
 [ "$(readlink /sys/class/net/$server/master)" = "../$bridge" ] &&
 [ "$(ls /sys/class/net/$bridge/brif | sort | tr '\n' ' ')" = "$(printf '%s\n%s\n' "$(cat "$stage/ap")" "$server" | sort | tr '\n' ' ')" ];
}
current(){
 ap=$(cat "$stage/ap")
 printf 'ap=%s bridge=%s server=%s ns=%s\n' "$(cat /sys/class/net/$ap/mtu)" "$(cat /sys/class/net/$bridge/mtu)" "$(cat /sys/class/net/$server/mtu)" "$(ip -n "$namespace" -o link show cac88 | sed -n 's/.*mtu \([0-9]*\).*/\1/p')"
}
setall(){
 value=$1
 ap=$(cat "$stage/ap")
 if [ "$value" -gt 1500 ]; then
  ip link set "$ap" mtu "$value"
  ip link set "$server" mtu "$value"
  ip -n "$namespace" link set cac88 mtu "$value"
  ip link set "$bridge" mtu "$value"
 else
  ip link set "$bridge" mtu "$value"
  ip link set "$ap" mtu "$value"
  ip link set "$server" mtu "$value"
  ip -n "$namespace" link set cac88 mtu "$value"
 fi
 [ "$(cat /sys/class/net/$ap/mtu)" = "$value" ]
 [ "$(cat /sys/class/net/$bridge/mtu)" = "$value" ]
 [ "$(cat /sys/class/net/$server/mtu)" = "$value" ]
 [ "$(ip -n "$namespace" -o link show cac88 | sed -n 's/.*mtu \([0-9]*\).*/\1/p')" = "$value" ]
}
restore(){
 [ -d "$stage" ] || return 0
 mkdir "$stage/restore.lock" 2>/dev/null || return 0
 trap 'rmdir "$stage/restore.lock" 2>/dev/null || true' EXIT
 if identity; then setall 1500 && echo "restored $(uptime)" > "$stage/restored"; fi
}
case "${1:-}" in
 start)
  ap=${2:?private AP required}
  [ ! -e "$stage" ] && [ "$ap" != ath1 ] && [ -e "/sys/class/net/$ap" ]
  [ "$(iw dev "$ap" info | awk '/wiphy/{print $2;exit}')" = 2 ]
  [ "$(iw dev "$ap" info | awk '/type/{print $2;exit}')" = AP ]
  [ "$(cat /sys/class/net/$ap/mtu)" = 1500 ]
  [ "$(cat /sys/class/net/$bridge/mtu)" = 1500 ]
  [ "$(cat /sys/class/net/$server/mtu)" = 1500 ]
  [ "$(ip -n "$namespace" -o link show cac88 | sed -n 's/.*mtu \([0-9]*\).*/\1/p')" = 1500 ]
  [ "$(ip -d link show "$ap" | sed -n 's/.*maxmtu \([0-9]*\).*/\1/p' | head -1)" -ge 2200 ]
  [ "$(cat /sys/class/net/ath1/mtu)" = 1500 ]
  [ "$(cat /sys/class/net/wmbhsta0/mtu)" = 1500 ]
  mkdir -m 700 "$stage"
  cat /proc/sys/kernel/random/boot_id > "$stage/boot"
  echo "$ap" > "$stage/ap"
  cat /sys/class/net/$ap/ifindex > "$stage/ap-index"
  cat /sys/class/net/$ap/address > "$stage/ap-mac"
  cat /sys/class/net/$bridge/ifindex > "$stage/bridge-index"
  cat /sys/class/net/$bridge/address > "$stage/bridge-mac"
  echo $(( $(uptime) + 150 )) > "$stage/due"
  identity
  nohup sh "$0" watch > "$stage/watch.log" 2>&1 </dev/null & echo $! > "$stage/watch.pid"
  echo "armed due=$(cat "$stage/due") ap=$ap";;
 2200|1500)
  identity
  [ "$(uptime)" -lt "$(cat "$stage/due")" ]
  setall "$1"
  current;;
 status) identity; current;;
 stop) restore;;
 watch)
  [ -r "$stage/due" ] || exit 0
  while [ "$(uptime)" -lt "$(cat "$stage/due")" ] && [ ! -e "$stage/stop" ]; do sleep 1; done
  n=0
  while [ "$n" -lt 5 ] && [ ! -e "$stage/restored" ]; do (restore) || true; n=$((n+1)); sleep 1; done;;
 *) exit 2;;
esac
