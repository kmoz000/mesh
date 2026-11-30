#!/bin/sh
# T2 root .38. Keep two four-address stations DOWN until a separately guarded
# association is explicitly started. This gate never retunes the stock AP.
set -eu
umask 077
s=/tmp/camesh-dual-wds24-sta
[ "$0" = "$s/guard" ] && [ -d "$s" ] && [ ! -L "$s" ] && [ "$(stat -c '%u:%a' "$s")" = 0:700 ] || exit 1
for f in "$s/guard" "$s/hold"; do
	[ -f "$f" ] && [ ! -L "$f" ] && [ "$(stat -c '%u:%a' "$f")" = 0:700 ] || exit 1
done
ctrl(){ hostapd_cli -p /var/run/hostapd-wifi0 -i ath0 "$@"; }
stock(){
	[ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || return 1
	[ "$(basename "$(readlink /sys/class/net/ath0/master)")" = br-service ] || return 1
	st=$(ctrl status) && printf '%s\n' "$st" | grep -Fxq 'state=ENABLED' &&
		printf '%s\n' "$st" | grep -Fxq 'freq=2417' &&
		printf '%s\n' "$st" | grep -Fxq 'num_sta[0]=0' &&
		printf '%s\n' "$st" | grep -Fxq 'beacon_int=100' || return 1
	iw dev ath0 info | grep -Fq '(2417 MHz), width: 20 MHz, center1: 2417 MHz' || return 1
	rows=$(ctrl all_sta) && [ -z "$rows" ] || return 1
	rows=$(iw dev ath0 station dump) && [ -z "$rows" ] || return 1
	rows=$(wlanconfig ath0 list sta) && printf '%s\n' "$rows" | awk 'NF{if (++n!=1 || $1!="ADDR" || $2!="AID") bad=1} END{exit n!=1 || bad}' || return 1
	ip -4 route get 192.168.24.252 from 192.168.24.250 | grep -q 'dev eth0' &&
		ip -4 route get 10.98.98.2 from 10.98.98.1 | grep -q 'dev br-lan' &&
		hostapd_cli -p /var/run/hostapd-wifi2 -i wmbh0 sta 00:03:7f:12:1b:1b | grep '^flags=' | grep -F '[MFP]' | grep -Fq '[AUTHORIZED]' &&
		arping -I eth0 -c1 -w2 192.168.24.252 | grep -Fiq 'reply from 192.168.24.252 [e0:5d:54:4b:e5:de]' &&
		ping -I 10.98.98.1 -c1 -W1 10.98.98.2 >/dev/null
}
identity(){
	cat /proc/sys/kernel/random/boot_id
	sha256sum /etc/config/wireless
	for n in eth0 ath0 wifi0 wmbh0; do
		cat "/sys/class/net/$n/ifindex" "/sys/class/net/$n/address"
	done
}
empty(){
	for n in cawds24 cawds25; do [ ! -e "/sys/class/net/$n" ] && [ ! -e "/var/run/wpa_supplicant/$n" ] || return 1; done
}
baseline(){
	stock && empty && [ "$(cat /sys/class/net/wifi0/phy80211/index)" = 0 ] &&
		[ "$(cat /sys/class/net/ath0/phy80211/index)" = 0 ] || return 1
	for f in /sys/class/net/*/phy80211; do
		[ "$(basename "$(readlink "$f")")" = phy0 ] || continue
		case "${f%/phy80211}" in /sys/class/net/ath0|/sys/class/net/wifi0) ;; *) return 1;; esac
	done
}
case "${1:-}" in
check) baseline && echo protected_baseline_ok;;
start)
	baseline && [ ! -e "$s/stop" ] || exit 1
	mkdir -m700 "$s/run"
	identity >"$s/run/before"
	nohup sh "$0" supervise </dev/null >"$s/run/guard.log" 2>&1 &
	echo "supervisor=$!"
	;;
supervise)
	[ "$(identity)" = "$(cat "$s/run/before")" ] && baseline || exit 1
	"$s/hold" "$$" phy0 pair >"$s/run/holder.log" 2>&1 & child=$!
	trap 'touch "$s/stop"' HUP TERM INT
	until ! kill -0 "$child" 2>/dev/null || [ -e "$s/stop" ]; do
		if ! stock || [ "$(identity)" != "$(cat "$s/run/before")" ]; then
			echo protected_predicate_changed; break
		fi
		sleep 1
	done
	# Only the child attached to this supervisor may receive the signal.
	if [ "$(awk '{print $4}' /proc/"$child"/stat 2>/dev/null)" = "$$" ]; then kill -TERM "$child" 2>/dev/null || :; fi
	rc=0; wait "$child" || rc=$?
	echo "holder_exit=$rc"
	for attempt in 1 2 3 4 5; do empty && break; sleep 1; done
	baseline && [ "$(identity)" = "$(cat "$s/run/before")" ] || { echo restoration_failed; exit 1; }
	echo protected_baseline_restored
	: >"$s/restored"
	;;
stop) : >"$s/stop";;
*) exit 2;;
esac
