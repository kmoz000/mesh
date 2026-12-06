#!/bin/sh
# Disposable OpenWrt parser/scan ABI diagnostic; never points at target all.log.
set -eu
out=$1
reader=$2
stat_helper=$3
[ "$(id -u)" = 0 ]
[ -x "$stat_helper" ]
if busybox --list | grep -qx stat; then
  stat() { busybox stat "$@"; }
  stat_origin=busybox_applet
else
  stat() { "$stat_helper" "$@"; }
  stat_origin=static_vm_subset
fi
printf 'stat_origin=%s\n' "$stat_origin" > "$out/stat-origin.txt"
[ -f /tmp/wmesh-disposable-vm-authorized ]
[ "$(stat -c '%a:%u:%h' /tmp/wmesh-disposable-vm-authorized)" = '600:0:1' ]
[ "$(cat /tmp/wmesh-disposable-vm-authorized)" = 'I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY' ]
{ cat /proc/device-tree/model /proc/device-tree/compatible 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; }
ls /sys/bus/virtio/devices/virtio* >/dev/null 2>&1
ipout=$(ip -4 -o addr show)
case "$ipout" in *10.255.255.*|*192.168.24.*) exit 3;; esac
for dev in /sys/class/net/*; do
  case "${dev##*/}" in ath*|wmbh*|eth5) exit 3;; esac
done
[ -d "$out" ] && [ ! -L "$out" ]
[ "$(stat -c %a "$out")" = 700 ]
mkdir "$out/private"
chmod 700 "$out/private"
dd if=/dev/zero of="$out/private/sample" bs=4096 count=1 2>/dev/null
printf A | dd of="$out/private/sample" bs=1 seek=0 conv=notrunc 2>/dev/null
chmod 600 "$out/private/sample"
dev=$(stat -c %d "$out/private/sample")
ino=$(stat -c %i "$out/private/sample")
mountpair=$(awk '$5=="/tmp" {print $3}' /proc/self/mountinfo)
case "$mountpair" in *:*) ;; *) exit 3;; esac
major=${mountpair%%:*}; minor=${mountpair#*:}
mapdev=$(printf '%02x:%02x' "$major" "$minor")
printf 'mountpair=%s mapdev=%s dev=%s ino=%s\n' "$mountpair" "$mapdev" "$dev" "$ino" > "$out/abi.txt"
case "$mapdev" in [0-9a-f][0-9a-f]:[0-9a-f][0-9a-f]) ;; *) exit 3;; esac
exec 9< "$out/private/sample"
fdpair=$(stat -Lc '%d:%i' /proc/$$/fd/9)
[ "$fdpair" = "$dev:$ino" ]
awk '/^(flags|pos|mnt_id|ino):/ {printf "%s%s ",$1,$2} END {print ""}' /proc/$$/fdinfo/9 > "$out/fdinfo.txt"
grep -q 'flags:' "$out/fdinfo.txt"
grep -q 'pos:' "$out/fdinfo.txt"
grep -q 'mnt_id:' "$out/fdinfo.txt"
grep -q 'ino:' "$out/fdinfo.txt"
printf 'fd_pair=%s\n' "$fdpair" >> "$out/abi.txt"
printf 'openwrt_stat_printf_fdinfo=passed\n'
"$reader" "$out/private/sample" > "$out/reader.stdout" 2> "$out/reader.stderr" &
reader_pid=$!
# This is a direct unreaped child. On failure, wait for its finite 32 s life;
# never numeric-kill a PID whose generation may have changed.
trap 'wait "$reader_pid" 2>/dev/null || true' EXIT
owner_start=$(awk '{sub(/^.*\) /,""); print $20}' "/proc/$reader_pid/stat")
owner_exe=$(readlink "/proc/$reader_pid/exe")
case "$owner_start" in ''|*[!0-9]*) exit 3;; esac
[ "$owner_start" -gt 0 ]
[ "$owner_exe" = "$reader" ]
printf 'pid=%s start=%s exe=%s\n' "$reader_pid" "$owner_start" "$owner_exe" > "$out/reader.owner"
ready=no
for attempt in 1 2 3 4 5 6 7 8 9 10; do
  if grep -qx mmap_reader_ready "$out/reader.stdout"; then ready=yes; break; fi
  sleep 0.1
done
[ "$ready" = yes ]
awk -v ino="$ino" -v dev="$mapdev" '$4==dev && $5==ino {n++} END {exit(n==1?0:3)}' "/proc/$reader_pid/maps"
printf 'busybox_maps_dev_inode=passed\n'
start=$(cut -d' ' -f1 /proc/uptime)
count=0
for p in /proc/[0-9]*; do
  [ -d "$p" ] || continue
  count=$((count+1))
  [ "$count" -le 256 ] || exit 3
  for f in "$p"/fd/*; do
    [ -L "$f" ] || continue
    stat -Lc '%d:%i' "$f" >/dev/null 2>&1 || true
  done
  [ -r "$p/maps" ] && head -c 65537 "$p/maps" >/dev/null || true
done
end=$(cut -d' ' -f1 /proc/uptime)
awk -v a="$start" -v b="$end" 'BEGIN { if (b-a > 20) exit 3; printf "scan_elapsed=%.3f pids=%d\n",b-a,'"$count"' }' > "$out/scan.txt"
printf 'busybox_scan_under20s=passed\n'
exec 9<&-
current_start=$(awk '{sub(/^.*\) /,""); print $20}' "/proc/$reader_pid/stat" 2>/dev/null) || exit 3
current_exe=$(readlink "/proc/$reader_pid/exe" 2>/dev/null) || exit 3
[ "$current_start" = "$owner_start" ] && [ "$current_exe" = "$owner_exe" ] || exit 3
wait "$reader_pid"
printf 'pid=%s start=%s exit=0\n' "$reader_pid" "$owner_start" > "$out/reader.terminal"
trap - EXIT
[ ! -e /proc/$$/fd/9 ]
rm "$out/private/sample"
rmdir "$out/private"
printf 'busybox_terminal=passed\n'
