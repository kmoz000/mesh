#!/bin/sh
set -eu
MARK=/tmp/wmtest3-client.active
cleanup() {
  ip link del wmtest30 2>/dev/null || :
  ip netns del wmtest3 2>/dev/null || :
  rm -f "$MARK"
}
[ ! -e "$MARK" ] || exit 2
[ ! -e /sys/class/net/wmtest30 ] || exit 2
[ -z "$(ip netns list)" ] || exit 2
ip -o -4 addr show dev br-lan | grep -Fq 'inet 192.168.200.2/24 '
ip -o -4 addr show dev wmbhsta0 | grep -Fq 'inet 10.98.98.2/30 '
ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0'
wpa_cli -p /var/run/wpa_supplicant -i wmbhsta0 status | grep -q '^wpa_state=COMPLETED'
: > "$MARK"
nohup sh -c 'sleep 45; [ ! -e /tmp/wmtest3-client.active ] || sh /tmp/wmtest3-client-cleanup.sh' >/tmp/wmtest3-watch.log 2>&1 </dev/null &
trap cleanup EXIT HUP INT TERM
ip netns add wmtest3
ip link add wmtest30 type veth peer name wmtest31
ip link set wmtest31 netns wmtest3
ip link set wmtest30 master br-lan
ip link set wmtest30 up
ip -n wmtest3 link set lo up
ip -n wmtest3 addr add 192.168.200.252/24 dev wmtest31
ip -n wmtest3 link set wmtest31 up
ip -n wmtest3 route add default via 192.168.200.2
{
  date -u
  cat /proc/sys/kernel/random/boot_id
  ip -n wmtest3 -4 route get 10.98.98.1 from 192.168.200.252
  ip -4 route get 10.98.98.1 from 192.168.200.252 iif br-lan
  ip netns exec wmtest3 ping -I 192.168.200.252 -c 2 -W 1 192.168.200.2
  ip netns exec wmtest3 ping -I 192.168.200.252 -c 5 -i 1 -W 1 10.98.98.1 || :
  ip -s link show wmtest30
  iptables -v -n -L zone_lan_forward
  ip neigh show dev wmbhsta0
} > /tmp/wmtest3-client-result2.txt 2>&1
cleanup
trap - EXIT HUP INT TERM
