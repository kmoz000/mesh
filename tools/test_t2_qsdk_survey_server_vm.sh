#!/bin/sh
# Disposable OpenWrt QEMU VM only. Exercises the unchanged relay server actor.
set -eu
actor_source=${1:?actor source}
init_source=${2:?6g init source}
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
[ -f "$actor_source" ] && [ -f "$init_source" ] || exit 1
command -v ubus >/dev/null && command -v procd >/dev/null &&
command -v jsonfilter >/dev/null && command -v flock >/dev/null || exit 1
sleep 0.1 >/dev/null 2>&1 || exit 1
stage=/tmp/wmesh-qsdk-survey-server
state=/tmp/run/wmesh-qsdk-survey-server-6g
service=wmesh-qsdk-survey-watch-6g
actor=$stage/server.sh
init=$stage/$service
fixture=$stage/mock
[ ! -e "$stage" ] && [ ! -e "$state" ] &&
[ "$(ubus -S call service list "{\"name\":\"$service\"}")" = '{}' ] || {
  echo vm_collision >&2; exit 1;
}
real_awk=$(command -v awk)
real_nohup=$(command -v nohup)
mkdir -m 700 "$stage"
mkdir -m 700 "$fixture"
cp "$actor_source" "$actor"
printf '%s\n' "$(sha256sum "$actor" | awk '{print $1}')" > "$stage/sha256"
chmod 600 "$stage/sha256"
chmod 755 "$actor"
REAL_AWK="$real_awk" REAL_NOHUP="$real_nohup" awk -v mock="$fixture" '
  { print }
  /procd_set_param command / { print "\tprocd_set_param env PATH=" mock ":/usr/sbin:/usr/bin:/sbin:/bin SURVEY_VM_FIXTURE=" mock " REAL_AWK=" ENVIRON["REAL_AWK"] " REAL_NOHUP=" ENVIRON["REAL_NOHUP"] }
' "$init_source" > "$init"
chmod 755 "$init"
cat > "$fixture/ip" <<'MOCK'
#!/bin/sh
case "$*" in
'-o -4 addr show dev wmbhsta0') echo '3: wmbhsta0 inet 10.98.99.2/30 brd 10.98.99.3 scope global wmbhsta0';;
'-4 route get 10.98.99.1 from 10.98.99.2') echo '10.98.99.1 from 10.98.99.2 dev wmbhsta0';;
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
echo '-P INPUT ACCEPT'
MOCK
cat > "$fixture/awk" <<'MOCK'
#!/bin/sh
case "$*" in
*'/proc/net/tcp'*)
  [ -f "$SURVEY_VM_FIXTURE/listener" ] || exit 1
  read -r p s < "$SURVEY_VM_FIXTURE/listener" || exit 1
  if [ ! -r "/proc/$p/stat" ]; then rm -f "$SURVEY_VM_FIXTURE/listener"; exit 1; fi
  observed=$($REAL_AWK '{print $22}' "/proc/$p/stat") || exit 1
  state=$($REAL_AWK '{print $3}' "/proc/$p/stat") || exit 1
  if [ "$observed" != "$s" ] || [ "$state" = Z ] || [ "$state" = X ]; then
    rm -f "$SURVEY_VM_FIXTURE/listener"; exit 1
  fi
  exit 0;;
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
cat > "$fixture/iperf3" <<'MOCK'
#!/bin/sh
case "$*" in *'-s -1 -J -B 10.98.99.2 --bind-dev wmbhsta0 -p 5201'*) :;; *) exit 2;; esac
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
chmod 700 "$fixture/ip" "$fixture/iptables" "$fixture/awk" "$fixture/nohup" "$fixture/iperf3"
export PATH="$fixture:/usr/sbin:/usr/bin:/sbin:/bin" SURVEY_VM_FIXTURE="$fixture" REAL_AWK="$real_awk" REAL_NOHUP="$real_nohup"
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
stopped() { sh "$actor" verify 6g >/dev/null 2>&1; }
cleanup() {
  [ ! -e "$init" ] || "$init" stop >/dev/null 2>&1 || :
  if [ -f "$state/server.pid" ] && ! receipt_exited "$state/server.pid"; then
    echo vm_server_unresolved_at="$stage" >&2; return
  fi
  if [ -f "$state/watch.ready" ] && ! watcher_exited; then
    echo vm_watcher_unresolved_at="$stage" >&2; return
  fi
  service_absent && [ ! -f "$fixture/listener" ] && [ ! -f "$state/quarantined" ] || {
    echo vm_state_unresolved_at="$stage" >&2; return;
  }
  rm -rf "$stage" "$state"
}
trap cleanup EXIT
# Stop before any launch: watcher must finish an empty trial and disarm.
mkdir -m 700 "$state"
boot=$(cat /proc/sys/kernel/random/boot_id)
printf '%s\n' "$boot" > "$state/active"
printf '%s\n' "$(( $($real_awk '{print int($1)}' /proc/uptime) + 30 ))" > "$state/deadline"
"$init" start
wait_for ready
sh "$actor" stop 6g >/dev/null
wait_for stopped
sh "$actor" disarm 6g >/dev/null
service_absent || exit 1
echo survey_vm_stop_before_launch=passed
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
echo survey_vm_late_child_cleanup=passed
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
echo survey_vm_watcher_sigkill_respawn=passed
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
echo survey_vm_pid_guard_and_hung_server=passed
