#!/bin/sh
# Official OpenWrt QEMU guest only. Never install or run this on T2.
set -eu
umask 077
[ "$#" -eq 3 ] || exit 2
default=$1; macro=$2; out=$3
fail() { echo "holeprobe_vm_error=$1" >&2; exit 3; }
nested=no; renamed=no; added=no; eth2_changed=no; eth2_up=no
cleanup() {
    rc=$?
    trap - EXIT HUP INT TERM
    if [ "$added" = yes ]; then ip addr del 10.99.99.250/32 dev lo || rc=3; fi
    if [ "$renamed" = yes ]; then ip link set wmbh1 name eth2 || rc=3; fi
    if [ "$eth2_changed" = yes ] && [ "$eth2_up" = yes ]; then ip link set eth2 up || rc=3; fi
    if [ "$nested" = yes ]; then umount "$stage2" || rc=3; fi
    if [ -d "$out" ]; then printf '%s\n' "$rc" > "$out/fixture.exit"; fi
    exit "$rc"
}
trap cleanup EXIT HUP INT TERM
[ "$(id -u)" = 0 ] || fail root
[ -f /tmp/wmesh-disposable-vm-authorized ] &&
    [ "$(cat /tmp/wmesh-disposable-vm-authorized)" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || fail sentinel
{ cat /proc/device-tree/model /proc/device-tree/compatible 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } || fail model
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1 || fail virtio
for dev in wmbhsta0 wmbhsta1 wmbh0 wmbh1 eth5; do
    [ ! -e "/sys/class/net/$dev" ] || fail t2_interface
done
addr=$(ip -4 -o addr show) || fail ip
case "$addr" in *10.98.98.*|*10.99.99.*|*10.255.255.*|*192.168.24.*) fail t2_address;; esac
[ ! -e "$out" ] && [ ! -L "$out" ] || fail out_exists
mkdir -m 0700 "$out" || fail out_create
boot=$(cat /proc/sys/kernel/random/boot_id) || fail boot
printf '%s\n' "$boot" > "$out/boot"
ip -o link show > "$out/network.before" || fail network
ip -4 route show table all > "$out/routes.before" || fail network
sha256sum "$default" "$macro" > "$out/binaries.sha256" || fail binaries

clock=$($default clock) || fail clock
case "$clock" in ''|*[!0-9]*) fail clock_format;; esac
printf '%s\n' "$clock" > "$out/clock"
echo 'clock=passed'

nonce1=11111111111111111111111111111111
stage1=/tmp/wmesh-rsyslog-holeprobe-$nonce1
[ ! -e "$stage1" ] && [ ! -L "$stage1" ] || fail stage1_exists
mkdir -m 0700 "$stage1"
printf 'VM_ONLY %s %s\n' "$boot" "$nonce1" > "$stage1/.vm-sentinel"
chmod 0600 "$stage1/.vm-sentinel"
if "$default" private "$nonce1" "$boot" > "$out/default.stdout" 2> "$out/default.stderr"; then rc=0; else rc=$?; fi
printf '%s\n' "$rc" > "$out/default.exit"
[ "$rc" -eq 77 ] && [ ! -e "$stage1/sample" ] || fail default_refusal
echo 'default_refused=passed'

"$macro" private "$nonce1" "$boot" > "$out/positive.stdout" 2> "$out/positive.stderr" || fail positive
grep -q '^private_probe=passed page=' "$out/positive.stdout" || fail positive_marker
[ -f "$stage1/sample" ] && [ -s "$stage1/probe.complete" ] && [ -s "$stage1/child.owner" ] || fail positive_receipts
cp "$stage1/sample" "$out/positive.sample.raw" || fail archive_sample
sha256sum "$out/positive.sample.raw" > "$out/positive.sample.sha256" || fail archive_hash
cp "$stage1/probe.complete" "$stage1/actor.owner" "$stage1/child.owner" "$out/" || fail archive_receipts
read child_pid child_start child_fd < "$stage1/child.owner" || fail child_owner
case "$child_pid:$child_start:$child_fd" in *[!0-9:]*|'') fail child_owner_format;; esac
[ ! -e "/proc/$child_pid" ] || fail child_not_terminal
echo 'private_positive=passed'

nonce2=22222222222222222222222222222222
stage2=/tmp/wmesh-rsyslog-holeprobe-$nonce2
[ ! -e "$stage2" ] && [ ! -L "$stage2" ] || fail stage2_exists
mkdir -m 0700 "$stage2"
mount -t tmpfs -o size=1m,mode=0700 tmpfs "$stage2" || fail nested_mount
nested=yes
printf 'VM_ONLY %s %s\n' "$boot" "$nonce2" > "$stage2/.vm-sentinel"
chmod 0600 "$stage2/.vm-sentinel"
if "$macro" private "$nonce2" "$boot" > "$out/wrong-mount.stdout" 2> "$out/wrong-mount.stderr"; then rc=0; else rc=$?; fi
printf '%s\n' "$rc" > "$out/wrong-mount.exit"
[ "$rc" -eq 3 ] && [ ! -e "$stage2/sample" ] || fail wrong_mount
umount "$stage2" || fail nested_umount
nested=no
echo 'wrong_mount_rejected=passed'

nonce3=33333333333333333333333333333333
stage3=/tmp/wmesh-rsyslog-holeprobe-$nonce3
[ ! -e "$stage3" ] && [ ! -L "$stage3" ] || fail stage3_exists
mkdir -m 0700 "$stage3"
printf 'VM_ONLY %s %s\n' "$boot" "$nonce3" > "$stage3/.vm-sentinel"
chmod 0600 "$stage3/.vm-sentinel"
[ -e /sys/class/net/eth2 ] || fail third_virtio_missing
eth2_line=$(ip -o link show eth2) || fail third_link_read
eth2_addr=$(ip -4 -o addr show eth2) || fail third_addr_read
[ -z "$eth2_addr" ] || fail third_nic_has_address
routes_before=$(cat "$out/routes.before") || fail third_route_read
case "$routes_before" in *' dev eth2 '*) fail third_nic_has_route;; esac
case "$eth2_line" in *'<UP,'*|*',UP,'*|*',UP>'*) eth2_up=yes;; esac
ip link set eth2 down || fail third_down
eth2_changed=yes
ip link set eth2 name wmbh1 || fail third_rename
renamed=yes
if "$macro" private "$nonce3" "$boot" > "$out/t2-interface.stdout" 2> "$out/t2-interface.stderr"; then rc=0; else rc=$?; fi
printf '%s\n' "$rc" > "$out/t2-interface.exit"
ip link set wmbh1 name eth2 || fail third_restore
renamed=no
if [ "$eth2_up" = yes ]; then ip link set eth2 up || fail third_up_restore; fi
eth2_changed=no
[ "$rc" -eq 3 ] && [ ! -e "$stage3/sample" ] || fail t2_interface
echo 't2_interface_rejected=passed'

nonce4=44444444444444444444444444444444
stage4=/tmp/wmesh-rsyslog-holeprobe-$nonce4
[ ! -e "$stage4" ] && [ ! -L "$stage4" ] || fail stage4_exists
mkdir -m 0700 "$stage4"
printf 'VM_ONLY %s %s\n' "$boot" "$nonce4" > "$stage4/.vm-sentinel"
chmod 0600 "$stage4/.vm-sentinel"
ip addr add 10.99.99.250/32 dev lo || fail ip_add
added=yes
if "$macro" private "$nonce4" "$boot" > "$out/t2-address.stdout" 2> "$out/t2-address.stderr"; then rc=0; else rc=$?; fi
printf '%s\n' "$rc" > "$out/t2-address.exit"
ip addr del 10.99.99.250/32 dev lo || fail ip_del
added=no
[ "$rc" -eq 3 ] && [ ! -e "$stage4/sample" ] || fail t2_address
echo 't2_address_rejected=passed'

ip -o link show > "$out/network.after" || fail network_after
ip -4 route show table all > "$out/routes.after" || fail routes_after
cmp "$out/network.before" "$out/network.after" || fail link_drift
cmp "$out/routes.before" "$out/routes.after" || fail route_drift
echo 'fixture=passed'
