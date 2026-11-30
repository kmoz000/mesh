#!/bin/sh
# Temporary AP only. The independent CSA owner controls/restores stock ath0.
set -eu
umask 077
stage=/tmp/camesh-dual-wds24-ap
s=$stage/state
csa=/tmp/camesh-relay-24ghz-csa/trial
br=br-c24w
uptime_s(){ awk '{print int($1)}' /proc/uptime; }
lock_fd(){ fd=$1; attempts=$2; until flock -n "$fd"; do attempts=$((attempts-1)); [ "$attempts" -gt 0 ] || return 1; sleep 1; done; }
private(){
	[ ! -L "$1" ] || return 1
	ls -ldn "$1" 2>/dev/null | awk -v m="$2" 'NR==1 && $3=="0" && ((m==700 && ($1=="drwx------" || $1=="-rwx------")) || (m==600 && $1=="-rw-------")){ok=1} END{exit !ok}'
}
stockid(){
	cat /proc/sys/kernel/random/boot_id /sys/class/net/ath0/ifindex /sys/class/net/ath0/address
	readlink /sys/class/net/ath0/phy80211
	readlink /sys/class/net/ath0/master
	sha256sum /etc/config/wireless
}
private_inventory(){
	for dev in /sys/class/net/ath*; do
		n=${dev##*/}; case "$n" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) continue;; esac
		phy=$(readlink "$dev/phy80211" 2>/dev/null) || continue
		[ "${phy##*/}" = phy0 ] || continue
		printf 'vif %s %s %s\n' "$n" "$(cat "$dev/ifindex")" "$(cat "$dev/address")"
	done
	for cfg in /var/run/wmeshd-root-ap-ath*/hostapd.conf; do
		[ -e "$cfg" ] && printf 'config %s\n' "$cfg"
	done
	for p in /proc/[0-9]*/comm; do
		read -r name <"$p" 2>/dev/null || continue
		[ "$name" = hostapd ] || continue
		dir=${p%/comm}
		awk '{print "hostapd",$1,$22}' "$dir/stat" 2>/dev/null || return 1
	done
	return 0
}
csa_live(){
	[ -f "$csa/sent" ] && [ ! -e "$csa/closing" ] && [ ! -e "$csa/restored" ] &&
	[ "$(stockid)" = "$(cat "$csa/identity")" ] || return 1
	w=$(cat "$csa/ready") || return 1
	case "$w" in ''|0*|*[!0-9]*) return 1;; esac
	[ "$(tr '\000' '\n' <"/proc/$w/cmdline" | tail -2)" = "$(printf '%s\n' /tmp/camesh-relay-24ghz-csa/guard watch)" ] || return 1
	[ "$(cat "$csa/deadline")" = "$(cat "$s/csa-deadline")" ] || return 1
	iw dev ath0 info | grep -Fq 'channel 2 (2417 MHz), width: 20 MHz, center1: 2417 MHz' || return 1
	st=$(hostapd_cli -p /var/run/hostapd-wifi0 -i ath0 status) || return 1
	for field in state=ENABLED freq=2417 'num_sta[0]=0'; do printf '%s\n' "$st" | grep -Fxq "$field" || return 1; done
	st=$(hostapd_cli -p /var/run/hostapd-wifi0 -i ath0 all_sta) && [ -z "$st" ] || return 1
	st=$(iw dev ath0 station dump) && [ -z "$st" ] || return 1
	ip -4 route get 10.98.98.1 from 10.98.98.2 | grep -q 'dev wmbhsta0 ' &&
	iw dev wmbhsta0 link | grep -q 'Connected to 02:03:7f:12:dd:df' &&
	ping -I 10.98.98.2 -c 1 -W 1 10.98.98.1 >/dev/null
}
bridge_owned(){
	[ "$(cat /proc/sys/kernel/random/boot_id)" = "$(cat "$s/boot")" ] &&
	[ -d "/sys/class/net/$br/bridge" ] &&
	[ ! -L "/sys/class/net/$br/master" ] &&
	[ "$(cat "/sys/class/net/$br/address")" = "$(cat "$s/mac")" ] &&
	{ [ ! -e "$s/ifindex" ] || [ "$(cat "/sys/class/net/$br/ifindex")" = "$(cat "$s/ifindex")" ]; }
}
create_bridge(){
	[ ! -e "/sys/class/net/$br" ] || return 1
	ip link add name "$br" address "$(cat "$s/mac")" type bridge || return 1
	bridge_owned || return 1
	cat "/sys/class/net/$br/ifindex" >"$s/ifindex"
	ip link set "$br" up &&
	ip addr add 198.18.54.1/30 dev "$br" &&
	ip addr add 198.18.55.1/30 dev "$br"
}
drop_bridge(){
	[ -e "/sys/class/net/$br" ] || return 0
	bridge_owned && [ -z "$(ls -A "/sys/class/net/$br/brif")" ] || return 1
	# Never remove an unrelated address introduced on this bridge.
	ip -4 -o addr show dev "$br" | awk '$4!="198.18.54.1/30" && $4!="198.18.55.1/30"{bad=1} END{exit bad}' || return 1
	ip -6 -o addr show dev "$br" | awk '$3=="inet6" && $4 !~ /^fe80:/ {bad=1} END{exit bad}' || return 1
	routes=$(ip -4 route show table all dev "$br") || return 1
	printf '%s\n' "$routes" | awk '
		NF && !($0 ~ / proto kernel / && $0 ~ / src 198[.]18[.](54|55)[.]1( |$)/ &&
			($1 ~ /^198[.]18[.](54|55)[.]0\/30$/ || $1=="broadcast" || $1=="local")) {bad=1}
		END{exit bad}' || return 1
	ip link del dev "$br" type bridge && [ ! -e "/sys/class/net/$br" ]
}
publish_ready(){
	bridge_owned || return 1
	for path in /sys/class/net/"$br"/brif/ath*; do
		n=${path##*/}; case "$n" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) continue;; esac
		d=/var/run/wmeshd-root-ap-$n
		[ "$(cat "$d/qsdk-ready" 2>/dev/null)" = "$(cat "/sys/class/net/$n/ifindex" 2>/dev/null)" ] && [ -s "$d/qsdk-ready" ] || continue
		[ "$(cat "$d/owner" 2>/dev/null)" = "phy0:$n" ] && [ "$(basename "$(readlink "/sys/class/net/$n/phy80211")")" = phy0 ] || continue
		mac=$(cat "/sys/class/net/$n/address")
		[ "$mac" = "$(cat "$d/mac")" ] || return 1
		conf=$(hostapd_cli -p /var/run/hostapd-wifi0 -i "$n" get_config) || return 1
		for field in ssid=ca-wds24-up key_mgmt=SAE wpa=2; do printf '%s\n' "$conf" | grep -Fxq "$field" || return 1; done
		st=$(hostapd_cli -p /var/run/hostapd-wifi0 -i "$n" status) || return 1
		for field in state=ENABLED freq=2417 "bssid[0]=$mac"; do printf '%s\n' "$st" | grep -Fxq "$field" || return 1; done
		for spec in 'cfg80211tool wds 1' 'cfg80211tool_mesh map 1' 'cfg80211tool_mesh MapBSSType 64'; do
			set -- $spec
			value=$(/bin/sh "/usr/sbin/$1" "$n" "get_$2") || return 1
			[ "$(printf '%s\n' "$value" | awk '{$1=$1;print}')" = "$n get_$2:$3" ] || return 1
		done
		printf 'ifname=%s\nbssid=%s\n' "$n" "$mac" >"$s/new-ready"
		if [ -e "$stage/ready" ]; then cmp -s "$s/new-ready" "$stage/ready" || return 1; fi
		mv "$s/new-ready" "$stage/ready"
		return 0
	done
	return 1
}
restore(){
	: >"$s/closing"
	(
	exec 9>"$s/lock"; lock_fd 9 8 || exit 1
	exec 8>"$s/hold.lock"; lock_fd 8 9 || exit 1
	if [ -e "$stage/ready" ]; then mv "$stage/ready" "$s/ap.identity"; fi
	if [ -e "$s/ap.identity" ]; then
		n=$(sed -n 's/^ifname=//p' "$s/ap.identity")
		case "$n" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) exit 1;; esac
		[ ! -e "/sys/class/net/$n" ] || exit 1
	fi
	drop_bridge || exit 1
	private_inventory >"$s/final-inventory" && cmp -s "$s/initial-inventory" "$s/final-inventory" || exit 1
	: >"$stage/restored"
	)
}
watch(){
	: >"$s/$1.armed"
	while [ "$(uptime_s)" -lt "$(cat "$s/deadline")" ] && [ ! -e "$stage/stop" ] && [ ! -e "$s/closing" ]; do
		if [ "$1" = watch ]; then
			csa_live || break
			if [ -e "$s/launched" ]; then
				( exec 9>"$s/lock"; lock_fd 9 2 && [ ! -e "$s/closing" ] && publish_ready ) || { [ ! -e "$stage/ready" ] || break; }
			fi
		fi
		sleep 1
	done
	for i in 1 2 3; do restore && return; sleep 1; done
	return 1
}
start(){
	[ "$(id -u)" = 0 ] && private "$stage" 700 && private "$0" 700 || return 1
	for file in cameshd wmeshd-root-ap hold; do private "$stage/$file" 700 && [ -f "$stage/$file" ] || return 1; done
	private "$stage/sae" 600 && [ -f "$stage/sae" ] && grep -Exq '[0-9a-fA-F]{64}' "$stage/sae" || return 1
	[ ! -e "$stage/ready" ] && [ ! -e "$stage/stop" ] && [ ! -e "$stage/restored" ] && [ ! -e "/sys/class/net/$br" ] || return 1
	mkdir -m 700 "$s" || return 1
	cat "$csa/deadline" >"$s/csa-deadline" || return 1
	due=$(cat "$s/csa-deadline"); case "$due" in ''|0*|*[!0-9]*) return 1;; esac
	now=$(uptime_s)
	[ "$due" -ge "$((now+36))" ] && [ "$due" -le "$((now+83))" ] || return 1
	echo "$((due-30))" >"$s/deadline"
	csa_live || return 1
	addresses=$(ip -4 -o addr show) && routes=$(ip -4 route show table all) || return 1
	if printf '%s\n' "$addresses" "$routes" | grep -Eq '198\.18\.(54|55)\.'; then return 1; fi
	private_inventory >"$s/initial-inventory" || return 1
	cat /proc/sys/kernel/random/boot_id >"$s/boot"
	{ printf '02'; head -c 5 /dev/urandom | hexdump -ve '1/1 ":%02x"'; echo; } >"$s/mac"
	: >"$s/hold.lock"
	for role in backup watch; do
		(trap '' HUP; exec /bin/sh "$0" "$role") >"$s/$role.log" 2>&1 </dev/null &
		pid=$!; i=0
		until [ -f "$s/$role.armed" ] && kill -0 "$pid"; do i=$((i+1)); [ "$i" -lt 3 ] || return 1; sleep 1; done
	done
	(
	exec 9>"$s/lock"; lock_fd 9 2 || exit 1
	[ ! -e "$s/closing" ] && [ ! -e "$stage/stop" ] && [ "$(uptime_s)" -lt "$(cat "$s/deadline")" ] && csa_live || exit 1
	create_bridge || exit 1
	(trap '' HUP; exec "$stage/hold") 9>&- >"$s/holder.log" 2>&1 </dev/null &
	: >"$s/launched"
	) || { : >"$stage/stop"; return 1; }
}
[ "${DUAL_WDS_TEST_SOURCE_ONLY:-0}" = 1 ] && { return 0 2>/dev/null || exit 0; }
[ "$0" = "$stage/guard" ] || exit 2
case "${1:-}" in start) start;; watch|backup) watch "$1";; stop) : >"$stage/stop";; *) exit 2;; esac
