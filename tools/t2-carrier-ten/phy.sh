#!/bin/sh
# One owned QSDK eth0 PHY port 1 trial, with a narrow Wi-Fi management rule.
set -eu
set +x
umask 077
dir=/tmp/ca-eth-rc7-flow-guard
self=$dir/guard
rule(){ iptables -C INPUT -s 10.98.98.1/32 -d 10.98.98.2/32 -i wmbhsta0 -p tcp --dport 22 -m comment --comment wmesh-bhssh-carrier10 -j ACCEPT; }
up(){ cut -d' ' -f1 /proc/uptime | cut -d. -f1; }
ident(){ cat /proc/sys/kernel/random/boot_id /sys/class/net/eth0/ifindex /sys/class/net/eth0/address /sys/class/net/wmbhsta0/ifindex; sha256sum /etc/config/network /etc/config/wireless; }
match(){ [ "$(ident)" = "$(cat "$dir/identity")" ]; }
wifi(){ ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0' && ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1 >/dev/null; }
port_up(){ ssdk_sh port linkstatus get 1 2>/dev/null | grep -q '\[Status\]:ENABLE'; }
port_poweron(){ ssdk_sh port poweron set 1 >"$dir/poweron.log" 2>&1; }
restore(){
  [ -f "$dir/owner" ] || return 0
  match || return 1
  if [ -f "$dir/fault.started" ] && { [ "$(cat /sys/class/net/eth0/carrier)" != 1 ] || ! port_up; }; then
    i=0
    while ! port_poweron; do i=$((i+1)); [ "$i" -lt 4 ] || return 1; sleep 1; done
  fi
  # The separate local SSH guard owns its rule.
  : > "$dir/restored"
}
case "${1:-}" in
start)
  [ "$(id -u)" = 0 ] && [ "$0" = "$self" ] || exit 2
  [ "$(stat -c '%u:%a' "$dir")" = 0:700 ] && [ "$(stat -c '%u:%a' "$self")" = 0:700 ] || exit 2
  [ ! -e "$dir/owner" ] && rule -C >/dev/null 2>&1 || exit 2
  [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] && [ "$(basename "$(readlink /sys/class/net/eth0/device)")" = 3a001000.dp1 ] || exit 2
  [ "$(ethtool eth0 | sed -n 's/^[[:space:]]*PHYAD: //p')" = 16 ] || exit 2
  [ "$(ethtool eth0 | sed -n 's/^[[:space:]]*Speed: //p')" = 100Mb/s ] || exit 2
  [ -z "$(readlink /sys/class/net/eth0/master 2>/dev/null || true)" ] && port_up && wifi || exit 2
  ident > "$dir/identity"
  cat /proc/sys/kernel/random/uuid > "$dir/owner"
  echo $(( $(up) + 70 )) > "$dir/deadline"
  nohup sh "$self" watch >"$dir/watch.log" 2>&1 </dev/null & watcher=$!
  i=0; until [ -f "$dir/ready" ] && [ "$(cat "$dir/ready")" = "$watcher" ] && kill -0 "$watcher"; do i=$((i+1)); [ "$i" -lt 4 ] || exit 2; sleep 1; done
  rule -C >/dev/null 2>&1 || exit 2
  echo "armed deadline=$(cat "$dir/deadline")"
  ;;
watch)
  echo $$ > "$dir/ready"
  while [ "$(up)" -lt "$(cat "$dir/deadline")" ] && [ ! -f "$dir/restored" ]; do sleep 1; done
  [ -f "$dir/restored" ] && exit 0
  for n in 1 2 3 4; do restore && exit 0; sleep 1; done
  exit 1
  ;;
approve)
  [ -f "$dir/owner" ] && match && rule -C >/dev/null 2>&1 && wifi || exit 2
  set -- ${SSH_CONNECTION:-}
  [ "$#" = 4 ] && [ "$1" = 10.98.98.1 ] && [ "$3" = 10.98.98.2 ] && [ "$4" = 22 ] || exit 2
  echo "$(up)" > "$dir/management.ok"
  echo management_verified
  ;;
fault)
  [ -f "$dir/owner" ] && [ -f "$dir/management.ok" ] && match && rule -C >/dev/null 2>&1 && wifi || exit 2
  [ "$(( $(up) - $(cat "$dir/management.ok") ))" -lt 60 ] || exit 2
  [ "$(( $(cat "$dir/deadline") - $(up) ))" -gt 30 ] || exit 2
  [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] && port_up || exit 2
  mkdir "$dir/cycle.lock" 2>/dev/null || exit 2
  trap 'rmdir "$dir/cycle.lock" 2>/dev/null || true' EXIT
  num=$(cat "$dir/cycle.number" 2>/dev/null || echo 0)
  num=$((num+1))
  [ "$num" -le 1 ] || exit 2
  printf '%s\n' "$num" > "$dir/cycle.number"
  : > "$dir/fault.started"
  carrier_file="$dir/carrier-$num.csv"
  action_file="$dir/action-$num.log"
  poweron_file="$dir/poweron-$num.log"
  echo 'uptime_s,carrier' > "$carrier_file"
  echo "cycle=$num start_uptime=$(cut -d' ' -f1 /proc/uptime)"
  ssdk_sh port poweroff set 1 >"$action_file" 2>&1 || exit 3
  i=0
  while [ "$i" -lt 80 ]; do printf '%s,%s\n' "$(cut -d' ' -f1 /proc/uptime)" "$(cat /sys/class/net/eth0/carrier 2>/dev/null || echo unknown)" >> "$carrier_file"; if [ "$i" -lt 35 ]; then { cut -d' ' -f1 /proc/uptime; ip -4 -o addr show | grep '198.18.210.2/' || echo private_addr_absent; ip -4 route show exact 198.18.213.1/32; } >> "$dir/route-state"; fi; usleep 100000; i=$((i+1)); done
  ssdk_sh port poweron set 1 >"$poweron_file" 2>&1 || exit 3
  i=0
  while [ "$i" -lt 100 ]; do
    carrier=$(cat /sys/class/net/eth0/carrier 2>/dev/null || echo unknown)
    printf '%s,%s\n' "$(cut -d' ' -f1 /proc/uptime)" "$carrier" >> "$carrier_file"
    [ "$carrier" = 1 ] && break
    usleep 100000; i=$((i+1))
  done
  [ "$carrier" = 1 ] && port_up && wifi || exit 4
  echo "cycle=$num carrier_restored uptime=$(cut -d' ' -f1 /proc/uptime)"
  ;;
restore)
  restore
  echo restored
  ;;
*) exit 2;;
esac
