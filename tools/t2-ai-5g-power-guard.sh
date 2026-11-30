#!/bin/sh
# Bounded TX power treatment on one owned 5 GHz AP; original numeric readback restored.
set -eu
umask 077
stage=/tmp/ca-ai-txpwr
up() { cut -d. -f1 /proc/uptime; }
power() { iw dev "$1" info | sed -n 's/^[[:space:]]*txpower \([0-9.]*\) dBm.*/\1/p'; }
owned() { [ -r "$stage/owner" ] && [ "$(cat "$stage/owner")" = "$1" ]; }
ap_identity() {
 ap=$(cat "$stage/ap")
 [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$stage/boot")" ] &&
 [ "$(cat "/sys/class/net/$ap/ifindex")" = "$(cat "$stage/ap-index")" ] &&
 [ "$(basename "$(readlink "/sys/class/net/$ap/phy80211")")" = phy2 ]
}
stock_empty() {
 for dev in ath1 wmbh1 wmml1; do
  [ -e "/sys/class/net/$dev" ] || continue
  [ -z "$(iw dev "$dev" station dump)" ] || return 1
  wlanconfig "$dev" list sta | awk 'NF{if(++n!=1||$1!="ADDR"||$2!="AID")bad=1} END{exit(n!=1||bad)}' || return 1
 done
}
restore() {
 [ -r "$stage/boot" ] && [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$stage/boot")" ] || return 1
 [ "$(cat /sys/class/net/ath1/ifindex)" = "$(cat "$stage/stock-index")" ] || return 1
 if ap_identity 2>/dev/null; then
  iw dev "$(cat "$stage/ap")" set txpower auto || return 1
  [ "$(power "$(cat "$stage/ap")")" = "$(cat "$stage/original-ap")" ] || return 1
 fi
 if [ "$(power ath1)" != "$(cat "$stage/original")" ]; then
  stock_empty && iw dev ath1 set txpower auto || return 1
 fi
 [ "$(power ath1)" = "$(cat "$stage/original")" ] || return 1
 : > "$stage/restored"
}
case "${1:-}" in
start)
 [ "$0" = "$stage/guard" ] && [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] && [ ! -L "$stage" ] || exit 2
 ap=$2
 case "$ap" in cap????????1) ;; *) exit 2;; esac
 [ "$(basename "$(readlink "/sys/class/net/$ap/phy80211")")" = phy2 ]
 [ -n "$(power ath1)" ] && [ -n "$(power "$ap")" ]
 stock_empty
 [ ! -e "$stage/owner" ] && [ ! -e "$stage/restored" ] || exit 2
 cat /proc/sys/kernel/random/boot_id > "$stage/boot"
 cat "/sys/class/net/$ap/ifindex" > "$stage/ap-index"
 cat /sys/class/net/ath1/ifindex > "$stage/stock-index"
 echo "$ap" > "$stage/ap"
 power ath1 > "$stage/original"
 power "$ap" > "$stage/original-ap"
 token=$(cat /proc/sys/kernel/random/uuid)
 echo "$token" > "$stage/owner"
 echo $(( $(up) + 165 )) > "$stage/deadline"
 nohup sh "$0" watch "$token" > "$stage/watch.log" 2>&1 </dev/null & watcher=$!
 echo "$watcher" > "$stage/watch.pid"
 i=0
 until [ -r "$stage/ready" ] && [ "$(cat "$stage/ready")" = "$watcher" ] && kill -0 "$watcher" 2>/dev/null; do
  i=$((i+1)); [ "$i" -lt 8 ] || exit 2; sleep 1
 done
 echo "power_guard_armed deadline=$(cat "$stage/deadline") stock_dbm=$(cat "$stage/original") private_dbm=$(cat "$stage/original-ap")"
 ;;
limit)
 [ ! -e "$stage/restored" ] && owned "$(cat "$stage/owner")" && ap_identity || exit 2
 mbm=$2
 case "$mbm" in 1500|500|0) ;; *) exit 2;; esac
 [ "$(up)" -lt "$(( $(cat "$stage/deadline") - 10 ))" ] || exit 2
 iw dev "$(cat "$stage/ap")" set txpower limit "$mbm"
 echo "uptime=$(cut -d' ' -f1 /proc/uptime) requested_limit_mbm=$mbm ap_dbm=$(power "$(cat "$stage/ap")") stock_dbm=$(power ath1)"
 ;;
restore) restore ;;
watch)
 token=$2
 echo "$$" > "$stage/ready"
 while owned "$token" && [ ! -e "$stage/restored" ] && [ "$(up)" -lt "$(cat "$stage/deadline")" ]; do sleep 1; done
 if owned "$token" && [ ! -e "$stage/restored" ]; then
  i=0; until restore; do i=$((i+1)); [ "$i" -lt 4 ] || exit 1; sleep 1; done
 fi
 ;;
*) exit 2 ;;
esac
