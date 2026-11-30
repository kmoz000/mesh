#!/bin/sh
# Temporary AP only. The independent CSA owner controls/restores stock ath0.
set -eu
umask 077
case "$0" in
/tmp/camesh-split-wds-ap/guard|/tmp/camesh-split-wds-ap/leaf-guard|/tmp/camesh-split-wds-ap/independent) stage=/tmp/camesh-split-wds-ap; split=1; ssid=ca-split-wds;;
*) stage=/tmp/camesh-dual-wds24-ap; split=0; ssid=ca-wds24-up;;
esac
s=$stage/state
csa=/tmp/camesh-relay-24ghz-csa/trial
csa5=/tmp/camesh-relay-5ghz-csa/trial
br=br-c24w
uptime_s(){ awk '{print int($1)}' /proc/uptime; }
lock_fd(){ fd=$1; attempts=$2; until flock -n "$fd"; do attempts=$((attempts-1)); [ "$attempts" -gt 0 ] || return 1; sleep 1; done; }
private(){
	[ ! -L "$1" ] || return 1
	ls -ldn "$1" 2>/dev/null | awk -v m="$2" 'NR==1 && $3=="0" && ((m==700 && ($1=="drwx------" || $1=="-rwx------")) || (m==600 && $1=="-rw-------")){ok=1} END{exit !ok}'
}
leaf_mode(){ [ "$split" = 1 ] && private "$stage/front-service" 600 && [ "$(cat "$stage/front-service")" = 1 ] && [ "$(wc -c <"$stage/front-service")" -eq 2 ]; }
stockid(){
	cat /proc/sys/kernel/random/boot_id "/sys/class/net/$1/ifindex" "/sys/class/net/$1/address"
	readlink "/sys/class/net/$1/phy80211"
	readlink "/sys/class/net/$1/master"
	sha256sum /etc/config/wireless
}
private_inventory(){
	for dev in /sys/class/net/ath*; do
		n=${dev##*/}; case "$n" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) continue;; esac
		phy=$(readlink "$dev/phy80211" 2>/dev/null) || continue
		{ [ "${phy##*/}" = phy0 ] || { [ "$split" = 1 ] && [ "${phy##*/}" = phy2 ]; }; } || continue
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
lease_live()(
	cs=$1; dev=$2; radio=$3; freq=$4; shape=$5; snapshot=$6
	[ -f "$cs/sent" ] && [ ! -e "$cs/closing" ] && [ ! -e "$cs/restored" ] &&
	[ "$(stockid "$dev")" = "$(cat "$cs/identity")" ] || return 1
	w=$(cat "$cs/ready") || return 1
	case "$w" in ''|0*|*[!0-9]*) return 1;; esac
	[ "$(tr '\000' '\n' <"/proc/$w/cmdline" | tail -2)" = "$(printf '%s\n' "${cs%/trial}/guard" watch)" ] || return 1
	[ "$(cat "$cs/deadline")" = "$(cat "$snapshot")" ] || return 1
	iw dev "$dev" info | grep -Fq "$shape" || return 1
	st=$(hostapd_cli -p "/var/run/hostapd-$radio" -i "$dev" status) || return 1
	for field in state=ENABLED "freq=$freq" 'num_sta[0]=0'; do printf '%s\n' "$st" | grep -Fxq "$field" || return 1; done
	st=$(hostapd_cli -p "/var/run/hostapd-$radio" -i "$dev" all_sta) && [ -z "$st" ] || return 1
	st=$(iw dev "$dev" station dump) && [ -z "$st" ] || return 1
	if [ "$split" = 1 ]; then
		st=$(wlanconfig "$dev" list sta) || return 1
		printf '%s\n' "$st" | awk 'NF { if (++n!=1 || $1!="ADDR" || $2!="AID") bad=1 } END {exit n!=1 || bad}' || return 1
	fi
)
csa_live(){
	lease_live "$csa" ath0 wifi0 2417 'channel 2 (2417 MHz), width: 20 MHz, center1: 2417 MHz' "$s/csa-deadline" || return 1
	if [ "$split" = 1 ]; then
		lease_live "$csa5" ath1 wifi1 5745 'channel 149 (5745 MHz), width: 80 MHz, center1: 5775 MHz' "$s/csa5-deadline" || return 1
	fi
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
	ip link set "$br" up || return 1
	[ "$split" != 1 ] || return 0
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
ap_receipt()(
	phy=$1 radio=$2 freq=$3 prefix=$4
	for path in /sys/class/net/"$br"/brif/ath*; do
		n=${path##*/}; case "$n" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) continue;; esac
		d=/var/run/wmeshd-root-ap-$n
		[ "$(cat "$d/qsdk-ready" 2>/dev/null)" = "$(cat "/sys/class/net/$n/ifindex" 2>/dev/null)" ] && [ -s "$d/qsdk-ready" ] || continue
		[ "$(cat "$d/owner" 2>/dev/null)" = "$phy:$n" ] && [ "$(basename "$(readlink "/sys/class/net/$n/phy80211")")" = "$phy" ] || continue
		mac=$(cat "/sys/class/net/$n/address")
		[ "$mac" = "$(cat "$d/mac")" ] || return 1
		conf=$(hostapd_cli -p "/var/run/hostapd-$radio" -i "$n" get_config) || return 1
		if [ "$split" = 1 ]; then
			grep -Fxq 'ieee80211w=2' "$d/hostapd.conf" || return 1
			grep -Fxq 'wds_sta=1' "$d/hostapd.conf" || return 1
			grep -Fxq "wds_bridge=$br" "$d/hostapd.conf" || return 1
			case "$freq" in 2417) shape='(2417 MHz), width: 20 MHz, center1: 2417 MHz';; 5745) shape='(5745 MHz), width: 80 MHz, center1: 5775 MHz';; *) return 1;; esac
			iw dev "$n" info | grep -Fq "$shape" || return 1
		fi
		for field in "ssid=$ssid" key_mgmt=SAE wpa=2; do printf '%s\n' "$conf" | grep -Fxq "$field" || return 1; done
		st=$(hostapd_cli -p "/var/run/hostapd-$radio" -i "$n" status) || return 1
		for field in state=ENABLED "freq=$freq" "bssid[0]=$mac"; do printf '%s\n' "$st" | grep -Fxq "$field" || return 1; done
		for spec in 'cfg80211tool wds 1' 'cfg80211tool_mesh map 1' 'cfg80211tool_mesh MapBSSType 64'; do
			set -- $spec
			value=$(/bin/sh "/usr/sbin/$1" "$n" "get_$2") || return 1
			[ "$(printf '%s\n' "$value" | awk '{$1=$1;print}')" = "$n get_$2:$3" ] || return 1
		done
		printf '%sifname=%s\n%sbssid=%s\n' "$prefix" "$n" "$prefix" "$mac"
		return 0
	done
	return 1
)
peer_net()(
	read -r pid netns portidx endpointmac <"$s/endpoint" || return 1
	case "$pid:$portidx" in *[!0-9:]*) return 1;; esac
	[ "$pid" -gt 1 ] && [ "$portidx" = "$(cat /sys/class/net/ca-c-port/ifindex)" ] &&
	[ "$(basename "$(readlink /sys/class/net/ca-c-port/master)")" = "$br" ] || return 1
	exec 6<"/proc/$pid/ns/net" || return 1
	[ "$(readlink /proc/self/fd/6)" = "$netns" ] || return 1
	nsenter --net=/proc/self/fd/6 "$@"
)
publish_ready(){
	bridge_owned || return 1
	ap_receipt phy0 wifi0 2417 '' >"$s/new-ready" || return 1
	if [ "$split" = 1 ]; then
		extra=0; if leaf_mode; then extra=1; fi
		peer_net ip -4 -o addr show dev ca-c-end | awk -v extra="$extra" '$4=="198.18.54.1/30"{a++} $4=="198.18.55.1/30"{b++} $4=="198.18.56.1/30"{c++} END{exit !(a==1 && b==1 && c==extra && NR==2+extra)}'  || return 1
		ap_receipt phy2 wifi1 5745 'five_' >>"$s/new-ready" || return 1
		awk -F= '$1=="ifname"{a=$2} $1=="five_ifname"{b=$2} $1=="bssid"{x=$2} $1=="five_bssid"{y=$2}
			END{exit !(a && b && x && y && a!=b && x!=y)}' "$s/new-ready" || return 1
	fi
	if [ -e "$stage/ready" ]; then cmp -s "$s/new-ready" "$stage/ready" || return 1; fi
	mv "$s/new-ready" "$stage/ready"
}
verify_peer()(
	vif=$1 radio=$2 sta=$3 bridge_mac=$4 sub=$5
	ipaddr="198.18.$sub.2"; src="198.18.$sub.1"
	# Commands run inside a substitution. Keep diagnostics on stderr; callers
	# can still capture the verified proof alone on stdout.
	reject(){ printf 'peer_proof_failed=%s upstream=%s station=%s endpoint=%s src=%s dst=%s\n' "$1" "$vif" "$sta" "$bridge_mac" "$src" "$ipaddr" >&2; exit 1; }
	st=$(hostapd_cli -p "/var/run/hostapd-$radio" -i "$vif" sta "$sta") || reject hostapd_query
	printf '%s\n' "$st" | grep -Fxq "$sta" || reject hostapd_identity
	printf '%s\n' "$st" | grep '^flags=' | grep -F '[AUTHORIZED]' | grep -F '[MFP]' | grep -Fq '[WDS]' || reject hostapd_protection
	all=$(hostapd_cli -p "/var/run/hostapd-$radio" -i "$vif" all_sta) || reject hostapd_enumeration
	[ "$(printf '%s\n' "$all" | grep -E '^([[:xdigit:]]{2}:){5}[[:xdigit:]]{2}$')" = "$sta" ] || reject hostapd_peer_set
	iw dev "$vif" station get "$sta" | grep -Fq "Station $sta (on $vif)" || reject kernel_peer
	peer_net ip -4 route get "$ipaddr" from "$src" | grep -Fq " dev ca-c-end " || reject bound_route
	result=$(peer_net ping -I "$src" -c 2 -W 1 "$ipaddr") || {
		printf '%s\n' "$result" | grep 'packets transmitted' >&2 || :
		reject reverse_ping
	}
	printf '%s\n' "$result" | grep -Eq '2 packets transmitted, 2 (packets )?received, 0% packet loss' || { printf '%s\n' "$result" | grep 'packets transmitted' >&2 || :; reject reverse_ping_count; }
	neighbors=$(peer_net ip -4 neigh show to "$ipaddr" dev ca-c-end) || reject neighbor_query
	printf '%s\n' "$neighbors" | awk -v ip="$ipaddr" -v mac="$bridge_mac" '
		$1==ip && ($NF=="REACHABLE" || $NF=="DELAY" || $NF=="STALE") {
			for (i=1;i<NF;i++) if ($i=="lladdr" && $(i+1)==mac) n++
		} END{exit n!=1}' || {
		printf '%s\n' "$neighbors" | awk -v ip="$ipaddr" '$1==ip {print "neighbor_observed=" $0}' >&2
		reject neighbor_identity
	}
	fdb=$(bridge fdb show br "$br") || reject fdb_query
	child=$(printf '%s\n' "$fdb" | awk -v m="$bridge_mac" -v br="$br" '
		$1==m && $2=="dev" && $4=="master" && $5==br && !/ permanent| static| self| local/ {n++; port=$3}
		END{if(n!=1) exit 1; print port}') || {
		printf '%s\n' "$fdb" | awk -v m="$bridge_mac" '$1==m { print "fdb_observed=" $0 }' >&2
		reject fdb_identity
	}
	unit=${child#"$vif".sta}
	case "$unit" in "$child"|''|*[!0-9]*) printf 'fdb_port=%s\n' "$child" >&2; reject wds_port;; esac
	[ "$(basename "$(readlink "/sys/class/net/$child/master")")" = "$br" ] || reject child_master
	printf 'station=%s upstream_bss=%s bridge_source=%s child=%s ifindex=%s reverse_source=%s reverse_peer=%s replies=2/2\n' 		"$sta" "$vif" "$bridge_mac" "$child" "$(cat "/sys/class/net/$child/ifindex")" "$src" "$ipaddr"
)
pair_live(){
	[ "$split" = 1 ] && [ ! -e "$s/closing" ] && [ ! -e "$stage/stop" ] && [ ! -e "$stage/restored" ] &&
	[ "$(uptime_s)" -lt "$(cat "$s/deadline")" ] && bridge_owned && csa_live || return 1
	ready_now=$(ap_receipt phy0 wifi0 2417 '' && ap_receipt phy2 wifi1 5745 'five_') || return 1
	[ -s "$stage/ready" ] && [ "$(cat "$stage/ready")" = "$ready_now" ]
}
verify_pair()(
	[ "$#" = 4 ] && pair_live || exit 1
	ap=$(sed -n 's/^ifname=//p' "$stage/ready")
	ap5=$(sed -n 's/^five_ifname=//p' "$stage/ready")
	macs=$(printf '%s\n' "$@" "$(cat "/sys/class/net/$ap/address")" "$(cat "/sys/class/net/$ap5/address")" "$(cat "/sys/class/net/$br/address")" "$(awk '{print $4}' "$s/endpoint")")
	[ "$(printf '%s\n' "$macs" | sort -u | wc -l)" -eq 8 ] || exit 1
	if printf '%s\n' "$macs" | grep -Evq '^([0-9a-f][02468ace]:)([0-9a-f]{2}:){4}[0-9a-f]{2}$'; then exit 1; fi
	if printf '%s\n' "$macs" | grep -Fxq '00:00:00:00:00:00'; then exit 1; fi
	a=$(verify_peer "$ap" wifi0 "$1" "$2" 54) && b=$(verify_peer "$ap5" wifi1 "$3" "$4" 55) || exit 1
	pair_live || exit 1
	# Both peers must still be authorized after probing the two paths.
	for spec in "$ap wifi0 $1" "$ap5 wifi1 $3"; do
		set -- $spec
		hostapd_cli -p "/var/run/hostapd-$2" -i "$1" sta "$3" | grep '^flags=' | grep -F '[AUTHORIZED]' | grep -F '[MFP]' | grep -Fq '[WDS]' || exit 1
	done
	printf '%s\n%s\nsplit_upstream_forwarding=verified\n' "$a" "$b"
)
verify_leaf()(
	failure(){ printf 'leaf_proof_failed=%s\n' "$1" >&2; exit 1; }
	[ "$#" = 3 ] && leaf_mode || failure grant
	pair_live || failure pair_at_start
	case "$1" in a) key=ifname; radio=wifi0;; b) key=five_ifname; radio=wifi1;; *) failure phase;; esac
	for mac in "$2" "$3"; do
		printf '%s\n' "$mac" | grep -Eq '^([[:xdigit:]][02468ace]:)([[:xdigit:]]{2}:){4}[[:xdigit:]]{2}$' && [ "$mac" != 00:00:00:00:00:00 ] || failure mac_syntax
	done
	[ "$2" != "$3" ] && [ -s "$s/leaf/$1-service" ] && [ "$(awk '{print $2}' "$s/leaf/$1-service")" = "$3" ] || failure service_identity
	vif=$(sed -n "s/^$key=//p" "$stage/ready")
	proof=$(verify_peer "$vif" "$radio" "$2" "$3" 56) || failure upstream_peer
	pair_live || failure pair_at_end
	printf '%s\n' "$proof"
)
restore(){
	: >"$s/closing"
	if leaf_mode && [ -d "$s/leaf" ] && [ ! -e "$s/leaf/restored" ]; then
		private "$stage/leaf-guard" 700 && sh "$stage/leaf-guard" restore || return 1
	fi
	(
	exec 9>"$s/lock"; lock_fd 9 8 || exit 1
	exec 8>"$s/hold.lock"; lock_fd 8 9 || exit 1
	if [ "$split" = 1 ]; then exec 7>"$s/hold5.lock"; lock_fd 7 9 || exit 1; fi
	if [ -f "$s/independent5/journal" ]; then
		[ -f "$s/independent5/restored" ] || { private "$stage/independent" 700 && sh "$stage/independent" recover; } || return 1
	fi
	if [ -e "$stage/ready" ]; then mv "$stage/ready" "$s/ap.identity"; fi
	if [ -e "$s/ap.identity" ]; then
		for n in $(sed -n -e 's/^ifname=//p' -e 's/^five_ifname=//p' "$s/ap.identity"); do
			case "$n" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) exit 1;; esac
			[ ! -e "/sys/class/net/$n" ] || exit 1
		done
	fi
	if [ "$split" = 1 ]; then [ ! -e /sys/class/net/ca-c-port ] || exit 1; fi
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
	if [ "$split" = 1 ]; then
		[ ! -e /sys/class/net/ca-c-port ] && command -v nsenter >/dev/null || return 1
		nsenter --net=/proc/self/ns/net true || return 1
	fi
	[ ! -e "$stage/ready" ] && [ ! -e "$stage/stop" ] && [ ! -e "$stage/restored" ] && [ ! -e "/sys/class/net/$br" ] || return 1
	mkdir -m 700 "$s" || return 1
	cat "$csa/deadline" >"$s/csa-deadline" || return 1
	cap=83; if leaf_mode; then cap=133; fi
	due=$(cat "$s/csa-deadline"); case "$due" in ''|0*|*[!0-9]*) return 1;; esac
	now=$(uptime_s)
	if [ "$split" = 1 ]; then
		cat "$csa5/deadline" >"$s/csa5-deadline" || return 1
		due5=$(cat "$s/csa5-deadline"); case "$due5" in ''|0*|*[!0-9]*) return 1;; esac
		[ "$due" -le "$((now+cap))" ] && [ "$due5" -le "$((now+cap))" ] || return 1
		[ "$due5" -ge "$due" ] || due=$due5
	fi
	[ "$due" -ge "$((now+36))" ] && [ "$due" -le "$((now+cap))" ] || return 1
	echo "$((due-30))" >"$s/deadline"
	csa_live || return 1
	addresses=$(ip -4 -o addr show) && routes=$(ip -4 route show table all) || return 1
	if printf '%s\n' "$addresses" "$routes" | grep -Eq '198\.18\.(54|55)\.'; then return 1; fi
	if leaf_mode && printf '%s\n' "$addresses" "$routes" | grep -Eq '198\.18\.56\.'; then return 1; fi
	private_inventory >"$s/initial-inventory" || return 1
	cat /proc/sys/kernel/random/boot_id >"$s/boot"
	{ printf '02'; head -c 5 /dev/urandom | hexdump -ve '1/1 ":%02x"'; echo; } >"$s/mac"
	: >"$s/hold.lock"
	if [ "$split" = 1 ]; then : >"$s/hold5.lock"; fi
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
	if [ "$split" = 1 ]; then
			(trap '' HUP; exec "$stage/hold" 5g) 9>&- >"$s/holder5.log" 2>&1 &
		fi
		: >"$s/launched"
	) || { : >"$stage/stop"; return 1; }
}
[ "${DUAL_WDS_TEST_SOURCE_ONLY:-0}" = 1 ] && { return 0 2>/dev/null || exit 0; }
[ "$0" = "$stage/guard" ] || exit 2
case "${1:-}" in start) start;; watch|backup) watch "$1";; verify) shift; verify_pair "$@";; leaf-verify) shift; verify_leaf "$@";; stop) : >"$stage/stop";; *) exit 2;; esac
