#!/bin/sh
# Bounded RPS A/B/A on relay's existing wmbhsta0 receive queues only.
set -eu
umask 077
stage=$(pwd -P)
case "$stage" in /tmp/ca-bh6-rps39.??????) ;; *) exit 2;; esac
[ "$(stat -c '%u:%a' "$stage")" = 0:700 ]
base=/sys/class/net/wmbhsta0
qs='rx-0 rx-1 rx-2 rx-3'
up(){ cut -d. -f1 /proc/uptime; }
identify(){ cat /proc/sys/kernel/random/boot_id "$base/ifindex" "$base/address" /sys/devices/system/cpu/online; readlink "$base/phy80211"; sha256sum /etc/config/wireless; }
healthy(){
 [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
 ip route get 192.168.24.250 | grep -q ' dev eth0 ' &&
 ip route get 10.98.98.1 from 10.98.98.2 | grep -q ' dev wmbhsta0 ' &&
 ping -I 10.98.98.2 -c1 -W1 10.98.98.1 >/dev/null
}
masks(){ for q in $qs; do printf '%s ' "$q"; cat "$base/queues/$q/rps_cpus"; done; }
restore(){
 (
 exec 9>lock; flock -x 9
 [ "$(identify)" = "$(cat ident)" ] || exit 2
 for q in $qs; do
  p="$base/queues/$q/rps_cpus"
  old=$(awk -v q="$q" '$1==q{print $2}' original)
  now=$(cat "$p")
  if [ "$now" = b ]; then printf '%s\n' "$old" > "$p" || :; [ "$(cat "$p")" = "$old" ] || exit 3
  elif [ "$now" != "$old" ]; then echo "unexpected externally changed $q $now" >&2; exit 3
  fi
 done
 [ "$(masks)" = "$(cat original)" ]
 : > restored
 )
}
case "${1:-}" in
start)
 [ ! -e ident ] && [ "$(cat /sys/devices/system/cpu/online)" = 0-3 ]
 [ "$(cat "$base/address")" = 00:03:7f:12:1b:1b ]
 [ ! -e "$base/master" ]
 [ "$(iw dev wmbhsta0 info | sed -n 's/.*channel \([0-9]*\) (\([0-9]*\) MHz), width: \([0-9]*\).*/\2:\3/p')" = 6595:160 ]
 healthy
 identify > ident; masks > original
 for q in $qs; do [ "$(cat "$base/queues/$q/rps_cpus")" = 0 ]; [ "$(cat "$base/queues/$q/rps_flow_cnt")" = 0 ]; done
 echo $(( $(up) + 195 )) > due
 nohup sh ./guard watch </dev/null > watch.log 2>&1 & owner=$!
 i=0; until [ -f ready ] && [ "$(cat ready)" = "$owner" ] && kill -0 "$owner"; do i=$((i+1)); [ "$i" -lt 4 ] || exit 2; sleep 1; done
 echo "armed watchdog=$owner until=$(cat due)";;
apply)
 [ -n "${SSH_CONNECTION:-}" ] && case "$SSH_CONNECTION" in '192.168.24.250 '*'192.168.24.252 22') :;; *) exit 2;; esac
 (
 exec 9>lock; flock -x 9
 [ ! -e restored ] && [ ! -e attempted ] && [ "$(identify)" = "$(cat ident)" ]
 [ "$(masks)" = "$(cat original)" ] && healthy && kill -0 "$(cat ready)" && [ "$(up)" -lt "$(( $(cat due) - 20 ))" ]
 : > attempted
 for q in $qs; do printf 'b\n' > "$base/queues/$q/rps_cpus" || :; [ "$(cat "$base/queues/$q/rps_cpus")" = b ] || exit 2; done
 : > applied
 ) || { restore; exit 3; }
 masks;;
restore) restore; masks;;
watch)
 echo "$$" > ready
 while [ "$(up)" -lt "$(cat due)" ] && [ ! -e restored ]; do
  if [ -e applied ]; then healthy || break; fi
  sleep 1
 done
 restore;;
*) exit 2;;
esac
