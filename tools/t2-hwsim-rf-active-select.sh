#!/bin/sh
# Disposable OpenWrt VM only. Both endpoints use mac80211_hwsim. The
# treatment uses the station's writable mac80211 debugfs active_links test
# control; it is not a normal production or QSDK actuator.
# /tmp/ca-t2-probe is the repository's Linux/arm64 traffic recorder.
set -eu
arm=${ARM:?set ARM=control or select}
case "$arm" in control|select) ;; *) exit 2;; esac
target_link=${TARGET_LINK:?set TARGET_LINK=0 or 1}
case "$target_link" in 0|1) ;; *) exit 2;; esac
run_id=${RUN_ID:?set a unique alphanumeric RUN_ID}
case "$run_id" in *[!a-zA-Z0-9_-]*|'') exit 2;; esac
d=/tmp/ca-rx-link-remove-$arm-$run_id
ap=ca-rx-ap
sta=ca-rx-sta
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
	cat > "$d/medium.cfg" <<'CONFIG'
ifaces : {
 ids = ["42:00:00:00:00:00", "42:00:00:00:01:00"];
 links = ((0, 1, 30));
};
CONFIG
	/tmp/ca-rx-medium-fixed -c "$d/medium.cfg" -l 7 > "$d/medium.log" 2>&1 </dev/null &
	medium_pid=$!
	sleep 1
	kill -0 "$medium_pid"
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
	ns "$sta" wpa_supplicant -dd -D nl80211 -i mld0 -c "$d/sta.conf" >"$d/wpa.log" 2>&1 </dev/null &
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
	ns "$sta" /root/t2-probe -source 198.18.78.2 -target 198.18.78.1 -interface mld0 -interval 50ms -duration 16s -wait 1s -output "$d/$kind.json" > "$d/probe.log" 2>&1 &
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
  busybox rm -f /tmp/ca-rx-drop-2412 /tmp/ca-rx-drop-5180
  if [ -n "${medium_pid:-}" ]; then kill "$medium_pid" 2>/dev/null || true; fi
  clean
  rmmod mac80211_hwsim 2>/dev/null || true
}
trap trial_clean EXIT
up
snapshot initial > "$d/initial.txt"
ns "$sta" ip route get 198.18.78.1 from 198.18.78.2 > "$d/route.txt"
start_line=$(wc -l < "$d/medium.log")
ns "$sta" /tmp/ca-t2-probe -source 198.18.78.2 -target 198.18.78.1 -interval 50ms -duration 23s -wait 1s -output "$d/probe.json" > "$d/probe.log" 2>&1 &
probe=$!
sleep 3
kill -0 "$probe"
freq=$(awk -v start="$start_line" 'NR > start && /CA_RF_DATA .*drop=0/{split($2,a,"=");n[a[2]]++} END{if(n[5180]>n[2412]) print 5180;else if(n[2412]>0) print 2412}' "$d/medium.log")
[ -n "$freq" ] || { echo missing-baseline-payload; exit 2; }
if [ "$freq" = 5180 ]; then carried=1; survivor=0; else carried=0; survivor=1; fi
printf 'selected_frequency=%s carried_link=%s survivor_link=%s\n' "$freq" "$carried" "$survivor" > "$d/selection.txt"
if [ "$carried" != "$target_link" ]; then
  printf 'ABORT_TARGET_MISMATCH observed=%s requested=%s\n' "$carried" "$target_link" > "$d/abort.txt"
  echo "ABORT_TARGET_MISMATCH observed=$carried requested=$target_link"
  exit 3
fi
snapshot before > "$d/before.txt"
printf 'RF_DROP_START %s\n' "$(upms)" > "$d/markers.txt"
touch "/tmp/ca-rx-drop-$freq"
sleep 2
snapshot suppressed_before_command > "$d/suppressed-before.txt"
if [ "$arm" = select ]; then
  [ "$(mask valid_links)" = 0x3 ] && [ "$(mask active_links)" = 0x3 ]
  printf 'SELECT_SURVIVOR_REQUEST %s carried=%s survivor=%s\n' "$(upms)" "$carried" "$survivor" >> "$d/markers.txt"
  printf '0x%x\n' "$((1 << survivor))" > "/sys/kernel/debug/ieee80211/$(cat "$d/$sta.phy")/netdev:mld0/active_links"
  [ "$(mask active_links)" = "$(printf '0x%x' "$((1 << survivor))")" ]
  printf 'SELECT_SURVIVOR_READBACK %s active=%s valid=%s\n' "$(upms)" "$(mask active_links)" "$(mask valid_links)" >> "$d/markers.txt"
fi
sleep 2
snapshot suppressed_after_command > "$d/suppressed-after.txt"
sleep 6
printf 'RF_DROP_END %s\n' "$(upms)" >> "$d/markers.txt"
busybox rm "/tmp/ca-rx-drop-$freq"
snapshot rf_restored > "$d/rf-restored.txt"
if [ "$arm" = select ]; then
  sleep 1
  printf 'RESTORE_BOTH_REQUEST %s\n' "$(upms)" >> "$d/markers.txt"
  echo 0x3 > "/sys/kernel/debug/ieee80211/$(cat "$d/$sta.phy")/netdev:mld0/active_links"
  [ "$(mask active_links)" = 0x3 ] && [ "$(mask valid_links)" = 0x3 ]
  printf 'RESTORE_BOTH_READBACK %s active=%s valid=%s\n' "$(upms)" "$(mask active_links)" "$(mask valid_links)" >> "$d/markers.txt"
  sleep 3
  snapshot after_restore > "$d/after-restore.txt"
  sleep 3
else
  sleep 7
fi
wait "$probe"
snapshot final > "$d/final.txt"
ns "$sta" ping -n -q -I 198.18.78.2 -c 3 -W 1 198.18.78.1 > "$d/post-ping.txt" 2>&1 || true
printf 'RESULT markers\n'; cat "$d/markers.txt"
printf 'PROBE_SUMMARY\n'; grep -E '"(sent|received|lost|longest_no_reply_run)"' "$d/probe.json" | head -8
printf 'RF_DATA_COUNTS\n'; for f in 2412 5180; do grep -c "CA_RF_DATA freq=$f drop=0" "$d/medium.log" || true; done
printf 'RF_DROP_COUNT\n'; grep -c "CA_RF_DROP freq=$freq" "$d/medium.log" || true
