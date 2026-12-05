#!/bin/sh
# Procd-supervised, exact .51 6 GHz primary peer-probe loss. The existing primary
# service owns metric 100 withdrawal/re-add. No route, bridge, radio or power writes.
set -eu
set +x
umask 077

action=${1:-status}
state=/tmp/run/wmesh-third-primary-probe-loss-v6
stage=/tmp/wmesh-third-primary-probe-loss-v6
watch_init=$stage/wmesh-third-primary-probe-watch-v6
watch_service=wmesh-third-primary-probe-watch-v6
route=/tmp/run/wmesh-third-5g-route
guard=/tmp/run/wmesh-third-5g-uplink-guard
assoc=/tmp/run/wmesh-third-5g-assoc-persistent
primary_init=/etc/init.d/wmesh-wifi-primary
primary_helper=/usr/libexec/wmesh-wifi-primary
primary_init_sha=d322cef7cdd4c292f06b23d692b461390f92ec828991c0950f44e7ebaa3e0ff3
primary_helper_sha=a04340e2841a5b0f532f883a2d66a58eccdbfb89e38a0271b6672dd8dc1b5d3a
tag=wmesh-third-primary-probe-loss-v6
boot=$(cat /proc/sys/kernel/random/boot_id)
rule="-o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request -m comment --comment $tag -j DROP"
fail() { echo "probe_loss_error=$1" >&2; exit 1; }
number() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
uptime_s() {
	u=$(awk '{split($1,a,"."); print a[1]}' /proc/uptime) || fail uptime_unreadable
	number "$u" || fail uptime_invalid
	echo "$u"
}
arm_deadline() { echo "$(( $(uptime_s) + 90 ))"; }
decision_lock() {
	exec 8> "$state/decision.lock" || return 1
	lock_tries=0
	while ! flock -n 8; do
		[ "$lock_tries" -lt 2 ] || { exec 8>&-; return 1; }
		sleep 1
		lock_tries=$((lock_tries + 1))
	done
}
decision_unlock() {
	flock -u 8 && exec 8>&-
}
inject_decision() {
	decision_lock || fail decision_lock_unavailable
	[ ! -f "$state/arm.expired" ] && [ ! -f "$state/stop.request" ] &&
	[ "$(uptime_s)" -lt "$(cat "$state/arm.deadline")" ] || { decision_unlock || :; fail arm_expired_before_insert; }
	: > "$state/insert.intent" || { decision_unlock || :; fail insert_intent_unwritable; }
	decision_unlock || fail decision_unlock_failed
}
request_stop() {
	decision_lock || fail decision_lock_unavailable
	: > "$state/stop.request" || { decision_unlock || :; fail stop_request_unwritable; }
	if [ -f "$state/insert.intent" ]; then stop_phase=pending_insert_cleanup; else stop_phase=no_insert; fi
	decision_unlock || fail decision_unlock_failed
}
proc_start() { awk '{print $22}' "/proc/$1/stat" 2>/dev/null || :; }
same_proc() {
	number "$1" && number "$2" && [ "$(proc_start "$1")" = "$2" ] &&
	case "$(awk '{print $3}' "/proc/$1/stat" 2>/dev/null || :)" in Z|X|'') return 1;; *) :;; esac &&
	kill -0 "$1" 2>/dev/null
}
owned() {
	[ -d "$state" ] && [ ! -L "$state" ] &&
	[ "$(stat -c '%u:%a' "$state")" = 0:700 ] &&
	[ -f "$state/boot" ] && [ ! -L "$state/boot" ] &&
	[ "$(cat "$state/boot")" = "$boot" ] || fail owner_or_boot_changed
}
line_snapshot() {
	snapshot=$(iptables -w 2 -S OUTPUT) || return 2
	printf '%s\n' "$snapshot" | grep -F -- "$tag" || :
}
rule_state() {
	lines=$(line_snapshot) || return 2
	if [ -z "$lines" ]; then
		# A successful full OUTPUT snapshot proves the unique tag absent. Do
		# not infer absence from -C rc1, which can also mean a lock error.
		echo absent; return 0
	fi
	[ "$(printf '%s\n' "$lines" | wc -l | tr -d ' ')" = 1 ] || return 3
	if iptables -w 2 -C OUTPUT $rule >/dev/null 2>&1; then echo present; return 0; else rc=$?; fi
	return 3
}
selected_primary() {
	selected=$(ip -4 route get 1.1.1.1) || return 1
	printf '%s\n' "$selected" | grep -Fq 'dev wmbhsta0'
}
metric300() {
	defaults=$(ip -4 route show default) || return 2
	printf '%s\n' "$defaults" | grep -Eq '^default via 10\.99\.99\.1 dev wmbhsta1 metric 300([[:space:]]|$)'
}
metric100() {
	defaults=$(ip -4 route show default) || return 2
	printf '%s\n' "$defaults" | grep -Eq '^default via 10\.98\.99\.1 dev wmbhsta0 metric 100([[:space:]]|$)'
}
defaults_known() {
	defaults=$(ip -4 route show default) || return 2
	printf '%s\n' "$defaults" | sed 's/[[:space:]]*$//' | while IFS= read -r line; do
		case "$line" in
			'default via 10.98.99.1 dev wmbhsta0 metric 100'|\
			'default via 10.99.99.1 dev wmbhsta1 metric 300'|\
			'default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500') :;;
			*) exit 1;;
		esac
	done
}
hash_is() {
	[ -f "$1" ] && [ ! -L "$1" ] && [ "$(stat -c '%u:%a' "$1")" = 0:755 ] || return 1
	full=$(sha256sum "$1") || return 1
	[ "${full%% *}" = "$2" ]
}
primary_owner() {
	hash_is "$primary_init" "$primary_init_sha" &&
	hash_is "$primary_helper" "$primary_helper_sha" || return 1
	service_json=$(ubus call service list '{"name":"wmesh-wifi-primary"}') || return 1
	running=$(jsonfilter -s "$service_json" -e '@["wmesh-wifi-primary"].instances.instance1.running') || return 1
	command=$(jsonfilter -s "$service_json" -e '@["wmesh-wifi-primary"].instances.instance1.command[0]') || return 1
	primary_pid=$(jsonfilter -s "$service_json" -e '@["wmesh-wifi-primary"].instances.instance1.pid') || return 1
	[ "$running" = true ] && [ "$command" = "$primary_helper" ] && number "$primary_pid" &&
	[ -r "/proc/$primary_pid/cmdline" ] &&
	tr '\000' '\n' < "/proc/$primary_pid/cmdline" | grep -Fxq "$primary_helper" &&
	same_proc "$primary_pid" "$(proc_start "$primary_pid")"
}
same_primary_owner() {
	primary_owner || return 1
	read -r pinned_pid pinned_start < "$state/primary.owner" || return 1
	[ "$primary_pid" = "$pinned_pid" ] && [ "$(proc_start "$primary_pid")" = "$pinned_start" ]
}
drop_packets() {
	listing=$(iptables -w 2 -v -x -L OUTPUT -n) || return 2
	packets=$(printf '%s\n' "$listing" | awk -v tag="$tag" 'index($0, tag) { count++; value=$1 } END { if (count == 1) print value; else exit 1 }') || return 2
	number "$packets" || return 2
	echo "$packets"
}
standby_owner() {
	[ -f "$route/owned.route" ] && [ -f "$route/owned.addr" ] &&
	[ -f "$guard/owned" ] && [ -f "$assoc/active" ] &&
	[ "$(cat "$route/ifindex")" = "$(cat /sys/class/net/wmbhsta1/ifindex)" ] &&
	[ "$(cat "$assoc/owner")" = "$(cat /sys/class/net/wmbhsta1/ifindex)" ] &&
	[ ! -e /sys/class/net/wmbhsta1/master ] &&
	[ ! -e /sys/class/net/wmbhsta0/master ] &&
	[ ! -e /sys/class/net/eth5/master ] &&
	[ "$(wpa_cli -i wmbhsta1 status 2>/dev/null | sed -n 's/^wpa_state=//p')" = COMPLETED ] &&
	[ "$(wpa_cli -i wmbhsta1 status 2>/dev/null | sed -n 's/^bssid=//p' | tr 'A-F' 'a-f')" = 06:03:7f:12:37:37 ] &&
	sh /usr/libexec/wmesh-third-5g-uplink-guard verify >/dev/null 2>&1
}
overlap_absent() {
	lines=$(iptables -w 2 -S OUTPUT) || return 2
	printf '%s\n' "$lines" | grep -Fq -- "$tag" && return 1
	printf '%s\n' "$lines" | grep -Fq -- 'wmesh-third-primary-probe-loss-v2' && return 1
	printf '%s\n' "$lines" | grep -Fq -- 'wmesh-third-primary-probe-loss-v3' && return 1
	printf '%s\n' "$lines" | grep -Fq -- 'wmesh-third-primary-probe-loss-v4' && return 1
	printf '%s\n' "$lines" | grep -Fq -- 'wmesh-third-primary-probe-loss-v5' && return 1
	# A preexisting exact or broader OUTPUT drop would invalidate attribution.
	printf '%s\n' "$lines" | grep -Eq -- '^-A OUTPUT .*-(o|s|d) (wmbhsta0|10\.98\.99\.(1|2)(/32)?) .* -j (DROP|REJECT)' && return 1
	return 0
}
legacy_watch_absent() {
	legacy_service=$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch"}') || return 1
	v3_service=$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v3"}') || return 1
	v4_service=$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v4"}') || return 1
	v5_service=$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v5"}') || return 1
	[ "$legacy_service" = '{}' ] && [ "$v3_service" = '{}' ] && [ "$v4_service" = '{}' ] && [ "$v5_service" = '{}' ]
}
watch_services_absent() {
	legacy_watch_absent || return 1
	v6_service=$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v6"}') || return 1
	[ "$v6_service" = '{}' ]
}
preflight() {
	command -v flock >/dev/null 2>&1 || fail flock_unavailable
	[ ! -e "$state" ] && [ ! -L "$state" ] || fail preexisting_injection
	watch_services_absent || fail overlapping_watch_service
	primary_owner || fail primary_owner_changed
	standby_owner || fail standby_not_owned_or_bridge
	defaults_known && metric100 && metric300 || fail defaults_unknown_or_missing
	selected_primary || fail primary_not_selected
	[ "$(rule_state)" = absent ] && overlap_absent || fail preexisting_or_overlapping_rule
	ping -c 1 -W 1 -I 10.98.99.2 10.98.99.1 >/dev/null 2>&1 || fail primary_peer_unreachable
	ping -c 1 -W 1 -I wmbhsta1 10.99.99.1 >/dev/null 2>&1 || fail standby_peer_unreachable
	ping -c 1 -W 1 -I wmbhsta1 1.1.1.1 >/dev/null 2>&1 || fail standby_upstream_unreachable
}

watch_snapshot() { ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v6"}'; }
watch_registered() {
	watch_json=$(watch_snapshot) || return 1
	run=$(jsonfilter -s "$watch_json" -e '@["wmesh-third-primary-probe-watch-v6"].instances.instance1.running') || return 1
	cmd0=$(jsonfilter -s "$watch_json" -e '@["wmesh-third-primary-probe-watch-v6"].instances.instance1.command[0]') || return 1
	cmd1=$(jsonfilter -s "$watch_json" -e '@["wmesh-third-primary-probe-watch-v6"].instances.instance1.command[1]') || return 1
	cmd2=$(jsonfilter -s "$watch_json" -e '@["wmesh-third-primary-probe-watch-v6"].instances.instance1.command[2]') || return 1
	wpid=$(jsonfilter -s "$watch_json" -e '@["wmesh-third-primary-probe-watch-v6"].instances.instance1.pid') || return 1
	[ "$run" = true ] && [ "$cmd0" = /bin/sh ] && [ "$cmd1" = "$stage/trial.sh" ] && [ "$cmd2" = watch ] && number "$wpid" || return 1
	read -r ready_boot ready_pid ready_start < "$state/watch.ready" || return 1
	[ "$ready_boot" = "$boot" ] && [ "$ready_pid" = "$wpid" ] && same_proc "$wpid" "$ready_start"
}
child_identity() {
	[ -f "$1" ] && [ ! -L "$1" ] || return 1
	read -r child_pid child_start < "$1" || return 1
	number "$child_pid" && number "$child_start"
}
drain_child() {
	intent=$1; receipt=$2
	[ -f "$intent" ] || return 0
	child_identity "$receipt" || return 1
	if same_proc "$child_pid" "$child_start"; then
		kill -TERM "$child_pid" 2>/dev/null || :
		sleep 1
		if same_proc "$child_pid" "$child_start"; then kill -KILL "$child_pid" 2>/dev/null || :; fi
		sleep 1
	fi
	! same_proc "$child_pid" "$child_start"
}
spawn_xtables() {
	kind=$1; shift
	: > "$state/$kind.intent"
	# Child-owned PID/starttime is written before exec. A killed parent cannot
	# leave an untracked late insert/delete that a new procd watcher would miss.
	sh -c 'p=$$; s=$(awk "{print \$22}" "/proc/$p/stat") || exit 1; printf "%s %s\n" "$p" "$s" > "$1" || exit 1; shift; exec iptables -w 2 "$@"' _ "$state/$kind.pid" "$@" &
	spawned=$!
	i=0
	while [ "$i" -lt 3 ] && kill -0 "$spawned" 2>/dev/null; do
		case "$(awk '{print $3}' "/proc/$spawned/stat" 2>/dev/null || :)" in Z|X|'') break;; esac
		sleep 1; i=$((i+1))
	done
	if kill -0 "$spawned" 2>/dev/null; then
		child_identity "$state/$kind.pid" && [ "$child_pid" = "$spawned" ] && drain_child "$state/$kind.intent" "$state/$kind.pid" || :
		return 1
	fi
	wait "$spawned" || return 1
	child_identity "$state/$kind.pid" && [ "$child_pid" = "$spawned" ]
}
cleanup_step() {
	owned
	# If an insert was interrupted before its receipt, quarantine and keep
	# procd's watcher alive. Never infer absence from one early route snapshot.
	drain_child "$state/insert.intent" "$state/insert.pid" || return 1
	if [ -f "$state/delete.intent" ]; then
		drain_child "$state/delete.intent" "$state/delete.pid" || return 1
	fi
	current=$(rule_state) || return 1
	case "$current" in
		absent)
			: > "$state/stopped"
			rm -f "$state/active"
			return 0;;
		present)
			if [ -f "$state/delete.intent" ]; then
				# Prior exact child has exited, but the rule remains. Retry a new
				# exact deletion only after its process is drained.
				rm -f "$state/delete.pid" "$state/delete.intent"
			fi
			spawn_xtables delete -D OUTPUT $rule || return 1
			[ "$(rule_state)" = absent ] || return 1
			: > "$state/stopped"
			rm -f "$state/active"
			return 0;;
		*) return 1;;
	esac
}
restored_now() {
	defaults_known && metric100 && metric300 && selected_primary &&
	ping -c 1 -W 1 -I 10.98.99.2 10.98.99.1 >/dev/null 2>&1
}
drain_inject_owner() {
	[ -d "$state/inject.lock" ] || return 0
	[ -f "$state/inject.owner" ] && [ ! -L "$state/inject.owner" ] || return 1
	read -r inject_pid inject_start < "$state/inject.owner" || return 1
	number "$inject_pid" && number "$inject_start" || return 1
	if same_proc "$inject_pid" "$inject_start"; then
		kill -TERM "$inject_pid" 2>/dev/null || :
		sleep 1
		if same_proc "$inject_pid" "$inject_start"; then kill -KILL "$inject_pid" 2>/dev/null || :; fi
		sleep 1
	fi
	! same_proc "$inject_pid" "$inject_start"
}
cleanup_without_insert() {
	owned
	[ -f "$state/arm.expired" ] || return 1
	drain_inject_owner || return 1
	# The insert intent precedes every child. Never certify no-insert while
	# a parent or late child can still create the firewall rule.
	[ ! -f "$state/insert.intent" ] || return 1
	[ "$(rule_state)" = absent ] && restored_now || return 1
	: > "$state/stopped"
	: > "$state/restored"
	: > "$state/no.insert"
	rm -f "$state/quarantined"
}
terminal_watch() {
	# The service stays registered until explicit disarm, preventing replay.
	while :; do sleep 5; done
}
watch_loop() {
	owned
	printf '%s %s %s\n' "$boot" "$$" "$(proc_start $$)" > "$state/watch.ready"
	# No firewall mutation is possible before inject.intent exists. An arm
	# abandoned by SSH expires without changing routes or firewall rules.
	arm_limit=$(cat "$state/arm.deadline") || fail arm_deadline_unreadable
	while [ ! -f "$state/insert.intent" ]; do
		if [ -f "$state/stop.request" ] || [ "$(uptime_s)" -ge "$arm_limit" ]; then
			if ! decision_lock; then : > "$state/quarantined"; sleep 1; continue; fi
			if [ -f "$state/insert.intent" ]; then decision_unlock || fail decision_unlock_failed; break; fi
			: > "$state/arm.expired"
			decision_unlock || fail decision_unlock_failed
			while [ ! -f "$state/insert.intent" ]; do
				if cleanup_without_insert; then terminal_watch; fi
				: > "$state/quarantined"
				sleep 1
			done
			break
		fi
		sleep 1
	done
	deadline=$(cat "$state/deadline") || fail inject_deadline_unreadable
	number "$deadline" || fail inject_deadline_invalid
	while [ "$(uptime_s)" -lt "$deadline" ] && [ ! -f "$state/stop.request" ]; do sleep 1; done
	while ! cleanup_step; do
		: > "$state/quarantined"
		sleep 1
	done
	# The route owner itself must republish metric 100 after two good probes.
	# Do not add or replace routes from this trial.
	while ! restored_now; do
		[ "$(uptime_s)" -le "$((deadline + 8))" ] || : > "$state/recovery.late"
		sleep 1
	done
	: > "$state/restored"
	rm -f "$state/quarantined"
	# Stay resident until explicit disarm so a procd restart never replays
	# the injection. The receipt remains for review.
	terminal_watch
}

case "$action" in
preflight) preflight; echo primary_probe_loss=preflight_ok;;
arm)
	[ "$0" = "$stage/trial.sh" ] || fail staged_path_changed
	[ -d "$stage" ] && [ ! -L "$stage" ] && [ "$(stat -c '%u:%a' "$stage")" = 0:700 ] || fail stage_directory_untrusted
	[ -f "$0" ] && [ ! -L "$0" ] && [ "$(stat -c '%u:%a' "$0")" = 0:755 ] || fail staged_script_untrusted
	[ -f "$watch_init" ] && [ ! -L "$watch_init" ] && [ "$(stat -c '%u:%a' "$watch_init")" = 0:755 ] || fail watcher_init_untrusted
	preflight
	mkdir -m 0700 "$state" || fail state_create_failed
	printf '%s\n' "$boot" > "$state/boot"
	printf '%s %s\n' "$primary_pid" "$(proc_start "$primary_pid")" > "$state/primary.owner"
	printf '%s\n' "$(arm_deadline)" > "$state/arm.deadline"
	"$watch_init" start || fail watcher_service_start_failed
	i=0
	while [ "$i" -lt 5 ]; do watch_registered && break; sleep 1; i=$((i+1)); done
	[ "$i" -lt 5 ] || fail watcher_not_registered
	echo primary_probe_loss=armed
	;;
inject)
	owned
	legacy_watch_absent || fail legacy_watch_service_present
	mkdir "$state/inject.lock" 2>/dev/null || fail concurrent_or_prior_inject
	printf '%s %s\n' "$$" "$(proc_start $$)" > "$state/inject.owner" || fail inject_owner_unwritable
	[ ! -f "$state/insert.intent" ] && [ ! -f "$state/arm.expired" ] &&
	[ ! -f "$state/stop.request" ] || fail already_started_or_expired
	[ "$(uptime_s)" -lt "$(cat "$state/arm.deadline")" ] || fail arm_expired
	watch_registered && legacy_watch_absent && same_primary_owner && standby_owner && defaults_known && metric100 && metric300 && selected_primary || fail owner_or_watcher_changed
	[ "$(rule_state)" = absent ] && overlap_absent || fail rule_changed
	printf '%s\n' "$(( $(uptime_s) + 12 ))" > "$state/deadline"
	printf '%s %s\n' "$$" "$(proc_start $$)" > "$state/start.pid"
	inject_decision
	spawn_xtables insert -I OUTPUT 1 $rule || fail insert_failed_or_unresolved
	[ "$(rule_state)" = present ] && watch_registered || fail insert_not_owned_or_watch_lost
	: > "$state/active"
	: > "$state/start.done"
	echo primary_probe_loss=injected
	;;
watch) watch_loop;;
stop)
	owned
	request_stop
	echo "primary_probe_loss=stop_requested_$stop_phase"
	;;
loss)
	owned
	[ -f "$state/active" ] && same_primary_owner && standby_owner && defaults_known && metric300 || fail loss_owner_or_standby_changed
	[ "$(rule_state)" = present ] || fail loss_rule_missing
	packets=$(drop_packets) || fail drop_counter_unreadable
	[ "$packets" -ge 2 ] || fail fewer_than_two_dropped_probes
	if metric100; then fail metric100_still_installed; else rc=$?; fi
	[ "$rc" -eq 1 ] || fail default_read_failed
	selected=$(ip -4 route get 1.1.1.1) || fail selected_route_unreadable
	printf '%s\n' "$selected" | grep -Fq 'via 10.99.99.1 dev wmbhsta1 src 10.99.99.2' || fail standby_not_selected
	echo primary_probe_loss=metric100_withdrawn_metric300_selected
	;;
verify)
	owned
	[ -f "$state/start.done" ] && [ ! -f "$state/no.insert" ] &&
	[ -f "$state/stopped" ] && [ -f "$state/restored" ] &&
	[ ! -f "$state/recovery.late" ] && [ ! -f "$state/quarantined" ] && [ ! -f "$state/active" ] &&
	[ "$(rule_state)" = absent ] && restored_now || fail cleanup_or_route_unverified
	echo primary_probe_loss=rule_absent_primary_restored
	;;
verify_idle)
	owned
	[ -f "$state/no.insert" ] && [ -f "$state/arm.expired" ] &&
	[ -f "$state/stopped" ] && [ -f "$state/restored" ] &&
	[ ! -f "$state/insert.intent" ] && [ ! -f "$state/quarantined" ] &&
	[ ! -f "$state/active" ] && [ "$(rule_state)" = absent ] &&
	restored_now || fail idle_cleanup_unverified
	echo primary_probe_loss=arm_expired_without_insert_clean
	;;
disarm)
	owned
	[ -f "$state/stopped" ] && [ -f "$state/restored" ] &&
	[ ! -f "$state/quarantined" ] && [ "$(rule_state)" = absent ] &&
	restored_now || fail unsafe_to_disarm
	watch_registered || fail watcher_not_owned
	read -r disarm_boot disarm_pid disarm_start < "$state/watch.ready" || fail watcher_receipt_unreadable
	"$watch_init" stop || fail watcher_service_stop_failed
	i=0
	while [ "$i" -lt 15 ]; do
		[ "$(watch_snapshot)" = '{}' ] && ! same_proc "$disarm_pid" "$disarm_start" && break
		sleep 1; i=$((i+1))
	done
	if [ "$i" -ge 15 ] || [ "$(watch_snapshot)" != '{}' ] || same_proc "$disarm_pid" "$disarm_start"; then
		printf 'disarm_unresolved service=%s pid=%s expected_start=%s observed_start=%s observed_state=%s\n' \
			"$(watch_snapshot 2>/dev/null || echo unreadable)" "$disarm_pid" "$disarm_start" \
			"$(proc_start "$disarm_pid")" \
			"$(awk '{print $3}' "/proc/$disarm_pid/stat" 2>/dev/null || echo absent)" >&2
		fail watcher_service_or_process_still_alive
	fi
	echo primary_probe_loss=disarmed
	;;
status)
	owned
	echo "watch_owned=$(watch_registered && echo yes || echo no)"
	echo "rule=$(rule_state || echo unknown)"
	echo "deadline=$(cat "$state/deadline" 2>/dev/null || :)"
	echo "stopped=$([ -f "$state/stopped" ] && echo yes || echo no)"
	echo "restored=$([ -f "$state/restored" ] && echo yes || echo no)"
	echo "quarantined=$([ -f "$state/quarantined" ] && echo yes || echo no)"
	echo "recovery_late=$([ -f "$state/recovery.late" ] && echo yes || echo no)"
	echo "arm_expired=$([ -f "$state/arm.expired" ] && echo yes || echo no)"
	echo "no_insert=$([ -f "$state/no.insert" ] && echo yes || echo no)"
	;;
*) fail usage_preflight_arm_inject_watch_stop_loss_verify_verify_idle_disarm_status;;
esac
