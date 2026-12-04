#!/bin/sh
# Independent .39 same-boot rollback actor. Never tears down the 5 GHz stack.
# The external controller must verify console control before final cleanup.
set -eu
set +x
umask 077

action=${1:-status}
test_root=${DUAL_RECOVERY_TEST_ROOT:-}
if [ -n "$test_root" ]; then
	[ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ] && [ -f "$test_root/vm-test-authorized" ] || exit 1
	case "$test_root" in /tmp/*) :;; *) exit 1;; esac
fi
state=$test_root/tmp/run/wmesh-relay39-dual-recovery
pending=$test_root/etc/wmeshd/relay39-dual-route.pending
binary=$test_root/usr/sbin/wmeshd
backup=$test_root/etc/wmeshd/rollback/wmeshd.old
boot_rescue=${DUAL_RECOVERY_BOOT_SCRIPT:-/usr/libexec/wmesh-relay39-dual-route-boot-rescue}
init=${DUAL_RECOVERY_INIT_SCRIPT:-/etc/init.d/wmeshd}
route_lock=$test_root/tmp/run/wmesh-relay39-dual-route
maintenance=$route_lock/maintenance
boot=$(cat /proc/sys/kernel/random/boot_id)
fail() { echo "dual_sameboot_error=$1" >&2; exit 1; }
hash() { sha256sum "$1" | awk '{print $1}'; }
uptime_s() { awk -F. '{print $1}' /proc/uptime; }
owner_mode() { LC_ALL=C ls -ldn "$1" | awk '{print $1 " " $3}'; }
valid_hash() { printf '%s\n' "$1" | grep -Eq '^[0-9a-f]{64}$'; }
stage() { cat "$state/stage" 2>/dev/null || echo new; }
set_stage() { printf '%s\n' "$1" > "$state/stage.next" && mv "$state/stage.next" "$state/stage"; }
vm_fault() { [ "${DUAL_RECOVERY_VM_TEST:-}" != 1 ] || [ "${DUAL_RECOVERY_FAIL_AT:-}" != "$1" ] || fail "injected_$1"; }

check_pending() {
	if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ] && [ -f "$test_root/run/fail-check-once" ]; then
		rm -f "$test_root/run/fail-check-once"
		fail injected_pending_read_failed
	fi
	[ -f "$pending" ] && [ ! -L "$pending" ] && [ "$(owner_mode "$pending")" = '-rw------- 0' ] || fail pending_invalid
	old_sha=$(sed -n 's/^old_sha=//p' "$pending" | head -n 1)
	new_sha=$(sed -n 's/^candidate_sha=//p' "$pending" | head -n 1)
	uci_old_sha=$(sed -n 's/^uci_old_sha=//p' "$pending" | head -n 1)
	init_old_sha=$(sed -n 's/^init_old_sha=//p' "$pending" | head -n 1)
	valid_hash "$old_sha" && valid_hash "$new_sha" && valid_hash "$uci_old_sha" && valid_hash "$init_old_sha" && [ "$old_sha" != "$new_sha" ] || fail pending_hash_invalid
	if [ "${DUAL_RECOVERY_VM_TEST:-}" != 1 ]; then
		[ "$old_sha" = ba2f76e6df4ec2155594d78a6ce2fb269d1f67c25faf4c1609dd4b1645e429d3 ] || fail old_binary_provenance_mismatch
	fi
	[ -f "$backup" ] && [ "$(hash "$backup")" = "$old_sha" ] || fail old_backup_invalid
	[ -f "$test_root/etc/wmeshd/rollback/wmesh.uci.old" ] && [ "$(hash "$test_root/etc/wmeshd/rollback/wmesh.uci.old")" = "$uci_old_sha" ] || fail old_uci_backup_invalid
	[ -f "$test_root/etc/wmeshd/rollback/wmeshd.init.old" ] && [ "$(hash "$test_root/etc/wmeshd/rollback/wmeshd.init.old")" = "$init_old_sha" ] || fail old_init_backup_invalid
	[ "$(cat "$state/boot_id")" = "$boot" ] || fail recovery_boot_changed
}
route_table() { routes=$(ip -4 route show default) || fail default_route_read_failed; routes=$(printf '%s\n' "$routes" | sed 's/[[:blank:]]*$//'); }
primary_route() { printf '%s\n' "$routes" | grep -Fqx 'default via 10.98.98.1 dev wmbhsta0 metric 100'; }
standby_route() { printf '%s\n' "$routes" | grep -Fqx 'default via 10.99.98.1 dev wmbhsta1 metric 300'; }
route_allowlist() {
	while IFS= read -r line; do
		case "$line" in ''|'default via 10.98.98.1 dev wmbhsta0 metric 100'|'default via 10.99.98.1 dev wmbhsta1 metric 300') :;; *) fail foreign_default;; esac
	done <<EOF
$routes
EOF
}
primary_probe() {
	[ "$(wpa_cli -i wmbhsta0 status | sed -n 's/^wpa_state=//p')" = COMPLETED ] || return 1
	ping -c 1 -W 1 -I wmbhsta0 10.98.98.1 >/dev/null 2>&1 || return 1
	[ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ] || sleep 3
	ping -c 1 -W 1 -I wmbhsta0 10.98.98.1 >/dev/null 2>&1
}
old_process() {
	if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ]; then [ -f "$test_root/run/old-running" ]; return; fi
	pids=$(pidof wmeshd) || return 1
	set -- $pids
	[ "$#" = 1 ] || return 1
	[ "$(hash "/proc/$1/exe")" = "$old_sha" ]
}
candidate_process() {
	if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ]; then [ -f "$test_root/run/candidate-running" ]; return; fi
	pids=$(pidof wmeshd) || return 1
	set -- $pids
	[ "$#" = 1 ] || return 1
	[ "$(hash "/proc/$1/exe")" = "$new_sha" ]
}
candidate_identity() {
	if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ]; then
		[ -f "$test_root/run/candidate-running" ] || fail candidate_identity_absent
		if [ -f "$test_root/run/candidate-pid" ]; then cat "$test_root/run/candidate-pid"; else echo '99999 1'; fi
		return
	fi
	pids=$(pidof wmeshd) || fail candidate_identity_absent
	set -- $pids
	[ "$#" = 1 ] && [ "$(hash "/proc/$1/exe")" = "$new_sha" ] || fail candidate_identity_foreign
	start=$(awk '{print $22}' "/proc/$1/stat" 2>/dev/null) || fail candidate_identity_unreadable
	case "$start" in ''|*[!0-9]*) fail candidate_identity_invalid;; esac
	printf '%s %s\n' "$1" "$start"
}
procd_absent() {
	# BusyBox on the target has no timeout applet. The tagged ubus child and
	# timer retain FD8, so a killed caller cannot free the writer lock early.
	out=$(mktemp "$state/ubus.XXXXXX") || fail ubus_temp_failed
	ubus -S call service list '{"name":"wmeshd"}' > "$out" & child=$!
	child_start=$(awk '{print $22}' "/proc/$child/stat" 2>/dev/null) || child_start=
	[ -n "$child_start" ] || { kill -KILL "$child" 2>/dev/null || :; rm -f "$out"; fail ubus_identity_unreadable; }
	(
		sleep 4 8>&- & sleeper=$!
		trap 'kill "$sleeper" 2>/dev/null || :; wait "$sleeper" 2>/dev/null || :; exit 0' TERM
		wait "$sleeper" 2>/dev/null || exit 0
		[ "$(awk '{print $22}' "/proc/$child/stat" 2>/dev/null)" = "$child_start" ] && kill -TERM "$child" 2>/dev/null || :
		sleep 1 8>&- & sleeper=$!
		wait "$sleeper" 2>/dev/null || exit 0
		[ "$(awk '{print $22}' "/proc/$child/stat" 2>/dev/null)" = "$child_start" ] && kill -KILL "$child" 2>/dev/null || :
	) & timer=$!
	if wait "$child"; then rc=0; else rc=$?; fi
	kill "$timer" 2>/dev/null || :; wait "$timer" 2>/dev/null || :
	if [ "$rc" != 0 ]; then rm -f "$out"; return 2; fi
	json=$(cat "$out") || { rm -f "$out"; return 2; }
	rm -f "$out"
	case "$json" in '{}'|'{'"'"'wmeshd'"'"':{}}'|'{'"'"'wmeshd'"'"':{'"'"'instances'"'"':{}}}') return 0;; *) return 1;; esac
}
stop_settled() {
	[ -f "$state/candidate.stop.owner" ] && [ ! -L "$state/candidate.stop.owner" ] || fail stop_owner_missing
	read -r stop_pid stop_start stop_boot < "$state/candidate.stop.owner" || fail stop_owner_unreadable
	[ "$stop_boot" = "$boot" ] || fail stop_owner_boot_mismatch
	case "$stop_pid:$stop_start" in *[!0-9:]*|:*|*:) fail stop_owner_invalid;; esac
	max_wait=25
	if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ]; then max_wait=${DUAL_RECOVERY_VM_PROCD_WAIT_S:-5}; fi
	deadline=$(( $(uptime_s) + max_wait ))
	while [ "$(uptime_s)" -lt "$deadline" ]; do
		if [ "$(awk '{print $22}' "/proc/$stop_pid/stat" 2>/dev/null)" != "$stop_start" ] && ! candidate_process && procd_absent; then return 0; fi
		sleep 1
	done
	fail candidate_procd_stop_unsettled
}
bounded_init() (
	# Keep FD 8 in the init process and its timer. If the recovery shell is
	# killed, a surviving mutator must continue to exclude the next writer.
	# A pinned lock is quarantine until the exact child is drained.
	"$init" "$1" & child=$!
	start=$(awk '{print $22}' "/proc/$child/stat" 2>/dev/null) || start=
	case "$start" in ''|*[!0-9]*) kill -KILL "$child" 2>/dev/null || :; wait "$child" 2>/dev/null || :; exit 1;; esac
	init_timeout=25
	if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ] && [ -n "${DUAL_RECOVERY_VM_INIT_TIMEOUT_S:-}" ]; then
		init_timeout=$DUAL_RECOVERY_VM_INIT_TIMEOUT_S
		case "$init_timeout" in ''|*[!0-9]*) exit 1;; esac
		[ "$init_timeout" -ge 1 ] && [ "$init_timeout" -le 5 ] || exit 1
	fi
	timeout_file=$state/init.timeout.$child.$start
	[ ! -e "$timeout_file" ] || exit 1
	(
		sleep "$init_timeout" 8>&- & sleeper=$!
		trap 'kill "$sleeper" 2>/dev/null || :; wait "$sleeper" 2>/dev/null || :; exit 0' TERM
		wait "$sleeper" 2>/dev/null || exit 0
		if [ -r "/proc/$child/stat" ] && [ "$(awk '{print $22}' "/proc/$child/stat")" = "$start" ]; then
			: > "$timeout_file"
			kill -TERM "$child" 2>/dev/null || :
			sleep 2 8>&- & sleeper=$!
			wait "$sleeper" 2>/dev/null || exit 0
			if [ -r "/proc/$child/stat" ] && [ "$(awk '{print $22}' "/proc/$child/stat")" = "$start" ]; then kill -KILL "$child" 2>/dev/null || :; fi
		fi
	) & timer=$!
	if wait "$child"; then rc=0; else rc=$?; fi
	kill "$timer" 2>/dev/null || :; wait "$timer" 2>/dev/null || :
	if [ -f "$timeout_file" ]; then rc=124; rm -f "$timeout_file"; fi
	exit "$rc"
)
selected_primary() {
	selection=$(ip -4 route get 1.1.1.1) || return 1
	case "$selection" in *'via 10.98.98.1 dev wmbhsta0'*) :;; *) return 1;; esac
}
standby_management() {
	[ -f "$test_root/tmp/run/wmesh-relay39-5g-address-dual/active" ] || return 1
	[ -f "$test_root/tmp/run/wmesh-relay39-5g-guard-persistent/owned" ] || return 1
	if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ]; then return 0; fi
	ping -c 1 -W 1 -I wmbhsta1 10.99.98.1 >/dev/null 2>&1
}
fault_clear() {
	if [ -f "$test_root/tmp/run/wmesh-relay39-primary-probe-loss/active" ]; then
		[ -x /usr/libexec/wmesh-relay39-primary-probe-loss ] || fail fault_cleanup_helper_missing
		/usr/libexec/wmesh-relay39-primary-probe-loss stop || fail fault_cleanup_failed
	fi
	rules=$(iptables -w 2 -S OUTPUT) || fail fault_rule_read_failed
	case "$rules" in *wmesh-relay39-primary-probe-loss-v1*) fail fault_rule_still_present;; esac
}
write_maintenance() {
	[ -d "$route_lock" ] && [ "$(owner_mode "$route_lock")" = 'drwx------ 0' ] || fail route_lock_owner_invalid
	[ ! -L "$maintenance" ] || fail maintenance_symlink
	if [ -f "$maintenance" ]; then [ "$(cat "$maintenance")" = "$boot" ] || fail foreign_maintenance; return; fi
	tmp=$route_lock/maintenance.$$
	[ ! -e "$tmp" ] || fail maintenance_temp_exists
	printf '%s\n' "$boot" > "$tmp"
	chmod 600 "$tmp"
	mv "$tmp" "$maintenance" || fail maintenance_write_failed
}
recover_locked() {
	check_pending
	fault_clear
	if [ "$(stage)" = new ]; then
		candidate_process || fail candidate_not_running
		standby_management || fail standby_management_missing
		write_maintenance
		set_stage maintenance_written; vm_fault maintenance_written
	fi
	if [ "$(stage)" = maintenance_written ]; then
		# The live candidate coordinator keeps 5 GHz L2 available while it
		# installs metric 100 and removes metric 300 under its route lease.
		maintenance_timeout=45
		if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ] && [ -n "${DUAL_RECOVERY_VM_MAINTENANCE_TIMEOUT_S:-}" ]; then
			maintenance_timeout=$DUAL_RECOVERY_VM_MAINTENANCE_TIMEOUT_S
			case "$maintenance_timeout" in ''|*[!0-9]*) fail vm_maintenance_timeout_invalid;; esac
			[ "$maintenance_timeout" -ge 1 ] && [ "$maintenance_timeout" -le 5 ] || fail vm_maintenance_timeout_invalid
		fi
		deadline=$(( $(uptime_s) + maintenance_timeout ))
		while [ "$(uptime_s)" -lt "$deadline" ]; do
			route_table; route_allowlist
			if primary_route && ! standby_route && selected_primary && primary_probe; then break; fi
			sleep 2
		done
		route_table; route_allowlist
		primary_route && ! standby_route && selected_primary && primary_probe || fail maintenance_primary_unverified
		standby_management || fail standby_management_missing
		set_stage maintenance_verified; vm_fault maintenance_verified
	fi
	if [ "$(stage)" = maintenance_verified ]; then
		route_table; route_allowlist
		primary_route && ! standby_route && selected_primary || fail primary_route_changed_before_stop
		standby_management || fail standby_management_missing
		if [ ! -f "$state/candidate.stop.owner" ]; then
			if candidate_process; then
				identity=$(candidate_identity)
				printf '%s %s\n' "$identity" "$boot" > "$state/candidate.stop.owner.next"
				mv "$state/candidate.stop.owner.next" "$state/candidate.stop.owner" || fail stop_owner_write_failed
				bounded_init stop || fail candidate_stop_failed
			else
				fail candidate_missing_before_stop_receipt
			fi
		fi
		stop_settled
		set_stage candidate_stopped; vm_fault candidate_stopped
		rm -f "$state/candidate.stop.owner"
	fi
	if [ "$(stage)" = candidate_stopped ]; then
		[ ! -f "$state/candidate.stop.owner" ] || { stop_settled; rm -f "$state/candidate.stop.owner"; }
		standby_management || fail standby_management_missing
		current=$(hash "$binary") || fail binary_unreadable
		[ "$current" = "$new_sha" ] || [ "$current" = "$old_sha" ] || fail foreign_binary
		# Re-run the idempotent rescue even when the binary is already old: a
		# crash can occur between binary, UCI, and init-file restoration.
		DUAL_RESCUE_TEST_ROOT="$test_root" DUAL_RESCUE_VM_TEST="${DUAL_RECOVERY_VM_TEST:-}" sh "$boot_rescue" boot || fail old_service_restore_failed
		[ "$(hash "$binary")" = "$old_sha" ] || fail old_binary_readback_failed
		set_stage old_binary_restored; vm_fault old_binary_restored
	fi
	if [ "$(stage)" = old_binary_restored ]; then
		standby_management || fail standby_management_missing
		if ! old_process; then bounded_init start || fail old_start_failed; fi
		old_process || fail old_process_unverified
		set_stage old_started; vm_fault old_started
	fi
	if [ "$(stage)" = old_started ]; then
		old_process || fail old_process_unverified
		route_table; route_allowlist
		primary_route && ! standby_route && selected_primary && primary_probe || fail old_primary_management_unverified
		standby_management || fail standby_management_missing
		set_stage restored_pending_external; vm_fault restored_pending_external
	fi
	if [ "$(stage)" = restored_pending_external ]; then
		echo dual_sameboot_result=old_agent_restored_pending_external_verification
	else
		fail stage_invalid
	fi
}
recover() {
	[ -d "$state" ] && [ ! -L "$state" ] || fail not_armed
	exec 8>"$state/recover.lock"
	flock -x -n 8 || fail recover_in_progress
	# Exec gives the worker and every child a visible, unique environment tag.
	# They also inherit FD8. If this worker is SIGKILLed, an orphaned mutator
	# keeps the lock until the independent watcher drains its exact identity.
	txid=$(hexdump -n 16 -e '16/1 "%02x"' /dev/urandom) || fail txid_generation_failed
	[ "${#txid}" = 32 ] && printf '%s\n' "$txid" | grep -Eq '^[0-9a-f]{32}$' || fail txid_invalid
	start=$(awk '{print $22}' "/proc/$$/stat") || fail worker_identity_unreadable
	case "$start" in ''|*[!0-9]*) fail worker_identity_invalid;; esac
	printf '%s %s %s %s\n' "$$" "$start" "$boot" "$txid" > "$state/recover.owner.next"
	mv "$state/recover.owner.next" "$state/recover.owner" || fail owner_write_failed
	export DUAL_RECOVERY_TXID=$txid
	exec sh "$0" worker
}
worker() {
	[ -n "${DUAL_RECOVERY_TXID:-}" ] || fail worker_tag_missing
	read -r owner_pid owner_start owner_boot owner_txid < "$state/recover.owner" || fail worker_receipt_unreadable
	[ "$owner_pid" = "$$" ] && [ "$owner_boot" = "$boot" ] && [ "$owner_txid" = "$DUAL_RECOVERY_TXID" ] &&
	[ "$(awk '{print $22}' "/proc/$$/stat" 2>/dev/null)" = "$owner_start" ] &&
	[ "$(readlink "/proc/$$/fd/8" 2>/dev/null)" = "$state/recover.lock" ] || fail worker_identity_mismatch
	recover_locked
}
reap_orphans() {
	[ -d "$state" ] && [ ! -L "$state" ] || fail not_armed
	exec 8>"$state/recover.lock"
	if flock -x -n 8; then return 0; fi
	[ -f "$state/recover.owner" ] && [ ! -L "$state/recover.owner" ] || fail orphan_owner_missing
	read -r owner_pid owner_start owner_boot owner_txid < "$state/recover.owner" || fail orphan_owner_unreadable
	[ "$owner_boot" = "$boot" ] && [ "${#owner_txid}" = 32 ] && printf '%s\n' "$owner_txid" | grep -Eq '^[0-9a-f]{32}$' || fail orphan_owner_invalid
	case "$owner_pid:$owner_start" in *[!0-9:]*|:*|*:) fail orphan_identity_invalid;; esac
	if [ "$(awk '{print $22}' "/proc/$owner_pid/stat" 2>/dev/null)" = "$owner_start" ]; then fail recover_owner_alive; fi
	# Scan only exact tagged holders of this FD, never all children of init.
	# Each holder is rechecked immediately before signalling. A foreign or
	# unreadable holder keeps the flock and leaves recovery quarantined.
	i=0
	while [ "$i" -lt 30 ]; do
		for proc in /proc/[0-9]*; do
			pid=${proc#/proc/}
			[ "$(readlink "$proc/fd/8" 2>/dev/null)" = "$state/recover.lock" ] || continue
			tr '\000' '\n' < "$proc/environ" 2>/dev/null | grep -Fqx "DUAL_RECOVERY_TXID=$owner_txid" || continue
			child_start=$(awk '{print $22}' "$proc/stat" 2>/dev/null) || continue
			[ "$(awk '{print $22}' "$proc/stat" 2>/dev/null)" = "$child_start" ] &&
			[ "$(readlink "$proc/fd/8" 2>/dev/null)" = "$state/recover.lock" ] || continue
			kill -TERM "$pid" 2>/dev/null || :
		done
		sleep 1
		if flock -x -n 8; then return 0; fi
		i=$((i+1))
		[ "$i" -lt 3 ] && continue
		for proc in /proc/[0-9]*; do
			pid=${proc#/proc/}
			[ "$(readlink "$proc/fd/8" 2>/dev/null)" = "$state/recover.lock" ] || continue
			tr '\000' '\n' < "$proc/environ" 2>/dev/null | grep -Fqx "DUAL_RECOVERY_TXID=$owner_txid" || continue
			child_start=$(awk '{print $22}' "$proc/stat" 2>/dev/null) || continue
			[ "$(awk '{print $22}' "$proc/stat" 2>/dev/null)" = "$child_start" ] &&
			[ "$(readlink "$proc/fd/8" 2>/dev/null)" = "$state/recover.lock" ] || continue
			kill -KILL "$pid" 2>/dev/null || :
		done
	done
	fail orphan_lock_quarantined
}
watch_recover() (
	sh "$0" recover & child=$!
	start=$(awk '{print $22}' "/proc/$child/stat" 2>/dev/null) || start=
	case "$start" in ''|*[!0-9]*) kill -KILL "$child" 2>/dev/null || :; wait "$child" 2>/dev/null || :; exit 1;; esac
	(
		# Per-stage waits are bounded (45s maintenance, 25s stop/start), but
		# allow the complete normal sequence before terminating a stuck actor.
		sleep 180 & sleeper=$!
		trap 'kill "$sleeper" 2>/dev/null || :; exit 0' TERM
		wait "$sleeper" 2>/dev/null || exit 0
		if [ -r "/proc/$child/stat" ] && [ "$(awk '{print $22}' "/proc/$child/stat")" = "$start" ]; then
			kill -TERM "$child" 2>/dev/null || :; sleep 2
			if [ -r "/proc/$child/stat" ] && [ "$(awk '{print $22}' "/proc/$child/stat")" = "$start" ]; then kill -KILL "$child" 2>/dev/null || :; fi
		fi
	) & timer=$!
	if wait "$child"; then rc=0; else rc=$?; fi
	kill "$timer" 2>/dev/null || :; wait "$timer" 2>/dev/null || :
	[ "$rc" = 0 ] || sh "$0" reap >> "$state/watch.log" 2>&1 || :
	exit "$rc"
)
case "$action" in
arm)
	[ "$(id -u)" = 0 ] || fail root_required
	[ -f "$pending" ] || fail pending_missing
	[ ! -e "$state" ] || fail prior_state
	mkdir -m 0700 "$state" || fail state_create_failed
	trap 'rc=$?; [ "$rc" = 0 ] || { [ ! -f "$state/watch.log" ] || tail -n 8 "$state/watch.log" >&2; }; rm -rf "$state"' EXIT
	printf '%s\n' "$boot" > "$state/boot_id"
	check_pending
	candidate_process || fail candidate_not_running
	standby_management || fail standby_management_missing
	fault_clear
	route_table; route_allowlist
	primary_route && standby_route && selected_primary && primary_probe || fail initial_dual_route_unverified
	trial_seconds=180
	if [ "${DUAL_RECOVERY_VM_TEST:-}" = 1 ] && [ -n "${DUAL_RECOVERY_VM_DEADLINE_S:-}" ]; then
		trial_seconds=$DUAL_RECOVERY_VM_DEADLINE_S
		case "$trial_seconds" in ''|*[!0-9]*) fail vm_deadline_invalid;; esac
		[ "$trial_seconds" -ge 1 ] && [ "$trial_seconds" -le 10 ] || fail vm_deadline_invalid
	fi
	printf '%s\n' "$(( $(uptime_s) + trial_seconds ))" > "$state/deadline"
	printf 'new\n' > "$state/stage"
	case "$0" in /*) :;; *) fail absolute_path_required;; esac
	# These T2 images have neither setsid nor nohup. The child ignores SSH
	# hangup before exec and owns no terminal or SSH stdio descriptors.
	( trap '' HUP; exec sh "$0" watch > "$state/watch.log" 2>&1 </dev/null ) & watcher=$!
	i=0; while [ ! -f "$state/ready" ] && [ "$i" -lt 20 ]; do sleep 0.1; i=$((i+1)); done
	[ -f "$state/ready" ] || fail watcher_not_ready
	read -r ready_pid ready_start ready_boot < "$state/ready" || fail watcher_identity_unreadable
	[ "$ready_pid" = "$watcher" ] && [ "$ready_boot" = "$boot" ] &&
	[ "$(awk '{print $22}' "/proc/$watcher/stat" 2>/dev/null)" = "$ready_start" ] &&
	kill -0 "$watcher" 2>/dev/null || fail watcher_not_ready
	trap - EXIT
	echo dual_sameboot_armed=yes
	;;
watch)
	[ -d "$state" ] || fail not_armed
	[ "$(cat "$state/boot_id")" = "$boot" ] || fail boot_changed
	printf '%s %s %s\n' "$$" "$(awk '{print $22}' /proc/$$/stat)" "$boot" > "$state/ready"
	trap 'rm -f "$state/ready"' EXIT
	trap '' HUP
	trap 'exit 1' INT TERM
	while [ "$(uptime_s)" -lt "$(cat "$state/deadline")" ]; do
		[ -f "$pending" ] || exit 0
		[ "$(stage)" = restored_pending_external ] && exit 0
		if ! (check_pending); then
			echo dual_sameboot_warning=pending_read_retry >> "$state/watch.log"
			sleep 3
			continue
		fi
		case "$(stage)" in
		new|maintenance_written)
			if ! candidate_process; then
				# An early crash must not wait for the trial deadline. Procd may
				# already be respawning; an exact candidate readback is required.
				bounded_init start >> "$state/watch.log" 2>&1 || :
				candidate_process || echo dual_sameboot_warning=candidate_restart_pending >> "$state/watch.log"
			fi
			;;
		maintenance_verified)
			candidate_process || watch_recover >> "$state/watch.log" 2>&1 || :
			;;
		candidate_stopped|old_binary_restored|old_started)
			watch_recover >> "$state/watch.log" 2>&1 || :
			;;
		esac
		sleep 3
	done
	while [ -f "$pending" ]; do
		[ "$(stage)" = restored_pending_external ] && exit 0
		watch_recover >> "$state/watch.log" 2>&1 || :
		sleep 5
	done
	;;
recover) recover;;
worker) worker;;
reap) reap_orphans;;
status) echo "stage=$(stage)"; echo "watcher=$([ -f "$state/ready" ] && echo ready || echo absent)";;
*) fail usage_arm_watch_recover_reap_status;;
esac
