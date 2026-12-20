#!/bin/sh
# T2 root .38. Keep two four-address stations DOWN until a separately guarded
# association is explicitly started. This gate never retunes the stock AP.
set -eu
umask 077
join=0
case "$0" in
/tmp/camesh-dual-wds24-sta/guard) split=0; extra=;;
/tmp/camesh-split-wds-join/guard) split=1; join=1; extra="wifi1 ath1 wmbh1 wmml1";;
/tmp/camesh-split-wds-sta/guard) split=1; extra="wifi1 ath1 wmbh1 wmml1";;
*) exit 1;;
esac
s=${0%/guard}
[ "$0" = "$s/guard" ] && [ -d "$s" ] && [ ! -L "$s" ] && [ "$(stat -c '%u:%a' "$s")" = 0:700 ] || exit 1
for f in "$s/guard" "$s/hold"; do
	[ -f "$f" ] && [ ! -L "$f" ] && [ "$(stat -c '%u:%a' "$f")" = 0:700 ] || exit 1
done
if [ "$join" = 1 ]; then
	[ ! -L "$s/bridges" ] && [ -f "$s/bridges" ] && [ "$(stat -c '%u:%a' "$s/bridges")" = 0:700 ] || exit 1
	. "$s/bridges"
	if [ -e "$s/front" ]; then
		[ ! -L "$s/front" ] && [ -f "$s/front" ] && [ "$(stat -c '%u:%a' "$s/front")" = 0:700 ] || exit 1
		. "$s/front"
	fi
fi
tables_empty(){
	rows=$(iw dev "$1" station dump) && [ -z "$rows" ] || return 1
	rows=$(wlanconfig "$1" list sta) && printf '%s\n' "$rows" | awk 'NF{if (++n!=1 || $1!="ADDR" || $2!="AID") bad=1} END{exit n!=1 || bad}'
}
idle_ap(){
	name=$1 sock=/var/run/hostapd-$2
	st=$(hostapd_cli -p "$sock" -i "$name" status) || return 1
	printf '%s\n' "$st" | grep -Fxq 'state=ENABLED' &&
		printf '%s\n' "$st" | grep -Fxq "freq=$3" &&
		printf '%s\n' "$st" | grep -Fxq 'num_sta[0]=0' &&
		printf '%s\n' "$st" | grep -Fxq 'beacon_int=100' || return 1
	iw dev "$name" info | grep -Fq "($3 MHz), width: $4 MHz, center1: $5 MHz" || return 1
	rows=$(hostapd_cli -p "$sock" -i "$name" all_sta) && [ -z "$rows" ] && tables_empty "$name"
}
inventory(){
	for f in /sys/class/net/*/phy80211; do
		phy=$(basename "$(readlink "$f")")
		case "$phy:$split" in phy0:*|phy2:1) ;; *) continue;; esac
		name=${f%/phy80211}; name=${name##*/}
		case "$name" in cawds24|cawds25) continue;; esac
		if [ "${1:-}" = live ] && [ "$phy" = phy2 ] && [ "$join" = 1 ] && [ -e "$s/front" ] && [ -e "$s/run/front.pid" ] && front_owns "$name"; then continue; fi
		printf '%s %s\n' "$phy" "$name"
	done | sort
}
stock(){
	[ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || return 1
	[ "$(basename "$(readlink /sys/class/net/ath0/master)")" = br-service ] || return 1
	idle_ap ath0 wifi0 2417 20 2417 || return 1
	if [ "$split" = 1 ]; then
		[ "$(basename "$(readlink /sys/class/net/ath1/master)")" = br-service ] || return 1
		idle_ap ath1 wifi1 5745 80 5775 || return 1
		for n in wmbh1 wmml1; do
			if [ -S "/var/run/hostapd-wifi1/$n" ]; then
				idle_ap "$n" wifi1 5745 80 5775 || return 1
			else
				[ "$(cat /sys/class/net/"$n"/carrier 2>/dev/null)" = 0 ] ||
					[ "$(( $(cat /sys/class/net/"$n"/flags) & 1 ))" = 0 ] || return 1
				tables_empty "$n" || return 1
			fi
		done
	fi
	ip -4 route get 192.168.24.252 from 192.168.24.250 | grep -q 'dev eth0' &&
		ip -4 route get 10.98.98.2 from 10.98.98.1 | grep -q 'dev br-lan' &&
		hostapd_cli -p /var/run/hostapd-wifi2 -i wmbh0 sta 00:03:7f:12:1b:1b | grep '^flags=' | grep -F '[MFP]' | grep -Fq '[AUTHORIZED]' &&
		arping -I eth0 -c1 -w2 192.168.24.252 | grep -Fiq 'reply from 192.168.24.252 [e0:5d:54:4b:e5:de]' &&
		ping -I 10.98.98.1 -c1 -W1 10.98.98.2 >/dev/null
}
identity(){
	cat /proc/sys/kernel/random/boot_id
	sha256sum /etc/config/wireless
	inventory live
	for n in eth0 ath0 wifi0 wmbh0 $extra; do
		cat "/sys/class/net/$n/ifindex" "/sys/class/net/$n/address"
		readlink "/sys/class/net/$n/master" || :
		readlink "/sys/class/net/$n/phy80211" || :
	done
}
empty(){
	for n in cawds24 cawds25; do [ ! -e "/sys/class/net/$n" ] && [ ! -e "/var/run/wpa_supplicant/$n" ] || return 1; done
}
baseline(){
	stock && empty && [ "$(cat /sys/class/net/wifi0/phy80211/index)" = 0 ] &&
		[ "$(cat /sys/class/net/ath0/phy80211/index)" = 0 ] || return 1
	expected=$(printf 'phy0 ath0\nphy0 wifi0\n')
	if [ "$split" = 1 ]; then
		expected=$(printf '%s\nphy2 ath1\nphy2 wifi1\nphy2 wmbh1\nphy2 wmml1\n' "$expected")
	fi
	[ "$(inventory)" = "$expected" ]
}
case "${1:-}" in
front-start) [ "$join" = 1 ] && [ -e "$s/front" ] && front_start;;
front-check) [ "$join" = 1 ] && [ -e "$s/front" ] && front_check;;
check) baseline && { [ "$join" = 0 ] || join_empty; } && echo protected_baseline_ok;;
start)
	baseline && [ ! -e "$s/stop" ] || exit 1
	mkdir -m700 "$s/run"
	identity >"$s/run/before"
	if [ "$join" = 1 ]; then
		join_empty || exit 1
		for f in sae; do [ ! -L "$s/$f" ] && [ -f "$s/$f" ] && [ "$(stat -c '%u:%a' "$s/$f")" = 0:600 ] || exit 1; done
		[ ! -e "$s/join" ] || exit 1
		head -c 5 /dev/urandom | hexdump -ve '1/1 ":%02x"' >"$s/run/mac-tail"
		for br in br-a24w br-b24w; do
			prefix=02; [ "$br" = br-a24w ] || prefix=06
			printf '%s%s\n' "$prefix" "$(cat "$s/run/mac-tail")" >"$s/run/$br.mac"
		done
		cat /proc/sys/kernel/random/boot_id >"$s/run/boot"
		nohup /bin/sh "$0" backup </dev/null >"$s/run/backup.log" 2>&1 &
		backup=$!
		for j in 1 2 3; do [ ! -f "$s/run/armed" ] || break; sleep 1; done
		test -f "$s/run/armed" && kill -0 "$backup" || exit 1
	fi
	nohup sh "$0" supervise </dev/null >"$s/run/guard.log" 2>&1 &
	echo "supervisor=$!"
	;;
supervise)
	[ "$(identity)" = "$(cat "$s/run/before")" ] && baseline || exit 1
	if [ "$join" = 1 ]; then
		exec 9>"$s/run/bridge.lock"
		bridge_lock 9 || exit 1
		[ ! -e "$s/stop" ] && join_empty && make_bridges || { : >"$s/stop"; exit 1; }
		flock -u 9
	fi
	set -- phy0 pair
	[ "$split" = 0 ] || set -- phy0 split phy2
	[ "$join" = 0 ] || set -- phy0 associate phy2
	"$s/hold" "$$" "$@" >"$s/run/holder.log" 2>&1 & child=$!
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
	if [ "$join" = 1 ]; then
		: >"$s/stop"
		join_clean || { echo bridge_cleanup_failed; exit 1; }
	fi
	baseline && [ "$(identity)" = "$(cat "$s/run/before")" ] || { echo restoration_failed; exit 1; }
	echo protected_baseline_restored
	: >"$s/restored"
	;;
backup)
	[ "$join" = 1 ] || exit 1
	: >"$s/run/armed"
	life=100
	if [ -f "$s/front-service" ] && [ "$(cat "$s/front-service")" = 1 ]; then life=145; fi
	last=$(( $(cut -d. -f1 /proc/uptime) + life ))
	while [ "$(cut -d. -f1 /proc/uptime)" -lt "$last" ] && [ ! -e "$s/stop" ] && [ ! -e "$s/restored" ]; do sleep 1; done
	[ ! -e "$s/restored" ] || exit 0
	: >"$s/stop"
	for retry in $(seq 15); do
		if empty && join_clean && baseline && [ "$(identity)" = "$(cat "$s/run/before")" ]; then : >"$s/restored"; exit 0; fi
		sleep 1
	done
	exit 1;;
stop) : >"$s/stop";;
*) exit 2;;
esac
