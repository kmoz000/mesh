#!/bin/sh
# Read-only root 5 GHz path identity gate. One-shot T2 smoke only.
set -eu
[ "$#" -eq 4 ] || exit 2
boot=$1
bridge_ifindex=$2
radio_ifindex=$3
peer_mac=$4
boot_read=$(cat /proc/sys/kernel/random/boot_id) || exit 2
bridge_read=$(cat /sys/class/net/br-lan/ifindex) || exit 2
radio_read=$(cat /sys/class/net/wmbh1/ifindex) || exit 2
[ "$boot_read" = "$boot" ] && [ "$bridge_read" = "$bridge_ifindex" ] &&
  [ "$radio_read" = "$radio_ifindex" ] || exit 2
[ "$peer_mac" = 06:03:7f:12:4b:4b ] || exit 2

route=$(ip -4 route get 10.99.99.2 from 10.99.99.1) || exit 2
printf '%s\n' "$route" | awk '
  NR == 1 {
    route_ok = NF == 7 && $1 == "10.99.99.2" && $2 == "from" &&
      $3 == "10.99.99.1" && $4 == "dev" && $5 == "br-lan" &&
      $6 == "uid" && $7 == "0"
    next
  }
  NR == 2 { cache_ok = NF == 1 && $1 == "cache"; next }
  { extra = 1 }
  END { exit !(route_ok && !extra && (NR == 1 || (NR == 2 && cache_ok))) }
' || exit 2

neighbor=$(ip neigh show 10.99.99.2 dev br-lan) || exit 2
printf '%s\n' "$neighbor" | awk -v mac="$peer_mac" '
  NR == 1 {
    if (NF == 4) ok = $1 == "10.99.99.2" && $2 == "lladdr" &&
      tolower($3) == mac && $4 == "REACHABLE"
    if (NF == 6) ok = $1 == "10.99.99.2" && $2 == "dev" &&
      $3 == "br-lan" && $4 == "lladdr" && tolower($5) == mac &&
      $6 == "REACHABLE"
  }
  END { exit !(NR == 1 && ok) }
' || exit 2

fdb=$(bridge fdb show br br-lan) || exit 2
printf '%s\n' "$fdb" | awk -v mac="$peer_mac" '
  tolower($1) == mac {
    seen++
    if ($2 != "dev" || $3 != "wmbh1" || $4 != "master" || $5 != "br-lan") bad=1
  }
  END { exit !(seen == 1 && !bad) }
' || exit 2
printf 'guard_ok boot=%s bridge_ifindex=%s radio_ifindex=%s peer=%s path=wmbh1\n' \
  "$boot" "$bridge_ifindex" "$radio_ifindex" "$peer_mac"
