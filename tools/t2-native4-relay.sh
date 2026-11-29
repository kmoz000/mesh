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
switch() {
 hostapd_cli -p "$apctrl" -i ath1 chan_switch 5 "$1" sec_channel_offset=1 "center_freq1=$2" bandwidth=80 vht | grep -qx OK
}
restore() {
 owned || return 0
 mkdir "$dir/restore.lock" 2>/dev/null || return 1
 trap 'rmdir "$dir/restore.lock" 2>/dev/null || true' EXIT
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
 mkdir -p "$dir"
 chmod 700 "$dir"
 echo "$token" > "$owner"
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
 ip link add "$bridge" type bridge
 ip link set "$bridge" mtu 1400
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
 ip link add "$bridge" type bridge
 ip link set "$bridge" mtu 1400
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
 ip link set eth0.4091 mtu 1400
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
status)
 echo "owner=$(cat "$owner" 2>/dev/null || true) channel=$(channel)"
 ip -o link show "$sta" 2>/dev/null || true
 ip -o link show "$bridge" 2>/dev/null || true
 ;;
cleanup) restore ;;
lease-check) owned ;;
watch)
 sleep 300
 while owned; do restore && exit 0; sleep 3; done
 ;;
*) exit 2 ;;
esac
