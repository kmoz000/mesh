#!/bin/sh
# Disposable OpenWrt VM only. Both endpoints use mac80211_hwsim.
# /root/t2-probe is the repository's Linux/arm64 traffic recorder.
set -eu
d=/tmp/vlab-mlo
ap=wm-mlo-ap
sta=wm-mlo-sta
ns() { space=$1; shift; ip netns exec "$space" "$@"; }
socket() { if [ -S "$d/ctrl$1/mld0_link$1" ]; then echo "mld0_link$1"; else echo mld0; fi; }
hap() { id=$1; shift; hostapd_cli -p "$d/ctrl$id" -i "$(socket "$id")" raw "$@"; }
wpa() { wpa_cli -p "$d/sta" -i mld0 "$@"; }
upms() { awk '{printf "%.0f\n",1000*$1}' /proc/uptime; }
clean() {
	for space in "$ap" "$sta"; do
		if ip netns list | awk '{print $1}' | grep -qx "$space"; then
			for proc in $(ip netns pids "$space"); do kill "$proc" 2>/dev/null || true; done
			ip netns del "$space"
		fi
	done
}
up() {
	clean
	mkdir -p "$d"; chmod 700 "$d"
	rmmod mac80211_hwsim 2>/dev/null || true
	radios=2
	[ "${MLO_STANDBY:-0}" != 1 ] || radios=4
	insmod mac80211_hwsim radios="$radios" channels=1 mlo=1 multi_radio=1
	set -- $(ls /sys/class/ieee80211 | sort -V)
	[ "$#" -eq "$radios" ]
	for space in "$ap" "$sta"; do
		phy=$1; shift
		echo "$phy" > "$d/$space.phy"
		ip netns add "$space"
		iw phy "$phy" set netns name "$space"
		ns "$space" ip link set lo up
		ns "$space" iw phy "$phy" interface add mld0 type managed
	done
	for id in 0 1; do
		[ "$id" = 0 ] && channel=1 || channel=36
		cat > "$d/$id.conf" <<CONFIG
ctrl_interface=$d/ctrl$id
driver=nl80211
interface=mld0
mld_ap=1
ssid=sim-mlo
hw_mode=$( [ "$id" = 0 ] && echo g || echo a )
channel=$channel
ieee80211n=1
ieee80211ac=1
ieee80211ax=1
ieee80211be=1
wmm_enabled=1
wpa=2
wpa_key_mgmt=OWE
rsn_pairwise=CCMP
group_mgmt_cipher=AES-128-CMAC
ieee80211w=2
beacon_prot=1
CONFIG
	done
	cat > "$d/medium.cfg" <<'CONFIG'
ifaces : {
 ids = ["42:00:00:00:00:00", "42:00:00:00:01:00"];
 links = ((0, 1, 30));
};
CONFIG
	/tmp/ca-wmediumd-rf -c "$d/medium.cfg" -l 6 > "$d/medium.log" 2>&1 </dev/null &
	medium_pid=$!
	sleep 1
	kill -0 "$medium_pid"
	ns "$ap" "${MLO_HOSTAPD:-hostapd}" -g "$d/global" > "$d/ap.log" 2>&1 </dev/null &
	for spin in $(seq 1 50); do [ -S "$d/global" ] && break; sleep .1; done
	for id in 0 1; do
		hostapd_cli -p "$d" -i global raw ADD mld0 config="$d/$id.conf" | grep -qx OK
		hap "$id" ENABLE | grep -qx OK
	done
	cat > "$d/sta.conf" <<CONFIG
ctrl_interface=$d/sta
network={
 ssid="sim-mlo"
 key_mgmt=OWE
 ieee80211w=2
 scan_freq=2412 5180
}
CONFIG
	ns "$sta" wpa_supplicant -B -D nl80211 -i mld0 -c "$d/sta.conf"
	ns "$ap" ip addr add 198.18.78.1/30 dev mld0
	ns "$sta" ip addr add 198.18.78.2/30 dev mld0
	for spin in $(seq 1 100); do wpa status | grep -qx 'wpa_state=COMPLETED' && break; sleep .1; done
	verify_two
	ns "$sta" ping -n -q -I 198.18.78.2 -c 1 -W 2 198.18.78.1
}
mask() { cat "/sys/kernel/debug/ieee80211/$(cat "$d/$sta.phy")/netdev:mld0/$1"; }
verify_two() {
	wpa status | grep -qx 'wifi_generation=7'
	wpa status | grep -qx 'key_mgmt=OWE'
	wpa status | grep -qx 'pmf=2'
	[ "$(mask valid_links)" = 0x3 ]; [ "$(mask active_links)" = 0x3 ]
	ns "$sta" iw dev mld0 link | grep -q 'Link 1 BSSID'
}
snapshot() {
	echo "SNAPSHOT $1 $(upms)"
	wpa status | grep -E '^(wpa_state|key_mgmt|pmf|ap_mld_addr|wifi_generation)=' || true
	echo "valid_links=$(mask valid_links) active_links=$(mask active_links)"
	ns "$sta" iw dev mld0 link
	ns "$ap" iw dev mld0 info
	for id in 0 1; do
		echo "AP_LINK $id"
		hap "$id" STATUS 2>/dev/null | grep -E '^(state|freq|bssid\[0\]|mld_addr\[0\])=' || true
	done
}
trial() {
	kind=$1
	case "$kind" in disable|remove) ;; *) return 2 ;; esac
	verify_two
	snapshot before
	ns "$sta" ip route get 198.18.78.1 from 198.18.78.2
	ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.78.1 -interface mld0 -interval 50ms -duration 12s -wait 1s -output "$d/$kind.json" > "$d/probe.log" 2>&1 &
	probe=$!
	sleep 2
	echo "REQUEST $kind $(upms)"
	if [ "$kind" = remove ]; then hap 1 LINK_REMOVE 4; else hap 1 DISABLE; fi
	sleep 1; snapshot after1
	sleep 3; snapshot after4
	wait "$probe"
	snapshot final
}

trial_clean() {
  busybox rm -f /tmp/ca-rf-drop-2437
  if [ -n "${medium_pid:-}" ]; then kill "$medium_pid" 2>/dev/null || true; fi
  clean
  rmmod mac80211_hwsim 2>/dev/null || true
}
trap trial_clean EXIT
up
snapshot initial > "$d/initial.txt"
ns "$sta" ip route get 198.18.78.1 from 198.18.78.2 > "$d/route.txt"
ns "$sta" /tmp/ca-t2-probe -source 198.18.78.2 -target 198.18.78.1 -interval 50ms -duration 12s -wait 1s -output "$d/rf-probe.json" > "$d/probe.log" 2>&1 &
probe=$!
sleep 3
if ! grep -q 'CA_RF_DATA freq=5180 drop=0' "$d/medium.log"; then
  echo 'INVALID: no pre-fault data observed on target frequency'
  wait "$probe" || true
  exit 2
fi
snapshot before > "$d/before.txt"
echo 'MEDIUM_PREFLIGHT'; tail -6 "$d/medium.log"; grep -c 'CA_RF_DATA freq=2412' "$d/medium.log" || true; grep -c 'CA_RF_DATA freq=5180' "$d/medium.log" || true
