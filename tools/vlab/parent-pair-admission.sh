#!/bin/sh
# Disposable hwsim guest only. Exercise the QSDK two-AP allocation entry point
# beside a genuinely associated, four-address SAE/PMF station.
set -eu
elf=${1:?absolute cameshd path}
s=$(mktemp -d /tmp/pair-admission.XXXXXX)
umask 077
[ ! -e /sys/module/mac80211_hwsim ]
[ ! -e /sys/class/net/cawds25 ] && [ ! -e /sys/class/net/catestap ]
ready=$(mktemp -d /tmp/run/wmeshd-ap-ready.XXXXXX)
cleanup(){
	for f in "$s/wpa.pid" "$s/ap.pid"; do [ ! -s "$f" ] || kill "$(cat "$f")" 2>/dev/null || :; done
	rmmod mac80211_hwsim || :
}
trap cleanup EXIT
insmod mac80211_hwsim radios=2
sleep 1
set -- $(ls /sys/class/ieee80211|sort -V)
[ "$#" = 2 ]; phy=$1; peerphy=$2
for n in /sys/class/net/*/phy80211; do
	n=${n%/phy80211}; n=${n##*/}
	case "$n" in wlan[0-9]*) iw dev "$n" del;; esac
done
iw reg set US
iw phy "$peerphy" interface add catestap type __ap addr 02:ca:32:51:01:01
iw phy "$phy" interface add wifi1 type managed addr 02:ca:32:51:02:03
iw phy "$phy" interface add cawds25 type managed addr 02:ca:32:51:02:02 4addr on
ip link set cawds25 up
cat >"$s/ap.conf" <<EOF
interface=catestap
driver=nl80211
ctrl_interface=$s/hostapd
ssid=ca-pair
hw_mode=a
channel=149
wpa=2
wpa_key_mgmt=SAE
ieee80211w=2
rsn_pairwise=CCMP
sae_pwe=2
sae_password=guest-calibration-only
wds_sta=1
EOF
if [ -n "${CA_FRONT_BSS_DIR:-}" ]; then
	cat >>"$s/ap.conf" <<EOF
ieee80211n=1
ieee80211ac=1
ht_capab=[HT40+]
vht_oper_chwidth=1
vht_oper_centr_freq_seg0_idx=155
EOF
fi
hostapd -B -P "$s/ap.pid" "$s/ap.conf" >"$s/ap.log" 2>&1
cat >"$s/sta.conf" <<EOF
ctrl_interface=$s/ctrl
sae_pwe=2
network={
 ssid="ca-pair"
 key_mgmt=SAE
 ieee80211w=2
 bssid=02:ca:32:51:01:01
 scan_freq=5745
 sae_password="guest-calibration-only"
}
EOF
wpa_supplicant -B -P "$s/wpa.pid" -Dnl80211 -i cawds25 -c "$s/sta.conf" >"$s/wpa.log" 2>&1
for i in $(seq 60); do wpa_cli -p "$s/ctrl" -i cawds25 status | grep -qx wpa_state=COMPLETED && break; sleep .2; done
wpa_cli -p "$s/ctrl" -i cawds25 status | grep -Fx 'wpa_state=COMPLETED'
iw dev cawds25 info | grep -F '4addr: on'
iw dev cawds25 link | grep -F 'Connected to 02:ca:32:51:01:01'
idx=$(cat /sys/class/net/cawds25/ifindex)
prefix="cawds25,$idx,02:ca:32:51:02:02"
"$elf" root-ap hold-auto-ath -parent "$$" -radio cawds25 -ready-dir "$ready" -pair-station "$prefix,02:ca:32:51:01:fe" -pair-duration 5s >"$s/negative" 2>&1 & child=$!
if wait "$child"; then exit 1; fi
[ ! -e "$ready/interfaces" ]; grep -F 'station lost its selected BSSID' "$s/negative"
spec="$prefix,02:ca:32:51:01:01"
"$elf" root-ap hold-auto-ath -parent "$$" -radio cawds25 -ready-dir "$ready" -pair-station "$spec" -pair-duration 15s >"$s/positive" 2>&1 & child=$!
for i in $(seq 50); do [ ! -f "$ready/interfaces" ] || break; kill -0 "$child" || { cat "$s/positive"; exit 1; }; sleep .1; done
set -- $(cat "$ready/interfaces"); [ "$#" = 2 ] && [ "$1" != "$2" ]
for n in "$1" "$2"; do
	d=/var/run/wmeshd-root-ap-$n
	test "$(cat "$d/ifindex")" = "$(cat "/sys/class/net/$n/ifindex")"
	test "$(cat "$d/mac")" = "$(cat "/sys/class/net/$n/address")"
	iw dev "$n" info | grep -F 'type AP'
	echo "allocated=$n ifindex=$(cat "$d/ifindex") mac=$(cat "$d/mac")"
done
iw dev cawds25 link | grep -F 'Connected to 02:ca:32:51:01:01'
wpa_cli -p "$s/ctrl" -i cawds25 disconnect | grep -Fx OK
if wait "$child"; then exit 1; fi
cat "$s/positive"
for n in "$1" "$2"; do test ! -e "/sys/class/net/$n" && test ! -e "/var/run/wmeshd-root-ap-$n/owner"; done
test ! -e "$ready/interfaces"
echo pair_released_after_incumbent_disconnect
if [ -n "${CA_FRONT_HELPER:-}" ]; then
	wpa_cli -p "$s/ctrl" -i cawds25 reconnect | grep -Fx OK
	for i in $(seq 60); do wpa_cli -p "$s/ctrl" -i cawds25 status | grep -qx wpa_state=COMPLETED && break; sleep .2; done
	front_stage=$s/front-stage
	mkdir -m700 "$front_stage" "$front_stage/run"
	cp "$elf" "$front_stage/cameshd"; chmod 700 "$front_stage/cameshd"
	echo '02:ca:32:51:02:04 02:ca:32:51:02:05 02:ca:32:51:02:02 02:ca:32:51:02:06' >"$front_stage/local-service"
	echo "02:ca:32:51:01:04 02:ca:32:51:01:01 $(( $(cut -d. -f1 /proc/uptime)+17 ))" >"$front_stage/join"
	sh -ec 's=$1; . "$2"; front_start' sh "$front_stage" "$CA_FRONT_HELPER" & owner=$!
	for i in $(seq 50); do [ ! -e "$front_stage/run/front-active" ] || break; sleep .1; done
	cat "$front_stage/run/front-active"
	sh -ec 's=$1; . "$2"; front_check' sh "$front_stage" "$CA_FRONT_HELPER"
	kill -STOP "$(cat "$front_stage/run/front.pid")"
	touch "$front_stage/run/front-stop"
	wait "$owner"
	[ "$(cat "$front_stage/run/front-done")" = 0 ] && [ ! -e "$(cat "$front_stage/run/front.dir")" ]
	for n in "$1" "$2"; do test ! -e "/sys/class/net/$n"; done
	iw dev cawds25 link | grep -F 'Connected to 02:ca:32:51:01:01'
	echo stopped_worker_released_on_guard_stop_station_still_associated
fi

if [ -n "${CA_FRONT_BSS_DIR:-}" ]; then
	wpa_cli -p "$s/ctrl" -i cawds25 reconnect | grep -Fx OK
	for i in $(seq 60); do wpa_cli -p "$s/ctrl" -i cawds25 status | grep -qx wpa_state=COMPLETED && break; sleep .2; done
	sh "$CA_FRONT_BSS_DIR/parent-front-bss.sh" "$CA_FRONT_BSS_DIR" "$idx"
fi
