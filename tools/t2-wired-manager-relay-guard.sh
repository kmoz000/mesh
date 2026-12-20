#!/bin/sh
# Disposable relay side of the isolated production uplink.Manager trial.
# Owns only cab90, cag90, eth0.4091 and caclient90 in /tmp. Never touches
# eth0, the production bridges/radios, main routes, or firewall.
set -eu
base=/tmp/ca-wired90-relay
token_file=$base/owner
vlan=eth0.4091
bridge=cab90
tunnel=cag90
client_ns=caclient90
gre_comment=ca-wired90-gre

gre_rule() {
	iptables "$1" INPUT -i wmbhsta0 -s 10.98.98.1/32 -d 10.98.98.2/32 -p 47 -m comment --comment "$gre_comment" -j ACCEPT
}

owned() {
	[ -f "$token_file" ] && [ "$(cat "$token_file")" = "$1" ]
}

cleanup() {
	owned "$1" || return 0
	gre_rule -D 2>/dev/null || true
	ip netns del "$client_ns" 2>/dev/null || true
	ip link del car90 2>/dev/null || true
	ip link del "$bridge" 2>/dev/null || true
	ip link del "$tunnel" 2>/dev/null || true
	ip link del "$vlan" 2>/dev/null || true
	rm -f "$token_file"
}

case "${1:-}" in
preflight)
	[ ! -e "$token_file" ]
	for link in "$vlan" "$bridge" "$tunnel" car90 cac90; do
		[ ! -e "/sys/class/net/$link" ] || { echo "owned name already exists: $link" >&2; exit 1; }
	done
	! ip netns list 2>/dev/null | grep -q "^$client_ns "
	[ "$(cat /sys/class/net/eth0/carrier)" = 1 ]
	ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0'
	ip -4 route get 10.255.255.38 | grep -q 'dev wantastic0'
	echo preflight_ok
	;;
arm)
	token=${2:?token required}
	case "$token" in *[!a-zA-Z0-9]*|'') echo invalid_token >&2; exit 1;; esac
	sh "$0" preflight
	mkdir -p "$base"
	chmod 700 "$base"
	printf '%s\n' "$token" > "$token_file"
	# The timer starts before the first interface change and survives SSH loss.
	nohup sh "$0" watchdog "$token" > "$base/watchdog.log" 2>&1 </dev/null &
	echo $! > "$base/watchdog.pid"
	if ! ip link add link eth0 name "$vlan" type vlan id 4091 ||
	   ! ip link add "$bridge" type bridge ||
	   ! ip link add "$tunnel" type gretap local 10.98.98.2 remote 10.98.98.1 dev wmbhsta0 ttl 64; then
		cleanup "$token"
		echo stage_link_failed >&2
		exit 1
	fi
	ip link set "$vlan" mtu 1400
	ip link set "$tunnel" mtu 1400
	ip link set "$bridge" mtu 1400
	ip link set "$vlan" master "$bridge"
	ip link set "$vlan" up
	ip link set "$tunnel" up
	ip link set "$bridge" up
	ip addr add 198.18.90.2/29 dev "$bridge"
	echo stage_ok
	;;
gre-on)
	owned "${2:?token required}"
	ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0'
	if gre_rule -C 2>/dev/null; then echo gre_already_owned; exit 0; fi
	# This second timer is independent of the link timer already running.
	nohup sh "$0" gre-watchdog "$2" > "$base/gre-watchdog.log" 2>&1 </dev/null &
	echo $! > "$base/gre-watchdog.pid"
	gre_rule -I
	echo gre_on
	;;
gre-off)
	owned "${2:?token required}"
	gre_rule -D 2>/dev/null || true
	echo gre_off
	;;
client)
	owned "${2:?token required}"
	[ ! -e /sys/class/net/car90 ]
	ip link add car90 type veth peer name cac90
	ip netns add "$client_ns"
	ip link set cac90 netns "$client_ns"
	ip link set car90 master "$bridge"
	ip link set car90 up
	ip -n "$client_ns" link set lo up
	ip -n "$client_ns" link set cac90 up
	ip -n "$client_ns" addr add 198.18.90.3/29 dev cac90
	echo client_ok
	;;
status)
	cat /proc/sys/kernel/random/boot_id
	[ -f "$token_file" ] && echo owned=true || echo owned=false
	for link in "$vlan" "$bridge" "$tunnel"; do ip -o link show "$link" 2>/dev/null || true; done
	ip -4 -o addr show dev "$bridge" 2>/dev/null || true
	ip netns list 2>/dev/null | grep "$client_ns" || true
	ip -4 route get 10.255.255.38
	;;
cleanup)
	cleanup "${2:?token required}"
	echo cleanup_done
	;;
watchdog)
	token=${2:?token required}
	sleep 300
	cleanup "$token"
	;;
gre-watchdog)
	sleep 300
	gre_rule -D 2>/dev/null || true
	;;
*) echo "usage: $0 preflight|arm TOKEN|gre-on TOKEN|gre-off TOKEN|client TOKEN|status|cleanup TOKEN|watchdog TOKEN" >&2; exit 2 ;;
esac
