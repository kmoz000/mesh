#!/bin/sh
# Exercise AP-side dual forwarding verification in private guest netns.
# The station tables are fixture replies. ARP, ICMP, FDB and bridge ports are real.
set -eu
src=${1:?guard.sh}
D=/tmp/camesh-split-wds-peer-check
[ ! -e "$D" ]
for n in wmsplc wmspla wmsplb; do [ ! -e "/var/run/netns/$n" ]; done
umask 077
mkdir "$D"
trap 'for n in wmsplc wmspla wmsplb; do ip netns del "$n" 2>/dev/null || :; done; rm -rf "$D"' EXIT
for n in wmsplc wmspla wmsplb; do ip netns add "$n"; ip netns exec "$n" ip link set lo up; done
c(){ ip netns exec wmsplc "$@"; }
c ip link add br-c24w address 02:42:aa:00:00:0c type bridge
c ip link set br-c24w up
c ip link add ath14 type veth peer name ath15
c ip link set ath14 address 02:42:aa:00:00:14
c ip link set ath15 address 02:42:aa:00:00:15
for tuple in 'ath14.sta1 wmspla 54 02:42:aa:00:00:0a' 'ath15.sta1 wmsplb 55 02:42:aa:00:00:0b'; do
	set -- $tuple
	c ip link add "$1" type veth peer name egress
	c ip link set egress netns "$2"
	c ip link set "$1" master br-c24w
	c ip link set "$1" up
	c ip addr add "198.18.$3.1/30" dev br-c24w
	ip netns exec "$2" ip link set egress address "$4"
	ip netns exec "$2" ip link set egress up
	ip netns exec "$2" ip addr add "198.18.$3.2/30" dev egress
done
printf 'ifname=ath14\nbssid=02:42:aa:00:00:14\nfive_ifname=ath15\nfive_bssid=02:42:aa:00:00:15\n' >"$D/ready"
c sh -es "$src" "$D" <<'INNER'
DUAL_WDS_TEST_SOURCE_ONLY=1
. "$1"
stage=$2
pair_live(){ return 0; }
peer_for(){ case "$1" in ath14) echo 02:42:cc:00:00:0a;; ath15) echo 02:42:cc:00:00:0b;; *) return 1;; esac; }
hostapd_cli(){
	real=$(peer_for "$4") || return 1
	case "$5" in sta) [ "$6" = "$real" ] || return 1;; all_sta) :;; *) return 1;; esac
	printf '%s\nflags=[ASSOC][AUTHORIZED][MFP][WDS]\n' "$real"
}
iw(){ [ "$5" = "$(peer_for "$2")" ] && printf 'Station %s (on %s)\n' "$5" "$2"; }
verify_pair 02:42:cc:00:00:0a 02:42:aa:00:00:0a 02:42:cc:00:00:0b 02:42:aa:00:00:0b
if verify_pair 02:42:cc:00:00:0a 02:42:aa:00:00:0b 02:42:cc:00:00:0b 02:42:aa:00:00:0a; then exit 1; fi
echo swapped_bridge_sources_rejected
INNER
