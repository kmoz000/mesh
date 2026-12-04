#!/bin/sh
# Persistent pending-receipt audit after reboot. Never creates a standby path.
# Stage before any management auto-start; do not enable until fault-tested.
set -eu
set +x
umask 077

action=${1:-check}
pending=/etc/wmeshd/relay39-5g-management.pending
state=/tmp/run/wmesh-relay39-5g-management-trial
ready=/tmp/run/wmesh-relay39-5g-management-rescue.ready
trial_script=/usr/libexec/wmesh-relay39-5g-management-trial
boot=$(cat /proc/sys/kernel/random/boot_id)
die() { echo "management_boot_rescue_error=$1" >&2; exit 1; }
seconds() { awk '{split($1,a,"."); print a[1]}' /proc/uptime; }
number() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
watch_identity() {
	[ -f "$state/watch.ready" ] && [ ! -L "$state/watch.ready" ] || return 1
	read -r watch_pid watch_start watch_boot < "$state/watch.ready" || return 1
	number "$watch_pid" && number "$watch_start" && [ "$watch_boot" = "$boot" ] || return 1
	[ "$(awk '{print $22}' "/proc/$watch_pid/stat" 2>/dev/null)" = "$watch_start" ] || return 1
	case "$(awk '{print $3}' "/proc/$watch_pid/stat" 2>/dev/null)" in Z|X|'') return 1;; esac
	cmd=$(tr '\000' '\n' < "/proc/$watch_pid/cmdline" 2>/dev/null) || return 1
	case "$cmd" in "sh
$trial_script
$role
watch
$trial"|"/bin/sh
$trial_script
$role
watch
$trial") :;; *) return 1;; esac
}
stop_stale_watch() {
	watch_identity || return 0
	deadline=$(cat "$state/deadline") || die deadline_unreadable
	number "$deadline" || die deadline_invalid
	[ "$(seconds)" -ge "$((deadline + 45))" ] || return 0
	[ "$(awk '{print $22}' "/proc/$watch_pid/stat" 2>/dev/null)" = "$watch_start" ] || return 0
	kill -TERM "$watch_pid" 2>/dev/null || :
	sleep 2
	if watch_identity; then kill -KILL "$watch_pid" 2>/dev/null || :; sleep 1; fi
	watch_identity && die stale_watch_unstoppable
}
arm_grace() {
	[ -f "$state/arm.inprogress" ] || return 1
	started=$(cat "$state/arm.inprogress") || return 1
	number "$started" && [ "$(seconds)" -le "$((started + 10))" ]
}

disabled() {
	for name in wmesh-relay39-root-persistent wmesh-relay39-stack-persistent \
		wmesh-relay39-guardian-persistent wmesh-relay39-management; do
		for link in /etc/rc.d/S*"$name"; do
			[ ! -e "$link" ] && [ ! -L "$link" ] || die service_autostart_enabled
		done
	done
}
replay_clear() {
	# No persistent config/hotplug/firewall replay may recreate trial state.
	for path in /etc/config /etc/hotplug.d /etc/firewall.user; do
		[ -e "$path" ] || continue
		if grep -R -E -q '(wmbhsta1|10\.99\.98\.|wmesh-relay39-5g-management)' "$path" 2>/dev/null; then
			die persistent_replay_reference
		fi
	done
}
kernel_clear() {
	[ ! -e /sys/class/net/wmbhsta1 ] || die standby_vif_recreated
	for tool in iptables ip6tables; do
		for chain in INPUT FORWARD; do
			listing=$($tool -w 2 -S "$chain") || die firewall_read_failed
			printf '%s\n' "$listing" | grep -Fq wmesh-relay39-5g-management-v1 && die trial_firewall_rule_recreated
		done
	done
	addresses=$(ip -o -4 addr show dev br-lan) || die root_address_read_failed
	printf '%s\n' "$addresses" | grep -Fq '10.99.98.1/30' && die root_alias_recreated
	routes=$(ip -4 route show table all) || die route_read_failed
	printf '%s\n' "$routes" | grep -Fq '10.99.98.' && die trial_route_recreated
}

case "$action" in
run)
	[ "$(id -u)" = 0 ] || die root_required
	[ ! -L "$ready" ] || die ready_symlink
	printf '%s %s %s\n' "$$" "$(awk '{print $22}' /proc/$$/stat)" "$boot" > "$ready"
	trap 'rm -f "$ready"' EXIT
	trap 'exit 1' HUP INT TERM
	while :; do
		if [ -e "$pending" ]; then
			[ -f "$pending" ] && [ ! -L "$pending" ] &&
			[ "$(stat -c '%u:%a' "$pending")" = 0:600 ] || die pending_invalid
			read -r saved_boot role trial < "$pending" || die pending_unreadable
			case "$role:$trial" in root:*|relay:*) :;; *) die pending_invalid;; esac
			if [ "$saved_boot" != "$boot" ]; then
				sh "$0" check || :
			else
				if [ "$role" = relay ]; then sh "$trial_script" "$role" bridge_check "$trial" >/dev/null 2>&1 || :; fi
				stop_stale_watch
				if ! watch_identity && ! arm_grace; then
					sh "$trial_script" "$role" rescue "$trial" >/dev/null 2>&1 || :
				fi
			fi
		fi
		sleep 1
	done
	;;
status)
	[ -f "$ready" ] && [ ! -L "$ready" ] || die guardian_not_ready
	read -r guardian_pid guardian_start guardian_boot < "$ready" || die guardian_receipt_unreadable
	number "$guardian_pid" && number "$guardian_start" && [ "$guardian_boot" = "$boot" ] &&
	[ "$(awk '{print $22}' "/proc/$guardian_pid/stat" 2>/dev/null)" = "$guardian_start" ] &&
	[ "$(awk '{print $3}' "/proc/$guardian_pid/stat" 2>/dev/null)" != Z ] || die guardian_not_alive
	echo management_rescue_ready=yes
	;;
watch_status)
	[ -f "$pending" ] && [ ! -L "$pending" ] || die pending_missing
	read -r saved_boot role trial < "$pending" || die pending_unreadable
	[ "$saved_boot" = "$boot" ] || die watcher_boot_changed
	watch_identity || die trial_watcher_not_identified
	echo management_trial_watcher_identified=yes
	;;
check)
	[ "$(id -u)" = 0 ] || die root_required
	[ -e "$pending" ] || { echo management_rescue_pending=no; exit 0; }
	[ -f "$pending" ] && [ ! -L "$pending" ] &&
	[ "$(stat -c '%u:%a' "$pending")" = 0:600 ] || die pending_invalid
	read -r saved_boot role trial < "$pending" || die pending_unreadable
	case "$role:$trial" in root:*|relay:*) :;; *) die pending_invalid;; esac
	[ "$saved_boot" != "$boot" ] || die same_boot_pending
	disabled
	replay_clear
	kernel_clear
	if [ "$role" = relay ]; then
		[ "$(uci -q get wmesh.global.role)" = relay ] || die role_changed
		defaults=$(ip -4 route show default) || die primary_route_read_failed
		[ "$(printf '%s\n' "$defaults" | sed 's/[[:space:]]*$//')" = 'default via 10.98.98.1 dev wmbhsta0 metric 100' ] || die primary_not_restored
		[ "$(wpa_cli -i wmbhsta0 status 2>/dev/null | sed -n 's/^wpa_state=//p')" = COMPLETED ] || die primary_not_associated
	else
		[ "$(uci -q get wmesh.global.role)" = root ] || die role_changed
		[ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || die wan_not_restored
		defaults=$(ip -4 route show default) || die wan_route_read_failed
		printf '%s\n' "$defaults" | grep -q 'dev eth0' || die wan_route_missing
	fi
	rm "$pending" || die pending_remove_failed
	echo management_rescue_verified=yes
	;;
*) die usage_run_status_watch_status_check ;;
esac
