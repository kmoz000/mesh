#!/bin/sh
# Disposable OpenWrt QEMU only. No T2 device changes.
set -eu
probe=$1
sender=$2
sentinel=/tmp/wmesh-disposable-vm-authorized
if [ "$(id -u)" != 0 ] || ! grep -qi openwrt /etc/os-release ||
   [ ! -f "$sentinel" ] || [ -L "$sentinel" ] ||
   [ "$(stat -c '%u:%a' "$sentinel")" != 0:600 ] ||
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
[ -f "$probe" ] && [ ! -L "$probe" ] && [ "$(stat -c '%u:%a' "$probe")" = 0:700 ] &&
[ -f "$sender" ] && [ ! -L "$sender" ] && [ "$(stat -c '%u:%a' "$sender")" = 0:700 ] || exit 1
boot=$(cat /proc/sys/kernel/random/boot_id)
ifindex=$(cat /sys/class/net/br-lan/ifindex)
work=/tmp/t2-v4-packet-vm
[ ! -e "$work" ] && [ ! -L "$work" ] || exit 1
mkdir -m 700 "$work"
{
  ip addr show eth0 2>&1 || :
  ip addr show br-lan 2>&1 || :
  ip route get 192.168.1.2 from 192.168.1.1 2>&1 || :
  ip route get 192.168.1.2 from 192.168.1.1 oif eth0 2>&1 || :
  ip neigh show 192.168.1.2 2>&1 || :
  cat /sys/class/net/br-lan/ifindex 2>&1 || :
} > "$work/netstate.txt"
ip addr show br-lan | grep -q 'inet 192\.168\.1\.1/24 ' || exit 1
ip route get 192.168.1.2 from 192.168.1.1 | grep -q ' dev br-lan ' || exit 1
pid=
cleanup() {
  [ -z "$pid" ] || kill "$pid" 2>/dev/null || :
  [ -z "$pid" ] || wait "$pid" 2>/dev/null || :
}
trap cleanup EXIT
ready() { grep -q '^# ready=1 ' "$work/$1.csv" 2>/dev/null; }
wait_ready() {
  n=0
  while ! ready "$1"; do
    [ "$n" -lt 20 ] || { echo ready_timeout >&2; exit 1; }
    sleep 1
    n=$((n+1))
  done
}
capture() {
  "$probe" 3 "$boot" br-lan "$ifindex" 192.168.1.1 192.168.1.2 41001 5203 5204 0102030405060708 1 \
    > "$work/$1.csv" 2> "$work/$1.stderr" &
  pid=$!
  wait_ready "$1"
}
capture good
if "$sender" good > "$work/good.sender.stdout" 2> "$work/good.sender.stderr"; then
  echo 0 > "$work/good.sender.rc"
else
  rc=$?
  echo "$rc" > "$work/good.sender.rc"
  exit "$rc"
fi
ip neigh show 192.168.1.2 > "$work/neigh-after.txt" 2>&1 || :
wait "$pid"
pid=
grep -q '^# summary reason=deadline .*data=2 start=1 end=1 invalid_timing=0$' "$work/good.csv"
[ "$(grep -c '^data,' "$work/good.csv")" -eq 2 ]
[ "$(grep -c '^start,' "$work/good.csv")" -eq 1 ]
[ "$(grep -c '^end,' "$work/good.csv")" -eq 1 ]
awk -F, '$1=="data" || $1=="start" || $1=="end" {if ($9 != 1) exit 1}' "$work/good.csv"
echo v4_vm_good_order_kernel_timing=passed
capture bad
"$sender" end_first
if wait "$pid"; then echo invalid_sequence_passed >&2; exit 1; else rc=$?; fi
pid=
[ "$rc" -eq 3 ] || exit 1
grep -q '^# summary reason=sequence_invalid ' "$work/bad.csv"
echo v4_vm_bad_order_rejected=passed
capture empty
if wait "$pid"; then echo empty_capture_passed >&2; exit 1; else rc=$?; fi
pid=
[ "$rc" -eq 3 ] || exit 1
grep -q '^# summary reason=incomplete_evidence .*data=0 start=0 end=0 ' "$work/empty.csv"
echo v4_vm_empty_self_exit=passed
echo v4_vm_evidence_dir="$work"
