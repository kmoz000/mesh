#!/bin/sh
# Disposable ARM/OpenWrt QEMU only; never run on a T2.
# Usage: script OBSERVER GUARD INIT OUTPUT_DIR
set -eu
observer=${1:?}
guard=${2:?}
init=${3:?}
out=${4:?}
stage=/tmp/wmesh-third-eth5-observer-stage
state=/tmp/run/wmesh-third-eth5-observer
sentinel=/tmp/wmesh-disposable-vm-authorized
service=wmesh-third-eth5-observer-watch

[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release &&
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] &&
[ "$(stat -c '%u:%a' "$sentinel")" = 0:600 ] &&
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] &&
[ ! -e /sys/class/net/eth5 ] && [ ! -e /sys/class/net/wmbhsta0 ] &&
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } &&
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 &&
[ ! -e "$stage" ] && [ ! -e "$state" ] && [ ! -e "$out" ] &&
[ -x "$observer" ] && [ -f "$guard" ] && [ -f "$init" ] || {
    echo disposable_vm_preflight_failed >&2; exit 2;
}
test "$(sha256sum "$observer" | cut -d' ' -f1)" = a7009528360792d6e0a161080a6cad960cd03c7244e429f2d239d7efb8eafea9
cleanup() {
    "$stage/$service" stop >/dev/null 2>&1 || :
    ip link del eth5 >/dev/null 2>&1 || :
}
numeric() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
proc_terminal() {
    pid=$1; expected_start=$2; evidence=$3
    numeric "$pid" && numeric "$expected_start" || return 1
    if [ ! -e "/proc/$pid" ]; then
        printf 'absent\n' > "$evidence"
        return 0
    fi
    line=$(cat "/proc/$pid/stat") || return 1
    printf '%s\n' "$line" > "$evidence"
    case "$line" in "$pid "*') '*) :;; *) return 1;; esac
    fields=${line##*) }
    set -- $fields
    [ "$#" -ge 20 ] || return 1
    proc_state=$1
    shift 19
    numeric "$1" || return 1
    [ "$1" != "$expected_start" ] ||
        [ "$proc_state" = Z ] || [ "$proc_state" = X ]
}
proc_exact_live() {
    pid=$1; expected_start=$2; evidence=$3
    numeric "$pid" && numeric "$expected_start" || return 1
    line=$(cat "/proc/$pid/stat") || return 1
    printf '%s\n' "$line" > "$evidence"
    case "$line" in "$pid "*') '*) :;; *) return 1;; esac
    fields=${line##*) }
    set -- $fields
    [ "$#" -ge 20 ] || return 1
    proc_state=$1
    shift 19
    numeric "$1" && [ "$1" = "$expected_start" ] &&
        [ "$proc_state" != Z ] && [ "$proc_state" != X ] &&
        kill -0 "$pid" 2>/dev/null
}
receipt_snapshot() {
    label=$1
    [ -f "$state/watch.ready" ] && [ -f "$state/child.owner" ] || return 1
    cp "$state/watch.ready" "$out/$label.watch.ready"
    cp "$state/child.owner" "$out/$label.child.owner"
    read -r wb wp ws < "$state/watch.ready"
    read -r cp cs < "$state/child.owner"
    test "$wb" = "$boot"
    ubus -S call service list "{\"name\":\"$service\"}" > "$out/$label.service.before"
    if [ -e "/proc/$wp/stat" ]; then
        cat "/proc/$wp/stat" > "$out/$label.watch.proc.before"
    else
        printf 'absent\n' > "$out/$label.watch.proc.before"
    fi
    if [ -e "/proc/$cp/stat" ]; then
        cat "/proc/$cp/stat" > "$out/$label.child.proc.before"
    else
        printf 'absent\n' > "$out/$label.child.proc.before"
    fi
}
terminal_snapshot() {
    label=$1
    [ -f "$state/stopped" ] && [ ! -e "$state/active" ] &&
        [ ! -e "$state/quarantine" ] || return 1
    printf 'stopped=1 active=0 quarantine=0\n' > "$out/$label.terminal-state"
    read -r wb wp ws < "$state/watch.ready"
    read -r cp cs < "$state/child.owner"
    ubus -S call service list "{\"name\":\"$service\"}" > "$out/$label.service.after"
    test "$(cat "$out/$label.service.after")" = '{}'
    cp "$state/watch.ready" "$out/$label.watch.final"
    cp "$state/child.owner" "$out/$label.child.final"
    proc_terminal "$wp" "$ws" "$out/$label.watch.proc.after"
    proc_terminal "$cp" "$cs" "$out/$label.child.proc.after"
}
trap 'exit 1' INT TERM
trap cleanup EXIT
mkdir -m 0700 "$out" "$stage"
cp "$observer" "$stage/t2-eth5-endpoint-observer"
cp "$guard" "$stage/guard.sh"
cp "$init" "$stage/$service"
chmod 0755 "$stage/t2-eth5-endpoint-observer" "$stage/guard.sh" "$stage/$service"
test "$(ubus -S call service list '{"name":"wmesh-third-eth5-observer-watch"}')" = '{}'
# Measure this firmware's ash file-size-unit behavior, rather than assuming
# that `ulimit -f 256` means the same number of bytes on every shell.
( ulimit -f 256; dd if=/dev/zero of="$out/limit.bin" bs=1024 count=1024 >/dev/null 2>&1 ) 2>/dev/null || :
limit_size=$(stat -c '%s' "$out/limit.bin")
[ "$limit_size" -gt 0 ] && [ "$limit_size" -le 262144 ] || {
    echo file_limit_unbounded >&2; exit 1;
}
echo eth5_observer_file_limit=passed
ip link add eth5 type veth peer name obspeer
ip addr add 192.168.24.245/24 dev eth5
ip link set eth5 up
ip link set obspeer up
boot=$(cat /proc/sys/kernel/random/boot_id)
index=$(cat /sys/class/net/eth5/ifindex)

"$stage/guard.sh" arm "$index" 192.0.2.171 51820 "$boot" > "$out/normal-arm.txt"
grep -qx 'eth5_observer=armed' "$out/normal-arm.txt"
terminal_pause=/tmp/wmesh-observer-vm-pause-before-terminal
: > "$terminal_pause"
sleep 22
if "$stage/guard.sh" stop > "$out/terminal-pause-stop-rejected.txt" 2>&1; then
    echo terminal_pause_stop_false_success >&2; exit 1
fi
test -f "$state/terminal.pause.entered"
test ! -f "$state/stopped"
cp "$state/watch.ready" "$out/terminal-pause.watch.ready"
cp "$state/child.owner" "$out/terminal-pause.child.owner"
ubus -S call service list "{\"name\":\"$service\"}" > "$out/terminal-pause.service"
if "$stage/guard.sh" verify > "$out/terminal-pause-verify-rejected.txt" 2>&1; then
    echo terminal_pause_verify_false_success >&2; exit 1
fi
if "$stage/guard.sh" disarm > "$out/terminal-pause-disarm-rejected.txt" 2>&1; then
    echo terminal_pause_disarm_false_success >&2; exit 1
fi
test "$(ubus -S call service list "{\"name\":\"$service\"}")" != '{}'
rm "$terminal_pause"
i=0
while [ ! -f "$state/stopped" ]; do
    i=$((i+1)); [ "$i" -le 5 ] || { echo terminal_pause_release_failed >&2; exit 1; }
    sleep 1
done
"$stage/guard.sh" stop > "$out/normal-stop.txt"
"$stage/guard.sh" verify > "$out/normal-verify.txt"
receipt_snapshot normal
# Deterministic stale-quarantine interleaving: terminal calls must reject a
# marker that survives between child drain and final stopped commit.
: > "$state/quarantine"
if "$stage/guard.sh" verify > "$out/quarantine-verify-rejected.txt" 2>&1; then
    echo quarantine_verify_false_success >&2; exit 1
fi
if "$stage/guard.sh" disarm > "$out/quarantine-disarm-rejected.txt" 2>&1; then
    echo quarantine_disarm_false_success >&2; exit 1
fi
test "$(ubus -S call service list "{\"name\":\"$service\"}")" != '{}'
rm "$state/quarantine"
disarm_pause=/tmp/wmesh-observer-vm-pause-before-disarm-final
: > "$disarm_pause"
"$stage/guard.sh" disarm > "$out/disarm-late-quarantine-rejected.txt" 2>&1 &
disarm_pid=$!
i=0
while [ ! -f "$state/disarm.pause.entered" ]; do
    i=$((i+1)); [ "$i" -le 8 ] || { echo disarm_pause_not_entered >&2; exit 1; }
    sleep 1
done
: > "$state/quarantine"
rm "$disarm_pause"
if wait "$disarm_pid"; then
    echo disarm_late_quarantine_false_success >&2; exit 1
fi
grep -q 'eth5_observer_error=terminal_changed' "$out/disarm-late-quarantine-rejected.txt"
rm "$state/quarantine"
ubus call service add '{"name":"wmesh-third-eth5-observer-watch","instances":{"instance1":{"command":["/bin/sleep","60"]}}}' > "$out/foreign-service-add.txt"
foreign_json=$(ubus -S call service list "{\"name\":\"$service\"}")
test "$foreign_json" != '{}'
printf '%s\n' "$foreign_json" > "$out/foreign-service.before"
foreign_pid=$(jsonfilter -s "$foreign_json" -e "@[\"$service\"].instances.instance1.pid")
case "$foreign_pid" in ''|*[!0-9]*) echo foreign_pid_unknown >&2; exit 1;; esac
foreign_start=$(awk '{print $22}' "/proc/$foreign_pid/stat")
numeric "$foreign_start"
if "$stage/guard.sh" disarm > "$out/foreign-service-disarm-rejected.txt" 2>&1; then
    echo foreign_service_disarm_false_success >&2; exit 1
fi
grep -q 'eth5_observer_error=watcher_not_owned' "$out/foreign-service-disarm-rejected.txt"
foreign_after=$(ubus -S call service list "{\"name\":\"$service\"}")
printf '%s\n' "$foreign_after" > "$out/foreign-service.after-reject"
test "$(jsonfilter -s "$foreign_after" -e "@[\"$service\"].instances.instance1.pid")" = "$foreign_pid"
test "$(jsonfilter -s "$foreign_after" -e "@[\"$service\"].instances.instance1.command[0]")" = /bin/sleep
proc_exact_live "$foreign_pid" "$foreign_start" "$out/foreign-service.proc.after-reject"
ubus call service delete "{\"name\":\"$service\"}" > "$out/foreign-service-delete.txt"
i=0
until [ "$(ubus -S call service list "{\"name\":\"$service\"}")" = '{}' ]; do
    i=$((i+1)); [ "$i" -le 8 ] || { echo foreign_service_not_removed >&2; exit 1; }
    sleep 1
done
i=0
until proc_terminal "$foreign_pid" "$foreign_start" "$out/foreign-service.proc.after"; do
    i=$((i+1)); [ "$i" -le 8 ] || { echo foreign_process_not_reaped >&2; exit 1; }
    sleep 1
done
"$stage/guard.sh" disarm > "$out/normal-disarm.txt"
terminal_snapshot normal
grep -q '^capture_summary reason=deadline ' "$state/capture.err"
cp "$state/capture.err" "$out/normal-capture.err"
cp "$state/capture.csv" "$out/normal-capture.csv"
grep -qx 'eth5_observer=disarmed' "$out/normal-disarm.txt"
echo eth5_observer_normal_deadline=passed
echo eth5_observer_quarantine_terminal_gate=passed
echo eth5_observer_terminal_pause_race=passed
echo eth5_observer_disarm_late_quarantine_gate=passed
echo eth5_observer_foreign_service_rejected=passed

rm -rf "$state"
pause=/tmp/wmesh-observer-vm-pause-before-receipt
: > "$pause"
if "$stage/guard.sh" arm "$index" 192.0.2.171 51820 "$boot" > "$out/pre-receipt-arm.txt" 2>&1; then
    echo pre_receipt_arm_unexpected_success >&2; exit 1
fi
grep -q 'eth5_observer_error=observer_not_ready' "$out/pre-receipt-arm.txt"
test -e "$state/launch.intent"
test ! -e "$state/child.owner"
cp "$state/watch.ready" "$out/pre-receipt-watch.before"
printf 'absent\n' > "$out/pre-receipt-child.before"
ubus -S call service list "{\"name\":\"$service\"}" > "$out/pre-receipt-service.before"
read -r rb rp rs < "$state/watch.ready"
kill -KILL "$rp"
i=0
while :; do
    read -r rb2 rp2 rs2 < "$state/watch.ready"
    [ "$rp2" != "$rp" ] && [ "$rb2" = "$boot" ] && break
    i=$((i+1)); [ "$i" -le 10 ] || { echo pre_receipt_no_respawn >&2; exit 1; }
    sleep 1
done
cp "$state/watch.ready" "$out/pre-receipt-watch.respawned"
rm "$pause"
i=0
while [ ! -f "$state/stopped" ]; do
    i=$((i+1)); [ "$i" -le 10 ] || { echo late_receipt_not_drained >&2; exit 1; }
    sleep 1
done
"$stage/guard.sh" verify > "$out/pre-receipt-verify.txt"
receipt_snapshot pre-receipt-late
"$stage/guard.sh" disarm > "$out/pre-receipt-disarm.txt"
terminal_snapshot pre-receipt-late
read -r old_boot old_pid old_start < "$out/pre-receipt-watch.before"
test "$old_boot" = "$boot"
proc_terminal "$old_pid" "$old_start" "$out/pre-receipt-old-watch.proc.after"
echo eth5_observer_late_child_after_watcher_kill=passed

rm -rf "$state"
"$stage/guard.sh" arm "$index" 192.0.2.171 51820 "$boot" > "$out/kill-arm.txt"
read -r rb rp rs < "$state/watch.ready"
cp "$state/watch.ready" "$out/kill-watch.before"
test "$rb" = "$boot"
kill -KILL "$rp"
i=0
while :; do
    read -r rb2 rp2 rs2 < "$state/watch.ready"
    [ "$rp2" != "$rp" ] && [ "$rb2" = "$boot" ] && break
    i=$((i+1)); [ "$i" -le 10 ] || { echo watcher_no_respawn >&2; exit 1; }
    sleep 1
done
cp "$state/watch.ready" "$out/kill-watch.respawned"
"$stage/guard.sh" stop > "$out/kill-stop.txt"
"$stage/guard.sh" verify > "$out/kill-verify.txt"
receipt_snapshot kill
"$stage/guard.sh" disarm > "$out/kill-disarm.txt"
terminal_snapshot kill
read -r old_boot old_pid old_start < "$out/kill-watch.before"
test "$old_boot" = "$boot"
proc_terminal "$old_pid" "$old_start" "$out/kill-old-watch.proc.after"
grep -qx 'eth5_observer=disarmed' "$out/kill-disarm.txt"
echo eth5_observer_watcher_sigkill_respawn=passed

rm -rf "$state"
"$stage/guard.sh" arm "$index" 192.0.2.171 51820 "$boot" > "$out/stopped-child-arm.txt"
read -r cp cs < "$state/child.owner"
kill -STOP "$cp"
"$stage/guard.sh" stop > "$out/stopped-child-stop.txt"
"$stage/guard.sh" verify > "$out/stopped-child-verify.txt"
receipt_snapshot stopped-child
"$stage/guard.sh" disarm > "$out/stopped-child-disarm.txt"
terminal_snapshot stopped-child
echo eth5_observer_hung_child_killed=passed

test ! -e /sys/class/net/eth5/master
test "$(cat /sys/class/net/eth5/ifindex)" = "$index"
test "$(ubus -S call service list '{"name":"wmesh-third-eth5-observer-watch"}')" = '{}'
echo eth5_observer_terminal_isolation=passed
