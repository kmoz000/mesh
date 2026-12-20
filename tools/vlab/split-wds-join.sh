#!/bin/sh
# Dedicated four-radio mac80211_hwsim guest. The AP network namespace keeps
# peer addresses off the station host. Run once on a fresh guest.
set -eu
umask 077
s=/tmp/camesh-split-wds-join
[ -x "$s/hold" ] && [ -r "$s/bridges" ] && [ ! -e /var/run/netns/cawsAP ]
for n in br-a24w br-b24w cawds24 cawds25; do [ ! -e /sys/class/net/"$n" ]; done
set -- /sys/class/ieee80211/phy*
[ "$#" = 4 ]
for p in "$@"; do [ "$(basename "$(readlink -f "$p/device/driver")")" = mac80211_hwsim ]; done
p1=${1##*/}; p2=${2##*/}; p3=${3##*/}; p4=${4##*/}
. "$s/bridges"
mkdir -m700 "$s/run"
cat /proc/sys/kernel/random/boot_id >"$s/run/boot"
echo 02:ca:37:01:00:01 >"$s/run/br-a24w.mac"
echo 02:ca:37:02:00:01 >"$s/run/br-b24w.mac"
cat /root/bhpsk >"$s/sae"
ip netns add cawsAP
ap(){ ip netns exec cawsAP "$@"; }
cleanup(){
	: >"$s/stop"
	[ -z "${holder:-}" ] || { kill -TERM "$holder" 2>/dev/null || :; wait "$holder" || :; }
	for p in $(ip netns pids cawsAP); do kill -KILL "$p" 2>/dev/null || :; done
	ip netns del cawsAP
	join_clean
}
trap cleanup EXIT
trap 'exit 1' HUP TERM INT
ip link set lo up
join_empty; make_bridges
iw phy "$p2" set netns name cawsAP
iw phy "$p4" set netns name cawsAP
ap ip link add name br-c24w type bridge
ap ip link set br-c24w up
ap ip addr add 198.18.54.1/30 dev br-c24w
ap ip addr add 198.18.55.1/30 dev br-c24w
for pair in "$p2 ap24 g 2" "$p4 ap5 a 149"; do
	set -- $pair; phy=$1 vif=$2 band=$3 ch=$4
	ap iw phy "$phy" interface add "$vif" type __ap
	cat >"$s/$vif.conf" <<CONF
interface=$vif
driver=nl80211
bridge=br-c24w
ctrl_interface=$s/apctrl
ssid=ca-split-wds
hw_mode=$band
channel=$ch
wpa=2
wpa_key_mgmt=SAE
rsn_pairwise=CCMP
ieee80211w=2
sae_pwe=1
sae_password=$(cat "$s/sae")
wds_sta=1
wds_bridge=br-c24w
multi_ap=1
CONF
	ap hostapd -B "$s/$vif.conf" >"$s/$vif.log" 2>&1
done
"$s/hold" "$$" "$p1" associate "$p3" >"$s/holder.log" 2>&1 & holder=$!
wait_file(){ for _ in $(seq 180); do [ ! -f "$1" ] || return 0; kill -0 "$holder" || { cat "$s/holder.log"; return 1; }; sleep .1; done; return 1; }
wait_file "$s/pair-ready"
printf '%s %s %d\n' "$(ap cat /sys/class/net/ap24/address)" "$(ap cat /sys/class/net/ap5/address)" "$(( $(cut -d. -f1 /proc/uptime) + 28 ))" >"$s/tx"
mv "$s/tx" "$s/join"
wait_file "$s/local-service"
read sta_a src_a sta_b src_b <"$s/local-service"
for row in "ap24 $sta_a $src_a 54" "ap5 $sta_b $src_b 55"; do
	set -- $row; vif=$1 sta=$2 src=$3 subnet=$4
	ap hostapd_cli -p "$s/apctrl" -i "$vif" sta "$sta" | grep '^flags=' | grep -F '[MFP]' | grep -F '[AUTHORIZED]' | grep -F '[WDS]'
	ap iw dev "$vif" station get "$sta" | head -1
	ap ping -I "198.18.$subnet.1" -c2 -W1 "198.18.$subnet.2" | grep ' 0% packet loss'
	ap bridge fdb show br br-c24w | awk -v m="$src" -v p="$vif.sta" '$1==m && index($3,p)==1 && /master br-c24w/ {print; n++} END{exit n!=1}'
done
cat "$s/holder.log"
kill -KILL "$holder"; wait "$holder" || :
holder=
for attempt in $(seq 50); do
	[ ! -e /sys/class/net/cawds24 ] && [ ! -e /sys/class/net/cawds25 ] && join_clean && break
	sleep .1
done
for n in cawds24 cawds25 br-a24w br-b24w cawdsva cawdsvb; do [ ! -e /sys/class/net/"$n" ]; done
echo both_forwarded_sources_verified_and_forced_cleanup_passed
