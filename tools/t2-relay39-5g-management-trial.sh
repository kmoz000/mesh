#!/bin/sh
# Bounded, same-boot management trial controller. Offline draft: NO-GO live.
# Install as /usr/libexec/wmesh-relay39-5g-management-trial on each device.
set -eu
set +x
umask 077

role=${1:-}
action=${2:-status}
trial=${3:-}
case "$role" in root|relay) :;; *) echo management_trial_error=bad_role >&2; exit 1;; esac
state=/tmp/run/wmesh-relay39-5g-management-trial
pending=/etc/wmeshd/relay39-5g-management.pending
root_owner=/usr/libexec/wmesh-relay39-5g-root-persistent
assoc=/usr/libexec/wmesh-relay39-5g-assoc-persistent
guard=/usr/libexec/wmesh-relay39-5g-management-guard
address=/usr/libexec/wmesh-relay39-5g-management-address
boot=$(cat /proc/sys/kernel/random/boot_id)
die() { echo "management_trial_error=$1" >&2; exit 1; }
seconds() { awk '{split($1,a,"."); print a[1]}' /proc/uptime; }
number() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
same_process() {
	[ -r "/proc/$1/stat" ] && [ "$(awk '{print $22}' "/proc/$1/stat")" = "$2" ] &&
	case "$(awk '{print $3}' "/proc/$1/stat")" in Z|X|'') return 1;; *) :;; esac &&
	kill -0 "$1" 2>/dev/null
}
start_owner() {
	[ -f "$state/start.owner" ] && [ ! -L "$state/start.owner" ] || return 1
	read -r start_pid start_ticks start_boot start_tag < "$state/start.owner" || return 1
	number "$start_pid" && number "$start_ticks" && [ "$start_boot" = "$boot" ] &&
	[ "${#start_tag}" = 32 ] && printf '%s\n' "$start_tag" | grep -Eq '^[0-9a-f]{32}$'
}
start_lock_free() { flock -n "$state/lock" true >/dev/null 2>&1; }
bridge_alarm() {
	[ -e /sys/class/net/wmbhsta1/master ] || return 1
	[ "$(readlink /sys/class/net/wmbhsta1/phy80211 2>/dev/null | sed 's@.*/@@')" = phy2 ] || { : > "$state/quarantined"; return 0; }
	if [ -f /tmp/run/wmesh-relay39-5g-assoc-persistent/owner ]; then
		[ "$(cat /tmp/run/wmesh-relay39-5g-assoc-persistent/owner)" = "$(cat /sys/class/net/wmbhsta1/ifindex)" ] || { : > "$state/quarantined"; return 0; }
		ip link set wmbhsta1 nomaster || :
		: > "$state/quarantined"
		return 0
	fi
	# Before the association receipt, detach only its new phy2 VIF within
	# the existing boot-bound 20-second create window and with no L3 state.
	intent=/tmp/run/wmesh-relay39-5g-assoc-persistent/create.started
	[ -f "$intent" ] && [ ! -L "$intent" ] || { : > "$state/quarantined"; return 0; }
	read -r create_boot create_time creator_pid creator_start < "$intent" || { : > "$state/quarantined"; return 0; }
	now=$(date +%s)
	number "$create_time" && number "$creator_pid" && number "$creator_start" &&
	[ "$create_boot" = "$boot" ] && [ "$create_time" -le "$now" ] && [ "$now" -le "$((create_time + 20))" ] || { : > "$state/quarantined"; return 0; }
	a4=$(ip -o -4 addr show dev wmbhsta1) && a6=$(ip -o -6 addr show dev wmbhsta1) &&
	r4=$(ip -4 route show table all dev wmbhsta1) && r6=$(ip -6 route show table all dev wmbhsta1) || { : > "$state/quarantined"; return 0; }
	[ -z "$a4$a6$r4$r6" ] || { : > "$state/quarantined"; return 0; }
	ip link set wmbhsta1 nomaster || :
	: > "$state/quarantined"
	return 0
}
# A helper can close the inherited lock before a delayed child mutates state.
# Drain every process carrying this transaction's 128-bit tag, then require
# the lock to be free. Never consume the pending receipt on uncertain cleanup.
drain_start() {
	start_owner || return 1
	i=0
	clear=0
	while [ "$i" -lt 10 ]; do
		found=no
		for proc in /proc/[0-9]*; do
			pid=${proc#/proc/}
			tr '\000' '\n' < "$proc/environ" 2>/dev/null | grep -Fqx "WMESH_MGMT_START_TAG=$start_tag" || continue
			found=yes
			tagged_drain_seen=yes
			start=$(awk '{print $22}' "$proc/stat" 2>/dev/null) || continue
			[ "$(awk '{print $22}' "$proc/stat" 2>/dev/null)" = "$start" ] || continue
			tr '\000' '\n' < "$proc/environ" 2>/dev/null | grep -Fqx "WMESH_MGMT_START_TAG=$start_tag" || continue
			if [ "$i" -lt 2 ]; then kill -TERM "$pid" 2>/dev/null || :; else kill -KILL "$pid" 2>/dev/null || :; fi
		done
		if [ "$found" = no ] && start_lock_free; then
			clear=$((clear+1))
			[ "$clear" -ge 2 ] && return 0
		else
			clear=0
		fi
		sleep 1
		i=$((i+1))
	done
	return 1
}
supervise_start() {
	[ ! -e "$state/start.owner" ] && [ ! -e "$state/start.intent" ] || return 1
	tagged_drain_seen=no
	: > "$state/start.intent"
	start_tag=$(hexdump -n 16 -e '16/1 "%02x"' /dev/urandom) || return 1
	WMESH_MGMT_START_TAG=$start_tag; export WMESH_MGMT_START_TAG
	sh "$0" "$role" start_worker "$trial" </dev/null > "$state/start.log" 2>&1 & start_pid=$!
	start_ticks=$(awk '{print $22}' "/proc/$start_pid/stat" 2>/dev/null) || start_ticks=
	if ! number "$start_ticks"; then
		: > "$state/quarantined"
		return 1
	fi
	printf '%s %s %s %s\n' "$start_pid" "$start_ticks" "$boot" "$start_tag" > "$state/start.owner.next"
	mv "$state/start.owner.next" "$state/start.owner" || return 1
	now=$(seconds); deadline=$(cat "$state/deadline") || return 1
	start_limit=$((now + 50)); [ "$start_limit" -lt "$((deadline - 35))" ] || start_limit=$((deadline - 35))
	while same_process "$start_pid" "$start_ticks" && [ "$(seconds)" -lt "$start_limit" ]; do
		[ ! -e "$state/stop.request" ] || break
		if bridge_alarm; then : > "$state/stop.request"; break; fi
		sleep 1
	done
	if same_process "$start_pid" "$start_ticks"; then
		drain_start || { : > "$state/quarantined"; return 1; }
	fi
	wait "$start_pid" 2>/dev/null || :
	# A descendant may have closed FD8, so scan the transaction tag even when
	# flock is already free. Its existence makes this admission inconclusive.
	late_child=$tagged_drain_seen
	if ! start_lock_free; then late_child=yes; fi
	drain_start || { : > "$state/quarantined"; return 1; }
	[ "$tagged_drain_seen" = no ] || late_child=yes
	rm -f "$state/start.owner" "$state/start.intent"
	[ "$late_child" = no ] || return 1
	[ -f "$state/started" ] && [ ! -e "$state/stop.request" ] && isolation
}
owner() {
	[ -d "$state" ] && [ ! -L "$state" ] &&
	[ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
	[ -f "$state/owner" ] && [ ! -L "$state/owner" ] &&
	[ "$(cat "$state/owner")" = "$boot $role $trial" ] &&
	[ -f "$pending" ] && [ ! -L "$pending" ] &&
	[ "$(stat -c '%u:%a' "$pending")" = 0:600 ] &&
	[ "$(cat "$pending")" = "$boot $role $trial" ]
}
watch_alive() {
	[ -f "$state/watch.ready" ] || return 1
	read -r pid start saved_boot < "$state/watch.ready" || return 1
	number "$pid" && number "$start" && [ "$saved_boot" = "$boot" ] && same_process "$pid" "$start"
}
no_legacy() {
	for name in wmesh-relay39-stack-persistent wmesh-relay39-guardian-persistent wmesh-relay39-root-persistent; do
		case "$role:$name" in root:wmesh-relay39-stack-persistent|root:wmesh-relay39-guardian-persistent|relay:wmesh-relay39-root-persistent) continue;; esac
		for link in /etc/rc.d/S*"$name"; do
			[ ! -e "$link" ] && [ ! -L "$link" ] || return 1
		done
	done
	[ ! -e /tmp/run/wmesh-relay39-5g-route-persistent/owned.addr ] &&
	[ ! -e /tmp/run/wmesh-relay39-5g-route-persistent/owned.route ]
}
preflight() {
	[ "$(id -u)" = 0 ] || die root_required
	[ -x /usr/bin/nohup ] && [ -x /usr/bin/flock ] || die watchdog_tools_missing
	[ "$(command -v nohup)" = /usr/bin/nohup ] &&
	[ "$(command -v flock)" = /usr/bin/flock ] || die watchdog_tool_path_changed
	[ ! -e "$state" ] && [ ! -L "$state" ] && [ ! -e "$pending" ] && [ ! -L "$pending" ] || die prior_trial
	[ -x /etc/init.d/wmesh-relay39-management-rescue ] || die boot_rescue_missing
	/etc/init.d/wmesh-relay39-management-rescue enabled >/dev/null 2>&1 || die boot_rescue_disabled
	/usr/libexec/wmesh-relay39-5g-management-boot-rescue status >/dev/null || die same_boot_guardian_not_alive
	no_legacy || die legacy_service_or_route_active
	routes4=$(ip -4 route show table all) || die route4_read_failed
	routes6=$(ip -6 route show table all) || die route6_read_failed
	rules4=$(ip -4 rule show) || die rules4_read_failed
	rules6=$(ip -6 rule show) || die rules6_read_failed
	[ -z "$(printf '%s\n' "$routes4" | grep -E '(^default | via ).*dev wmbhsta1' || :)" ] || die standby_route_exists
	[ -z "$(printf '%s\n' "$routes6" | grep -E '(^default | via ).*dev wmbhsta1' || :)" ] || die standby_route6_exists
	[ -z "$(printf '%s\n' "$rules4" | grep -F wmbhsta1 || :)" ] &&
	[ -z "$(printf '%s\n' "$rules6" | grep -F wmbhsta1 || :)" ] || die standby_policy_exists
	if [ "$role" = root ]; then
		[ "$(uci -q get wmesh.global.role)" = root ] || die root_role_changed
		[ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || die root_wan_down
		defaults=$(ip -4 route show default) || die root_wan_route_read_failed
		printf '%s\n' "$defaults" | grep -q 'dev eth0' || die root_wan_default_changed
		[ ! -e /tmp/run/wmesh-relay39-5g-root-persistent/owned ] || die root_alias_owned
		root_addrs=$(ip -o -4 addr show dev br-lan) || die root_addr_read_failed
		[ -z "$(printf '%s\n' "$root_addrs" | grep -F '10.99.98.1/30' || :)" ] || die root_alias_conflict
	else
		[ "$(uci -q get wmesh.global.role)" = relay ] || die relay_role_changed
		[ ! -e /sys/class/net/wmbhsta1 ] || die standby_interface_exists
		[ ! -e /tmp/run/wmesh-relay39-5g-assoc-persistent/active ] || die association_owned
		[ ! -e /tmp/run/wmesh-relay39-5g-management-address ] &&
		[ ! -e /tmp/run/wmesh-relay39-5g-management-guard ] || die management_state_exists
		defaults=$(ip -4 route show default) || die primary_route_read_failed
		[ "$(printf '%s\n' "$defaults" | sed 's/[[:space:]]*$//')" = 'default via 10.98.98.1 dev wmbhsta0 metric 100' ] || die primary_default_changed
		[ "$(wpa_cli -i wmbhsta0 status | sed -n 's/^wpa_state=//p')" = COMPLETED ] || die primary_down
		stations=$(iw dev ath1 station dump) || die shared_radio_station_read_failed
		[ -z "$stations" ] || die shared_radio_has_clients
		ping -c 1 -W 2 -I wmbhsta0 10.98.98.1 >/dev/null || die primary_peer_down
	fi
}
isolation() {
	if [ "$role" = root ]; then
		[ -f /tmp/run/wmesh-relay39-5g-root-persistent/owned ] &&
		ip -o -4 addr show dev br-lan | grep -Fq 'inet 10.99.98.1/30 ' || return 1
		unbound=$(ip -4 route get 10.99.98.2) || return 1
		printf '%s\n' "$unbound" | grep -Eq '(from 10\.99\.98\.1 dev br-lan|dev br-lan src 10\.99\.98\.1)([[:space:]]|$)' || return 1
		[ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || return 1
	else
		sh "$guard" verify >/dev/null && sh "$address" verify "$trial" >/dev/null || return 1
		[ -f /tmp/run/wmesh-relay39-5g-assoc-persistent/active ] || return 1
		ping -c 1 -W 2 -I wmbhsta0 10.98.98.1 >/dev/null 2>&1 || return 1
	fi
}
cleanup_once() {
	if [ "$role" = relay ]; then
		if [ -f /tmp/run/wmesh-relay39-5g-management-address/owner ]; then sh "$address" stop "$trial" || return 1; fi
		if [ -f /tmp/run/wmesh-relay39-5g-assoc-persistent/active ]; then sh "$assoc" stop "$trial" || return 1; fi
		if [ -f /tmp/run/wmesh-relay39-5g-management-guard/owned ]; then sh "$guard" stop || return 1; fi
		[ ! -e /sys/class/net/wmbhsta1 ] || return 1
		defaults=$(ip -4 route show default) || return 1
		[ "$(printf '%s\n' "$defaults" | sed 's/[[:space:]]*$//')" = 'default via 10.98.98.1 dev wmbhsta0 metric 100' ] || return 1
	else
		if [ -f /tmp/run/wmesh-relay39-5g-root-persistent/owned ]; then sh "$root_owner" stop || return 1; fi
		root_addrs=$(ip -o -4 addr show dev br-lan) || return 1
		[ -z "$(printf '%s\n' "$root_addrs" | grep -F '10.99.98.1/30' || :)" ] || return 1
		[ "$(cat /sys/class/net/eth0/carrier)" = 1 ] || return 1
	fi
}
supervise_cleanup() {
	owner || return 1
	[ ! -e "$state/start.intent" ] && [ ! -e "$state/start.owner" ] &&
	[ ! -e "$state/cleanup.intent" ] || return 1
	: > "$state/cleanup.intent"
	rm -f "$state/cleanup.done"
	cleanup_tag=$(hexdump -n 16 -e '16/1 "%02x"' /dev/urandom) || return 1
	WMESH_MGMT_START_TAG=$cleanup_tag; export WMESH_MGMT_START_TAG
	sh "$0" "$role" cleanup_worker "$trial" </dev/null > "$state/cleanup.log" 2>&1 & cleanup_pid=$!
	cleanup_ticks=$(awk '{print $22}' "/proc/$cleanup_pid/stat" 2>/dev/null) || cleanup_ticks=
	if ! number "$cleanup_ticks"; then : > "$state/quarantined"; return 1; fi
	printf '%s %s %s %s\n' "$cleanup_pid" "$cleanup_ticks" "$boot" "$cleanup_tag" > "$state/start.owner.next"
	mv "$state/start.owner.next" "$state/start.owner" || return 1
	cleanup_limit=$(( $(seconds) + 25 ))
	while same_process "$cleanup_pid" "$cleanup_ticks" && [ "$(seconds)" -lt "$cleanup_limit" ]; do sleep 1; done
	if same_process "$cleanup_pid" "$cleanup_ticks"; then
		drain_start || { : > "$state/quarantined"; return 1; }
	fi
	wait "$cleanup_pid" 2>/dev/null || :
	late_child=no
	if ! start_lock_free; then late_child=yes; fi
	drain_start || { : > "$state/quarantined"; return 1; }
	rm -f "$state/start.owner" "$state/cleanup.intent"
	[ "$late_child" = no ] && [ -f "$state/cleanup.done" ] || { : > "$state/quarantined"; return 1; }
	# The pending receipt is consumed only after the exact stop worker and all
	# inherited-lock descendants are gone and cleanup readback has passed.
	rm -f "$state/started" "$state/start.request" "$state/stop.request" "$state/watch.ready" "$state/deadline" "$state/quarantined"
	rm "$pending" || return 1
	rm "$state/owner" || return 1
	: > "$state/cleaned"
	echo management_trial_stopped=yes
}

case "$action" in
arm)
	case "$trial" in ''|*[!A-Za-z0-9_-]*) die bad_trial;; esac
	case "$0" in /*) :;; *) die absolute_path_required;; esac
	preflight
	mkdir -m 0700 "$state" || die state_create_failed
	printf '%s\n' "$(seconds)" > "$state/arm.inprogress"
	printf '%s %s %s\n' "$boot" "$role" "$trial" > "$state/owner"
	printf '%s %s %s\n' "$boot" "$role" "$trial" > "$pending"
	chmod 0600 "$pending"
	sync "$pending" 2>/dev/null || sync
	limit=120; [ "$role" = root ] && limit=240
	printf '%s\n' "$(($(seconds) + limit))" > "$state/deadline"
	nohup sh "$0" "$role" watch "$trial" </dev/null > "$state/watch.log" 2>&1 &
	watch_pid=$!
	watch_start=$(awk '{print $22}' "/proc/$watch_pid/stat" 2>/dev/null || :)
	i=0
	while [ "$i" -lt 5 ]; do watch_alive && break; sleep 1; i=$((i+1)); done
	if ! watch_alive; then
		# The receipt contains no credentials. Keep a bounded launch diagnosis
		# before any failed-arm cleanup so hosted faults can distinguish an
		# exited watcher from a slow QEMU start.
		printf 'watch_launch_pid=%s watch_launch_start=%s watch_launch_alive=%s state_mode=%s pending_mode=%s owner=%s pending=%s ready=%s\n' \
			"$watch_pid" "${watch_start:-missing}" \
			"$(number "$watch_start" && same_process "$watch_pid" "$watch_start" && echo yes || echo no)" \
			"$(stat -c '%u:%a' "$state" 2>/dev/null || echo unreadable)" \
			"$(stat -c '%u:%a' "$pending" 2>/dev/null || echo unreadable)" \
			"$(cat "$state/owner" 2>/dev/null || echo unreadable)" \
			"$(cat "$pending" 2>/dev/null || echo unreadable)" \
			"$([ -f "$state/watch.ready" ] && cat "$state/watch.ready" || echo absent)" >&2
		[ ! -f "$state/watch.log" ] || tail -n 8 "$state/watch.log" >&2
		# No network mutation has begun. Reap an exact starter child before
		# clearing the pending receipt; otherwise quarantine for boot rescue.
		if number "$watch_start" && same_process "$watch_pid" "$watch_start"; then
			kill -TERM "$watch_pid" 2>/dev/null || :
			wait "$watch_pid" 2>/dev/null || :
		fi
		if number "$watch_start" && same_process "$watch_pid" "$watch_start"; then
			: > "$state/quarantined"
			die watchdog_start_ambiguous
		fi
		rm "$pending" "$state/owner" "$state/deadline" "$state/arm.inprogress"
		[ ! -e "$state/watch.ready" ] || rm "$state/watch.ready"
		rm -f "$state/watch.log"
		rmdir "$state" || die arm_state_cleanup_failed
		die watchdog_not_ready
	fi
	rm "$state/arm.inprogress"
	echo management_trial_armed=yes
	;;
start)
	owner && watch_alive || die unarmed_or_watch_lost
	[ ! -e "$state/start.request" ] && [ ! -e "$state/started" ] &&
	[ ! -e "$state/stop.request" ] && [ ! -e "$state/cleanup.intent" ] || die start_already_requested
	: > "$state/start.request"
	echo management_trial_start_requested=yes
	;;
start_worker)
	owner && watch_alive || die unarmed_or_watch_lost
	[ -f "$state/start.intent" ] && [ -n "${WMESH_MGMT_START_TAG:-}" ] || die start_intent_missing
	# The watcher writes the exact owner before any child can mutate a device.
	i=0
	while ! start_owner; do
		[ "$i" -lt 3 ] || die start_owner_missing
		sleep 1; i=$((i+1))
	done
	[ "$start_pid" = "$$" ] && [ "$(awk '{print $22}' /proc/$$/stat)" = "$start_ticks" ] &&
	[ "$start_tag" = "$WMESH_MGMT_START_TAG" ] || die start_identity_changed
	exec 8>"$state/lock"
	flock -x 8 || die start_lock_failed
	owner && watch_alive && [ ! -e "$state/stop.request" ] || die start_cancelled
	[ "$(seconds)" -lt "$(cat "$state/deadline")" ] || die deadline_passed
	if [ "$role" = root ]; then
		sh "$root_owner" start || die root_alias_failed
	else
		sh "$guard" start || die guard_failed
		watch_alive || die watchdog_lost
		sh "$assoc" start "$trial" || die association_failed
		watch_alive || die watchdog_lost
		sh "$address" start "$trial" || die address_failed
	fi
	isolation || die isolation_failed
	watch_alive || die watchdog_lost
	: > "$state/started"
	echo management_trial_started=yes
	;;
watch)
	owner || die unarmed
	printf '%s %s %s\n' "$$" "$(awk '{print $22}' /proc/$$/stat)" "$boot" > "$state/watch.ready"
	while owner; do
		now=$(seconds); deadline=$(cat "$state/deadline") || die deadline_unreadable
		if [ -f "$state/start.intent" ] && [ -f "$state/stop.request" ]; then
			if drain_start; then
				rm -f "$state/start.owner" "$state/start.intent"
			else
				: > "$state/quarantined"
			fi
		fi
		if [ -f "$state/cleanup.intent" ]; then
			if drain_start; then
				rm -f "$state/start.owner" "$state/cleanup.intent"
			else
				: > "$state/quarantined"
			fi
		fi
		if [ -f "$state/start.request" ] && [ ! -f "$state/started" ] && [ ! -e "$state/stop.request" ]; then
			if ! supervise_start; then : > "$state/stop.request"; fi
			rm -f "$state/start.request"
		fi
		if [ "$now" -ge "$deadline" ] || [ -f "$state/stop.request" ]; then supervise_cleanup || :; fi
		# A firewall reload, bridge attachment, or primary loss ends the trial.
		if [ -f "$state/started" ] && ! isolation; then supervise_cleanup || :; fi
		if [ "$role" = relay ] && bridge_alarm; then
			supervise_cleanup || :
		fi
		sleep 2
	done
	;;
stop)
	owner || die unarmed
	: > "$state/stop.request"
	echo management_trial_stop_requested=yes
	;;
bridge_check)
	owner || die unarmed
	[ "$role" = relay ] || exit 0
	if bridge_alarm; then
		: > "$state/stop.request"
		die bridge_master_alarm
	fi
	;;
rescue)
	owner || die unarmed
	watch_alive && die watcher_still_alive
	if [ -f "$state/start.intent" ] || [ -f "$state/cleanup.intent" ]; then
		drain_start || { : > "$state/quarantined"; die worker_not_drained; }
		rm -f "$state/start.owner" "$state/start.intent" "$state/cleanup.intent"
	fi
	supervise_cleanup || die rescue_retry
	;;
cleanup_worker)
	owner && [ -f "$state/cleanup.intent" ] && [ -n "${WMESH_MGMT_START_TAG:-}" ] || die cleanup_intent_missing
	i=0
	while ! start_owner; do
		[ "$i" -lt 3 ] || die cleanup_owner_missing
		sleep 1; i=$((i+1))
	done
	[ "$start_pid" = "$$" ] && [ "$(awk '{print $22}' /proc/$$/stat)" = "$start_ticks" ] &&
	[ "$start_tag" = "$WMESH_MGMT_START_TAG" ] || die cleanup_identity_changed
	exec 8>"$state/lock"
	flock -x 8 || die cleanup_lock_failed
	owner || die owner_changed
	cleanup_once || { : > "$state/quarantined"; die cleanup_incomplete; }
	: > "$state/cleanup.done"
	;;
status)
	echo "pending=$([ -f "$pending" ] && echo yes || echo no)"
	echo "watch=$([ -f "$state/watch.ready" ] && watch_alive && echo live || echo absent)"
	echo "started=$([ -f "$state/started" ] && echo yes || echo no)"
	;;
*) die usage_arm_start_watch_stop_rescue_status ;;
esac
