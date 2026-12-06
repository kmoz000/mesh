#!/bin/sh
# Disposable OpenWrt QEMU semantics test. No T2 address or device mutation.
set -eu
set +x
umask 077
out=${1:-}
[ -n "$out" ] || exit 2
fail() { echo "prefix_vm_error=$1" >&2; exit 2; }
num() { case "$1" in ''|*[!0-9]*) return 1;; esac; }
[ "$(id -u)" = 0 ] || fail root
[ -f /tmp/wmesh-disposable-vm-authorized ] &&
    [ ! -L /tmp/wmesh-disposable-vm-authorized ] &&
    [ "$(stat -c '%u:%a:%h' /tmp/wmesh-disposable-vm-authorized)" = 0:600:1 ] &&
    [ "$(cat /tmp/wmesh-disposable-vm-authorized)" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || fail sentinel
{ cat /proc/device-tree/model /proc/device-tree/compatible 2>/dev/null |
  tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt'; } || fail qemu
[ -d /sys/bus/virtio/devices ] || fail virtio
set -- /sys/bus/virtio/devices/*
[ -e "$1" ] || fail virtio_empty
for dev in wmbhsta0 wmbhsta1 wmbh0 wmbh1 eth5; do
    [ ! -e "/sys/class/net/$dev" ] || fail t2_interface
done
addrs=$(ip -4 -o addr show) || fail addr_read
case "$addrs" in *10.98.99.*|*10.99.99.*|*192.168.24.*|*10.255.255.*) fail t2_address;; esac
for tool in stat head sha256sum dd awk; do command -v "$tool" >/dev/null 2>&1 || fail "missing_$tool"; done
[ ! -e "$out" ] && [ ! -L "$out" ] || fail output_exists
mkdir -m 0700 "$out" || fail output_create
file=$out/synthetic-all.log
ready=$out/writer.ready
release=$out/writer.release
pid=
start=
cleanup() {
    # $pid is this shell's direct, unreaped child, so it cannot be reused
    # before wait even if parsing its starttime failed during setup.
    if [ -n "$pid" ]; then
        kill -CONT "$pid" 2>/dev/null || :
        kill -KILL "$pid" 2>/dev/null || :
        wait "$pid" 2>/dev/null || :
        if [ -d "$out" ]; then printf 'direct_child_reaped=%s\n' "$pid" > "$out/cleanup.receipt" || :; fi
    fi
}
trap cleanup EXIT
dd if=/dev/zero of="$file" bs=1024 count=1024 > "$out/dd.stdout" 2> "$out/dd.stderr" || fail initial_file
n=1048576
initial=$(stat -Lc '%d:%i:%s:%h:%u' "$file") || fail file_stat
case "$initial" in *:"$n":1:0) :;; *) fail file_identity;; esac
sh -c 'file=$1; ready=$2; release=$3; exec 9>>"$file"; printf "%s\n" "$$" > "$ready"; while [ ! -e "$release" ]; do sleep 1; done; printf "append-bytes\n" >&9; sleep 5' \
    sh "$file" "$ready" "$release" &
pid=$!
i=0
until [ -f "$ready" ]; do i=$((i+1)); [ "$i" -le 10 ] || fail writer_ready; sleep 1; done
[ "$(cat "$ready")" = "$pid" ] || fail writer_pid
raw=$(cat "/proc/$pid/stat") || fail writer_proc
case "$raw" in "$pid "*') '*) :;; *) fail writer_proc_shape;; esac
tail=${raw##*) }; set -- $tail
[ "$#" -ge 20 ] || fail writer_stat_fields
start=${20}; num "$start" && [ "$start" -gt 0 ] || fail writer_start
expected=${initial%:*:*:*}
[ "$(stat -Lc '%d:%i' "/proc/$pid/fd/9")" = "$expected" ] || fail writer_fd_inode
kill -STOP "$pid" || fail writer_stop
cat "/proc/$pid/fdinfo/9" > "$out/fdinfo.before" || fail fdinfo_before
pos_before=$(awk '$1=="pos:" {print $2}' "$out/fdinfo.before") || fail pos_before
num "$pos_before" || fail pos_before_shape
exec 3<"/proc/$pid/fd/9" || fail procfd_open
[ "$(stat -Lc '%d:%i' /proc/self/fd/3)" = "$expected" ] || fail procfd_inode
head -c "$n" <&3 > "$out/prefix.bin" || fail procfd_head
[ "$(stat -c '%s' "$out/prefix.bin")" = "$n" ] || fail prefix_count
cat "/proc/$pid/fdinfo/9" > "$out/fdinfo.after" || fail fdinfo_after
pos_after=$(awk '$1=="pos:" {print $2}' "$out/fdinfo.after") || fail pos_after
[ "$pos_before" = "$pos_after" ] || fail writer_offset_changed_by_read
echo prefix_vm_procfd_offset_independent=passed
kill -CONT "$pid" || fail writer_cont
: > "$release" || fail writer_release
i=0
until [ "$(stat -c '%s' "$file")" -gt "$n" ]; do
    i=$((i+1)); [ "$i" -le 10 ] || fail append_missing; sleep 1
done
head -c "$n" "$file" > "$out/prefix.after-append" || fail append_read
[ "$(sha256sum "$out/prefix.bin" | awk '{print $1}')" = \
  "$(sha256sum "$out/prefix.after-append" | awk '{print $1}')" ] || fail prefix_changed_by_append
echo prefix_vm_append_stable=passed
dd if=/dev/zero of="$out/short.log" bs=1024 count=512 > "$out/short-dd.stdout" 2> "$out/short-dd.stderr" || fail short_create
head -c "$n" "$out/short.log" > "$out/short-prefix.bin" || fail short_head
[ "$(stat -c '%s' "$out/short-prefix.bin")" -lt "$n" ] || fail short_not_rejected
echo prefix_vm_short_stream_rejected=passed
printf 'X' | dd of="$out/prefix.after-append" bs=1 seek=0 conv=notrunc > "$out/mutate.stdout" 2> "$out/mutate.stderr" || fail mutate
[ "$(sha256sum "$out/prefix.bin" | awk '{print $1}')" != \
  "$(sha256sum "$out/prefix.after-append" | awk '{print $1}')" ] || fail hash_mutation_not_rejected
echo prefix_vm_copy_hash_mutation_rejected=passed
cleanup
pid=
[ ! -e "/proc/$(cat "$ready")" ] || fail writer_not_terminal
echo prefix_vm_writer_terminal=passed
