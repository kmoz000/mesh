#!/bin/sh
# Disposable OpenWrt VM only. Runs the unchanged v6 watcher under real procd,
# with ip, ping and iptables confined to mocks. Never run on a T2.
# In a disposable virtio/QEMU OpenWrt VM, create a root-owned mode-0600
# /tmp/wmesh-disposable-vm-authorized containing exactly
# I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY, then pass actor and init paths.
set -eu
actor_source=${1:?pass v6 actor source path}
init_source=${2:?pass v6 watcher init source path}
sentinel=/tmp/wmesh-disposable-vm-authorized
if [ "$(id -u)" != 0 ] || ! grep -qi openwrt /etc/os-release ||
   [ ! -f "$sentinel" ] || [ -L "$sentinel" ] ||
   [ "$(stat -c '%u:%a' "$sentinel" 2>/dev/null)" != 0:600 ] ||
   [ "$(cat "$sentinel")" != I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ]; then
	echo disposable_openwrt_vm_sentinel_required >&2; exit 1
fi
# A marker alone is insufficient: require QEMU model and virtio, and reject
# every known T2 backhaul interface/driver signature even if misconfigured.
if [ -e /sys/class/net/wmbhsta0 ] || [ -e /sys/class/net/wmbhsta1 ] ||
   [ -e /sys/class/net/eth5 ] ||
   lsmod | grep -Eq '^(wifi_3_0|qca_ol)[[:space:]]' ||
   ! { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
       tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } ||
   ! ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1; then
	echo virtual_hardware_not_verified >&2; exit 1
fi
command -v ubus >/dev/null && command -v procd >/dev/null || { echo procd_missing >&2; exit 1; }
sleep 0.1 >/dev/null 2>&1 || { echo fractional_sleep_unsupported >&2; exit 1; }
stage=/tmp/wmesh-third-primary-probe-loss-v6
state=/tmp/run/wmesh-third-primary-probe-loss-v6
service=wmesh-third-primary-probe-watch-v6
init=$stage/$service
actor=$stage/trial.sh
[ -f "$actor_source" ] && [ -f "$init_source" ] || { echo source_missing >&2; exit 1; }
[ ! -e "$stage" ] && [ ! -e "$state" ] || { echo fixture_collision >&2; exit 1; }
[ "$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v6"}')" = '{}' ] || {
	echo service_collision >&2; exit 1;
}
mkdir -m 0700 "$stage"
mkdir -p "$stage/mock"
fixture=$stage/mock
receipt_live() {
	[ -f "$1" ] || return 1
	read -r receipt_pid receipt_start < "$1" || return 1
	case "$receipt_pid:$receipt_start" in *[!0-9:]*|:*|*:) return 1;; esac
	[ "$(awk '{print $22}' "/proc/$receipt_pid/stat" 2>/dev/null)" = "$receipt_start" ] || return 1
	case "$(awk '{print $3}' "/proc/$receipt_pid/stat" 2>/dev/null)" in Z|X|'') return 1;; esac
}
receipt_exited() {
	[ -f "$1" ] && [ ! -L "$1" ] || return 1
	read -r exited_pid exited_start exited_extra < "$1" || return 1
	case "$exited_pid" in ''|*[!0-9]*) return 1;; esac
	case "$exited_start" in ''|*[!0-9]*) return 1;; esac
	[ -z "${exited_extra:-}" ] || return 1
	[ ! -e "/proc/$exited_pid" ] && return 0
	[ -r "/proc/$exited_pid/stat" ] || return 1
	observed_start=$(awk '{print $22}' "/proc/$exited_pid/stat") || return 1
	observed_state=$(awk '{print $3}' "/proc/$exited_pid/stat") || return 1
	case "$observed_start" in ''|*[!0-9]*) return 1;; esac
	[ "$observed_start" != "$exited_start" ] && return 0
	case "$observed_state" in Z|X) return 0;; *) return 1;; esac
}
receipt_safe_or_absent() {
	[ ! -e "$1" ] && [ ! -L "$1" ] || receipt_exited "$1"
}
cleanup() {
	[ ! -e "$init" ] || "$init" stop >/dev/null 2>&1 || :
	settled=no
	j=0
	while [ "$j" -lt 100 ]; do
		if [ "$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v6"}' 2>/dev/null)" = '{}' ]; then
			settled=yes; break
		fi
		sleep 0.1; j=$((j+1))
	done
	if [ -f "$state/watch.ready" ]; then
		if read -r cleanup_boot cleanup_pid cleanup_start < "$state/watch.ready" &&
		   [ "$(awk '{print $22}' "/proc/$cleanup_pid/stat" 2>/dev/null)" = "$cleanup_start" ]; then settled=no; fi
	fi
	# The rule exists only in a mock file. Retain unexpected fixture state for
	# diagnosis instead of claiming a completed cleanup.
	if [ "$settled" != yes ] || ! receipt_safe_or_absent "$state/insert.pid" ||
	   ! receipt_safe_or_absent "$state/delete.pid" || [ -f "$fixture/rule-live" ] ||
	   [ -f "$state/quarantined" ]; then
		echo vm_fixture_quarantined_at="$stage" >&2
	else
		rm -rf "$stage" "$state"
	fi
}
trap cleanup EXIT
cp "$actor_source" "$actor"
[ "$(sha256sum "$actor_source" | awk '{print $1}')" = "$(sha256sum "$actor" | awk '{print $1}')" ] || exit 1
cat > "$fixture/ip" <<'MOCK'
#!/bin/sh
case "$*" in
'-4 route show default')
	echo 'default via 10.98.99.1 dev wmbhsta0 metric 100'
	echo 'default via 10.99.99.1 dev wmbhsta1 metric 300';;
'-4 route get 1.1.1.1')
	echo '1.1.1.1 via 10.98.99.1 dev wmbhsta0 src 10.98.99.2';;
*) exit 2;;
esac
MOCK
cat > "$fixture/ping" <<'MOCK'
#!/bin/sh
exit 0
MOCK
cat > "$fixture/sh" <<'MOCK'
#!/bin/sh
f=${PROBE_VM_FIXTURE:?}
case " $* " in
*' -I OUTPUT 1 '*)
	if [ -f "$f/pre-receipt-block" ]; then
		: > "$f/pre-receipt-entered"
		trap '' TERM
		while [ ! -f "$f/release-pre-receipt" ]; do sleep 1; done
	fi;;
esac
exec /bin/sh "$@"
MOCK
cat > "$fixture/iptables" <<'MOCK'
#!/bin/sh
set -eu
f=${PROBE_VM_FIXTURE:?}
[ "$1" = -w ] && [ "$2" = 2 ] || exit 2
shift 2
case "$*" in
'-S OUTPUT')
	echo '-P OUTPUT ACCEPT'
	[ ! -f "$f/rule-live" ] || cat "$f/rule-live";;
'-C OUTPUT '*) [ -f "$f/rule-live" ] && [ "$(cat "$f/rule-live")" = "-A OUTPUT ${*#-C OUTPUT }" ];;
'-I OUTPUT 1 '*)
	if [ -f "$f/delay-insert" ]; then
		: > "$f/insert-entered"
		trap '' TERM
		sleep 8
	fi
	printf '%s\n' "-A OUTPUT ${*#-I OUTPUT 1 }" > "$f/rule-live";;
'-D OUTPUT '*)
	[ -f "$f/rule-live" ] && [ "$(cat "$f/rule-live")" = "-A OUTPUT ${*#-D OUTPUT }" ] || exit 1
	if [ -f "$f/hang-delete" ]; then
		: > "$f/delete-entered"
		trap '' TERM
		while :; do sleep 1; done
	fi
	rm -f "$f/rule-live";;
*) exit 2;;
esac
MOCK
chmod 700 "$fixture/ip" "$fixture/ping" "$fixture/sh" "$fixture/iptables"
# Inject only the mock PATH into this ephemeral procd instance. The actor
# itself remains byte-for-byte identical to actor_source.
awk -v mock="$fixture" '
  { print }
  /procd_set_param command / { print "\tprocd_set_param env PATH=" mock ":/usr/sbin:/usr/bin:/sbin:/bin PROBE_VM_FIXTURE=" mock }
' "$init_source" > "$init"
chmod 755 "$actor" "$init"
boot=$(cat /proc/sys/kernel/random/boot_id)
uptime_s() { awk '{split($1,a,"."); print a[1]}' /proc/uptime; }
awk '/^arm_deadline\(\) \{/ {print; exit}' "$actor" > "$fixture/arm-deadline.function"
. "$fixture/arm-deadline.function"
arm_before=$(uptime_s)
arm_value=$(arm_deadline)
arm_after=$(uptime_s)
[ "$arm_value" -ge "$((arm_before + 90))" ] &&
	[ "$arm_value" -le "$((arm_after + 90))" ] || { echo arm_grace_not_90_seconds >&2; exit 1; }
echo v6_arm_grace_90_seconds=passed
reset_state() {
	[ ! -e "$state" ] || { echo state_collision >&2; exit 1; }
	mkdir -m 0700 "$state"
	printf '%s\n' "$boot" > "$state/boot"
	printf '%s\n' "$(( $(uptime_s) + 30 ))" > "$state/arm.deadline"
	printf '%s\n' "$(( $(uptime_s) + 25 ))" > "$state/deadline"
}
same_pid() {
	[ "$(awk '{print $22}' "/proc/$1/stat" 2>/dev/null)" = "$2" ] || return 1
	case "$(awk '{print $3}' "/proc/$1/stat" 2>/dev/null)" in Z|X|'') return 1;; esac
}
ready_pid() {
	[ -f "$state/watch.ready" ] || return 1
	read -r ready_boot pid start < "$state/watch.ready" || return 1
	[ "$ready_boot" = "$boot" ] && same_pid "$pid" "$start" &&
	tr '\000' '\n' < "/proc/$pid/environ" | grep -Fxq "PATH=$fixture:/usr/sbin:/usr/bin:/sbin:/bin" &&
	tr '\000' '\n' < "/proc/$pid/environ" | grep -Fxq "PROBE_VM_FIXTURE=$fixture"
}
wait_for() {
	i=0
	while ! "$1" && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done
	"$1" || { echo "timeout_$1" >&2; exit 1; }
}
watch_stopped() { [ -f "$state/stopped" ] && [ -f "$state/restored" ] && [ ! -f "$state/quarantined" ] && [ ! -f "$fixture/rule-live" ]; }
watch_idle() { watch_stopped && [ -f "$state/no.insert" ] && [ -f "$state/arm.expired" ] && [ ! -f "$state/insert.intent" ] && ready_pid && service_registered; }
watch_quarantined() { [ -f "$state/quarantined" ] && [ ! -f "$state/stopped" ] && [ ! -f "$state/restored" ] && [ -f "$fixture/rule-live" ] && ready_pid && service_registered; }
watch_pre_receipt_quarantined() { [ -f "$state/quarantined" ] && [ ! -f "$state/stopped" ] && [ ! -f "$state/restored" ] && [ ! -f "$fixture/rule-live" ] && ready_pid && service_registered; }
insert_receipt() { [ -f "$state/insert.intent" ] && [ -f "$state/insert.pid" ] && [ -f "$fixture/insert-entered" ]; }
pre_receipt_entered() { [ -f "$state/insert.intent" ] && [ -f "$fixture/pre-receipt-entered" ] && [ ! -f "$state/insert.pid" ]; }
delete_hung_live() { [ -f "$fixture/delete-entered" ] && receipt_live "$state/delete.pid" && [ ! -f "$state/stopped" ]; }
service_absent() { [ "$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v6"}' 2>/dev/null)" = '{}' ]; }
service_registered() {
	registered=$(ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v6"}') || return 1
	printf '%s\n' "$registered" | grep -Fq '"wmesh-third-primary-probe-watch-v6"'
}
start_watch() { "$init" start; wait_for ready_pid; }
stop_watch() {
	"$init" stop
	wait_for service_absent
	if [ -f "$state/watch.ready" ]; then
		read -r stop_boot stop_pid stop_start < "$state/watch.ready" || :
		i=0
		while same_pid "$stop_pid" "$stop_start" && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done
		! same_pid "$stop_pid" "$stop_start" || { echo watcher_stop_unsettled >&2; exit 1; }
	fi
	service_absent || { echo watcher_service_reappeared >&2; exit 1; }
}
clear_state() {
	service_absent && watch_stopped && [ ! -f "$state/quarantined" ] || {
		echo state_clear_unverified >&2; exit 1;
	}
	receipt_safe_or_absent "$state/insert.pid" || { echo insert_child_unresolved >&2; exit 1; }
	receipt_safe_or_absent "$state/delete.pid" || { echo delete_child_unresolved >&2; exit 1; }
	sleep 1
	service_absent && [ ! -f "$fixture/rule-live" ] || { echo late_service_or_rule >&2; exit 1; }
	if [ -f "$state/watch.ready" ]; then
		read -r clear_boot clear_pid clear_start < "$state/watch.ready" || { echo ready_unreadable >&2; exit 1; }
		! same_pid "$clear_pid" "$clear_start" || { echo watcher_reappeared >&2; exit 1; }
	fi
	rm -rf "$state"
}
disarm_or_diagnose() {
	if PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" disarm > "$fixture/disarm.out" 2>&1; then return 0; fi
	cat "$fixture/disarm.out" >&2
	ubus -S call service list '{"name":"wmesh-third-primary-probe-watch-v6"}' >&2 || :
	if [ -f "$state/watch.ready" ]; then
		cat "$state/watch.ready" >&2
		read -r diag_boot diag_pid diag_start < "$state/watch.ready" || :
		[ ! -r "/proc/$diag_pid/stat" ] || awk '{print "watch_proc_state=" $3 " start=" $22}' "/proc/$diag_pid/stat" >&2
	fi
	echo vm_disarm_failed >&2
	exit 1
}

# 1. A killed watcher must respawn, drain a known insert receipt, then clean.
reset_state
printf '%s\n' '-A OUTPUT -o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-primary-probe-loss-v6 -j DROP' > "$fixture/rule-live"
: > "$state/insert.intent"
printf '999999 1\n' > "$state/insert.pid"
start_watch
read -r old_boot old_pid old_start < "$state/watch.ready"
kill -KILL "$old_pid"
new_pid=
i=0
while [ "$i" -lt 100 ]; do
	if ready_pid; then read -r new_boot new_pid new_start < "$state/watch.ready"; [ "$new_pid" = "$old_pid" ] || break; fi
	sleep 0.1; i=$((i+1))
done
[ "$new_pid" != "$old_pid" ] && ready_pid || { echo procd_respawn_unverified >&2; exit 1; }
: > "$state/stop.request"
wait_for watch_stopped
stop_watch
awk '/^watch_snapshot\(\) \{/ {print; exit}' "$actor" > "$fixture/watch-snapshot.function"
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh -c '. "$PROBE_VM_FIXTURE/watch-snapshot.function"; [ "$(watch_snapshot)" = "{}" ]' || {
	echo compact_empty_watch_snapshot_failed >&2; exit 1;
}
clear_state
echo v6_watcher_sigkill_procd_respawn=passed
echo v6_compact_empty_watch_snapshot=passed

# Exercise the exact spawn_xtables body without the actor's preflight, which
# would otherwise inspect real QSDK interfaces absent from this VM.
awk '/^spawn_xtables\(\) \{/ {copy=1} copy {print} copy && /^}/ {exit}' "$actor" > "$fixture/spawn.function"
cat > "$fixture/spawn-caller" <<'CALLER'
#!/bin/sh
set -eu
state=/tmp/run/wmesh-third-primary-probe-loss-v6
rule='-o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-primary-probe-loss-v6 -j DROP'
child_identity() { read -r child_pid child_start < "$1"; }
same_proc() { [ "$(awk '{print $22}' "/proc/$1/stat" 2>/dev/null)" = "$2" ]; }
drain_child() { return 1; }
. "$PROBE_VM_FIXTURE/spawn.function"
spawn_xtables insert -I OUTPUT 1 $rule
CALLER
chmod 700 "$fixture/spawn-caller"

# 2. Kill the injector after intent but before its child can publish a PID.
# The watcher must quarantine, then drain the late child once it appears.
reset_state
start_watch
: > "$fixture/pre-receipt-block"
: > "$fixture/delay-insert"
PATH="$fixture:$PATH" PROBE_VM_FIXTURE="$fixture" "$fixture/spawn-caller" & caller=$!
wait_for pre_receipt_entered
kill -KILL "$caller" 2>/dev/null || :
wait "$caller" 2>/dev/null || :
: > "$state/stop.request"
wait_for watch_pre_receipt_quarantined
: > "$fixture/release-pre-receipt"
wait_for watch_stopped
receipt_exited "$state/insert.pid" || { echo pre_receipt_child_not_drained >&2; exit 1; }
sleep 8
[ ! -f "$fixture/rule-live" ] || { echo late_pre_receipt_insert >&2; exit 1; }
stop_watch
clear_state
rm -f "$fixture/pre-receipt-block" "$fixture/pre-receipt-entered" "$fixture/release-pre-receipt" "$fixture/delay-insert" "$fixture/insert-entered"
echo v6_pre_receipt_caller_sigkill=passed

# 3. Kill the injector after its child receipt but before the delayed insert.
reset_state
start_watch
: > "$fixture/delay-insert"
PATH="$fixture:$PATH" PROBE_VM_FIXTURE="$fixture" "$fixture/spawn-caller" & caller=$!
wait_for insert_receipt
kill -KILL "$caller" 2>/dev/null || :
wait "$caller" 2>/dev/null || :
: > "$state/stop.request"
wait_for watch_stopped
receipt_exited "$state/insert.pid" || { echo insert_child_not_drained >&2; exit 1; }
sleep 8
[ ! -f "$fixture/rule-live" ] && [ ! -f "$state/quarantined" ] || { echo late_insert_after_cleanup >&2; exit 1; }
rm -f "$fixture/delay-insert" "$fixture/insert-entered"
stop_watch
clear_state
echo v6_late_insert_child_receipt=passed

# 4. A hung exact delete keeps the watcher quarantined; releasing the mock
# allows a later exact delete and only then a terminal cleanup receipt.
reset_state
printf '%s\n' '-A OUTPUT -o wmbhsta0 -s 10.98.99.2/32 -d 10.98.99.1/32 -p icmp --icmp-type echo-request -m comment --comment wmesh-third-primary-probe-loss-v6 -j DROP' > "$fixture/rule-live"
: > "$state/insert.intent"
printf '999999 1\n' > "$state/insert.pid"
: > "$fixture/hang-delete"
start_watch
: > "$state/stop.request"
wait_for delete_hung_live
wait_for watch_quarantined
receipt_exited "$state/delete.pid" || { echo hung_delete_child_not_drained >&2; exit 1; }
rm -f "$fixture/hang-delete"
wait_for watch_stopped
receipt_exited "$state/delete.pid" || { echo final_delete_child_not_drained >&2; exit 1; }
stop_watch
clear_state
echo v6_hung_delete_quarantine_cleanup=passed

# 5. A legacy v2 service appearing after v6 arm must reject inject before
# it creates the one-shot lock or any OUTPUT rule.
reset_state
start_watch
cat > "$fixture/ubus" <<'MOCK'
#!/bin/sh
case "$*" in
'-S call service list {"name":"wmesh-third-primary-probe-watch"}')
	echo '{"wmesh-third-primary-probe-watch":{}}';;
 '-S call service list {"name":"wmesh-third-primary-probe-watch-v3"}'|'-S call service list {"name":"wmesh-third-primary-probe-watch-v4"}'|'-S call service list {"name":"wmesh-third-primary-probe-watch-v5"}') echo '{}' ;;
*) exit 2;;
esac
MOCK
chmod 700 "$fixture/ubus"
set +e
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" inject > "$fixture/legacy-inject.out" 2>&1
legacy_rc=$?
set -e
rm -f "$fixture/ubus"
[ "$legacy_rc" -ne 0 ] &&
	grep -q '^probe_loss_error=legacy_watch_service_present$' "$fixture/legacy-inject.out" &&
	[ ! -e "$state/inject.lock" ] && [ ! -f "$fixture/rule-live" ] || {
	echo legacy_service_did_not_block_inject >&2; exit 1;
}
: > "$state/insert.intent"
printf '999999 1\n' > "$state/insert.pid"
: > "$state/stop.request"
wait_for watch_stopped
stop_watch
clear_state
echo v6_legacy_service_inject_rejected=passed

# 5b. A retained v3 service or v3 tagged rule must block v6 attribution.
reset_state
start_watch
cat > "$fixture/ubus" <<'MOCK'
#!/bin/sh
case "$*" in
'-S call service list {"name":"wmesh-third-primary-probe-watch"}') echo '{}' ;;
'-S call service list {"name":"wmesh-third-primary-probe-watch-v3"}') echo '{"wmesh-third-primary-probe-watch-v3":{}}' ;;
'-S call service list {"name":"wmesh-third-primary-probe-watch-v4"}'|'-S call service list {"name":"wmesh-third-primary-probe-watch-v5"}') echo '{}' ;;
*) exit 2 ;;
esac
MOCK
chmod 700 "$fixture/ubus"
set +e
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" inject > "$fixture/v3-inject.out" 2>&1
v3_rc=$?
set -e
rm -f "$fixture/ubus"
[ "$v3_rc" -ne 0 ] &&
	grep -q '^probe_loss_error=legacy_watch_service_present$' "$fixture/v3-inject.out" &&
	[ ! -e "$state/inject.lock" ] && [ ! -f "$fixture/rule-live" ] || {
	echo v3_service_did_not_block_inject >&2; exit 1;
}
: > "$state/stop.request"
wait_for watch_idle
stop_watch
clear_state
awk '/^overlap_absent\(\) \{/ {copy=1} copy {print} copy && /^}/ {exit}' "$actor" > "$fixture/overlap.function"
cat > "$fixture/overlap-caller" <<'CALLER'
#!/bin/sh
set -eu
tag=wmesh-third-primary-probe-loss-v6
. "$PROBE_VM_FIXTURE/overlap.function"
overlap_absent
CALLER
chmod 700 "$fixture/overlap-caller"
printf '%s\n' '-A OUTPUT -m comment --comment wmesh-third-primary-probe-loss-v3 -j DROP' > "$fixture/rule-live"
set +e
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" "$fixture/overlap-caller" >/dev/null 2>&1
tag_rc=$?
set -e
[ "$tag_rc" -ne 0 ] || { echo v3_tag_not_rejected >&2; exit 1; }
rm -f "$fixture/rule-live"
echo v6_v3_service_and_tag_rejected=passed

# 5c. A retained v4 service or v4 tagged OUTPUT rule also blocks v6.
reset_state
start_watch
cat > "$fixture/ubus" <<'MOCK'
#!/bin/sh
case "$*" in
'-S call service list {"name":"wmesh-third-primary-probe-watch"}'|'-S call service list {"name":"wmesh-third-primary-probe-watch-v3"}'|'-S call service list {"name":"wmesh-third-primary-probe-watch-v5"}') echo '{}' ;;
'-S call service list {"name":"wmesh-third-primary-probe-watch-v4"}') echo '{"wmesh-third-primary-probe-watch-v4":{}}' ;;
*) exit 2 ;;
esac
MOCK
chmod 700 "$fixture/ubus"
set +e
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" inject > "$fixture/v4-inject.out" 2>&1
v4_rc=$?
set -e
rm -f "$fixture/ubus"
[ "$v4_rc" -ne 0 ] &&
	grep -q '^probe_loss_error=legacy_watch_service_present$' "$fixture/v4-inject.out" &&
	[ ! -e "$state/inject.lock" ] && [ ! -f "$fixture/rule-live" ] || {
	echo v4_service_did_not_block_inject >&2; exit 1;
}
: > "$state/stop.request"
wait_for watch_idle
stop_watch
clear_state
printf '%s\n' '-A OUTPUT -m comment --comment wmesh-third-primary-probe-loss-v4 -j DROP' > "$fixture/rule-live"
set +e
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" "$fixture/overlap-caller" >/dev/null 2>&1
v4_tag_rc=$?
set -e
[ "$v4_tag_rc" -ne 0 ] || { echo v4_tag_not_rejected >&2; exit 1; }
rm -f "$fixture/rule-live"
echo v6_v4_service_and_tag_rejected=passed

# 5d. A retained v5 service or v5 tagged OUTPUT rule also blocks v6.
reset_state
start_watch
cat > "$fixture/ubus" <<'MOCK'
#!/bin/sh
case "$*" in
'-S call service list {"name":"wmesh-third-primary-probe-watch"}'|'-S call service list {"name":"wmesh-third-primary-probe-watch-v3"}'|'-S call service list {"name":"wmesh-third-primary-probe-watch-v4"}') echo '{}' ;;
'-S call service list {"name":"wmesh-third-primary-probe-watch-v5"}') echo '{"wmesh-third-primary-probe-watch-v5":{}}' ;;
*) exit 2 ;;
esac
MOCK
chmod 700 "$fixture/ubus"
set +e
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" inject > "$fixture/v5-inject.out" 2>&1
v5_rc=$?
set -e
rm -f "$fixture/ubus"
[ "$v5_rc" -ne 0 ] &&
	grep -q '^probe_loss_error=legacy_watch_service_present$' "$fixture/v5-inject.out" &&
	[ ! -e "$state/inject.lock" ] && [ ! -f "$fixture/rule-live" ] || {
	echo v5_service_did_not_block_inject >&2; exit 1;
}
: > "$state/stop.request"
wait_for watch_idle
stop_watch
clear_state
printf '%s\n' '-A OUTPUT -m comment --comment wmesh-third-primary-probe-loss-v5 -j DROP' > "$fixture/rule-live"
set +e
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" "$fixture/overlap-caller" >/dev/null 2>&1
v5_tag_rc=$?
set -e
[ "$v5_tag_rc" -ne 0 ] || { echo v5_tag_not_rejected >&2; exit 1; }
rm -f "$fixture/rule-live"
echo v6_v5_service_and_tag_rejected=passed

# 6. An arm that expires before inject must terminate cleanly without an
# insert intent or OUTPUT rule. A later inject remains one-shot rejected.
reset_state
printf '%s\n' "$(( $(uptime_s) + 2 ))" > "$state/arm.deadline"
start_watch
wait_for watch_idle
[ ! -e "$state/inject.lock" ] && [ ! -f "$fixture/rule-live" ] || { echo idle_arm_mutated >&2; exit 1; }
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" verify_idle >/dev/null
set +e
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" inject > "$fixture/expired-inject.out" 2>&1
expired_rc=$?
set -e
[ "$expired_rc" -ne 0 ] &&
	grep -q '^probe_loss_error=already_started_or_expired$' "$fixture/expired-inject.out" &&
	[ ! -f "$state/insert.intent" ] && [ ! -f "$fixture/rule-live" ] || {
	echo expired_inject_not_rejected >&2; exit 1;
}
disarm_or_diagnose
wait_for service_absent
clear_state
echo v6_arm_expired_late_inject_rejected=passed

# 7. Stop before any insert must reach the same terminal no-insert state.
reset_state
start_watch
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" stop >/dev/null
wait_for watch_idle
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" sh "$actor" verify_idle >/dev/null
disarm_or_diagnose
wait_for service_absent
clear_state
echo v6_stop_before_insert_clean=passed

# 8. Exercise the exact production decision functions at both flock orders.
# No iptables child is started in this test. The held-lock wrapper pauses
# after the real flock succeeds, making each ordering deterministic.
real_flock=$(command -v flock) || { echo flock_missing >&2; exit 1; }
cat > "$fixture/flock" <<'MOCK'
#!/bin/sh
if ! "${REAL_FLOCK:?}" "$@"; then
	[ "$1" != -n ] || : > "$PROBE_VM_FIXTURE/contended"
	exit 1
fi
if [ "$1" = -n ] && [ -n "${PROBE_HOLD:-}" ]; then
	: > "$PROBE_VM_FIXTURE/lock-held"
	while [ ! -f "$PROBE_VM_FIXTURE/release-lock" ]; do sleep 0.1; done
fi
MOCK
chmod 700 "$fixture/flock"
awk '/^(decision_lock|decision_unlock|inject_decision|request_stop)\(\) \{/ {copy=1} copy {print} copy && /^}/ {copy=0}' "$actor" > "$fixture/decision.functions"
cat > "$fixture/decision-caller" <<'CALLER'
#!/bin/sh
set -eu
state=/tmp/run/wmesh-third-primary-probe-loss-v6
fail() { echo "decision_error=$1" >&2; exit 1; }
uptime_s() { awk '{split($1,a,"."); print a[1]}' /proc/uptime; }
. "$PROBE_VM_FIXTURE/decision.functions"
case "$1" in
stop) request_stop; echo "stop_phase=$stop_phase";;
inject) inject_decision;;
*) exit 2;;
esac
CALLER
chmod 700 "$fixture/decision-caller"
test_lock_held() { [ -f "$fixture/lock-held" ]; }
test_contended() { [ -f "$fixture/contended" ]; }

reset_state
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" REAL_FLOCK="$real_flock" PROBE_HOLD=stop "$fixture/decision-caller" stop > "$fixture/stop-first.out" & first=$!
wait_for test_lock_held
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" REAL_FLOCK="$real_flock" "$fixture/decision-caller" inject > "$fixture/inject-second.out" 2>&1 & second=$!
wait_for test_contended
: > "$fixture/release-lock"
wait "$first" || { echo first_stop_failed >&2; exit 1; }
set +e
wait "$second"
second_rc=$?
set -e
[ "$second_rc" -ne 0 ] && [ -f "$state/stop.request" ] &&
	[ ! -f "$state/insert.intent" ] &&
	grep -q '^stop_phase=no_insert$' "$fixture/stop-first.out" &&
	grep -q '^decision_error=arm_expired_before_insert$' "$fixture/inject-second.out" || {
	echo stop_first_interleaving_failed >&2; exit 1;
}
rm -rf "$state"
rm -f "$fixture/lock-held" "$fixture/contended" "$fixture/release-lock"

reset_state
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" REAL_FLOCK="$real_flock" PROBE_HOLD=inject "$fixture/decision-caller" inject > "$fixture/inject-first.out" 2>&1 & first=$!
wait_for test_lock_held
PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" PROBE_VM_FIXTURE="$fixture" REAL_FLOCK="$real_flock" "$fixture/decision-caller" stop > "$fixture/stop-second.out" 2>&1 & second=$!
wait_for test_contended
: > "$fixture/release-lock"
wait "$first" || { echo first_inject_failed >&2; exit 1; }
wait "$second" || { echo second_stop_failed >&2; exit 1; }
[ -f "$state/insert.intent" ] && [ -f "$state/stop.request" ] &&
	grep -q '^stop_phase=pending_insert_cleanup$' "$fixture/stop-second.out" || {
	echo inject_first_interleaving_failed >&2; exit 1;
}
[ ! -f "$fixture/rule-live" ] && service_absent || { echo unexpected_decision_test_mutation >&2; exit 1; }
rm -rf "$state"
rm -f "$fixture/lock-held" "$fixture/contended" "$fixture/release-lock" "$fixture/flock"
echo v6_stop_inject_decision_interleavings=passed

exit 0
