#!/bin/sh
# Disposable hosted Linux only. Creates and mounts private tmpfs per case.
set -eu
umask 077

[ "$(id -u)" -eq 0 ] || exit 2
[ -n "${RUNNER_TEMP:-}" ] || exit 2
[ -d "$RUNNER_TEMP" ] || exit 2
[ -f /proc/self/mountinfo ] || exit 2

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
fixture="$script_dir/t2_relay51_holepunch_vm.py"
[ -f "$fixture" ] || exit 2
out=$(mktemp -d "$RUNNER_TEMP/t2-holepunch-evidence.XXXXXX")
chmod 0700 "$out"
printf '%s\n' "$out" > "$RUNNER_TEMP/t2-holepunch-evidence-path"

current_stage=
current_archive=
cleanup() {
    rc=$?
    trap - EXIT HUP INT TERM
    if [ -n "$current_stage" ] || [ -n "$current_archive" ]; then
        # Failure preserves the private archive and mounted stage. The runner
        # is disposable; never delete an archive on unknown actor/child state.
        printf 'unresolved_stage=%s\nunresolved_archive=%s\n' "$current_stage" "$current_archive" > "$out/retained.quarantine"
        rc=3
    fi
    printf '%s\n' "$rc" > "$out/fixture.exit"
    exit "$rc"
}
trap cleanup EXIT HUP INT TERM

terminal_audit() {
    PYTHONPATH="$script_dir" python3 - "$current_stage" <<'PY'
from pathlib import Path
import sys
from test_t2_relay51_holepunch_vm_faults import audit_terminal
audit_terminal(Path(sys.argv[1]))
PY
}

run_case() {
    label=$1
    scale=$2
    inject=$3
    current_stage=$(mktemp -d "$RUNNER_TEMP/t2-holepunch-stage.XXXXXX")
    current_archive=$(mktemp -d "$RUNNER_TEMP/t2-holepunch-archive.XXXXXX")
    mount -t tmpfs -o size=1200m,mode=0700,nosuid,nodev,noexec tmpfs "$current_stage"
    printf 't2-holepunch-disposable-vm-only\n' > "$current_stage/vm.sentinel"
    chmod 0600 "$current_stage/vm.sentinel"
    if [ "$inject" = yes ]; then
        if timeout 360 python3 "$fixture" --stage "$current_stage" --archive "$current_archive" --scale-mib "$scale" --inject-post-punch-abort > "$out/$label.stdout" 2> "$out/$label.stderr"; then
            status=0
        else
            status=$?
        fi
    else
        if timeout 360 python3 "$fixture" --stage "$current_stage" --archive "$current_archive" --scale-mib "$scale" > "$out/$label.stdout" 2> "$out/$label.stderr"; then
            status=0
        else
            status=$?
        fi
    fi
    printf '%s\n' "$status" > "$out/$label.exit"
    tar -cf "$out/$label.stage.tar" --exclude=./all.log.synthetic -C "$current_stage" .
    if terminal_audit > "$out/$label.terminal" 2> "$out/$label.terminal.stderr"; then
        :
    else
        exit 3
    fi
    sha256sum "$current_archive/prefix.bin" > "$out/$label.archive.sha256"
    cp "$current_archive/archive.manifest" "$out/$label.archive.manifest"
    cp "$current_archive/archive.complete" "$out/$label.archive.complete"
    cp "$current_archive/writer.times" "$out/$label.writer.times"
    read -r archive_name archive_size archive_digest archive_dev archive_ino < "$current_archive/archive.manifest"
    [ "$archive_name" = prefix.bin ] && [ -n "$archive_size" ] && [ -n "$archive_dev" ] && [ -n "$archive_ino" ] || exit 3
    actual_digest=$(cut -d ' ' -f 1 "$out/$label.archive.sha256")
    [ "$archive_digest" = "$actual_digest" ] || exit 3
    manifest_digest=$(sha256sum "$current_archive/archive.manifest" | cut -d ' ' -f 1)
    [ "$(cat "$current_archive/archive.complete")" = "$manifest_digest" ] || exit 3
    if [ "$inject" = yes ]; then
        [ "$status" -eq 3 ] && grep -qx 'RuntimeError:injected_post_punch_before_done' "$current_stage/quarantine" && [ -s "$current_stage/chunk.0000.intent" ] && [ ! -e "$current_stage/chunk.0000.done" ] && [ -s "$current_stage/writer.terminal" ] && [ ! -e "$current_stage/punch.complete" ] || exit 3
        python3 - "$current_stage/all.log.synthetic" <<'PY' > "$out/$label.zero-first-chunk" || exit 3
import os, sys
fd = os.open(sys.argv[1], os.O_RDONLY | os.O_NOFOLLOW)
try:
    data = os.read(fd, 4 * 1024 * 1024)
finally:
    os.close(fd)
assert len(data) == 4 * 1024 * 1024 and not any(data)
print("punched_first_chunk_zero=1")
PY
    else
        [ "$status" -eq 0 ] && [ -s "$current_stage/punch.complete" ] && [ -s "$current_stage/writer.terminal" ] || exit 3
    fi
    timeout 8 umount "$current_stage"
    rmdir "$current_stage"
    current_stage=
    if [ "$inject" = yes ]; then
        printf 'retained_archive=%s\n' "$current_archive" > "$out/$label.retained.quarantine"
    else
        rm -f -- "$current_archive/prefix.bin" "$current_archive/archive.manifest" "$current_archive/archive.complete" "$current_archive/writer.times"
        rmdir "$current_archive"
    fi
    current_archive=
    printf 'case=%s status=%s\n' "$label" "$status"
}

run_fault() {
    label=$1
    current_stage=$(mktemp -d "$RUNNER_TEMP/t2-holepunch-stage.XXXXXX")
    current_archive=$(mktemp -d "$RUNNER_TEMP/t2-holepunch-archive.XXXXXX")
    mount -t tmpfs -o size=128m,mode=0700,nosuid,nodev,noexec tmpfs "$current_stage"
    printf 't2-holepunch-disposable-vm-only\n' > "$current_stage/vm.sentinel"
    chmod 0600 "$current_stage/vm.sentinel"
    if timeout 45 python3 "$script_dir/test_t2_relay51_holepunch_vm_faults.py" --stage "$current_stage" --archive "$current_archive" --out "$out" --phase "$label" > "$out/$label.fault.stdout" 2> "$out/$label.fault.stderr"; then
        status=0
    else
        status=$?
    fi
    printf '%s\n' "$status" > "$out/$label.fault.exit"
    tar -cf "$out/$label.fault-stage.tar" --exclude=./all.log.synthetic -C "$current_stage" .
    [ "$status" -eq 0 ] && [ -s "$out/$label.terminal.json" ] && [ ! -e "$current_stage/punch.complete" ] || exit 3
    printf 'retained_stage=%s\nretained_archive=%s\n' "$current_stage" "$current_archive" > "$out/$label.retained.quarantine"
    current_stage=
    current_archive=
    printf 'fault=%s status=quarantined\n' "$label"
}

run_case small_normal 16 no
run_case journal_abort 16 yes
run_fault pre-owner
run_fault post-punch
run_fault timeout-post-punch
run_case large_normal 800 no
printf 'fixture=passed\n'
