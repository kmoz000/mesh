front_sleep(){
	if command -v usleep >/dev/null 2>&1; then usleep "$1"; else
		case "$1" in 100000) sleep 0.1;; 200000) sleep 0.2;; *) return 1;; esac
	fi
}
front_private(){
	[ ! -L "$1" ] && ls -ldn "$1" | awk -v mode="$2" 'NR==1 && $1==mode && $3==0 {ok=1} END {exit !ok}'
}
# Optional short-lived AP-netdev admission next to the .38 joined 5 GHz STA.
# Sourced by the root-only split guard if this extra stage file is installed.
front_live(){
	[ -s "$s/run/front.pid" ] && [ -s "$s/run/front.dir" ] || return 1
	fpid=$(cat "$s/run/front.pid")
	case "$fpid" in ''|0*|*[!0-9]*) return 1;; esac
	[ "$(readlink "/proc/$fpid/exe")" = "$s/cameshd" ] || return 1
	fd=$(cat "$s/run/front.dir")
	[ "${fd%/*}" = /tmp/run ] && front_private "$fd" drwx------ || return 1
	case "${fd##*/}" in wmeshd-ap-ready.*) :;; *) return 1;; esac
}
front_owns()(
	n=$1
	case "$n" in ath[4-9]|ath[12][0-9]|ath3[01]) :;; *) return 1;; esac
	front_live || return 1
	# NEW_INTERFACE and both receipt publications are separate kernel calls.
	# Recheck briefly, then fail closed if the final pair never includes n.
	for attempt in $(seq 10); do [ ! -e /sys/class/net/"$n" ] && return 0; [ -f "$fd/interfaces" ] && break; front_sleep 100000; done
	test -f "$fd/interfaces" && test "$(wc -l <"$fd/interfaces")" -eq 2 && grep -Fxq "$n" "$fd/interfaces" || return 1
	d=/var/run/wmeshd-root-ap-$n
	[ "$(cat "$d/owner")" = "$(basename "$(readlink /sys/class/net/wifi1/phy80211)"):$n" ] && [ "$(cat "$d/ifindex")" = "$(cat /sys/class/net/"$n"/ifindex)" ] &&
		[ "$(cat "$d/mac")" = "$(cat /sys/class/net/"$n"/address)" ] && [ "$(basename "$(readlink /sys/class/net/"$n"/phy80211)")" = "$(basename "$(readlink /sys/class/net/wifi1/phy80211)")" ]
)
front_check(){
	front_live && [ ! -e "$s/stop" ] && [ -s "$s/local-service" ] || return 1
	[ -s "$fd/interfaces" ] || return 1
	read -r m1 x m2 y <"$s/local-service"
	read -r b1 b2 due <"$s/join"
	[ "$(cat /sys/class/net/cawds25/address)" = "$m2" ] &&
		iw dev cawds25 link | grep -Fqx "Connected to $b2 (on cawds25)" || return 1
	read -r first <"$fd/interfaces"; second=$(sed -n '2p' "$fd/interfaces")
	[ "$first" != "$second" ] || return 1
	for n in "$first" "$second"; do
		front_owns "$n" && iw dev "$n" info | awk '$1=="type"&&$2=="AP" {yes++}END{exit yes!=1}' || return 1
		flags=$(cat /sys/class/net/"$n"/flags) && [ $((flags & 1)) -eq 0 ] || return 1
		echo "held_down_ap=$n index=$(cat /sys/class/net/"$n"/ifindex) mac=$(cat /sys/class/net/"$n"/address) upstream=$m2 bssid=$b2"
	done
}
front_start(){
	[ ! -L "$s/cameshd" ] && [ -f "$s/cameshd" ] && front_private "$s/cameshd" -rwx------ || return 1
	[ -s "$s/local-service" ] && [ ! -e "$s/run/front.dir" ] && [ ! -e "$s/stop" ] || return 1
	read -r m1 x m2 y <"$s/local-service"
	read -r b1 b2 due <"$s/join"
	now=$(cut -d. -f1 /proc/uptime); left=$((due-now-3)); [ "$left" -ge 7 ] || return 1
	[ "$left" -le 12 ] || left=12
	front_sleep 100000 || return 1
	idx=$(cat /sys/class/net/cawds25/ifindex)
	fd=$(mktemp -d /tmp/run/wmeshd-ap-ready.XXXXXX) || return 1
	echo "$fd" >"$s/run/front.dir"
	"$s/cameshd" root-ap hold-auto-ath -parent "$$" -radio wifi1 -ready-dir "$fd" -pair-station "cawds25,$idx,$m2,$b2" -pair-duration "${left}s" >"$s/run/front-holder.log" 2>&1 & child=$!
	echo "$child" >"$s/run/front.pid"
	# The child has an independent hard deadline and exits on lost association.
	owned_front_child(){ [ "$(awk '{print $4}' "/proc/$child/stat" 2>/dev/null)" = "$$" ] && [ "$(readlink /proc/"$child"/exe)" = "$s/cameshd" ]; }
	stop_front_child(){
		if owned_front_child; then
			kill -TERM "$child" 2>/dev/null || :
			# A SIGSTOP'ed worker cannot process TERM until resumed.
			owned_front_child && kill -CONT "$child" 2>/dev/null || :
		fi
	}
	trap stop_front_child HUP INT TERM
	for i in $(seq 45); do [ ! -f "$fd/interfaces" ] || break; kill -0 "$child" 2>/dev/null || break; front_sleep 100000; done
	if front_check >"$s/run/front-seen"; then mv "$s/run/front-seen" "$s/run/front-active"; fi
	while [ "$(cut -d. -f1 /proc/uptime)" -lt "$((now+left))" ] && kill -0 "$child" 2>/dev/null && [ ! -e "$s/run/front-stop" ] && [ ! -e "$s/stop" ]; do front_sleep 200000; done
	stop_front_child
	for i in $(seq 12); do owned_front_child || break; front_sleep 100000; done
	owned_front_child && kill -KILL "$child" 2>/dev/null || :
	rc=0; wait "$child" || rc=$?
	rmdir "$fd" || return 1
	echo "$rc" >"$s/run/front-done"
}
