#!/bin/sh
# Disposable OpenWrt/QEMU lifecycle fixture. Mock leaves never send packets.
set -eu
supervisor=$1
mock_leaf=$2
sentinel=/tmp/wmesh-disposable-vm-authorized
if [ "$(id -u)" != 0 ] || ! grep -qi openwrt /etc/os-release ||
   [ ! -f "$sentinel" ] || [ -L "$sentinel" ] ||
   [ "$(stat -c '%u:%a' "$sentinel")" != 0:600 ] ||
   [ "$(cat "$sentinel")" != I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] ||
   [ -e /sys/class/net/wmbhsta0 ] || [ -e /sys/class/net/wmbhsta1 ] ||
   [ -e /sys/class/net/eth5 ] ||
   lsmod | grep -Eq '^(wifi_3_0|qca_ol)[[:space:]]' ||
   ! { cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
       tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } ||
   ! ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1; then
  echo disposable_openwrt_vm_sentinel_required >&2; exit 1
fi
for binary in "$supervisor" "$mock_leaf"; do
  [ -f "$binary" ] && [ ! -L "$binary" ] &&
  [ "$(stat -c '%u:%a' "$binary")" = 0:700 ] || exit 1
done
command -v usleep >/dev/null
usleep 100000
boot=$(cat /proc/sys/kernel/random/boot_id)
bridge_index=$(cat /sys/class/net/br-lan/ifindex)
[ -e /sys/class/net/wmbh1/ifindex ] || { echo vm_fake_wmbh1_missing >&2; exit 1; }
radio_index=$(cat /sys/class/net/wmbh1/ifindex)
[ "$bridge_index" -gt 0 ] && [ "$radio_index" -gt 0 ] || exit 1
base=/tmp/t2-v4-root-smoke-vm-evidence
[ ! -e "$base" ] && [ ! -L "$base" ] || exit 1
mkdir -m 700 "$base"
nonce=0102030405060708

prepare() {
  name=$1
  case_dir=/tmp/t2-v4-root-smoke-vm-$name
  [ ! -e "$case_dir" ] && [ ! -L "$case_dir" ] || exit 1
  mkdir -m 700 "$case_dir"
  cp "$mock_leaf" "$case_dir/probe"
  cp "$mock_leaf" "$case_dir/sender"
  cat > "$case_dir/guard" <<'GUARD'
#!/bin/sh
case "$(cat case.txt)" in
  stopped_worker|parent_hup|parent_kill|watchdog_stop|watchdog_kill)
    printf '%s\n' "$$" > guard.started
    sleep 30 ;;
  linger)
    sleep 30 &
    child=$!
    awk '{print $22}' "/proc/$child/stat" > guard-descendant.start
    printf '%s\n' "$child" > guard-descendant.pid
    ;;
  guard_hang) sleep 30 ;;
esac
echo vm_mock_guard_pass
GUARD
  chmod 700 "$case_dir/probe" "$case_dir/sender" "$case_dir/guard"
  printf '%s\n' "$name" > "$case_dir/case.txt"
}
start_case() {
  (cd "$case_dir" && exec "$supervisor" "$case_dir" "$boot" "$bridge_index" "$radio_index" "$nonce") &
  parent=$!
}
wait_file() {
  target=$1
  n=0
  while [ ! -s "$target" ]; do
    [ "$n" -lt 100 ] || { echo "vm_wait_file_timeout=$target" >&2; exit 1; }
    usleep 100000
    n=$((n+1))
  done
}
wait_terminal() {
  n=0
  while ! grep -q '^terminal=' "$case_dir/watchdog.txt" 2>/dev/null; do
    [ "$n" -lt 100 ] || { echo "vm_terminal_timeout=$case_dir" >&2; exit 1; }
    usleep 100000
    n=$((n+1))
  done
}
exited_exact() {
  pid=$1
  start=$2
  [ "$pid" -gt 1 ] && [ "$start" -gt 0 ] || return 1
  if [ ! -e "/proc/$pid/stat" ]; then return 0; fi
  [ -r "/proc/$pid/stat" ] || return 1
  awk -v want="$start" '{if ($22!=want || $3=="Z" || $3=="X") exit 0; exit 1}' "/proc/$pid/stat"
}
role_identity() {
  role=$1
  case "$role" in
    watchdog|worker) file=$case_dir/watchdog.txt ;;
    *) file=$case_dir/receipt.txt ;;
  esac
  role_pid=$(sed -n "s/.*${role}_pid=\\([0-9][0-9]*\\).*/\\1/p" "$file" | head -1)
  role_start=$(sed -n "s/.*${role}_start=\\([0-9][0-9]*\\).*/\\1/p" "$file" | head -1)
  [ -n "$role_pid" ] && [ -n "$role_start" ] || {
    echo "vm_missing_receipt=$role" >&2; exit 1;
  }
}
check_receipted_exits() {
  for role in "$@"; do
    role_identity "$role"
    exited_exact "$role_pid" "$role_start" || {
      echo "vm_lingering=$role:$role_pid:$role_start" >&2; exit 1;
    }
  done
}
live_exact() {
  pid=$1
  start=$2
  [ -r "/proc/$pid/stat" ] || return 1
  awk -v want="$start" '{if ($22==want && $3!="Z" && $3!="X") exit 0; exit 1}' "/proc/$pid/stat"
}
wait_exact_exit() {
  target_pid=$1
  target_start=$2
  n=0
  until exited_exact "$target_pid" "$target_start"; do
    [ "$n" -lt 20 ] || { echo "vm_exact_exit_timeout=$target_pid" >&2; exit 1; }
    usleep 100000
    n=$((n+1))
  done
}
wait_guard_live() {
  wait_file "$case_dir/guard.started"
  for role in watchdog worker capture guard_before; do
    role_identity "$role"
    live_exact "$role_pid" "$role_start" || {
      echo "vm_not_live_before_fault=$role" >&2; exit 1;
    }
  done
  [ -r "/proc/$parent/stat" ] || exit 1
  parent_start=$(awk '{print $22}' "/proc/$parent/stat")
  live_exact "$parent" "$parent_start" || exit 1
}
record() {
  cp "$case_dir/watchdog.txt" "$base/$1-watchdog.txt"
  cp "$case_dir/receipt.txt" "$base/$1-receipt.txt"
  cp "$case_dir/sender.err" "$base/$1-sender.err"
}

prepare normal
start_case
wait_terminal
wait "$parent"
grep -q '^terminal=verified ' "$case_dir/watchdog.txt"
[ -s "$case_dir/sender.started" ]
check_receipted_exits watchdog worker capture guard_before sender guard_after
record normal
echo v4_root_vm_normal_terminal=passed

prepare linger
start_case
wait_terminal
if wait "$parent"; then echo linger_false_success >&2; exit 1; fi
grep -q '^terminal=quarantine ' "$case_dir/watchdog.txt"
wait_file "$case_dir/guard-descendant.pid"
child=$(cat "$case_dir/guard-descendant.pid")
child_start=$(cat "$case_dir/guard-descendant.start")
exited_exact "$child" "$child_start"
check_receipted_exits watchdog worker capture guard_before
record linger
echo v4_root_vm_guard_descendant_quarantine=passed

prepare stopped_worker
start_case
wait_guard_live
role_identity worker
kill -STOP "$role_pid"
wait_terminal
if wait "$parent"; then echo stopped_worker_false_success >&2; exit 1; fi
grep -q '^terminal=quarantine ' "$case_dir/watchdog.txt"
check_receipted_exits watchdog worker capture guard_before
record stopped_worker
echo v4_root_vm_worker_stop_deadline=passed

prepare parent_hup
start_case
wait_guard_live
kill -HUP "$parent" 2>/dev/null || :
wait_exact_exit "$parent" "$parent_start"
wait_terminal
wait "$parent" 2>/dev/null || :
check_receipted_exits watchdog worker capture guard_before
record parent_hup
echo v4_root_vm_parent_hup_cleanup=passed

prepare parent_kill
start_case
wait_guard_live
kill -KILL "$parent" 2>/dev/null || :
wait_exact_exit "$parent" "$parent_start"
wait_terminal
wait "$parent" 2>/dev/null || :
check_receipted_exits watchdog worker capture guard_before
record parent_kill
echo v4_root_vm_parent_kill_cleanup=passed

prepare guard_hang
start_case
wait_terminal
if wait "$parent"; then echo guard_hang_false_success >&2; exit 1; fi
grep -q '^terminal=quarantine ' "$case_dir/watchdog.txt"
[ ! -e "$case_dir/sender.started" ]
check_receipted_exits watchdog worker capture guard_before
record guard_hang
echo v4_root_vm_guard_hang_quarantine=passed

prepare watchdog_stop
start_case
wait_guard_live
role_identity watchdog
watchdog=$role_pid
kill -STOP "$watchdog"
sleep 7
if grep -q '^terminal=' "$case_dir/watchdog.txt"; then
  echo stopped_watchdog_false_terminal >&2; exit 1
fi
kill -CONT "$watchdog"
wait_terminal
wait "$parent" 2>/dev/null || :
check_receipted_exits watchdog worker capture guard_before
record watchdog_stop
echo v4_root_vm_watchdog_stop_no_false_terminal=passed

prepare watchdog_kill
start_case
wait_guard_live
role_identity watchdog
watchdog=$role_pid
watchdog_start=$role_start
kill -KILL "$watchdog"
wait "$parent" 2>/dev/null || :
usleep 500000
! grep -q '^terminal=verified ' "$case_dir/watchdog.txt"
exited_exact "$watchdog" "$watchdog_start"
check_receipted_exits worker capture guard_before
record watchdog_kill
echo v4_root_vm_watchdog_kill_no_false_terminal=passed
