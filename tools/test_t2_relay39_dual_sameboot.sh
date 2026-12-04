#!/bin/sh
# Disposable OpenWrt VM fault matrix for the independent same-boot actor.
set -eu
actor=$1 boot_rescue=$2
exact_old=${3:-}
root=$(mktemp -d /tmp/wmesh-dual-sameboot.XXXXXX) || exit 1
fixture_unit=/etc/init.d/wmeshd
fixture_owned=0
cleanup() {
  if [ "$fixture_owned" = 1 ]; then
    "$fixture_unit" stop >/dev/null 2>&1 || :
    if [ -f "$root/run/candidate-pid" ]; then
      read -r cleanup_pid cleanup_start < "$root/run/candidate-pid"
      i=0
      while [ "$(awk '{print $22}' "/proc/$cleanup_pid/stat" 2>/dev/null)" = "$cleanup_start" ] && [ "$i" -lt 70 ]; do sleep 0.1; i=$((i+1)); done
      [ "$(awk '{print $22}' "/proc/$cleanup_pid/stat" 2>/dev/null)" != "$cleanup_start" ] || kill -KILL "$cleanup_pid" 2>/dev/null || :
    fi
    "$fixture_unit" stop >/dev/null 2>&1 || :
    i=0
    while [ "$(/bin/ubus -S call service list '{"name":"wmeshd"}' 2>/dev/null)" != '{}' ] && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done
    if [ "$(/bin/ubus -S call service list '{"name":"wmeshd"}' 2>/dev/null)" != '{}' ]; then
      echo real_procd_fixture_cleanup_pending >&2
      return 1
    fi
    rm -f "$fixture_unit"
  fi
  rm -rf "$root"
}
trap cleanup EXIT
mkdir -p "$root/etc/wmeshd/rollback" "$root/etc/rc.d" "$root/etc/config" "$root/etc/init.d" "$root/usr/sbin" "$root/tmp/run/wmesh-relay39-dual-route" \
	"$root/tmp/run/wmesh-relay39-dual-recovery" "$root/tmp/run/wmesh-relay39-5g-address-dual" \
	"$root/tmp/run/wmesh-relay39-5g-guard-persistent" "$root/run" "$root/mock"
chmod 700 "$root/tmp/run/wmesh-relay39-dual-route" "$root/tmp/run/wmesh-relay39-dual-recovery"
: > "$root/vm-test-authorized"
: > "$root/tmp/run/wmesh-relay39-5g-address-dual/active"
: > "$root/tmp/run/wmesh-relay39-5g-guard-persistent/owned"
: > "$root/run/candidate-running"
echo "$(cat /proc/sys/kernel/random/boot_id)" > "$root/tmp/run/wmesh-relay39-dual-recovery/boot_id"
echo new > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
printf 'old-binary\n' > "$root/etc/wmeshd/rollback/wmeshd.old"
[ -z "$exact_old" ] || cp "$exact_old" "$root/etc/wmeshd/rollback/wmeshd.old"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
chmod 700 "$root/etc/wmeshd/rollback/wmeshd.old" "$root/usr/sbin/wmeshd"
printf 'original UCI\n' > "$root/etc/wmeshd/rollback/wmesh.uci.old"
printf 'candidate UCI\n' > "$root/etc/config/wmesh"
printf 'original init\n' > "$root/etc/wmeshd/rollback/wmeshd.init.old"
printf 'candidate init\n' > "$root/etc/init.d/wmeshd"
chmod 600 "$root/etc/wmeshd/rollback/wmesh.uci.old"
chmod 700 "$root/etc/wmeshd/rollback/wmeshd.init.old"
old=$(sha256sum "$root/etc/wmeshd/rollback/wmeshd.old" | awk '{print $1}')
[ -z "$exact_old" ] || [ "$old" = ba2f76e6df4ec2155594d78a6ce2fb269d1f67c25faf4c1609dd4b1645e429d3 ]
new=$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')
uci_old=$(sha256sum "$root/etc/wmeshd/rollback/wmesh.uci.old" | awk '{print $1}')
init_old=$(sha256sum "$root/etc/wmeshd/rollback/wmeshd.init.old" | awk '{print $1}')
printf 'old_sha=%s\ncandidate_sha=%s\nuci_old_sha=%s\ninit_old_sha=%s\n' "$old" "$new" "$uci_old" "$init_old" > "$root/etc/wmeshd/relay39-dual-route.pending"
chmod 600 "$root/etc/wmeshd/relay39-dual-route.pending"
cat > "$root/mock/ip" <<'MOCK'
#!/bin/sh
case "$*" in
'-4 route show default')
  if [ "${MOCK_IP_STUCK:-0}" = 1 ]; then
    : > "$DUAL_RECOVERY_TEST_ROOT/run/stuck-ip-started"
    while [ ! -f "$DUAL_RECOVERY_TEST_ROOT/run/release-stuck-ip" ]; do sleep 0.1; done
    : > "$DUAL_RECOVERY_TEST_ROOT/run/stuck-ip-completed"
  fi
  [ "${MOCK_PRIMARY_ROUTE_ABSENT:-0}" = 1 ] && exit 0
  echo 'default via 10.98.98.1 dev wmbhsta0 metric 100'
  [ -f "$DUAL_RECOVERY_TEST_ROOT/tmp/run/wmesh-relay39-dual-route/maintenance" ] && [ "${MOCK_MAINTENANCE_STUCK:-0}" != 1 ] || echo 'default via 10.99.98.1 dev wmbhsta1 metric 300';;
'-4 route get 1.1.1.1') echo '1.1.1.1 via 10.98.98.1 dev wmbhsta0 src 10.98.98.2';;
*) exit 2;; esac
MOCK
cat > "$root/mock/ping" <<'MOCK'
#!/bin/sh
[ "${MOCK_PRIMARY_PING_FAIL:-0}" != 1 ]
MOCK
cat > "$root/mock/wpa_cli" <<'MOCK'
#!/bin/sh
echo wpa_state=COMPLETED
MOCK
cat > "$root/mock/iptables" <<'MOCK'
#!/bin/sh
[ "$*" = '-w 2 -S OUTPUT' ] || exit 2
MOCK
cat > "$root/mock/ubus" <<'MOCK'
#!/bin/sh
[ "$*" = '-S call service list {"name":"wmeshd"}' ] || exit 2
[ "${MOCK_REAL_PROCD:-0}" != 1 ] || exec /bin/ubus "$@"
[ ! -f "$DUAL_RECOVERY_TEST_ROOT/run/ubus-read-fail" ] || exit 2
if [ -f "$DUAL_RECOVERY_TEST_ROOT/run/procd-running" ]; then
  echo '{"wmeshd":{"instances":{"instance1":{"running":true,"pid":99999}}}}'
else
  echo '{}'
fi
MOCK
cat > "$root/mock/uci" <<'MOCK'
#!/bin/sh
case "$*" in '-q set wmesh.global.backhaul_route_dual_coordinator=0'|'commit wmesh') exit 0;; *) exit 2;; esac
MOCK
cat > "$root/mock/init" <<'MOCK'
#!/bin/sh
[ "${MOCK_INIT_SLEEP:-0}" = 0 ] || sleep "$MOCK_INIT_SLEEP"
case "$1" in
stop)
  echo stop >> "$DUAL_RECOVERY_TEST_ROOT/run/stop-count"
  if [ "${MOCK_REAL_PROCD:-0}" = 1 ]; then
    : > "$DUAL_RECOVERY_TEST_ROOT/run/real-stop-branch"
    procd_snapshot() {
      now=$(cut -d' ' -f1 /proc/uptime)
      if service_json=$(/bin/ubus -S call service list '{"name":"wmeshd"}' 2>/dev/null); then
        service_rc=0
        service_pid=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.pid' 2>/dev/null || :)
        service_running=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.running' 2>/dev/null || :)
      else service_rc=$?; service_pid=unknown; service_running=unknown; fi
      worker_state=absent
      if [ -f "$DUAL_RECOVERY_TEST_ROOT/run/candidate-pid" ]; then
        read -r worker_pid worker_start < "$DUAL_RECOVERY_TEST_ROOT/run/candidate-pid"
        worker_state=$(awk -v start="$worker_start" '$22==start {print $3}' "/proc/$worker_pid/stat" 2>/dev/null || :)
        [ -n "$worker_state" ] || worker_state=absent
      fi
      printf 'mono=%s event=%s ubus_rc=%s procd_pid=%s running=%s worker_state=%s term=%s exit=%s\n' \
        "$now" "$1" "$service_rc" "${service_pid:-absent}" "${service_running:-absent}" "$worker_state" \
        "$([ -f "$DUAL_RECOVERY_TEST_ROOT/run/procd-term" ] && echo yes || echo no)" \
        "$([ -f "$DUAL_RECOVERY_TEST_ROOT/run/procd-late" ] && echo yes || echo no)" \
        >> "$DUAL_RECOVERY_TEST_ROOT/run/real-procd-events"
    }
    procd_snapshot stop_before
    /etc/init.d/wmeshd stop >> "$DUAL_RECOVERY_TEST_ROOT/run/init-stop-output" 2>&1
    rc=$?
    procd_snapshot stop_after
    printf 'mono=%s event=init_stop_return rc=%s\n' "$(cut -d' ' -f1 /proc/uptime)" "$rc" >> "$DUAL_RECOVERY_TEST_ROOT/run/real-procd-events"
    exit "$rc"
  fi
  if [ -n "${MOCK_PROCD_DELAY_S:-}" ]; then
    : > "$DUAL_RECOVERY_TEST_ROOT/run/procd-running"
    ( exec 8>&-; sleep "$MOCK_PROCD_DELAY_S";
      if [ -f "$DUAL_RECOVERY_TEST_ROOT/run/candidate-pid" ]; then
        read -r candidate_pid candidate_start < "$DUAL_RECOVERY_TEST_ROOT/run/candidate-pid"
        [ "$(awk '{print $22}' "/proc/$candidate_pid/stat" 2>/dev/null)" = "$candidate_start" ] && kill "$candidate_pid" 2>/dev/null || :
      fi
      rm -f "$DUAL_RECOVERY_TEST_ROOT/run/candidate-running" "$DUAL_RECOVERY_TEST_ROOT/run/procd-running";
      : > "$DUAL_RECOVERY_TEST_ROOT/run/procd-late" ) </dev/null >/dev/null 2>&1 &
    exit 0
  fi
  if [ "${MOCK_INIT_STOP_STUCK:-0}" = 1 ]; then
    : > "$DUAL_RECOVERY_TEST_ROOT/run/stuck-stop-started"
    while [ ! -f "$DUAL_RECOVERY_TEST_ROOT/run/release-stuck-stop" ]; do sleep 0.1; done
    : > "$DUAL_RECOVERY_TEST_ROOT/run/stuck-stop-completed"
  fi
  rm -f "$DUAL_RECOVERY_TEST_ROOT/run/candidate-running";;
start)
  [ "${MOCK_INIT_FAIL_START:-0}" != 1 ] || exit 1
  old_sha=$(sed -n 's/^old_sha=//p' "$DUAL_RECOVERY_TEST_ROOT/etc/wmeshd/relay39-dual-route.pending" | head -n 1)
  if [ "$(sha256sum "$DUAL_RECOVERY_TEST_ROOT/usr/sbin/wmeshd" | awk '{print $1}')" = "$old_sha" ]; then
    : > "$DUAL_RECOVERY_TEST_ROOT/run/old-running"
  else
    : > "$DUAL_RECOVERY_TEST_ROOT/run/candidate-running"
  fi;;
*) exit 2;; esac
MOCK
chmod 700 "$root/mock"/*
common_env="DUAL_RECOVERY_TEST_ROOT=$root DUAL_RECOVERY_VM_TEST=1 DUAL_RECOVERY_BOOT_SCRIPT=$boot_rescue DUAL_RECOVERY_INIT_SCRIPT=$root/mock/init PATH=$root/mock:$PATH"
recover() {
  if env $common_env "$@" sh "$actor" recover; then return 0; else rc=$?; fi
  if [ "$rc" != 0 ]; then
    for proc in /proc/[0-9]*; do
      [ "$(readlink "$proc/fd/8" 2>/dev/null)" = "$root/tmp/run/wmesh-relay39-dual-recovery/recover.lock" ] || continue
      echo "vm_lock_holder=${proc#/proc/}:$(tr '\000' ' ' < "$proc/cmdline" 2>/dev/null)" >&2
    done
  fi
  return "$rc"
}
wait_lock_clear() {
  i=0
  while ! flock -n "$root/tmp/run/wmesh-relay39-dual-recovery/recover.lock" true && [ "$i" -lt 50 ]; do sleep 0.1; i=$((i+1)); done
  [ "$i" -lt 50 ] || { echo recovery_lock_not_drained >&2; exit 1; }
}
start_vm_candidate() {
  rm -f "$root/run/candidate-pid"
  ( sleep 30 & child=$!; start=$(awk '{print $22}' "/proc/$child/stat"); printf '%s %s\n' "$child" "$start" > "$root/run/candidate-pid"; wait "$child" 2>/dev/null || : ) & keeper=$!
  i=0; while [ ! -f "$root/run/candidate-pid" ] && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
  [ -f "$root/run/candidate-pid" ] || { echo vm_candidate_not_started >&2; exit 1; }
}
for boundary in maintenance_written maintenance_verified candidate_stopped old_binary_restored old_started restored_pending_external; do
	if recover DUAL_RECOVERY_FAIL_AT="$boundary" > "$root/recover.log" 2>&1; then
		echo "fault_$boundary_not_injected" >&2; exit 1
	fi
	[ "$(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" = "$boundary" ] || {
		echo "fault_${boundary}_wrong_stage: $(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" >&2
		cat "$root/recover.log" >&2; exit 1;
	}
	done
recover >/dev/null
[ "$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')" = "$old" ]
[ "$(sha256sum "$root/etc/config/wmesh" | awk '{print $1}')" = "$uci_old" ]
[ "$(sha256sum "$root/etc/init.d/wmeshd" | awk '{print $1}')" = "$init_old" ]
[ -f "$root/run/old-running" ] && [ -f "$root/etc/wmeshd/relay39-dual-route.pending" ]
[ -f "$root/tmp/run/wmesh-relay39-5g-address-dual/active" ]
echo dual_sameboot_crash_each_boundary=passed

# After candidate stop, a lost primary path blocks final verification while
# preserving 5 GHz L2 and the pending receipt; a later recovery can finish.
echo old_started > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
if recover MOCK_PRIMARY_PING_FAIL=1 >/dev/null 2>&1; then echo bad_primary_accepted >&2; exit 1; fi
[ -f "$root/tmp/run/wmesh-relay39-5g-address-dual/active" ]
[ -f "$root/etc/wmeshd/relay39-dual-route.pending" ]
recover >/dev/null
echo dual_sameboot_primary_loss_retry=passed

# Crash after candidate stop can erase the primary route. The old binary and
# config are restored, but external success is withheld until primary proof.
echo candidate_stopped > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
printf 'candidate UCI\n' > "$root/etc/config/wmesh"
printf 'candidate init\n' > "$root/etc/init.d/wmeshd"
rm -f "$root/run/old-running"
if recover MOCK_PRIMARY_ROUTE_ABSENT=1 >/dev/null 2>&1; then echo missing_primary_route_accepted >&2; exit 1; fi
[ "$(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" = old_started ]
[ "$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')" = "$old" ]
[ "$(sha256sum "$root/etc/config/wmesh" | awk '{print $1}')" = "$uci_old" ]
[ "$(sha256sum "$root/etc/init.d/wmeshd" | awk '{print $1}')" = "$init_old" ]
[ -f "$root/tmp/run/wmesh-relay39-5g-address-dual/active" ]
[ -f "$root/etc/wmeshd/relay39-dual-route.pending" ]
recover >/dev/null
echo dual_sameboot_primary_route_loss_retry=passed

# Each bounded wait can expire independently; retry must resume from its
# durable stage without accepting a partial old-agent restoration.
echo maintenance_written > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
if recover MOCK_MAINTENANCE_STUCK=1 DUAL_RECOVERY_VM_MAINTENANCE_TIMEOUT_S=1 >/dev/null 2>&1; then echo maintenance_timeout_accepted >&2; exit 1; fi
[ "$(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" = maintenance_written ]
: > "$root/run/candidate-running"
rm -f "$root/run/old-running"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
recover >/dev/null
echo maintenance_verified > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
: > "$root/run/candidate-running"
rm -f "$root/run/old-running"
if recover MOCK_INIT_SLEEP=3 DUAL_RECOVERY_VM_INIT_TIMEOUT_S=1 > "$root/stop-timeout.log" 2>&1; then echo stop_timeout_accepted >&2; cat "$root/stop-timeout.log" >&2; exit 1; fi
[ "$(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" = maintenance_verified ]
[ -f "$root/tmp/run/wmesh-relay39-dual-recovery/candidate.stop.owner" ]
if recover DUAL_RECOVERY_VM_PROCD_WAIT_S=1 >/dev/null 2>&1; then echo unsettled_stop_accepted >&2; exit 1; fi
[ -f "$root/run/candidate-running" ]
# A separately verified candidate exit permits the pending transaction to
# advance; retry must not issue a second overlapping stop.
rm -f "$root/run/candidate-running"
wait_lock_clear
recover >/dev/null
echo old_binary_restored > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
rm -f "$root/run/old-running"
if recover MOCK_INIT_SLEEP=3 DUAL_RECOVERY_VM_INIT_TIMEOUT_S=1 >/dev/null 2>&1; then echo start_timeout_accepted >&2; exit 1; fi
[ "$(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" = old_binary_restored ]
wait_lock_clear
recover >/dev/null
echo dual_sameboot_bounded_stage_retry=passed

# An out-of-band procd worker is not tagged and does not inherit FD8. Stop
# client completion alone must not advance the rollback transaction.
echo maintenance_verified > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
: > "$root/run/candidate-running"
rm -f "$root/run/old-running" "$root/run/procd-late" "$root/run/procd-running"
start_vm_candidate
recover MOCK_PROCD_DELAY_S=2 >/dev/null
[ -f "$root/run/procd-late" ] && [ ! -f "$root/run/procd-running" ] || { echo delayed_procd_not_waited >&2; exit 1; }
wait "$keeper" 2>/dev/null || :
rm -f "$root/run/candidate-pid"
echo dual_sameboot_delayed_procd_wait=passed

echo maintenance_verified > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
: > "$root/run/candidate-running"
rm -f "$root/run/old-running" "$root/run/procd-late" "$root/run/procd-running"
start_vm_candidate
before=$(wc -l < "$root/run/stop-count")
if recover MOCK_PROCD_DELAY_S=4 DUAL_RECOVERY_VM_PROCD_WAIT_S=1 >/dev/null 2>&1; then echo procd_timeout_accepted >&2; exit 1; fi
[ -f "$root/tmp/run/wmesh-relay39-dual-recovery/candidate.stop.owner" ] && [ -f "$root/run/procd-running" ] || { echo procd_quarantine_missing >&2; exit 1; }
if recover DUAL_RECOVERY_VM_PROCD_WAIT_S=1 >/dev/null 2>&1; then echo procd_second_stop_accepted >&2; exit 1; fi
[ "$(wc -l < "$root/run/stop-count")" = "$((before + 1))" ] || { echo second_stop_issued >&2; exit 1; }
i=0; while [ ! -f "$root/run/procd-late" ] && [ "$i" -lt 50 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/procd-late" ] || { echo delayed_procd_never_exited >&2; exit 1; }
recover >/dev/null
wait "$keeper" 2>/dev/null || :
rm -f "$root/run/candidate-pid"
echo dual_sameboot_procd_timeout_quarantine=passed

# A SIGKILLed recovery shell must leave its blocked child holding the flock.
# Releasing that child later must precede any second recovery mutation.
echo old_started > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
rm -f "$root/run/stuck-ip-started" "$root/run/stuck-ip-completed" "$root/run/release-stuck-ip"
env $common_env MOCK_IP_STUCK=1 sh "$actor" recover > "$root/stuck.log" 2>&1 & holder=$!
i=0; while [ ! -f "$root/run/stuck-ip-started" ] && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/stuck-ip-started" ] || { echo stuck_ip_not_started >&2; exit 1; }
kill -KILL "$holder" 2>/dev/null || :
wait "$holder" 2>/dev/null || :
if flock -n "$root/tmp/run/wmesh-relay39-dual-recovery/recover.lock" true; then echo unsafe_second_writer_granted >&2; exit 1; fi
if recover > "$root/overlap.log" 2>&1; then echo overlapping_recovery_accepted >&2; exit 1; fi
[ ! -f "$root/run/stuck-ip-completed" ] || { echo stuck_ip_unexpectedly_completed >&2; exit 1; }
: > "$root/run/release-stuck-ip"
i=0; while [ ! -f "$root/run/stuck-ip-completed" ] && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/stuck-ip-completed" ] || { echo stuck_ip_did_not_complete >&2; exit 1; }
i=0; while ! flock -n "$root/tmp/run/wmesh-relay39-dual-recovery/recover.lock" true && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
[ "$i" -lt 30 ] || { echo lock_still_pinned_after_child_exit >&2; exit 1; }
recover >/dev/null
echo dual_sameboot_sigkill_late_child_serialized=passed

# Repeat with an actual mutator: the init stop child is delayed before it
# removes candidate-running. A second rollback must not start while that
# stop can still run, even after its recover parent receives SIGKILL.
echo maintenance_verified > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
: > "$root/run/candidate-running"
rm -f "$root/run/old-running" "$root/run/stuck-stop-started" "$root/run/stuck-stop-completed" "$root/run/release-stuck-stop"
env $common_env MOCK_INIT_STOP_STUCK=1 sh "$actor" recover > "$root/stuck-stop.log" 2>&1 & holder=$!
i=0; while [ ! -f "$root/run/stuck-stop-started" ] && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/stuck-stop-started" ] || { echo stuck_stop_not_started >&2; exit 1; }
kill -KILL "$holder" 2>/dev/null || :
wait "$holder" 2>/dev/null || :
if recover > "$root/overlap-stop.log" 2>&1; then echo overlapping_stop_recovery_accepted >&2; exit 1; fi
[ -f "$root/run/candidate-running" ] && [ ! -f "$root/run/stuck-stop-completed" ] || { echo stop_mutated_early >&2; exit 1; }
: > "$root/run/release-stuck-stop"
i=0; while [ ! -f "$root/run/stuck-stop-completed" ] && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/stuck-stop-completed" ] || { echo stuck_stop_did_not_complete >&2; exit 1; }
i=0; while ! flock -n "$root/tmp/run/wmesh-relay39-dual-recovery/recover.lock" true && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
[ "$i" -lt 30 ] || { echo stop_lock_still_pinned >&2; exit 1; }
recover >/dev/null
[ "$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')" = "$old" ]
echo dual_sameboot_sigkill_late_mutator_serialized=passed

# The independent reaper may terminate only descendants with the exact
# transaction tag and inherited recovery-lock FD. A blocked stop must not
# complete after the parent has died and a new transaction begins.
echo maintenance_verified > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
: > "$root/run/candidate-running"
rm -f "$root/run/old-running" "$root/run/stuck-stop-started" "$root/run/stuck-stop-completed" "$root/run/release-stuck-stop"
env $common_env MOCK_INIT_STOP_STUCK=1 sh "$actor" recover > "$root/reap-stop.log" 2>&1 & holder=$!
i=0; while [ ! -f "$root/run/stuck-stop-started" ] && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/stuck-stop-started" ] || { echo reap_stop_not_started >&2; exit 1; }
kill -KILL "$holder" 2>/dev/null || :
wait "$holder" 2>/dev/null || :
env $common_env sh "$actor" reap > "$root/reap.log" 2>&1 || { cat "$root/reap.log" >&2; echo orphan_reap_failed >&2; exit 1; }
flock -n "$root/tmp/run/wmesh-relay39-dual-recovery/recover.lock" true || { echo orphan_lock_not_drained >&2; exit 1; }
[ -f "$root/run/candidate-running" ] && [ ! -f "$root/run/stuck-stop-completed" ] || { echo orphan_stop_mutated_after_reap >&2; exit 1; }
if recover DUAL_RECOVERY_VM_PROCD_WAIT_S=1 >/dev/null 2>&1; then echo reaped_stop_assumed_complete >&2; exit 1; fi
rm -f "$root/run/candidate-running"
recover >/dev/null
[ "$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')" = "$old" ]
echo dual_sameboot_exact_orphan_reap=passed

# The actor now faces real OpenWrt procd. Its service stop returns before a
# TERM-delayed worker exits; the actor must keep FD8 and its durable stop
# receipt until both the instance and exact worker PID have disappeared.
[ ! -e "$fixture_unit" ] && [ "$(/bin/ubus -S call service list '{"name":"wmeshd"}')" = '{}' ] || { echo real_procd_fixture_collision >&2; exit 1; }
printf '#!/bin/sh\nDUAL_RECOVERY_TEST_ROOT=%s\nMOCK_REAL_PROCD_TERM_DELAY_S=3\n' "$root" > "$root/mock/procd-worker"
cat >> "$root/mock/procd-worker" <<'MOCK'
event() { printf 'mono=%s event=%s pid=%s\n' "$(cut -d' ' -f1 /proc/uptime)" "$1" "$$" >> "$DUAL_RECOVERY_TEST_ROOT/run/real-procd-events"; }
start=$(awk '{print $22}' "/proc/$$/stat")
printf '%s %s\n' "$$" "$start" > "$DUAL_RECOVERY_TEST_ROOT/run/candidate-pid"
: > "$DUAL_RECOVERY_TEST_ROOT/run/candidate-running"
event worker_started
trap 'event term_received; : > "$DUAL_RECOVERY_TEST_ROOT/run/procd-term"; sleep "${MOCK_REAL_PROCD_TERM_DELAY_S:-3}"; rm -f "$DUAL_RECOVERY_TEST_ROOT/run/candidate-running"; : > "$DUAL_RECOVERY_TEST_ROOT/run/procd-late"; event worker_exit; exit 0' TERM
while :; do sleep 1; done
MOCK
cat > "$fixture_unit" <<EOF
#!/bin/sh /etc/rc.common
START=99
USE_PROCD=1
start_service() {
  procd_open_instance
  procd_set_param command /bin/sh $root/mock/procd-worker
  procd_set_param term_timeout 40
  procd_close_instance
}
EOF
chmod 700 "$root/mock/procd-worker" "$fixture_unit"
fixture_owned=1
echo maintenance_verified > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
rm -f "$root/run/old-running" "$root/run/candidate-running" "$root/run/candidate-pid" "$root/run/procd-term" "$root/run/procd-late"
"$fixture_unit" start
i=0; while [ ! -f "$root/run/candidate-pid" ] && [ "$i" -lt 200 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/candidate-pid" ] || {
  echo real_procd_worker_missing >&2
  service_json=$(/bin/ubus -S call service list '{"name":"wmeshd"}' 2>/dev/null || :)
  printf 'procd_pid=%s running=%s term_timeout=%s\n' \
    "$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.pid' 2>/dev/null || echo unknown)" \
    "$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.running' 2>/dev/null || echo unknown)" \
    "$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.term_timeout' 2>/dev/null || echo unknown)" >&2
  service_pid=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.pid' 2>/dev/null || :)
  case "$service_pid" in ''|*[!0-9]*) :;; *) printf 'procd_proc_state=%s exe=%s\n' "$(awk '{print $3}' "/proc/$service_pid/stat" 2>/dev/null || echo unknown)" "$(readlink "/proc/$service_pid/exe" 2>/dev/null || echo unknown)" >&2;; esac
  logread -e wmeshd 2>/dev/null | tail -n 8 >&2 || :
  exit 1
}
read -r ready_pid ready_start < "$root/run/candidate-pid"
i=0
while [ "$i" -lt 200 ]; do
  service_json=$(/bin/ubus -S call service list '{"name":"wmeshd"}') || { echo real_procd_service_read_failed >&2; exit 1; }
  service_pid=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.pid' 2>/dev/null || :)
  service_running=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.running' 2>/dev/null || :)
  service_term_timeout=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.term_timeout' 2>/dev/null || :)
  [ "$service_pid" = "$ready_pid" ] && [ "$service_running" = true ] && [ "$service_term_timeout" = 40 ] && break
  sleep 0.1; i=$((i+1))
done
[ "$i" -lt 200 ] || { echo real_procd_instance_not_ready >&2; exit 1; }
printf 'mono=%s event=instance_ready pid=%s\n' "$(cut -d' ' -f1 /proc/uptime)" "$ready_pid" >> "$root/run/real-procd-events"
env $common_env MOCK_REAL_PROCD=1 DUAL_RECOVERY_VM_PROCD_WAIT_S=25 sh "$actor" recover > "$root/real-procd.log" 2>&1 & holder=$!
i=0; while [ ! -f "$root/run/procd-term" ] && [ "$i" -lt 50 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/procd-term" ] || {
  echo real_procd_stop_not_sent >&2
  cat "$root/run/real-procd-events" >&2
  cat "$root/run/init-stop-output" >&2
  cat "$root/real-procd.log" >&2
  if /bin/ubus -S call service delete '{"name":"wmeshd"}' > "$root/run/direct-delete-output" 2>&1; then direct_rc=0; else direct_rc=$?; fi
  printf 'diagnostic_direct_delete_rc=%s\n' "$direct_rc" >&2
  cat "$root/run/direct-delete-output" >&2
  i=0; while [ ! -f "$root/run/procd-term" ] && [ "$i" -lt 30 ]; do sleep 0.1; i=$((i+1)); done
  printf 'diagnostic_term_after_direct_delete=%s\n' "$([ -f "$root/run/procd-term" ] && echo yes || echo no)" >&2
  exit 1
}
[ -f "$root/tmp/run/wmesh-relay39-dual-recovery/candidate.stop.owner" ] || { echo real_procd_receipt_missing >&2; exit 1; }
if recover MOCK_REAL_PROCD=1 > "$root/real-procd-overlap.log" 2>&1; then echo real_procd_second_writer_accepted >&2; exit 1; fi
wait "$holder" || { cat "$root/run/real-procd-events" >&2; cat "$root/real-procd.log" >&2; echo real_procd_recovery_failed >&2; exit 1; }
[ -f "$root/run/procd-late" ] && [ ! -f "$root/tmp/run/wmesh-relay39-dual-recovery/candidate.stop.owner" ] || { echo real_procd_not_settled >&2; exit 1; }
[ "$(/bin/ubus -S call service list '{"name":"wmeshd"}')" = '{}' ] || { echo real_procd_instance_remained >&2; exit 1; }
[ "$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')" = "$old" ]
echo dual_sameboot_real_procd_stop_serialized=passed

# The next real procd worker takes longer than the production 25-second
# settle window. Timeout must retain the exact stop receipt, forbid a second
# stop or old-binary publication, and permit retry only after PID/instance
# cessation is independently observed.
sed -i 's/MOCK_REAL_PROCD_TERM_DELAY_S=3/MOCK_REAL_PROCD_TERM_DELAY_S=28/' "$root/mock/procd-worker"
echo maintenance_verified > "$root/tmp/run/wmesh-relay39-dual-recovery/stage"
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
rm -f "$root/run/old-running" "$root/run/candidate-running" "$root/run/candidate-pid" "$root/run/procd-term" "$root/run/procd-late" "$root/run/real-stop-branch"
"$fixture_unit" start
i=0
while [ "$i" -lt 200 ]; do
  if [ -f "$root/run/candidate-pid" ]; then
    read -r ready_pid ready_start < "$root/run/candidate-pid"
    service_json=$(/bin/ubus -S call service list '{"name":"wmeshd"}') || { echo long_procd_service_read_failed >&2; exit 1; }
    service_pid=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.pid' 2>/dev/null || :)
    service_running=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.running' 2>/dev/null || :)
    service_term_timeout=$(printf '%s\n' "$service_json" | jsonfilter -e '@.wmeshd.instances.*.term_timeout' 2>/dev/null || :)
    [ "$service_pid" = "$ready_pid" ] && [ "$service_running" = true ] && [ "$service_term_timeout" = 40 ] && break
  fi
  sleep 0.1; i=$((i+1))
done
[ "$i" -lt 200 ] || { echo long_procd_instance_not_ready >&2; exit 1; }
before=$(wc -l < "$root/run/stop-count")
if recover MOCK_REAL_PROCD=1 DUAL_RECOVERY_VM_PROCD_WAIT_S=25 > "$root/real-procd-long.log" 2>&1; then echo long_procd_timeout_accepted >&2; exit 1; fi
[ "$(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" = maintenance_verified ] &&
[ -f "$root/tmp/run/wmesh-relay39-dual-recovery/candidate.stop.owner" ] &&
[ "$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')" = "$new" ] || { echo long_procd_quarantine_missing >&2; exit 1; }
if recover MOCK_REAL_PROCD=1 DUAL_RECOVERY_VM_PROCD_WAIT_S=1 >/dev/null 2>&1; then echo long_procd_second_writer_accepted >&2; exit 1; fi
[ "$(wc -l < "$root/run/stop-count")" = "$((before + 1))" ] || { echo long_procd_second_stop_issued >&2; exit 1; }
i=0; while [ ! -f "$root/run/procd-late" ] && [ "$i" -lt 350 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/procd-late" ] || { echo long_procd_worker_never_exited >&2; exit 1; }
recover MOCK_REAL_PROCD=1 DUAL_RECOVERY_VM_PROCD_WAIT_S=25 >/dev/null
[ ! -f "$root/tmp/run/wmesh-relay39-dual-recovery/candidate.stop.owner" ] &&
[ "$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')" = "$old" ] || { echo long_procd_retry_not_restored >&2; exit 1; }
echo dual_sameboot_real_procd_timeout_quarantine_retry=passed
tail -n 18 "$root/run/real-procd-events"
rm -f "$fixture_unit"
fixture_owned=0

# Arm a detached watcher, then simulate candidate exit before its deadline.
# It must restart the exact candidate promptly and later perform recovery.
printf 'candidate-binary\n' > "$root/usr/sbin/wmeshd"
chmod 700 "$root/usr/sbin/wmeshd"
rm -f "$root/run/old-running" "$root/tmp/run/wmesh-relay39-dual-route/maintenance" \
	"$root/etc/wmeshd/relay39-dual-route.boot-restored"
: > "$root/run/candidate-running"
rm -rf "$root/tmp/run/wmesh-relay39-dual-recovery"
env $common_env DUAL_RECOVERY_VM_DEADLINE_S=10 sh "$actor" arm > "$root/arm.log"
: > "$root/run/fail-check-once"
i=0; while [ -f "$root/run/fail-check-once" ] && [ "$i" -lt 60 ]; do sleep 0.1; i=$((i+1)); done
[ ! -f "$root/run/fail-check-once" ] || { echo watcher_did_not_retry_pending_read >&2; exit 1; }
read -r watch_pid watch_start watch_boot < "$root/tmp/run/wmesh-relay39-dual-recovery/ready"
kill -0 "$watch_pid" 2>/dev/null || { echo watcher_exited_on_transient_read >&2; exit 1; }
rm -f "$root/run/candidate-running"
i=0
while [ ! -f "$root/run/candidate-running" ] && [ "$i" -lt 70 ]; do sleep 0.1; i=$((i+1)); done
[ -f "$root/run/candidate-running" ] || { echo early_candidate_crash_not_restarted >&2; exit 1; }
i=0
while [ "$(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" != restored_pending_external ] && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done
[ "$(cat "$root/tmp/run/wmesh-relay39-dual-recovery/stage")" = restored_pending_external ] || {
	echo detached_watchdog_failed >&2
	cat "$root/tmp/run/wmesh-relay39-dual-recovery/watch.log" >&2; exit 1;
}
[ "$(sha256sum "$root/usr/sbin/wmeshd" | awk '{print $1}')" = "$old" ]
echo dual_sameboot_detached_watch_and_early_crash=passed
