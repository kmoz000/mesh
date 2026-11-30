#!/bin/sh
# Independent volatile lease for L; C and both upstreams are owned elsewhere.
set -eu
umask 077
stage=/tmp/camesh-split-wds-ap
[ "$0" = "$stage/leaf-guard" ] || exit 2
DUAL_WDS_TEST_SOURCE_ONLY=1
. "$stage/guard"
l=$s/leaf
brl=br-l24w
current(){
	leaf_mode && [ ! -e "$stage/restored" ] && [ ! -e "$s/closing" ] &&
	[ ! -e "$stage/stop" ] && [ ! -e "$l/stop" ] && [ ! -e "$l/restored" ] &&
	[ "$(cat "$s/boot")" = "$(cat /proc/sys/kernel/random/boot_id)" ] &&
	[ "$(uptime_s)" -lt "$(cat "$s/deadline")" ] && pair_live
}
absent(){
	for n in "$brl" cawds26 ca-l-port; do [ ! -e "/sys/class/net/$n" ] || return 1; done
}
leaf_empty_routes(){
	addr=$(ip -4 -o addr show) && rt=$(ip -4 route show table all) || return 1
	if printf '%s\n' "$addr" "$rt" | grep -Eq '198[.]18[.]56[.]'; then return 1; fi
}
start_leaf(){
	command -v usleep >/dev/null && usleep 1 || return 1
	[ "$#" = 3 ] && private "$stage" 700 && private "$stage/leaf-hold" 700 && private "$0" 700 &&
	current && absent && leaf_empty_routes || return 1
	case "$3" in ''|0*|*[!0-9]*) return 1;; esac
	[ "$3" -ge 8 ] && [ "$3" -le 40 ] || return 1
	five=$(sed -n 's/^five_ifname=//p' "$stage/ready")
	phy=$(cat "/sys/class/net/$five/phy80211/index") || return 1
	case "$phy" in ''|*[!0-9]*) return 1;; esac
	# Each parent target must differ from every local AP, STA and bridge MAC.
	for m in "$1" "$2"; do
		printf '%s\n' "$m" | grep -Eq '^([a-f0-9][02468ace]:)([0-9a-f]{2}:){4}[0-9a-f]{2}$' &&
		[ "$m" != 00:00:00:00:00:00 ] && ! grep -Fxl "$m" /sys/class/net/*/address >/dev/null || return 1
	done
	[ "$1" != "$2" ] || return 1
	now=$(uptime_s); due=$((now+$3)); [ "$due" -le "$(( $(cat "$s/deadline")-4 ))" ] || return 1
	mkdir -m 700 "$l" || return 1
	for lab in br ep; do
		{ printf '02'; head -c5 /dev/urandom | hexdump -ve '1/1 ":%02x"'; echo; } >"$l/$lab.mac"
	done
	for lab in br ep; do
		m=$(cat "$l/$lab.mac")
		! grep -Fxl "$m" /sys/class/net/*/address >/dev/null || return 1
	done
	echo "$phy $due $1 $2 $(cat "$l/br.mac") $(cat "$l/ep.mac")" >"$l/grant"
	(trap '' HUP; exec /bin/sh "$0" watch) </dev/null >"$l/watch.log" 2>&1 &
	(trap '' HUP; exec /bin/sh "$0" run) </dev/null >"$l/holder.log" 2>&1 &
}
run_leaf(){
	[ ! -e "$l/stop" ] || return 1
	"$stage/leaf-hold" leaf "$$" & child=$!
	start=$(awk '{print $22}' "/proc/$child/stat") || { wait "$child" || :; return 1; }
	printf '%s %s\n' "$child" "$start" >"$l/worker.new"
	mv "$l/worker.new" "$l/worker"
	rc=0; wait "$child" || rc=$?
	: >"$l/stop"; return "$rc"
}
restore_leaf()(
	exec 8>"$l/cleanup.lock"; lock_fd 8 5 || exit 1
	[ ! -f "$l/restored" ] || exit 0
	: >"$l/stop"
	if [ -f "$l/worker" ]; then
		read -r pid ticks <"$l/worker"
		if [ "$(awk '{print $22}' "/proc/$pid/stat" 2>/dev/null || :)" = "$ticks" ]; then
			"$stage/leaf-hold" stop-leaf "$pid" "$ticks" || [ ! -e "/proc/$pid" ] || return 1
		fi
	fi
	for i in $(seq 30); do
		[ ! -e /sys/class/net/cawds26 ] && [ ! -e /sys/class/net/ca-l-port ] && break
		usleep 100000
	done
	if [ -e "/sys/class/net/$brl" ]; then
		[ "$(cat "$s/boot")" = "$(cat /proc/sys/kernel/random/boot_id)" ] &&
		[ -d "/sys/class/net/$brl/bridge" ] && [ ! -e "/sys/class/net/$brl/master" ] &&
		[ "$(cat "/sys/class/net/$brl/address")" = "$(cat "$l/br.mac")" ] &&
		{ [ ! -e "$l/bridge-index" ] || [ "$(cat "$l/bridge-index")" = "$(cat "/sys/class/net/$brl/ifindex")" ]; } &&
		[ -z "$(ls -A "/sys/class/net/$brl/brif")" ] && [ -z "$(ip -4 -o addr show dev "$brl")" ] || return 1
		ip -6 -o addr show dev "$brl" | awk 'NF && $4 !~ /^fe80:/ {bad=1} END{exit bad}' || return 1
		ip link del "$brl" || return 1
	fi
	absent && leaf_empty_routes || return 1
	# Wpa may leave its private Unix pathname after kernel parent-death SIGKILL.
	# Refuse cleanup while any supplicant still uses this exact per-run profile.
	for comm in /proc/[0-9]*/comm; do
		read -r name <"$comm" 2>/dev/null || continue
		[ "$name" = wpa_supplicant ] || continue
		if tr '\000' '\n' <"${comm%/comm}/cmdline" 2>/dev/null | grep -Fxq "$l/wpa/profile"; then return 1; fi
	done
	if [ -S "$l/wpa/cawds26" ]; then
		[ ! -L "$l/wpa/cawds26" ] && rm "$l/wpa/cawds26" || return 1
	fi
	[ ! -f "$l/wpa/profile" ] || rm "$l/wpa/profile"
	: >"$l/restored"
)
watch_leaf(){
	read -r phy due a b brm epm <"$l/grant"
	for i in $(seq 30); do [ ! -f "$l/worker" ] || break; usleep 100000; done
	if [ -f "$l/worker" ] && current; then
		read -r pid ticks <"$l/worker"
		if [ "$(awk '{print $22}' "/proc/$pid/stat" 2>/dev/null)" = "$ticks" ] && [ "$(readlink "/proc/$pid/exe")" = "$stage/leaf-hold" ]; then
			echo "$pid" >"$l/permitted"; mv "$l/permitted" "$l/armed"
			while [ "$(uptime_s)" -lt "$due" ] && [ "$(awk '{print $22}' "/proc/$pid/stat" 2>/dev/null || :)" = "$ticks" ] && current; do usleep 300000; done
		fi
	fi
	for i in 1 2 3; do restore_leaf && return 0; usleep 300000; done
	return 1
}
case "${1:-}" in
start) shift; [ "$#" = 2 ] && set -- "$@" 36; start_leaf "$@";;
run) run_leaf;;
watch) watch_leaf;;
join|move)
	cmd=$1; previous=identity; [ "$cmd" = join ] || previous=a-service
	current && private "$l/$previous" 600 || exit 1
	ln "$l/$previous" "$l/$cmd"
	;;
stop) [ -d "$l" ] && : >"$l/stop";;
restore) [ -d "$l" ] && [ -f "$s/closing" ] && restore_leaf;;
*) exit 2;;
esac
