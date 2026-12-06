#!/bin/sh
# Disposable OpenWrt/QEMU source-only identity fault fixture. No sockets,
# service calls, route changes, packet sends, or T2 device paths.
set -eu
umask 077
nonce=${1:-}
[ "${#nonce}" -eq 32 ] || exit 2
case "$nonce" in *[!0-9a-f]*) exit 2;; esac
out=/tmp/t2-udp-binding-identity-vm-$nonce
[ ! -L /tmp ] && [ -d /tmp ] &&
    [ ! -e "$out" ] && [ ! -L "$out" ] || exit 2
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
live() {
    [ -d "/proc/$1" ] || return 1
    line=$(cat "/proc/$1/stat") || return 1
    case "$line" in "$1 "*) :;; *) return 1;; esac
    tail=${line##*) }
    [ "$tail" != "$line" ] || return 1
    case "${tail%% *}" in R|S|D|T|t) :;; *) return 1;; esac
    [ "$(printf '%s\n' "$tail" | awk 'NF>=20 {print $20}')" = "$2" ]
}
terminal() {
    [ ! -d "/proc/$1" ] && return 0
    line=$(cat "/proc/$1/stat") || return 1
    case "$line" in "$1 "*) :;; *) return 1;; esac
    tail=${line##*) }
    [ "$tail" != "$line" ] || return 1
    case "${tail%% *}" in Z|X|x) :;; *) return 1;; esac
    [ "$(printf '%s\n' "$tail" | awk 'NF>=20 {print $20}')" = "$2" ]
}
bounded_wait() {
    bp=$1; bs=$2; expected=$3; n=0
    until terminal "$bp" "$bs"; do
        n=$((n+1)); [ "$n" -le 15 ] || return 1
        sleep 1
    done
    if [ "$expected" = zero ]; then
        wait "$bp" || return 1
    else
        wait "$bp" 2>/dev/null || :
    fi
    [ ! -d "/proc/$bp" ]
}
wait_file() {
    f=$1; n=0
    while [ ! -f "$f" ]; do
        n=$((n+1)); [ "$n" -le 15 ] || return 1
        sleep 1
    done
    [ ! -L "$f" ]
}
cleanup() {
    trap - HUP INT TERM
    if [ -n "${child:-}" ] && [ -n "${child_start:-}" ] && live "$child" "$child_start"; then
        kill -TERM "$child" 2>/dev/null || :
    fi
    rm -f "$out/pause.edit" "$out/pause.exec" "$out/pause.exec.after"
    if [ -n "${child:-}" ]; then
        if [ -z "${child_start:-}" ]; then
            printf '%s unknown_start_unresolved_vm_teardown_required\n' "$child" \
                > "$out/cleanup.child.terminal"
            return 1
        fi
        i=0
        while live "$child" "$child_start"; do
            i=$((i+1)); [ "$i" -le 5 ] || break
            sleep 1
        done
        if live "$child" "$child_start"; then kill -KILL "$child" 2>/dev/null || :; fi
        i=0
        while live "$child" "$child_start"; do
            i=$((i+1)); [ "$i" -le 5 ] || break
            sleep 1
        done
        if ! terminal "$child" "$child_start"; then
            printf '%s %s unresolved_vm_teardown_required\n' "$child" "$child_start" \
                > "$out/cleanup.child.terminal"
            return 1
        fi
        wait "$child" 2>/dev/null || :
        [ ! -d "/proc/$child" ] || {
            printf '%s %s pid_reused_or_unresolved\n' "$child" "$child_start" \
                > "$out/cleanup.child.terminal"
            return 1
        }
        printf '%s %s absent\n' "$child" "$child_start" > "$out/cleanup.child.terminal"
    else
        printf 'none\n' > "$out/cleanup.child.terminal"
    fi
}
on_exit() {
    rc=$?
    trap - EXIT
    cleanup || rc=1
    exit "$rc"
}
trap on_exit EXIT
trap 'exit 2' HUP INT TERM

mkdir -m 700 "$out/edit" "$out/exec" "$out/elf" || fail mkdir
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
bounded_wait "$child" "$child_start" zero || fail edit_wait
printf '%s %s absent\n' "$child" "$child_start" > "$out/edit.child.terminal"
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
bounded_wait "$child" "$child_start" zero || fail exec_wait
printf '%s %s absent\n' "$child" "$child_start" > "$out/exec.child.terminal"
child=; child_start=

# A private copy of the guest ELF distinguishes executable-text write denial
# from the interpreted-script result. It is not the staged UDP helper.
[ -f /bin/busybox ] && [ ! -L /bin/busybox ] || fail guest_elf
cp /bin/busybox "$out/elf/busybox" || fail elf_copy
chmod 700 "$out/elf/busybox" || fail elf_mode
"$out/elf/busybox" sleep 30 & child=$!
child_start=$(start "$child") || fail elf_child
live "$child" "$child_start" || fail elf_child_changed
stat -c '%d:%i:%u:%g:%a:%h:%s' "$out/elf/busybox" > "$out/elf.stage.before"
stat -Lc '%d:%i' "/proc/$child/exe" > "$out/elf.exe.before"
sha256sum "$out/elf/busybox" > "$out/elf.sha.before"
elf_bytes=$(wc -c < "$out/elf/busybox") || fail elf_size
[ "$elf_bytes" -ge 2 ] || fail elf_size
if printf B | dd of="$out/elf/busybox" bs=1 seek="$((elf_bytes-1))" conv=notrunc \
        2> "$out/elf.write.err"; then
    printf '0\n' > "$out/elf.write.rc"
else
    printf '1\n' > "$out/elf.write.rc"
fi
stat -c '%d:%i:%u:%g:%a:%h:%s' "$out/elf/busybox" > "$out/elf.stage.after"
stat -Lc '%d:%i' "/proc/$child/exe" > "$out/elf.exe.after"
sha256sum "$out/elf/busybox" > "$out/elf.sha.after"
live "$child" "$child_start" || fail elf_child_exit
[ "$(cat "$out/elf.stage.before")" = "$(cat "$out/elf.stage.after")" ] &&
    [ "$(cat "$out/elf.exe.before")" = "$(cat "$out/elf.exe.after")" ] ||
    fail elf_inode_changed
if [ "$(cat "$out/elf.write.rc")" = 0 ]; then
    [ "$(cat "$out/elf.sha.before")" != "$(cat "$out/elf.sha.after")" ] ||
        fail elf_write_no_change
else
    [ "$(cat "$out/elf.sha.before")" = "$(cat "$out/elf.sha.after")" ] ||
        fail elf_denied_changed
fi
live "$child" "$child_start" || fail elf_changed_before_kill
kill -TERM "$child" || fail elf_kill
bounded_wait "$child" "$child_start" any || fail elf_wait
printf '%s %s absent\n' "$child" "$child_start" > "$out/elf.child.terminal"
child=; child_start=
cleanup || fail cleanup
trap - EXIT HUP INT TERM
printf 'udp_binding_vm=observed\n'
