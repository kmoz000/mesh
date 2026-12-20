#!/bin/sh
# Run inside a disposable OpenWrt VM with no active radios.
# Pass a Linux test ELF built with go test -c ./cmd/wmeshd.
set -eu
elf=${1:?pass the absolute path to the Linux wmeshd test ELF}
case "$elf" in /*) ;; *) exit 2;; esac
[ -x "$elf" ] && [ "$(id -u)" = 0 ]
[ ! -e /sys/module/mac80211_hwsim ]
[ -z "$(ls /sys/class/ieee80211)" ]
for name in wmbh0 wmbh1 capgtsta; do [ ! -e "/sys/class/net/$name" ]; done
umask 077
stage=$(mktemp -d /tmp/camesh-ap-owner.XXXXXX)
cleanup() {
	for name in capgtsta wmbh0 wmbh1; do
		[ -s "$stage/$name.pid" ] || continue
		pid=$(cat "$stage/$name.pid")
		if [ -r "/proc/$pid/cmdline" ] && tr '\0' '\n' < "/proc/$pid/cmdline" | grep -Fxq "$stage/$name.pid"; then
			kill -TERM "$pid" || true
		fi
	done
	sleep 1
	rmmod mac80211_hwsim
	rm -r "$stage"
}
modprobe mac80211_hwsim
trap cleanup EXIT
sleep 1
phy=$(ls /sys/class/ieee80211 | sort -V | head -1)
test -n "$phy"
iw phy "$phy" info | grep -Eq '5745([.]0)? MHz'
for name in wmbh0 wmbh1; do
	iw phy "$phy" interface add "$name" type __ap
	run="$stage/$name"
	mkdir "$run"
	unshare --mount --propagation private sh -eu -c '
		phy=$1 name=$2 run=$3 stage=$4
		mount --bind "$run" /var/run
		dir=/var/run/wmeshd-root-ap
		[ "$name" = wmbh0 ] || dir=$dir-$name
		mkdir -m 700 "$dir"
		printf "%s:%s\n" "$phy" "$name" > "$dir/owner"
		cat > "$dir/hostapd.conf" <<CONF
interface=$name
driver=nl80211
ctrl_interface=/var/run/hostapd-$phy
ssid=camesh-shared-phy-guest
hw_mode=a
channel=149
wpa=2
wpa_key_mgmt=SAE
rsn_pairwise=CCMP
ieee80211w=2
sae_pwe=2
sae_password=disposable-hwsim-only
CONF
		hostapd -B -P "$stage/$name.pid" "$dir/hostapd.conf" >"$stage/$name.log" 2>&1 || { cat "$stage/$name.log"; exit 1; }
	' sh "$phy" "$name" "$run" "$stage"
done
client_phy=$(ls /sys/class/ieee80211 | sort -V | sed -n '2p')
test -n "$client_phy"
iw phy "$client_phy" interface add capgtsta type managed
ip link set capgtsta up
printf 'ctrl_interface=%s/wpa\nsae_pwe=2\n' "$stage" > "$stage/station.conf"
for name in wmbh0 wmbh1; do
	bss=$(cat "/sys/class/net/$name/address")
	cat >> "$stage/station.conf" <<CONF
network={
	ssid="camesh-shared-phy-guest"
	bssid=$bss
	key_mgmt=SAE
	ieee80211w=2
	sae_password="disposable-hwsim-only"
	scan_freq=5745
	disabled=1
}
CONF
done
wpa_supplicant -D nl80211 -i capgtsta -c "$stage/station.conf" -B -P "$stage/capgtsta.pid" >/dev/null
id=0
for selected in wmbh0 wmbh1; do
	wpa_cli -p "$stage/wpa" -i capgtsta select_network "$id" | grep -qx OK
	peer=$(cat "/sys/class/net/$selected/address")
	mac=$(cat /sys/class/net/capgtsta/address)
	tries=0
	until wpa_cli -p "$stage/wpa" -i capgtsta status | grep -qx "bssid=$peer" &&
		nsenter -m -t "$(cat "$stage/$selected.pid")" hostapd_cli -p "/var/run/hostapd-$phy" -i "$selected" sta "$mac" | grep '^flags=' | grep -F '[MFP]' | grep -Fq '[AUTHORIZED]'; do
		tries=$((tries+1)); [ "$tries" -lt 100 ] || exit 1
		sleep .1
	done
	for name in wmbh0 wmbh1; do
		other=wmbh0; [ "$name" = wmbh1 ] || other=wmbh1
		pid=$(cat "$stage/$name.pid")
		nsenter -m -t "$pid" env CAMESH_GUEST_OWN_AP="$name" CAMESH_GUEST_OTHER_AP="$other" CAMESH_GUEST_ASSOCIATED_AP="$selected" \
			"$elf" -test.run '^TestGuestSharedPHYAPOwner$' -test.v
	done
	id=$((id+1))
done
