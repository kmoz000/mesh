#!/bin/sh
# Transmit only under a live pair allocator. Each AP belongs to its own bridge,
# each of which the station owner has already bound to one measured upstream.
set -eu
umask 077
s=/tmp/camesh-split-wds-join
[ "$0" = "$s/front-bss" ] || exit 2
. "$s/front"
. "$s/bridges"
for f in cameshd ap-child root-ap front-bss; do front_private "$s/$f" -rwx------ || exit 1; done
front_private "$s/sae" -rw------- && front_live || exit 1
# Reuse the packaged renderer, bridge identity policy, WPA/PHY checks and
# QSDK setters. Source-only does not start its second singleton allocator.
WMESH_ROOT_AP_SOURCE_ONLY=1
. "$s/root-ap"
bin=$s/cameshd radio=wifi1 band=5g channel=149 center=155 width=80
ssid=ca-split-wds manage_address=0 auto_ath=1 wds=1 multi_ap=1
child_a= child_b=
slot(){
	value=$1
	case "$value" in a) line=1; bridge=br-a24w;; b) line=2; bridge=br-b24w;; *) return 1;; esac
	front_live && owned_bridge "$bridge" || return 1
	ifname=$(sed -n "${line}p" "$fd/interfaces")
	front_owns "$ifname" || return 1
	holder=$fpid; run_dir=/var/run/wmeshd-root-ap-$ifname; owner=$run_dir/owner; config=$run_dir/hostapd.conf
	phy=$(basename "$(readlink /sys/class/net/"$ifname"/phy80211)")
	owns_ap && numeric_ap_parameters
}
prepare(){
	slot "$1" && [ ! -e "$config" ] && [ ! -S "/var/run/hostapd-$radio/$ifname" ] || return 1
	"$bin" root-ap render -wds -multi-ap-backhaul -beacon "$beacon" -sae-file "$s/sae" -output "$config" -if "$ifname" -radio "$radio" -band "$band" -bridge "$bridge" -ssid "$ssid" -channel "$channel" -center "$center" -width "$width"
}
live(){
	slot "$1" && numeric_ap_ready && grep -Fxq 'multi_ap=1' "$config" && grep -Fxq 'wds_sta=1' "$config" && grep -Fxq "wds_bridge=$bridge" "$config" || return 1
	for row in 'cfg80211tool wds 1' 'cfg80211tool_mesh map 1' 'cfg80211tool_mesh MapBSSType 64'; do
		set -- $row
		reply=$(/bin/sh "/usr/sbin/$1" "$ifname" "get_$2") || return 1
		[ "$(echo "$reply" | awk '{$1=$1;print}')" = "$ifname get_$2:$3" ] || return 1
	done
}
configure(){
	slot "$1" || return 1
	for j in $(seq 24); do numeric_ap_ready && break; front_live || return 1; front_sleep 200000; done
	numeric_ap_ready && qsdk_setting /usr/sbin/cfg80211tool_mesh map 1 &&
		qsdk_setting /usr/sbin/cfg80211tool_mesh MapBSSType 64 && qsdk_setting /usr/sbin/cfg80211tool wds 1 &&
		live "$1" || return 1
	cat "$run_dir/ifindex" >"$run_dir/.qsdk-ready.$$" && mv "$run_dir/.qsdk-ready.$$" "$run_dir/qsdk-ready"
}
end_fronts(){
	for p in "$child_a" "$child_b"; do
		[ -n "$p" ] || continue
		if [ "$(awk '{print $4}' "/proc/$p/stat" 2>/dev/null)" = "$$" ]; then kill -TERM "$p" 2>/dev/null || :; kill -CONT "$p" 2>/dev/null || :; fi
	done
	for p in "$child_a" "$child_b"; do
		[ -n "$p" ] || continue
		for i in $(seq 12); do [ "$(awk '{print $4}' "/proc/$p/stat" 2>/dev/null)" = "$$" ] || break; front_sleep 100000; done
		if [ "$(awk '{print $4}' "/proc/$p/stat" 2>/dev/null)" = "$$" ]; then kill -KILL "$p" 2>/dev/null || :; fi
		wait "$p" 2>/dev/null || :
	done
}
serve(){
	[ -s "$s/run/front-active" ] && [ ! -e "$s/run/front-service-ready" ] || return 1
	trap end_fronts EXIT
	trap 'exit 1' TERM INT HUP
	prepare a; a=$ifname; ma=$(cat "$run_dir/mac")
	prepare b; b=$ifname; mb=$(cat "$run_dir/mac")
	[ "$a" != "$b" ] && [ "$ma" != "$mb" ] || return 1
	"$s/ap-child" "$$" "$a" >"$s/run/front-a.log" 2>&1 & child_a=$!
	"$s/ap-child" "$$" "$b" >"$s/run/front-b.log" 2>&1 & child_b=$!
	configure a; configure b; live a; live b
	printf 'a_ifname=%s\na_bssid=%s\nb_ifname=%s\nb_bssid=%s\n' "$a" "$ma" "$b" "$mb" >"$s/run/front-ready.new"
	mv "$s/run/front-ready.new" "$s/run/front-service-ready"
	while [ ! -e "$s/run/front-stop" ] && [ ! -e "$s/stop" ]; do
		front_live && kill -0 "$child_a" && kill -0 "$child_b" && live a && live b || return 1
		sleep 1
	done
}
verify(){
	[ "$#" = 3 ] && [ -e "$s/run/front-service-ready" ] && [ ! -e "$s/run/front-stop" ] && [ ! -e "$s/stop" ] || return 1
	side=$1 sta=$2 end=$3
	[ "$sta $end" = "$(cat "$s/run/front-leaf")" ] && live "$side" || return 1
	st=$(hostapd_cli -p "/var/run/hostapd-$radio" -i "$ifname" sta "$sta") || return 1
	echo "$st" | grep -Fxq "$sta" && echo "$st" | grep '^flags=' | grep -F '[MFP]' | grep -F '[WDS]' | grep -Fq '[AUTHORIZED]' || return 1
	iw dev "$ifname" station get "$sta" | grep -Fq "Station $sta (on $ifname)" || return 1
	port=$(bridge fdb show br "$bridge" | awk -v m="$end" -v b="$bridge" '$1==m&&$2=="dev"&&$4=="master"&&$5==b&&!/permanent|static|local|self/{p=$3;n++}END{if(n!=1)exit 1;print p}') || return 1
	unit=${port#"$ifname".sta}; case "$unit" in "$port"|''|*[!0-9]*) return 1;; esac
	front_owns "$port" && [ "$(basename "$(readlink /sys/class/net/"$port"/master)")" = "$bridge" ] || return 1
	echo "front=$side vif=$ifname bssid=$(cat "$run_dir/mac") sta=$sta source=$end dynamic_child=$port bridge=$bridge"
}
case "${1:-}" in serve) serve;; verify) shift; verify "$@";; *) exit 2;; esac
