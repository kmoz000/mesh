#!/bin/sh
# Disposable official OpenWrt QEMU only. No T2 device or network configuration.
set -eu
[ "$#" -eq 2 ] || exit 2
binary=$1
expected_sha=$2
sentinel=/tmp/wmesh-disposable-vm-authorized
[ "$(id -u)" = 0 ] && grep -qi openwrt /etc/os-release || exit 2
[ -f "$sentinel" ] && [ ! -L "$sentinel" ] || exit 2
listing=$(ls -ldn "$sentinel") || exit 2
set -- $listing
[ "$1" = -rw------- ] && [ "$3" = 0 ] && [ "$4" = 0 ] || exit 2
[ "$(cat "$sentinel")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || exit 2
for iface in wmbh0 wmbh1 wmbhsta0 wmbhsta1 eth5; do
    [ ! -e "/sys/class/net/$iface" ] || exit 2
done
{ cat /proc/device-tree/model /proc/device-tree/compatible \
      /sys/class/dmi/id/product_name 2>/dev/null | tr '\000' '\n' |
      grep -Eiq 'qemu|linux,dummy-virt'; } || exit 2
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 || exit 2
[ -f "$binary" ] && [ ! -L "$binary" ] && [ -x "$binary" ] || exit 2
checksum=$(sha256sum "$binary") || exit 2
[ "${checksum%% *}" = "$expected_sha" ] || exit 2
echo vm_guard=passed
first=$("$binary" clock) || exit 2
case "$first" in ''|*[!0-9]*) exit 2;; esac
[ "$first" -gt 0 ] || exit 2
sleep 1
second=$("$binary" clock) || exit 2
case "$second" in ''|*[!0-9]*) exit 2;; esac
[ "$second" -gt "$first" ] || exit 2
printf 'first_ns=%s\nsecond_ns=%s\n' "$first" "$second"
echo guest_clock=passed
