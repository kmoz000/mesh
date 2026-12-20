#!/bin/sh
# OpenWrt hwsim guest only. Usage: sh root-ap-2g-wds.sh /tmp/cameshd /tmp/wmeshd-root-ap
set -eu
umask 077
bin=$1
helper=$2
case "${SIM_MULTI_AP:-0}" in 0|1) :;; *) exit 2;; esac
[ ! -e /sys/module/mac80211_hwsim ] && [ -z "$(ls /sys/class/ieee80211)" ] || exit 1
[ -z "$(ip netns list)" ] && [ ! -e /var/run/hostapd-sim2g ] || exit 1
stage=$(mktemp -d /tmp/camesh-2gwds.XXXXXX)
spaces='sim2gAP sim2gA sim2gB sim2gHostA sim2gHostB'
cleanup() {
	for n in $spaces; do
		for pid in $(ip netns pids "$n" 2>/dev/null); do kill "$pid" 2>/dev/null || :; done
		ip netns del "$n" 2>/dev/null || :
	done
	rmmod mac80211_hwsim
	rm -rf "$stage"
}
trap cleanup EXIT
trap 'exit 1' HUP TERM INT
insmod mac80211_hwsim radios=3
set -- $(ls /sys/class/ieee80211 | sort -V)
[ "$#" = 3 ]
ap_phy=$1; a_phy=$2; b_phy=$3
for n in $spaces; do ip netns add "$n"; ip netns exec "$n" ip link set lo up; done
iw phy "$ap_phy" set netns name sim2gAP
iw phy "$a_phy" set netns name sim2gA
iw phy "$b_phy" set netns name sim2gB
ap() { ip netns exec sim2gAP "$@"; }
ap iw phy "$ap_phy" interface add ath4 type __ap
ap ip link add br-c type bridge
ap ip link set br-c up
ap ip addr add 198.18.21.1/24 dev br-c
head -c 32 /dev/urandom | hexdump -ve '1/1 "%02x"' >"$stage/sae"
chmod 600 "$stage/sae"
ap env WMESH_ROOT_AP_SOURCE_ONLY=1 WMESH_ROOT_AP_IF=ath4 WMESH_ROOT_AP_RADIO=sim2g WMESH_ROOT_AP_BAND=2g WMESH_ROOT_AP_CHANNEL=1 WMESH_ROOT_AP_CENTER=1 WMESH_ROOT_AP_WIDTH_MHZ=20 /bin/sh -c '. "$1"; phy=$2; numeric_ap_parameters' sh "$helper" "$ap_phy"
set --
[ "${SIM_MULTI_AP:-0}" = 0 ] || set -- -multi-ap-backhaul
ap "$bin" root-ap render "$@" -if ath4 -radio sim2g -bridge br-c -ssid sim-secure-2g -band 2g -width 20 -channel 1 -center 1 -wds -sae-file "$stage/sae" -output "$stage/hostapd.conf"
ap hostapd -B "$stage/hostapd.conf" >"$stage/ap.log"
for role in A B; do
	sta() { ip netns exec "sim2g$role" "$@"; }
	host() { ip netns exec "sim2gHost$role" "$@"; }
	if [ "$role" = A ]; then phy=$a_phy; address=2; else phy=$b_phy; address=3; fi
	sta iw phy "$phy" interface add sta0 type managed
	sta iw dev sta0 set 4addr on
	sta ip link add br-leaf type bridge
	sta ip link set br-leaf up
	sta ip link set sta0 master br-leaf
	sta ip link add hport type veth peer name hpeer
	sta ip link set hpeer netns "sim2gHost$role"
	sta ip link set hport master br-leaf
	sta ip link set hport up
	host ip link set hpeer up
	host ip addr add "198.18.21.$address/24" dev hpeer
	cat >"$stage/$role.conf" <<CONF
ctrl_interface=$stage/$role
sae_pwe=1
network={
 ssid="sim-secure-2g"
 key_mgmt=SAE
 ieee80211w=2
 sae_password="$(cat "$stage/sae")"
 multi_ap_backhaul_sta=${SIM_MULTI_AP:-0}
 scan_freq=2412
}
CONF
	sta wpa_supplicant -B -D nl80211 -i sta0 -b br-leaf -c "$stage/$role.conf" >"$stage/$role.log"
	for i in $(seq 1 60); do sta wpa_cli -p "$stage/$role" -i sta0 status | grep -qx wpa_state=COMPLETED && break; sleep .1; done
	sta wpa_cli -p "$stage/$role" -i sta0 status | grep -x 'wpa_state=COMPLETED'
	host ping -q -c 2 -W 2 198.18.21.1 | grep ', 0% packet loss'
done
ap iw dev ath4 info | grep 'channel 1 (2412 MHz), width: 20 MHz, center1: 2412 MHz'
for role in A B; do
	ip netns exec "sim2gHost$role" ping -q -c 1 -W 2 198.18.21.1 | grep ', 0% packet loss'
	mac=$(ip netns exec "sim2g$role" cat /sys/class/net/sta0/address)
	peer=$(ap hostapd_cli -p /var/run/hostapd-sim2g -i ath4 sta "$mac")
	echo "$peer" | grep '^flags=' | grep -F '[AUTHORIZED]' | grep -F '[MFP]' | grep -F '[WDS]'
	client=$(ip netns exec "sim2gHost$role" cat /sys/class/net/hpeer/address)
	port=$(ap bridge fdb show br br-c | awk -v peer="$client" '$1==peer && $2=="dev"{print $3}')
	case "$port" in ath4.sta*) :;; *) exit 1;; esac
	if [ "$role" = A ]; then first_port=$port; else [ "$port" != "$first_port" ]; fi
	printf '%s downstream=%s FDB=%s station=%s\n' "$role" "$client" "$port" "$mac"
done
