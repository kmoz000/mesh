#!/bin/sh
# Disposable OpenWrt/QEMU source-only identity fault fixture. No sockets,
# service calls, route changes, packet sends, or T2 device paths.
set -eu
umask 077
out=${1:-}
[ -n "$out" ] && [ ! -e "$out" ] && [ ! -L "$out" ] || exit 2
case "$out" in /tmp/*) :;; *) exit 2;; esac
vm=/tmp/wmesh-disposable-vm-authorized
[ -f "$vm" ] && [ ! -L "$vm" ] &&
    [ "$(stat -c '%u:%a:%h' "$vm")" = 0:600:1 ] &&
    [ "$(cat "$vm")" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY ] || exit 2
{ cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null || :; } |
    tr '\000' '\n' | grep -Eiq 'qemu|linux,dummy-virt' || exit 2
mkdir -m 700 "$out" || exit 2
[ "$(stat -c '%u:%g:%a' "$out")" = 0:0:700 ] || exit 2

fail() { printf 'udp_binding_vm_error=%s\n' "$1" >&2; exit 1; }
start() {
    p=$1
    line=$(cat "/proc/$p/stat") || return 1
    case "$line" in "$p "*) :;; *) return 1;; esac
    tail=${line##*) }
    [ "$tail" != "$line" ] || return 1
    printf '%s\n' "$tail" | awk 'NF>=20 {print $20}'
}
live() { [ -d "/proc/$1" ] && [ "$(start "$1")" = "$2" ]; }
wait_file() {
    f=$1; n=0
    while [ ! -f "$f" ]; do
        n=$((n+1)); [ "$n" -le 15 ] || return 1
        sleep 1
    done
    [ ! -L "$f" ]
}
cleanup() {
    if [ -n "${child:-}" ] && [ -n "${child_start:-}" ] && live "$child" "$child_start"; then
        kill -TERM "$child" 2>/dev/null || :
    fi
    rm -f "$out/pause.edit" "$out/pause.exec" "$out/pause.exec.after"
    if [ -n "${child:-}" ]; then wait "$child" 2>/dev/null || :; fi
}
trap cleanup EXIT HUP INT TERM

mkdir -m 700 "$out/edit" "$out/exec" || fail mkdir
printf 'hold\n' > "$out/pause.edit"
cat > "$out/edit/guard.sh" <<'EOS'
#!/bin/sh
printf 'ready\n' > "$1/ready"
while [ -f "$1/pause.edit" ]; do sleep 1; done
sleep 2
# guard_identity_marker=A
EOS
chmod 755 "$out/edit/guard.sh"
(
    exec 8< "$out/edit/guard.sh"
    exec /bin/sh /proc/self/fd/8 "$out"
) & child=$!
child_start=$(start "$child") || fail edit_child
wait_file "$out/ready" || fail edit_ready
live "$child" "$child_start" || fail edit_child_changed
stat -c '%d:%i:%u:%g:%a:%h:%s' "$out/edit/guard.sh" > "$out/edit.stage.before"
stat -Lc '%d:%i:%u:%g:%a:%h:%s' "/proc/$child/fd/8" > "$out/edit.fd.before"
stat -Lc '%d:%i' "/proc/$child/exe" > "$out/edit.exe.before"
sha256sum "$out/edit/guard.sh" > "$out/edit.sha.before"
printf '%s %s\n' "$child" "$child_start" > "$out/edit.pid-start"
# Change one byte in a trailing comment without replacing the inode. Capture
# denial as evidence too; the VM result is not a QSDK assertion.
edit_bytes=$(wc -c < "$out/edit/guard.sh") || fail edit_size
[ "$edit_bytes" -ge 2 ] || fail edit_size
if printf B | dd of="$out/edit/guard.sh" bs=1 seek="$((edit_bytes-2))" conv=notrunc \
        2> "$out/edit.write.err"; then
    printf '0\n' > "$out/edit.write.rc"
else
    printf '1\n' > "$out/edit.write.rc"
fi
stat -c '%d:%i:%u:%g:%a:%h:%s' "$out/edit/guard.sh" > "$out/edit.stage.after"
stat -Lc '%d:%i:%u:%g:%a:%h:%s' "/proc/$child/fd/8" > "$out/edit.fd.after"
sha256sum "$out/edit/guard.sh" > "$out/edit.sha.after"
live "$child" "$child_start" || fail edit_child_exit
if [ "$(cat "$out/edit.write.rc")" = 0 ]; then
    [ "$(cat "$out/edit.stage.before")" = "$(cat "$out/edit.stage.after")" ] &&
    [ "$(cat "$out/edit.fd.before")" = "$(cat "$out/edit.fd.after")" ] &&
    [ "$(cat "$out/edit.sha.before")" != "$(cat "$out/edit.sha.after")" ] ||
        fail edit_not_same_inode
fi
rm "$out/pause.edit"
wait "$child" || fail edit_wait
child=; child_start=

printf 'hold\n' > "$out/pause.exec"
printf 'hold\n' > "$out/pause.exec.after"
cat > "$out/exec/original.sh" <<'EOS'
#!/bin/sh
printf 'ready\n' > "$1/exec.before"
while [ -f "$1/pause.exec" ]; do sleep 1; done
exec 8< "$1/exec/replacement.sh"
exec /bin/sh /proc/self/fd/8 "$1"
EOS
cat > "$out/exec/replacement.sh" <<'EOS'
#!/bin/sh
printf 'ready\n' > "$1/exec.after"
while [ -f "$1/pause.exec.after" ]; do sleep 1; done
EOS
chmod 755 "$out/exec/original.sh" "$out/exec/replacement.sh"
(
    exec 8< "$out/exec/original.sh"
    exec /bin/sh /proc/self/fd/8 "$out"
) & child=$!
child_start=$(start "$child") || fail exec_child
wait_file "$out/exec.before" || fail exec_before
live "$child" "$child_start" || fail exec_child_changed
stat -Lc '%d:%i' "/proc/$child/fd/8" > "$out/exec.fd.before"
stat -Lc '%d:%i' "/proc/$child/exe" > "$out/exec.exe.before"
printf '%s %s\n' "$child" "$child_start" > "$out/exec.pid-start"
rm "$out/pause.exec"
wait_file "$out/exec.after" || fail exec_after
live "$child" "$child_start" || fail exec_generation_changed
stat -Lc '%d:%i' "/proc/$child/fd/8" > "$out/exec.fd.after"
stat -Lc '%d:%i' "/proc/$child/exe" > "$out/exec.exe.after"
[ "$(cat "$out/exec.fd.before")" != "$(cat "$out/exec.fd.after")" ] ||
    fail exec_fd_not_changed
[ "$(cat "$out/exec.exe.before")" = "$(cat "$out/exec.exe.after")" ] ||
    fail exec_exe_changed
rm "$out/pause.exec.after"
wait "$child" || fail exec_wait
child=; child_start=
printf 'udp_binding_vm=observed\n'
