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
sleep 22
"$stage/guard.sh" stop > "$out/normal-stop.txt"
"$stage/guard.sh" verify > "$out/normal-verify.txt"
"$stage/guard.sh" disarm > "$out/normal-disarm.txt"
grep -q '^capture_summary reason=deadline ' "$state/capture.err"
cp "$state/capture.err" "$out/normal-capture.err"
cp "$state/capture.csv" "$out/normal-capture.csv"
grep -qx 'eth5_observer=disarmed' "$out/normal-disarm.txt"
echo eth5_observer_normal_deadline=passed

rm -rf "$state"
pause=/tmp/wmesh-observer-vm-pause-before-receipt
: > "$pause"
if "$stage/guard.sh" arm "$index" 192.0.2.171 51820 "$boot" > "$out/pre-receipt-arm.txt" 2>&1; then
    echo pre_receipt_arm_unexpected_success >&2; exit 1
fi
grep -q 'eth5_observer_error=observer_not_ready' "$out/pre-receipt-arm.txt"
test -e "$state/launch.intent"
test ! -e "$state/child.owner"
read -r rb rp rs < "$state/watch.ready"
kill -KILL "$rp"
i=0
while :; do
    read -r rb2 rp2 rs2 < "$state/watch.ready"
    [ "$rp2" != "$rp" ] && [ "$rb2" = "$boot" ] && break
    i=$((i+1)); [ "$i" -le 10 ] || { echo pre_receipt_no_respawn >&2; exit 1; }
    sleep 1
done
rm "$pause"
i=0
while [ ! -f "$state/stopped" ]; do
    i=$((i+1)); [ "$i" -le 10 ] || { echo late_receipt_not_drained >&2; exit 1; }
    sleep 1
done
"$stage/guard.sh" verify > "$out/pre-receipt-verify.txt"
"$stage/guard.sh" disarm > "$out/pre-receipt-disarm.txt"
echo eth5_observer_late_child_after_watcher_kill=passed

rm -rf "$state"
"$stage/guard.sh" arm "$index" 192.0.2.171 51820 "$boot" > "$out/kill-arm.txt"
read -r rb rp rs < "$state/watch.ready"
test "$rb" = "$boot"
kill -KILL "$rp"
i=0
while :; do
    read -r rb2 rp2 rs2 < "$state/watch.ready"
    [ "$rp2" != "$rp" ] && [ "$rb2" = "$boot" ] && break
    i=$((i+1)); [ "$i" -le 10 ] || { echo watcher_no_respawn >&2; exit 1; }
    sleep 1
done
"$stage/guard.sh" stop > "$out/kill-stop.txt"
"$stage/guard.sh" verify > "$out/kill-verify.txt"
"$stage/guard.sh" disarm > "$out/kill-disarm.txt"
grep -qx 'eth5_observer=disarmed' "$out/kill-disarm.txt"
echo eth5_observer_watcher_sigkill_respawn=passed

rm -rf "$state"
"$stage/guard.sh" arm "$index" 192.0.2.171 51820 "$boot" > "$out/stopped-child-arm.txt"
read -r cp cs < "$state/child.owner"
kill -STOP "$cp"
"$stage/guard.sh" stop > "$out/stopped-child-stop.txt"
"$stage/guard.sh" verify > "$out/stopped-child-verify.txt"
"$stage/guard.sh" disarm > "$out/stopped-child-disarm.txt"
echo eth5_observer_hung_child_killed=passed

test ! -e /sys/class/net/eth5/master
test "$(cat /sys/class/net/eth5/ifindex)" = "$index"
test "$(ubus -S call service list '{"name":"wmesh-third-eth5-observer-watch"}')" = '{}'
echo eth5_observer_terminal_isolation=passed
