#!/bin/sh
# Disposable relay-side native 4-address forwarding trial. No UCI edits.
set -eu
set +x
umask 077
dir=${WMESH_NATIVE4_STATE_DIR:-/tmp/ca-native4}
owner=$dir/owner
sta=csta88
bridge=cab88
ns=caclient88
apctrl=/var/run/hostapd-wifi1
bssid=0e:03:7f:12:41:41
case "${1:-}" in
arm) token=$(cat /proc/sys/kernel/random/uuid) ;;
watch|lease-check) token=${2:-} ;;
*) token=$(cat "$owner" 2>/dev/null || true) ;;
esac

owned() { [ -n "$token" ] && [ -f "$owner" ] && [ "$(cat "$owner")" = "$token" ]; }
channel() { iw dev ath1 info | sed -n 's/^[[:space:]]*channel /channel /p' | head -1; }
uptime_s() { cut -d' ' -f1 /proc/uptime | cut -d. -f1; }
switch() {
 hostapd_cli -p "$apctrl" -i ath1 chan_switch 5 "$1" sec_channel_offset=1 "center_freq1=$2" bandwidth=80 vht | grep -qx OK
}
proc_ticks() { sed 's/^.*) //' "/proc/$1/stat" 2>/dev/null | awk '{print $20}'; }
stop_owned_agent() {
 [ -r "$dir/agent.pid" ] || return 0
 [ -r "$dir/agent.exe" ] || return 1
 p=$(cat "$dir/agent.pid")
 exe=$(cat "$dir/agent.exe")
 case "$p" in ''|*[!0-9]*) return 1;; esac
 [ -r "/proc/$p/stat" ] || return 0
 if [ -r "$dir/agent.start_ticks" ]; then
  [ "$(proc_ticks "$p")" = "$(cat "$dir/agent.start_ticks")" ] || return 0
 fi
 first=$(tr '\000' '\n' < "/proc/$p/cmdline" | sed -n '1p')
 second=$(tr '\000' '\n' < "/proc/$p/cmdline" | sed -n '2p')
 [ "$first" = "$exe" ] && [ "$second" = agent ] || return 1
 kill "$p" 2>/dev/null || true
 i=0
 while [ "$i" -lt 8 ] && [ -r "/proc/$p/stat" ] &&
  { [ ! -r "$dir/agent.start_ticks" ] || [ "$(proc_ticks "$p")" = "$(cat "$dir/agent.start_ticks")" ]; } &&
  [ "$(sed 's/^.*) //' "/proc/$p/stat" | awk '{print $1}')" != Z ]; do
  sleep 1; i=$((i+1))
 done
 if [ -r "/proc/$p/stat" ] &&
  { [ ! -r "$dir/agent.start_ticks" ] || [ "$(proc_ticks "$p")" = "$(cat "$dir/agent.start_ticks")" ]; } &&
  [ "$(sed 's/^.*) //' "/proc/$p/stat" | awk '{print $1}')" != Z ]; then
  kill -9 "$p" 2>/dev/null || true
 fi
}
restore() {
 owned || return 0
 mkdir "$dir/restore.lock" 2>/dev/null || return 1
 trap 'rmdir "$dir/restore.lock" 2>/dev/null || true' EXIT
 stop_owned_agent || return 1
 if [ -r "$dir/udhcpc.pid" ]; then
  p=$(cat "$dir/udhcpc.pid")
  if [ -r "/proc/$p/cmdline" ] && tr '\000' ' ' < "/proc/$p/cmdline" | grep -q 'udhcpc.*cac88'; then kill "$p" 2>/dev/null || true; fi
 fi
 ip netns del "$ns" 2>/dev/null || true
 ip link del car88 2>/dev/null || true
 ip link del eth0.4091 2>/dev/null || true
 ip link del "$bridge" 2>/dev/null || true
 if [ -r "$dir/wpa.pid" ]; then
  p=$(cat "$dir/wpa.pid")
  if [ -r "/proc/$p/cmdline" ] && tr '\000' ' ' < "/proc/$p/cmdline" | grep -q 'wpa_supplicant.*csta88'; then kill "$p" 2>/dev/null || true; fi
 fi
 sleep 1
 wpa_cli -g /var/run/wpa_supplicantglobal raw 'IFNAME=csta88 REMOVE_NETWORK all' >/dev/null 2>&1 || true
 wpa_cli -g /var/run/wpa_supplicantglobal raw 'INTERFACE_REMOVE csta88' >/dev/null 2>&1 || true
 iw dev "$sta" del 2>/dev/null || true
 if [ "$(channel)" != 'channel 116 (5580 MHz), width: 80 MHz, center1: 5610 MHz' ]; then
  switch 5580 5610 || return 1
  i=0
  while [ "$i" -lt 95 ]; do
   [ "$(channel)" = 'channel 116 (5580 MHz), width: 80 MHz, center1: 5610 MHz' ] && break
   sleep 1; i=$((i+1))
  done
  [ "$(channel)" = 'channel 116 (5580 MHz), width: 80 MHz, center1: 5610 MHz' ] || return 1
 fi
 rm -f "$owner"
 echo restored
}
case "${1:-}" in
preflight)
 [ "$(cat /sys/class/net/eth0/carrier)" = 1 ]
 ip -4 route get 10.255.255.38 | grep -q 'dev wantastic0'
 ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0'
 [ "$(channel)" = 'channel 116 (5580 MHz), width: 80 MHz, center1: 5610 MHz' ]
 [ ! -e /sys/class/net/$sta ] && [ ! -e /sys/class/net/$bridge ] && [ ! -e /sys/class/net/car88 ] && [ ! -e /sys/class/net/eth0.4091 ]
 [ ! -f "$owner" ]
 [ -f /tmp/ca-native4.sae ] && [ ! -L /tmp/ca-native4.sae ]
 case "$(stat -c '%u:%a:%s' /tmp/ca-native4.sae)" in 0:600:49|0:600:65) ;; *) exit 1;; esac
 if iw dev ath1 station dump | grep -q '^Station '; then echo ath1_has_client >&2; exit 1; fi
 echo preflight_ok
 ;;
arm)
 sh "$0" preflight
 lease=${WMESH_NATIVE4_LEASE_SECS:-300}
 case "$lease" in 180|240|300|420) ;; *) exit 2;; esac
 mkdir -p "$dir"
 chmod 700 "$dir"
 echo "$token" > "$owner"
 echo $(( $(uptime_s) + lease )) > "$dir/deadline"
 cat /proc/sys/kernel/random/boot_id > "$dir/boot-id"
 sha256sum /etc/config/wireless | awk '{print $1}' > "$dir/wireless.sha256"
 nohup sh "$0" watch "$token" > "$dir/watch.log" 2>&1 </dev/null & echo $! > "$dir/watch.pid"
 switch 5745 5775
 i=0
 while [ "$i" -lt 20 ]; do
  [ "$(channel)" = 'channel 149 (5745 MHz), width: 80 MHz, center1: 5775 MHz' ] && break
  sleep 1; i=$((i+1))
 done
 [ "$(channel)" = 'channel 149 (5745 MHz), width: 80 MHz, center1: 5775 MHz' ]
 echo csa_ready
 ;;
join)
 owned
 [ "$(channel)" = 'channel 149 (5745 MHz), width: 80 MHz, center1: 5775 MHz' ]
 iw phy phy2 interface add "$sta" type managed
 ip link set "$sta" address 06:03:7f:12:46:46
 ip link set "$sta" up
 cfg80211tool "$sta" wds 1
 cfg80211tool_mesh "$sta" map 1
 cfg80211tool_mesh "$sta" MapBSSType 128
 add_cmd=$(printf 'INTERFACE_ADD csta88\t\tnl80211\t/var/run/wpa_supplicant')
 wpa_cli -g /var/run/wpa_supplicantglobal raw "$add_cmd" | tail -1 | grep -qx OK
 echo station_staged
 ;;
client)
 owned
 iw dev "$sta" info | grep -q '4addr: on'
 native_mtu=$(cat /sys/class/net/$sta/mtu)
 [ "$native_mtu" = "$(cat /sys/class/net/eth0/mtu)" ] && [ "$native_mtu" = 1500 ] || exit 1
 ip link add "$bridge" type bridge
 ip link set "$bridge" mtu "$native_mtu"
 ip link set "$sta" master "$bridge"
 ip link set "$bridge" up
 ip addr add 198.18.88.2/29 dev "$bridge"
 ip link add car88 type veth peer name cac88
 ip netns add "$ns"
 ip link set cac88 netns "$ns"
 ip link set car88 master "$bridge"
 ip link set car88 up
 ip -n "$ns" link set lo up
 ip -n "$ns" link set cac88 address 02:ca:fe:88:00:03
 ip -n "$ns" link set cac88 up
 ip -n "$ns" addr add 198.18.88.3/29 dev cac88
 echo client_ready
 ;;
manager_client)
 owned
 iw dev "$sta" info | grep -q '4addr: on'
 native_mtu=$(cat /sys/class/net/$sta/mtu)
 [ "$native_mtu" = "$(cat /sys/class/net/eth0/mtu)" ] && [ "$native_mtu" = 1500 ] || exit 1
 ip link add "$bridge" type bridge
 ip link set "$bridge" mtu "$native_mtu"
 ip link set "$bridge" up
 ip addr add 198.18.88.2/29 dev "$bridge"
 ip link add car88 type veth peer name cac88
 ip netns add "$ns"
 ip link set cac88 netns "$ns"
 ip link set car88 master "$bridge"
 ip link set car88 up
 ip -n "$ns" link set lo up
 ip -n "$ns" link set cac88 address 02:ca:fe:88:00:03
 ip -n "$ns" link set cac88 up
 ip -n "$ns" addr add 198.18.88.3/29 dev cac88
 ip link add link eth0 name eth0.4091 type vlan id 4091
 ip link set eth0.4091 mtu "$native_mtu"
 ip link set eth0.4091 up
 [ ! -e /sys/class/net/eth0.4091/master ]
 [ ! -e /sys/class/net/csta88/master ]
 echo manager_client_ready_ports_detached
 ;;
manager_dhcp_client)
 sh "$0" manager_client
 ip -n "$ns" addr del 198.18.88.3/29 dev cac88
 [ -z "$(ip -n "$ns" -4 addr show dev cac88 | grep 'inet ')" ]
 echo manager_dhcp_client_ready_no_address
 ;;
agent_dhcp_client)
 # The isolated agent binds its control socket to this bridge before it forms
 # csta88 itself. Both upstream ports remain detached until its own Manager
 # selects one; the existing guard cleans every owned object on timeout.
 owned
 [ "$(channel)" = 'channel 149 (5745 MHz), width: 80 MHz, center1: 5775 MHz' ]
 [ ! -e /sys/class/net/$sta ] && [ ! -e /sys/class/net/$bridge ] &&
 [ ! -e /sys/class/net/car88 ] && [ ! -e /sys/class/net/eth0.4091 ]
 native_mtu=$(cat /sys/class/net/eth0/mtu)
 [ "$native_mtu" = 1500 ] || exit 1
 ip link add "$bridge" type bridge
 ip link set "$bridge" mtu "$native_mtu"
 ip link set "$bridge" up
 ip addr add 198.18.88.2/29 dev "$bridge"
 ip link add car88 type veth peer name cac88
 ip netns add "$ns"
 ip link set cac88 netns "$ns"
 ip link set car88 master "$bridge"
 ip link set car88 up
 ip -n "$ns" link set lo up
 ip -n "$ns" link set cac88 address 02:ca:fe:88:00:03
 ip -n "$ns" link set cac88 up
 ip link add link eth0 name eth0.4091 type vlan id 4091
 ip link set eth0.4091 mtu "$native_mtu"
 ip link set eth0.4091 up
 [ ! -e /sys/class/net/eth0.4091/master ]
 [ ! -e /sys/class/net/csta88 ]
 [ -z "$(ip -n "$ns" -4 addr show dev cac88 | grep 'inet ')" ]
 echo agent_dhcp_client_ready_ports_detached
 ;;
native_mtu_check)
 owned
 [ -e /sys/class/net/$sta ] && iw dev "$sta" info | grep -q '4addr: on'
 native_mtu=$(cat /sys/class/net/eth0/mtu)
 [ "$native_mtu" = 1500 ] || exit 1
 for iface in "$sta" "$bridge" eth0.4091 car88; do
  [ "$(cat "/sys/class/net/$iface/mtu")" = "$native_mtu" ] || exit 1
 done
 [ "$(ip -n "$ns" -o link show cac88 | sed -n 's/.*mtu \([0-9]*\).*/\1/p')" = "$native_mtu" ] || exit 1
 echo "native_mtu_ready=$native_mtu"
 ;;
start_agent)
 owned
 [ "$#" -eq 5 ] || exit 2
 [ -e /sys/class/net/$bridge ] && [ -e /sys/class/net/eth0.4091 ] && [ ! -e /sys/class/net/$sta ]
 [ ! -e "$dir/agent.pid" ]
 binary=$2 expected_hash=$3 secret=$4 seconds=$5
 case "$binary:$secret" in /tmp/*:/tmp/*) ;; *) exit 2;; esac
 case "$expected_hash" in *[!0-9a-f]*|'') exit 2;; esac
 [ "${#expected_hash}" -eq 64 ] || exit 2
 case "$seconds" in *[!0-9]*|'') exit 2;; esac
 [ "$seconds" -ge 30 ] && [ "$seconds" -le 360 ] || exit 2
 [ "$(( $(cat "$dir/deadline") - $(uptime_s) ))" -gt "$(( seconds + 15 ))" ] || exit 2
 [ -f "$binary" ] && [ ! -L "$binary" ] && [ "$(stat -c '%u:%a' "$binary")" = 0:700 ] || exit 2
 [ "$(sha256sum "$binary" | cut -d' ' -f1)" = "$expected_hash" ] || exit 2
 [ "$(stat -c '%u:%a:%s' "$secret")" = 0:600:32 ]
 printf '%s\n' "$binary" > "$dir/agent.exe"
 nohup env -i PATH=/usr/sbin:/usr/bin:/sbin:/bin \
  WMESH_BACKHAUL_SSID=camesh-trial-local WMESH_BACKHAUL_RADIO=wifi1 \
  WMESH_BACKHAUL_STA_IF=csta88 WMESH_BACKHAUL_BSSID="$bssid" \
  WMESH_BACKHAUL_FREQ=5745 WMESH_BACKHAUL_4ADDR=1 WMESH_BACKHAUL_MULTI_AP=1 \
  WMESH_BACKHAUL_KEY_FILE="$secret" WMESH_UPLINK_FAILOVER=1 \
  WMESH_UPLINK_BRIDGE="$bridge" WMESH_UPLINK_WIRED_IF=eth0.4091 \
  WMESH_UPLINK_HEALTH_TARGET=198.18.88.1 \
  "$binary" agent -net a7e7777766665555 \
  -id a7e77777666655554444333322221111 \
  -controller-id a7e77777666655550000111122223333 \
  -key-file "$secret" -control-interface "$bridge" -manage-aps=false \
  -status "$dir/agent-status.json" -duration "$seconds" \
  > "$dir/agent.log" 2>&1 </dev/null & p=$!
 echo "$p" > "$dir/agent.pid"
 i=0
 until [ -r "/proc/$p/stat" ] && [ -n "$(proc_ticks "$p")" ]; do
  i=$((i+1)); [ "$i" -lt 10 ] || exit 1; usleep 100000
 done
 proc_ticks "$p" > "$dir/agent.start_ticks"
 kill -0 "$p"
 echo "agent_started pid=$p"
 ;;
status)
 echo "owner=$(cat "$owner" 2>/dev/null || true) channel=$(channel)"
 ip -o link show "$sta" 2>/dev/null || true
 ip -o link show "$bridge" 2>/dev/null || true
 ;;
cleanup) restore ;;
lease-check) owned ;;
watch)
 while owned && [ "$(uptime_s)" -lt "$(cat "$dir/deadline")" ]; do sleep 1; done
 while owned; do restore && exit 0; sleep 3; done
 ;;
*) exit 2 ;;
esac
