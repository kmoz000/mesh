#!/bin/sh
# Disposable OpenWrt QEMU VM only. Exercises the unchanged full-survey v3 actor.
set -eu
actor_source=${1:?actor source}
init_source=${2:?6g init source}
init5g_source=${3:?5g init source}
sentinel=/tmp/wmesh-disposable-vm-authorized
if [ "$(id -u)" != 0 ] || ! grep -qi openwrt /etc/os-release ||
   [ ! -f "$sentinel" ] || [ -L "$sentinel" ] ||
   [ "$(stat -c '%u:%a' "$sentinel" 2>/dev/null)" != 0:600 ] ||
   [ "$(cat "$sentinel")" != I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ]; then
  echo disposable_openwrt_vm_sentinel_required >&2; exit 1
fi
if [ -e /sys/class/net/wmbhsta0 ] || [ -e /sys/class/net/wmbhsta1 ] ||
   [ -e /sys/class/net/eth5 ] ||
   lsmod | grep -Eq '^(wifi_3_0|qca_ol)[[:space:]]' ||
   ! { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
       tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } ||
   ! ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1; then
  echo virtual_hardware_not_verified >&2; exit 1
fi
[ -f "$actor_source" ] && [ -f "$init_source" ] && [ -f "$init5g_source" ] || exit 1
command -v ubus >/dev/null && command -v procd >/dev/null &&
command -v jsonfilter >/dev/null && command -v flock >/dev/null || exit 1
sleep 0.1 >/dev/null 2>&1 || exit 1
stage=/tmp/wmesh-qsdk-survey-full-v3
state=/tmp/run/wmesh-qsdk-survey-full-v3-6g
service=wmesh-qsdk-survey-full-watch-v3-6g
band=6g
actor=$stage/server.sh
init=$stage/$service
fixture=$stage/mock
[ ! -e /tmp/run/wmesh-qsdk-survey-server-5g ] &&
[ ! -e /tmp/run/wmesh-qsdk-survey-server-6g ] &&
[ ! -e /tmp/run/wmesh-qsdk-survey-full-v2-6g ] &&
[ ! -e /tmp/run/wmesh-qsdk-survey-full-v2-5g ] &&
[ ! -e /tmp/wmesh-qsdk-survey-full-v2 ] || {
  echo legacy_fixture_collision >&2; exit 1;
}
[ ! -e "$stage" ] && [ ! -e "$state" ] &&
[ "$(ubus -S call service list "{\"name\":\"$service\"}")" = '{}' ] || {
  echo vm_collision >&2; exit 1;
}
real_awk=$(command -v awk)
real_nohup=$(command -v nohup)
real_flock=$(command -v flock)
real_iperf=$(command -v iperf3)
mkdir -m 700 "$stage"
mkdir -m 700 "$fixture"
cp "$actor_source" "$actor"
printf '%s\n' "$(sha256sum "$actor" | awk '{print $1}')" > "$stage/sha256"
chmod 600 "$stage/sha256"
chmod 755 "$actor"
REAL_AWK="$real_awk" REAL_NOHUP="$real_nohup" REAL_FLOCK="$real_flock" awk -v mock="$fixture" '
  { print }
  /procd_set_param command / { print "\tprocd_set_param env PATH=" mock ":/usr/sbin:/usr/bin:/sbin:/bin SURVEY_VM_FIXTURE=" mock " REAL_AWK=" ENVIRON["REAL_AWK"] " REAL_NOHUP=" ENVIRON["REAL_NOHUP"] " REAL_FLOCK=" ENVIRON["REAL_FLOCK"] }
' "$init_source" > "$init"
chmod 755 "$init"
init5g=$stage/wmesh-qsdk-survey-full-watch-v3-5g
REAL_AWK="$real_awk" REAL_NOHUP="$real_nohup" REAL_FLOCK="$real_flock" awk -v mock="$fixture" '
  { print }
  /procd_set_param command / { print "\tprocd_set_param env PATH=" mock ":/usr/sbin:/usr/bin:/sbin:/bin SURVEY_VM_FIXTURE=" mock " REAL_AWK=" ENVIRON["REAL_AWK"] " REAL_NOHUP=" ENVIRON["REAL_NOHUP"] " REAL_FLOCK=" ENVIRON["REAL_FLOCK"] }
' "$init5g_source" > "$init5g"
chmod 755 "$init5g"
cat > "$fixture/ip" <<'MOCK'
#!/bin/sh
case "$*" in
'-o -4 addr show dev wmbhsta0') echo '3: wmbhsta0 inet 10.98.99.2/30 brd 10.98.99.3 scope global wmbhsta0';;
'-o -4 addr show dev wmbhsta1') echo '4: wmbhsta1 inet 10.99.99.2/30 brd 10.99.99.3 scope global wmbhsta1';;
'-4 route get 10.98.99.1 from 10.98.99.2') echo '10.98.99.1 from 10.98.99.2 dev wmbhsta0';;
'-4 route get 10.99.99.1 from 10.99.99.2') echo '10.99.99.1 from 10.99.99.2 dev wmbhsta1';;
'-4 route show default')
  echo 'default via 10.98.99.1 dev wmbhsta0 metric 100'
  echo 'default via 10.99.99.1 dev wmbhsta1 metric 300'
  echo 'default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500';;
'-4 route get 1.1.1.1') echo '1.1.1.1 via 10.98.99.1 dev wmbhsta0 src 10.98.99.2';;
*) exit 2;;
esac
MOCK
cat > "$fixture/iptables" <<'MOCK'
#!/bin/sh
[ "$*" = '-w 2 -S INPUT' ] || exit 2
: >> "$SURVEY_VM_FIXTURE/iptables-calls"
echo '-P INPUT ACCEPT'
MOCK
cat > "$fixture/awk" <<'MOCK'
#!/bin/sh
case "$*" in
*'/proc/net/tcp'*)
  port_free_query=no
  case "$*" in *':1451$'*) port_free_query=yes;; esac
  if [ ! -f "$SURVEY_VM_FIXTURE/listener" ]; then
    [ "$port_free_query" = yes ]; exit $?
  fi
  read -r p s < "$SURVEY_VM_FIXTURE/listener" || exit 2
  if [ ! -r "/proc/$p/stat" ]; then
    rm -f "$SURVEY_VM_FIXTURE/listener"
    [ "$port_free_query" = yes ]; exit $?
  fi
  observed=$($REAL_AWK '{print $22}' "/proc/$p/stat") || exit 1
  state=$($REAL_AWK '{print $3}' "/proc/$p/stat") || exit 1
  if [ "$observed" != "$s" ] || [ "$state" = Z ] || [ "$state" = X ]; then
    rm -f "$SURVEY_VM_FIXTURE/listener"
    [ "$port_free_query" = yes ]; exit $?
  fi
  [ "$port_free_query" != yes ]; exit $?;;
esac
exec "$REAL_AWK" "$@"
MOCK
cat > "$fixture/nohup" <<'MOCK'
#!/bin/sh
if [ -f "$SURVEY_VM_FIXTURE/block-spawn" ]; then
  : > "$SURVEY_VM_FIXTURE/pre-receipt-entered"
  while [ ! -f "$SURVEY_VM_FIXTURE/release-spawn" ]; do sleep 0.1; done
fi
exec "$REAL_NOHUP" "$@"
MOCK
cat > "$fixture/flock" <<'MOCK'
#!/bin/sh
if [ "$*" = '-n 9' ]; then
  if ! "$REAL_FLOCK" "$@"; then
    : > "$SURVEY_VM_FIXTURE/admission-contended"
    exit 1
  fi
  if [ -f "$SURVEY_VM_FIXTURE/block-admission" ] &&
     [ ! -f "$SURVEY_VM_FIXTURE/admission-entered" ]; then
    : > "$SURVEY_VM_FIXTURE/admission-entered"
    while [ ! -f "$SURVEY_VM_FIXTURE/release-admission" ]; do sleep 0.1; done
  fi
  exit 0
fi
exec "$REAL_FLOCK" "$@"
MOCK
cat > "$fixture/iperf3" <<'MOCK'
#!/bin/sh
case "$*" in
*'-s -1 -J -B 10.98.99.2 --bind-dev wmbhsta0 -p 5201'*) :;;
*'-s -1 -J -B 10.99.99.2 --bind-dev wmbhsta1 -p 5201'*) :;;
*) exit 2;;
esac
printf '%s %s\n' "$$" "$(sed 's/^.*) //' /proc/$$/stat | "$REAL_AWK" '{print $20}')" > "$SURVEY_VM_FIXTURE/listener"
if [ -f "$SURVEY_VM_FIXTURE/ignore-term" ]; then
  trap '' TERM
else
  trap 'rm -f "$SURVEY_VM_FIXTURE/listener"; exit 0' TERM
fi
while [ ! -f "$SURVEY_VM_FIXTURE/complete" ]; do sleep 0.1; done
rm -f "$SURVEY_VM_FIXTURE/listener"
echo '{"end":{"sum_received":{"sender":false,"bytes":1,"packets":1,"lost_packets":0}}}'
MOCK
chmod 700 "$fixture/ip" "$fixture/iptables" "$fixture/awk" "$fixture/nohup" "$fixture/flock" "$fixture/iperf3"
guard_stub=/usr/libexec/wmesh-third-5g-uplink-guard
[ ! -e "$guard_stub" ] && [ ! -L "$guard_stub" ] || { echo vm_guard_collision >&2; exit 1; }
mkdir -p /usr/libexec
cat > "$guard_stub" <<'MOCK'
#!/bin/sh
[ "$1" = verify ] || exit 2
: >> "$SURVEY_VM_FIXTURE/guard-calls"
[ ! -f "$SURVEY_VM_FIXTURE/guard-deny" ]
MOCK
chmod 700 "$guard_stub"
export PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" SURVEY_VM_FIXTURE="$fixture" REAL_AWK="$real_awk" REAL_NOHUP="$real_nohup" REAL_FLOCK="$real_flock"
receipt_exited() {
  [ -f "$1" ] && [ ! -L "$1" ] || return 1
  read -r p s extra < "$1" || return 1
  case "$p:$s" in *[!0-9:]*|:*|*:) return 1;; esac
  [ -z "${extra:-}" ] || return 1
  [ ! -e "/proc/$p" ] && return 0
  [ -r "/proc/$p/stat" ] || return 1
  now=$($real_awk '{print $22}' "/proc/$p/stat") || return 1
  [ "$now" != "$s" ] && return 0
  case "$($real_awk '{print $3}' "/proc/$p/stat")" in Z|X) return 0;; esac
  return 1
}
service_absent() { [ "$(ubus -S call service list "{\"name\":\"$service\"}")" = '{}' ]; }
watcher_exited() {
  [ -f "$state/watch.ready" ] || return 1
  read -r old_boot old_pid old_start < "$state/watch.ready" || return 1
  printf '%s %s\n' "$old_pid" "$old_start" > "$fixture/watch-receipt"
  receipt_exited "$fixture/watch-receipt"
}
wait_for() {
  n=0
  while ! "$1" && [ "$n" -lt 200 ]; do sleep 0.1; n=$((n+1)); done
  if ! "$1"; then
    echo "vm_timeout=$1" >&2
    [ ! -d "$state" ] || ls -la "$state" >&2
    [ ! -f "$fixture/start3.out" ] || tail -20 "$fixture/start3.out" >&2
    [ ! -f "$state/server.pid" ] || cat "$state/server.pid" >&2
    [ ! -f "$fixture/listener" ] || cat "$fixture/listener" >&2
    exit 1
  fi
}
ready() {
  [ -f "$state/watch.ready" ] || return 1
  read -r ready_boot ready_pid ready_start < "$state/watch.ready" || return 1
  [ "$ready_boot" = "$boot" ] &&
  tr '\000' '\n' < "/proc/$ready_pid/environ" | grep -Fxq "SURVEY_VM_FIXTURE=$fixture" &&
  tr '\000' '\n' < "/proc/$ready_pid/environ" | grep -Fxq "PATH=$fixture:/usr/sbin:/usr/bin:/sbin:/bin" &&
  sh "$actor" status 6g | grep -Fq 'watch_owned=yes'
}
stopped() { sh "$actor" verify "$band" >/dev/null 2>&1; }
cleanup() {
  [ ! -e "$init" ] || "$init" stop >/dev/null 2>&1 || :
  [ ! -e "${legacy_init:-}" ] || "$legacy_init" stop >/dev/null 2>&1 || :
  [ ! -e "${prior_v2_init:-}" ] || "$prior_v2_init" stop >/dev/null 2>&1 || :
  if [ -n "${real_server_pid:-}" ] && [ -n "${real_server_start:-}" ] &&
     [ -r "/proc/$real_server_pid/stat" ] &&
     [ "$($real_awk '{print $22}' "/proc/$real_server_pid/stat")" = "$real_server_start" ]; then
    kill -TERM "$real_server_pid" 2>/dev/null || :
  fi
  [ ! -e "$guard_stub" ] || rm -f "$guard_stub"
  if [ -f "$state/server.pid" ] && ! receipt_exited "$state/server.pid"; then
    echo vm_server_unresolved_at="$stage" >&2; return
  fi
  if [ -f "$state/watch.ready" ] && ! watcher_exited; then
    echo vm_watcher_unresolved_at="$stage" >&2; return
  fi
  service_absent && [ ! -f "$fixture/listener" ] && [ ! -f "$state/quarantined" ] || {
    echo vm_state_unresolved_at="$stage" >&2; return;
  }
  [ "${legacy_fixture_created:-no}" != yes ] || rm -rf /tmp/run/wmesh-qsdk-survey-server-5g
  [ "${legacy_stage_created:-no}" != yes ] || rm -rf /tmp/wmesh-qsdk-survey-server
  [ "${prior_v2_fixture_created:-no}" != yes ] || rm -rf /tmp/run/wmesh-qsdk-survey-full-v2-6g
  [ "${prior_v2_stage_created:-no}" != yes ] || rm -rf /tmp/wmesh-qsdk-survey-full-v2
  rm -rf "$stage" "$state"
}
trap cleanup EXIT
# A retained v1 state is allowed only when it is same-boot, disarmed and
# stopped, with both exact old PIDs exited and both old services absent.
boot=$(cat /proc/sys/kernel/random/boot_id)
sh "$actor" preflight 6g > "$fixture/v2-no-legacy.out"
legacy_state=/tmp/run/wmesh-qsdk-survey-server-5g
mkdir -m 700 "$legacy_state"
legacy_fixture_created=yes
printf '%s\n' "$boot" > "$legacy_state/active"
: > "$legacy_state/disarmed"
: > "$legacy_state/stopped"
[ ! -e /proc/99999998 ] && [ ! -e /proc/99999999 ] || exit 1
printf '99999999 1\n' > "$legacy_state/server.pid"
printf '%s 99999998 1\n' "$boot" > "$legacy_state/watch.ready"
legacy_stage=/tmp/wmesh-qsdk-survey-server
[ ! -e "$legacy_stage" ] && [ ! -L "$legacy_stage" ] || exit 1
mkdir -m 700 "$legacy_stage"
legacy_stage_created=yes
for legacy_file in server.sh wmesh-qsdk-survey-watch-6g wmesh-qsdk-survey-watch-5g; do
  printf 'retained v1 staged file\n' > "$legacy_stage/$legacy_file"
  chmod 755 "$legacy_stage/$legacy_file"
done
if sh "$actor" preflight 6g > "$fixture/v2-legacy-runnable.out" 2>&1; then
  echo runnable_legacy_stage_accepted >&2; exit 1
fi
for legacy_file in server.sh wmesh-qsdk-survey-watch-6g wmesh-qsdk-survey-watch-5g; do
  mv "$legacy_stage/$legacy_file" "$legacy_stage/$legacy_file.retired"
done
sh "$actor" preflight 6g > "$fixture/v2-legacy-disarmed.out"
echo survey_v3_vm_v1_runnable_stage_rejected=passed
echo survey_v3_vm_retained_v1_disarmed_accepted=passed
rm "$legacy_state/disarmed"
if sh "$actor" preflight 6g > "$fixture/v2-legacy-active.out" 2>&1; then
  echo active_legacy_state_accepted >&2; exit 1
fi
: > "$legacy_state/disarmed"
legacy_init=$stage/wmesh-qsdk-survey-watch-5g
cat > "$legacy_init" <<'MOCK'
#!/bin/sh /etc/rc.common
START=99
USE_PROCD=1
start_service() {
  procd_open_instance
  procd_set_param command /bin/sleep 30
  procd_close_instance
}
MOCK
chmod 700 "$legacy_init"
"$legacy_init" start
legacy_service_present() {
  [ "$(ubus -S call service list '{"name":"wmesh-qsdk-survey-watch-5g"}')" != '{}' ]
}
legacy_service_absent() {
  [ "$(ubus -S call service list '{"name":"wmesh-qsdk-survey-watch-5g"}')" = '{}' ]
}
wait_for legacy_service_present
if sh "$actor" preflight 6g > "$fixture/v2-legacy-service.out" 2>&1; then
  echo active_legacy_service_accepted >&2; exit 1
fi
"$legacy_init" stop
wait_for legacy_service_absent
echo survey_v3_vm_v1_overlap_rejected=passed
# V3 must also reject any runnable, active or unknown retained V2 trial.
prior_v2_state=/tmp/run/wmesh-qsdk-survey-full-v2-6g
prior_v2_stage=/tmp/wmesh-qsdk-survey-full-v2
mkdir -m 700 "$prior_v2_state" "$prior_v2_stage"
prior_v2_fixture_created=yes
prior_v2_stage_created=yes
printf '%s\n' "$boot" > "$prior_v2_state/active"
: > "$prior_v2_state/disarmed"
: > "$prior_v2_state/stopped"
printf '99999997 1\n' > "$prior_v2_state/server.pid"
printf '%s 99999996 1\n' "$boot" > "$prior_v2_state/watch.ready"
[ ! -e /proc/99999996 ] && [ ! -e /proc/99999997 ] || exit 1
for old_file in server.sh wmesh-qsdk-survey-full-watch-v2-6g wmesh-qsdk-survey-full-watch-v2-5g; do
  printf 'retained v2 staged file\n' > "$prior_v2_stage/$old_file"
  chmod 755 "$prior_v2_stage/$old_file"
done
if sh "$actor" preflight 6g > "$fixture/v3-v2-runnable.out" 2>&1; then
  echo runnable_prior_v2_stage_accepted >&2; exit 1
fi
for old_file in server.sh wmesh-qsdk-survey-full-watch-v2-6g wmesh-qsdk-survey-full-watch-v2-5g; do
  mv "$prior_v2_stage/$old_file" "$prior_v2_stage/$old_file.retired"
done
sh "$actor" preflight 6g > "$fixture/v3-v2-disarmed.out"
echo survey_v3_vm_v2_runnable_stage_rejected=passed
echo survey_v3_vm_retained_v2_disarmed_accepted=passed
rm "$prior_v2_state/disarmed"
if sh "$actor" preflight 6g > "$fixture/v3-v2-active.out" 2>&1; then
  echo active_prior_v2_state_accepted >&2; exit 1
fi
: > "$prior_v2_state/disarmed"
prior_v2_init=$stage/wmesh-qsdk-survey-full-watch-v2-6g
cat > "$prior_v2_init" <<'MOCK'
#!/bin/sh /etc/rc.common
START=99
USE_PROCD=1
start_service() {
  procd_open_instance
  procd_set_param command /bin/sleep 30
  procd_close_instance
}
MOCK
chmod 700 "$prior_v2_init"
"$prior_v2_init" start
prior_v2_service_present() {
  [ "$(ubus -S call service list '{"name":"wmesh-qsdk-survey-full-watch-v2-6g"}')" != '{}' ]
}
prior_v2_service_absent() {
  [ "$(ubus -S call service list '{"name":"wmesh-qsdk-survey-full-watch-v2-6g"}')" = '{}' ]
}
wait_for prior_v2_service_present
if sh "$actor" preflight 6g > "$fixture/v3-v2-service.out" 2>&1; then
  echo active_prior_v2_service_accepted >&2; exit 1
fi
"$prior_v2_init" stop
wait_for prior_v2_service_absent
echo survey_v3_vm_v2_overlap_rejected=passed
# Hold one 6G admission lock while a concurrent 5G start attempts admission.
# The second caller must observe real lock contention and fail without state.
: > "$fixture/block-admission"
sh "$actor" start 6g > "$fixture/concurrent-first.out" 2>&1 & first=$!
admission_entered() { [ -f "$fixture/admission-entered" ] && [ ! -e "$state" ]; }
wait_for admission_entered
sh "$actor" start 5g > "$fixture/concurrent-second.out" 2>&1 & second=$!
admission_contended() { [ -f "$fixture/admission-contended" ]; }
wait_for admission_contended
if wait "$second"; then echo concurrent_second_started >&2; exit 1; fi
grep -Fq 'survey_server_error=admission_lock_failed' "$fixture/concurrent-second.out" || exit 1
[ ! -e /tmp/run/wmesh-qsdk-survey-full-v3-5g ] || exit 1
: > "$fixture/release-admission"
wait "$first"
sh "$actor" stop 6g >/dev/null
wait_for stopped
sh "$actor" disarm 6g >/dev/null
service_absent || exit 1
echo survey_v3_vm_concurrent_admission_rejected=passed
rm -rf "$state"
rm -f "$fixture/block-admission" "$fixture/admission-entered" "$fixture/admission-contended" "$fixture/release-admission"
# Stop before any launch: watcher must finish an empty trial and disarm.
mkdir -m 700 "$state"
printf '%s\n' "$boot" > "$state/active"
printf '%s\n' "$(( $($real_awk '{print int($1)}' /proc/uptime) + 30 ))" > "$state/deadline"
"$init" start
wait_for ready
sh "$actor" stop 6g >/dev/null
wait_for stopped
sh "$actor" disarm 6g >/dev/null
service_absent || exit 1
echo survey_v3_vm_stop_before_launch=passed
if sh "$actor" start 6g > "$fixture/v2-replay.out" 2>&1; then
  echo v2_one_shot_replayed >&2; exit 1
fi
echo survey_v3_vm_replay_rejected=passed
rm -rf "$state"
# Kill caller in the intent-to-receipt gap; the watcher must quarantine then
# drain the late exact child. This also simulates client SSH loss.
: > "$fixture/block-spawn"
sh "$actor" start 6g > "$fixture/start.out" 2>&1 & caller=$!
entered() { [ -f "$state/launch.intent" ] && [ -f "$fixture/pre-receipt-entered" ] && [ ! -e "$state/server.pid" ]; }
wait_for entered
kill -KILL "$caller" 2>/dev/null || :
sh "$actor" stop 6g >/dev/null
quarantined() { [ -f "$state/quarantined" ] && [ ! -f "$state/stopped" ]; }
wait_for quarantined
: > "$fixture/release-spawn"
wait_for stopped
receipt_exited "$state/server.pid" || { echo late_child_not_exited >&2; exit 1; }
sh "$actor" disarm 6g >/dev/null
service_absent || exit 1
echo survey_v3_vm_late_child_cleanup=passed
rm -rf "$state"
rm -f "$fixture/block-spawn" "$fixture/release-spawn" "$fixture/pre-receipt-entered"
# Fresh one-shot run, then kill watcher and require procd replacement.
sh "$actor" start 6g > "$fixture/start2.out" 2>&1
read -r old_boot old_pid old_start < "$state/watch.ready"
kill -KILL "$old_pid"
restarted() {
  [ -f "$state/watch.ready" ] || return 1
  read -r new_boot new_pid new_start < "$state/watch.ready" || return 1
  [ "$new_boot" = "$boot" ] && [ "$new_pid" != "$old_pid" ] && ready
}
wait_for restarted
sh "$actor" stop 6g >/dev/null
wait_for stopped
receipt_exited "$state/server.pid" || exit 1
sh "$actor" disarm 6g >/dev/null
service_absent || exit 1
echo survey_v3_vm_watcher_sigkill_respawn=passed
rm -rf "$state"
# A wrong starttime must never authorize killing a live process. The watcher
# quarantines, then exact receipt restoration permits cleanup of a TERM-resistant
# server via its bounded KILL fallback.
: > "$fixture/ignore-term"
sh "$actor" start 6g > "$fixture/start3.out" 2>&1
cp "$state/server.pid" "$fixture/server.pid.valid"
read -r live_pid live_start < "$state/server.pid"
printf '%s %s\n' "$live_pid" "$((live_start + 1))" > "$state/server.pid"
sh "$actor" stop 6g >/dev/null
wait_for quarantined
[ -f "$fixture/listener" ] && [ -r "/proc/$live_pid/stat" ] || {
  echo pid_reuse_guard_unproven >&2; exit 1;
}
cp "$fixture/server.pid.valid" "$state/server.pid"
wait_for stopped
receipt_exited "$state/server.pid" || { echo hung_server_not_killed >&2; exit 1; }
sh "$actor" disarm 6g >/dev/null
service_absent || exit 1
echo survey_v3_vm_pid_guard_and_hung_server=passed
rm -rf "$state"
# 5G admission must invoke its owner guard; a refused guard cannot create state.
state=/tmp/run/wmesh-qsdk-survey-full-v3-5g
service=wmesh-qsdk-survey-full-watch-v3-5g
band=5g
init=$init5g
: > "$fixture/guard-deny"
if sh "$actor" preflight 5g > "$fixture/guard-denied.out" 2>&1; then
  echo vm_5g_guard_failed_open >&2; exit 1
fi
[ ! -e "$state" ] && [ ! -f "$fixture/listener" ] || exit 1
rm -f "$fixture/guard-deny" "$fixture/complete" "$fixture/ignore-term"
sh "$actor" start 5g > "$fixture/start5g.out" 2>&1
before_guard=$(wc -l < "$fixture/guard-calls")
before_iptables=$(wc -l < "$fixture/iptables-calls")
sleep 2
[ "$(wc -l < "$fixture/guard-calls")" = "$before_guard" ] &&
[ "$(wc -l < "$fixture/iptables-calls")" = "$before_iptables" ] || {
  echo vm_5g_watcher_polled_xtables >&2; exit 1;
}
: > "$fixture/complete"
natural_start=$($real_awk '{printf "%.0f",$1*1000}' /proc/uptime)
natural_child_exited() { receipt_exited "$state/server.pid"; }
wait_for natural_child_exited
natural_end=$($real_awk '{printf "%.0f",$1*1000}' /proc/uptime)
[ "$((natural_end - natural_start))" -lt 3000 ] || {
  echo vm_5g_mock_json_exit_slow >&2; exit 1;
}
sh "$actor" stop 5g >/dev/null
wait_for stopped
sh "$actor" disarm 5g >/dev/null
service_absent && [ ! -f "$fixture/listener" ] || exit 1
grep -Fq '"sum_received"' "$state/server.log" || exit 1
echo survey_v3_vm_5g_guard_no_poll_natural_cleanup=passed
# Real iperf3 in the VM must produce sender and receiver JSON and release a
# loopback one-shot listener promptly. This checks the installed VM version,
# not the T2 firmware's 3.10.1 build or its radio driver.
"$real_iperf" --version | head -n 1 > "$fixture/real-iperf-version"
"$real_iperf" -s -1 -J -B 127.0.0.1 --bind-dev lo -p 52151 > "$fixture/real-server.json" 2> "$fixture/real-server.err" &
real_server_pid=$!
real_server_start=$($real_awk '{print $22}' "/proc/$real_server_pid/stat")
sleep 1
"$real_iperf" -c 127.0.0.1 -B 127.0.0.1 --bind-dev lo -u -b 1M -l 1200 -t 2 -p 52151 -J > "$fixture/real-client.json" 2> "$fixture/real-client.err"
real_start=$($real_awk '{printf "%.0f",$1*1000}' /proc/uptime)
real_server_done() {
  [ ! -r "/proc/$real_server_pid/stat" ] && return 0
  case "$($real_awk '{print $3}' "/proc/$real_server_pid/stat")" in Z|X) return 0;; esac
  return 1
}
wait_for real_server_done
real_end=$($real_awk '{printf "%.0f",$1*1000}' /proc/uptime)
[ "$((real_end - real_start))" -lt 3000 ] || { echo vm_real_iperf_json_exit_slow >&2; exit 1; }
wait "$real_server_pid"
[ "$(jsonfilter -i "$fixture/real-client.json" -e '@.end.sum_sent.sender')" = true ] &&
[ "$(jsonfilter -i "$fixture/real-server.json" -e '@.end.sum_received.sender')" = false ] || {
  echo vm_real_iperf_json_fields_missing >&2; exit 1;
}
received=$(jsonfilter -i "$fixture/real-server.json" -e '@.end.sum_received.bytes')
case "$received" in ''|*[!0-9]*) echo vm_real_iperf_bytes_invalid >&2; exit 1;; esac
[ "$received" -gt 0 ] || exit 1
if "$real_awk" '$2 ~ /:CBB7$/ && $4 == "0A" {found=1} END {exit !found}' /proc/net/tcp; then
  echo vm_real_iperf_listener_remains >&2; exit 1
fi
echo "survey_v3_vm_real_iperf_loopback_json=passed version=$(cat "$fixture/real-iperf-version")"
