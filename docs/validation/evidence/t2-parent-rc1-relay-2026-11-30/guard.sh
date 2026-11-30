#!/bin/sh
# One bounded, Ethernet-administered RC1 agent admission on the existing T2 STA.
set -eu
umask 077
d=/tmp/ca-parent-rc1-relay
bin=$d/cameshd
now(){ awk '{print int($1)}' /proc/uptime; }
ident(){
 cat /proc/sys/kernel/random/boot_id
 sha256sum /etc/config/wmesh /etc/config/wireless
 cat /sys/class/net/wmbhsta0/ifindex /sys/class/net/wmbhsta0/address
}
path_ok(){
 [ "$(cat /sys/class/net/eth0/carrier)" = 1 ] &&
 [ "$(cat /sys/class/net/wmbhsta0/ifindex)" = 350 ] &&
 [ "$(cat /sys/class/net/wmbhsta0/address)" = 00:03:7f:12:1b:1b ] &&
 ip -4 addr show dev wmbhsta0 | grep -q 'inet 10.98.98.2/30' &&
 iw dev wmbhsta0 link | grep -q 'Connected to 02:03:7f:12:dd:df' &&
 ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0' &&
 ping -I 10.98.98.2 -c 1 -W 2 10.98.98.1 >/dev/null
}
status_ok(){
 s=$(wpa_cli -i wmbhsta0 status 2>/dev/null)
 printf '%s\n' "$s" | grep -qx 'wpa_state=COMPLETED' &&
 printf '%s\n' "$s" | grep -qx 'bssid=02:03:7f:12:dd:df' &&
 printf '%s\n' "$s" | grep -qx 'ssid=wmesh-bh' &&
 printf '%s\n' "$s" | grep -qx 'freq=6595' &&
 printf '%s\n' "$s" | grep -qx 'id=0' &&
 printf '%s\n' "$s" | grep -qx 'key_mgmt=SAE' &&
 [ "$(wpa_cli -i wmbhsta0 list_networks 2>/dev/null | grep -c '\[CURRENT\]')" = 1 ]
}
restore(){
 (
 exec 9>"$d/lock"; flock -x 9
 [ -e "$d/restored" ] && exit 0
 [ "$(cat /proc/sys/kernel/random/boot_id)" = "$(head -1 "$d/identity")" ] || { echo boot_changed; exit 1; }
 if [ -r "$d/new.pid" ]; then
  p=$(cat "$d/new.pid")
  if [ -r "/proc/$p/cmdline" ] && tr '\000' ' ' <"/proc/$p/cmdline" | grep -q "$bin agent"; then
   kill "$p" 2>/dev/null || true
   i=0; while kill -0 "$p" 2>/dev/null && [ "$i" -lt 8 ]; do sleep 1; i=$((i+1)); done
  fi
 fi
 if ! pidof wmeshd >/dev/null 2>&1; then /etc/init.d/wmeshd start; fi
 i=0; until pidof wmeshd >/dev/null 2>&1 && path_ok; do i=$((i+1)); [ "$i" -lt 20 ] || { echo restore_failed; exit 1; }; sleep 1; done
 rm -f "$d/owner-marker"
 : >"$d/restored"
 echo stock_restored
 )
}
case "${1:-}" in
check)
 [ "$(id -u)" = 0 ] && [ "$(stat -c '%u:%a' "$d")" = 0:700 ] && [ "$(stat -c '%u:%a' "$bin")" = 0:700 ]
 [ "$(sha256sum "$bin" | cut -d' ' -f1)" = ea850862469a017c35068491759fe7d4e2728cdfd6a9aa3ec16f24a06f8050c8 ]
 [ ! -e "$d/identity" ] && [ ! -e "$d/owner-marker" ] && [ ! -e "$d/new.pid" ]
 [ "$(pidof wmeshd | wc -w)" = 1 ] && ! pidof cameshd >/dev/null 2>&1
 [ "$(sha256sum /usr/sbin/wmeshd | cut -d' ' -f1)" = 921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647 ]
 path_ok && status_ok
 "$bin" parent-capable relay -source-ip 10.98.98.2 -root-ip 10.98.98.1 -station-if wmbhsta0
 echo preflight_ok
 ;;
start)
 set -- ${SSH_CONNECTION:-}
 [ "$#" = 4 ] && [ "$1" = 192.168.24.250 ] && [ "$3" = 192.168.24.252 ] && [ "$4" = 22 ] || { echo ethernet_ssh_required; exit 2; }
 sh "$d/guard" check
 ident >"$d/identity"
 due=$(( $(now) + 155 )); echo "$due" >"$d/deadline"
 nohup sh "$d/guard" watch >"$d/watch.log" 2>&1 </dev/null & echo $! >"$d/watch.pid"
 i=0; until [ -e "$d/ready" ]; do i=$((i+1)); [ "$i" -lt 5 ] || exit 2; sleep 1; done
 echo "watchdog=$(cat "$d/watch.pid") deadline=$due"
 /etc/init.d/wmeshd stop
 i=0; while pidof wmeshd >/dev/null 2>&1 && [ "$i" -lt 8 ]; do i=$((i+1)); sleep 1; done
 if pidof wmeshd >/dev/null 2>&1 || ! path_ok || ! status_ok; then restore; echo station_changed_after_park; exit 3; fi
 printf 'ifname=wmbhsta0\nifindex=350\nnetwork_id=0\nbssid=02:03:7f:12:dd:df\n' >"$d/owner-marker"
 chmod 600 "$d/owner-marker"
 net=$(uci -q get wmesh.global.net)
 [ "${#net}" = 16 ] || { restore; exit 3; }
 nohup env WMESH_BACKHAUL_SSID=wmesh-bh WMESH_BACKHAUL_RADIO=wifi2 \
  WMESH_BACKHAUL_STA_IF=wmbhsta0 WMESH_BACKHAUL_KEY_FILE=/etc/wmeshd/net.key \
  WMESH_BACKHAUL_FREQ=6595 "$bin" agent -net "$net" \
  -controller-id 38000000000000000000000000000038 \
  -id 39000000000000000000000000000039 \
  -key-file /etc/wmeshd/control.key -key-id 1 \
  -status "$d/agent-status.json" -duration 120 \
  -protocol-v3-experimental -parent-trial-experimental \
  -parent-trial-discovered-target-experimental \
  -parent-trial-root-ip 10.98.98.1 -parent-trial-source-ip 10.98.98.2 \
  -parent-trial-owner-marker "$d/owner-marker" >"$d/agent.log" 2>&1 </dev/null &
 p=$!; echo "$p" >"$d/new.pid"; : >"$d/started"
 sleep 2
 if ! kill -0 "$p" 2>/dev/null || ! path_ok; then restore; echo rc1_or_path_failed; exit 4; fi
 echo "rc1_agent_pid=$p"
 ;;
watch)
 : >"$d/ready"
 due=$(cat "$d/deadline")
 while [ "$(now)" -lt "$due" ] && [ ! -e "$d/restored" ]; do
  if [ -e "$d/started" ] && [ -r "$d/new.pid" ]; then
   p=$(cat "$d/new.pid"); if ! kill -0 "$p" 2>/dev/null; then break; fi
  fi
  sleep 1
 done
 [ -e "$d/restored" ] || restore
 ;;
restore) restore ;;
*) exit 2;;
esac
