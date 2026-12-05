#!/usr/bin/env python3
"""Disposable QEMU localhost SSH caller loss after exact owner commit."""
from __future__ import annotations

import json
import os
from pathlib import Path
import re
import shlex
import signal
import subprocess
import sys
import time

SSH = ["ssh", "-F", "/dev/null", "-p", "2222", "-o", "StrictHostKeyChecking=no",
       "-o", "UserKnownHostsFile=/dev/null", "-o", "BatchMode=yes",
       "-o", "ConnectTimeout=3", "-o", "ControlMaster=no", "-o", "ControlPath=none",
       "root@127.0.0.1"]
STAGE = "/tmp/wmesh-matched-inert.0123456789abcdef01234567.root"
READY = "/tmp/wmesh-inert-vm-ssh-owner.ready"
RELEASE = "/tmp/wmesh-inert-vm-ssh-owner.release"
COMPLETED = "/tmp/wmesh-inert-vm-ssh-owner.completed"
SERVICE = "wmesh-matched-service-v1-root-vm-watch"


def proc_pair(pid: int) -> tuple[str, int] | None:
    path = Path(f"/proc/{pid}/stat")
    if not path.exists():
        return None
    raw = path.read_text()
    close = raw.rfind(") ")
    if close < 0 or not raw.startswith(f"{pid} ("):
        raise RuntimeError("proc_stat_malformed")
    fields = raw[close + 2:].split()
    if len(fields) < 20 or not fields[19].isdigit():
        raise RuntimeError("proc_stat_unreadable")
    return fields[0], int(fields[19])


def drain_group(process: subprocess.Popen) -> None:
    # Popen still owns an unreaped child here. Its PID cannot be reused while
    # poll() says live, even if /proc/stat is unreadable.
    uncertainty = None
    try:
        if process.poll() is None:
            try:
                group = os.getpgid(process.pid)
            except ProcessLookupError:
                group = None
            except OSError as error:
                group = None
                uncertainty = f"ssh_group_unreadable:{error}"
            if group == process.pid:
                try:
                    os.killpg(group, signal.SIGKILL)
                except ProcessLookupError:
                    pass
            elif process.poll() is None:
                uncertainty = uncertainty or "ssh_group_identity_mismatch"
                try:
                    process.kill()  # Popen still owns this unreaped exact child.
                except ProcessLookupError:
                    pass
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired as error:
            try:
                process.kill()
                process.wait(timeout=5)
            except BaseException as cleanup:
                raise RuntimeError(f"ssh_child_cleanup_unproven:{cleanup}") from error
            uncertainty = uncertainty or "ssh_child_first_drain_timed_out"
        if process.poll() is None:
            raise RuntimeError("ssh_child_not_reaped")
    finally:
        for stream in (process.stdin, process.stdout, process.stderr):
            if stream is not None and not stream.closed:
                stream.close()
    if uncertainty:
        raise RuntimeError(uncertainty)


def checked_start(argv: list[str], *, stdin, stdout, stderr) -> tuple[subprocess.Popen, int]:
    if any("\x00" in item for item in argv):
        raise RuntimeError("ssh_command_contains_nul")
    process = subprocess.Popen(argv, stdin=stdin, stdout=stdout, stderr=stderr,
                               start_new_session=True)
    try:
        pair = proc_pair(process.pid)
        if pair is None or pair[0] in {"Z", "X"}:
            raise RuntimeError("ssh_pid_exited_before_receipt")
        if os.getpgid(process.pid) != process.pid:
            raise RuntimeError("ssh_group_mismatch")
        return process, pair[1]
    except BaseException:
        drain_group(process)
        raise


class Trial:
    def __init__(self, out: Path):
        self.out = out
        self.events = []

    def event(self, value: str) -> None:
        self.events.append(f"{time.time_ns()} {value}")
        (self.out / "events.log").write_text("\n".join(self.events) + "\n")

    def remote(self, label: str, command: str, *, allow_fail: bool = False,
               timeout: int = 10) -> str:
        process, start = checked_start(SSH + [command], stdin=subprocess.DEVNULL,
                                       stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        try:
            stdout, stderr = process.communicate(timeout=timeout)
        except BaseException:
            drain_group(process)
            raise
        if len(stdout) > 16384 or len(stderr) > 16384:
            raise RuntimeError("ssh_output_limit")
        (self.out / f"{label}.stdout").write_bytes(stdout)
        (self.out / f"{label}.stderr").write_bytes(stderr)
        (self.out / f"{label}.rc").write_text(f"{process.returncode}\n")
        if process.returncode and not allow_fail:
            raise RuntimeError(f"{label}_ssh_rc_{process.returncode}")
        return stdout.decode().rstrip("\n")

    def owner_readback(self, label: str, boot: str) -> None:
        expected = f"0123456789abcdef01234567 root {boot}"
        command = (
            "set -eu; stage='" + STAGE + "'; "
            "test -d \"$stage\" && test ! -L \"$stage\"; "
            "test \"$(stat -c '%u:%a' \"$stage\")\" = 0:700; "
            "test -f \"$stage/.owner\" && test ! -L \"$stage/.owner\"; "
            "test \"$(stat -c '%u:%a:%h' \"$stage/.owner\")\" = 0:600:1; "
            "cat \"$stage/.owner\"; "
            "test \"$(cat \"$stage/.owner\")\" = '" + expected + "'"
        )
        output = self.remote(label, command)
        if output != expected:
            raise RuntimeError("owner_readback_mismatch")


def qemu_admission_command() -> str:
    return r"""set -eu
test -f /tmp/wmesh-disposable-vm-authorized && test ! -L /tmp/wmesh-disposable-vm-authorized
test "$(stat -c '%u:%a' /tmp/wmesh-disposable-vm-authorized)" = 0:600
test "$(cat /tmp/wmesh-disposable-vm-authorized)" = I_ACKNOWLEDGE_DISPOSABLE_OPENWRT_VM_ONLY
ls /sys/bus/virtio/devices/virtio* >/dev/null
model=$(cat /proc/device-tree/model /proc/device-tree/compatible /sys/class/dmi/id/product_name 2>/dev/null | tr '\000' '\n') || exit 2
printf '%s\n' "$model" | grep -Eiq 'qemu|linux,dummy-virt'
test ! -e /sys/class/net/eth5 && test ! -e /sys/class/net/wmbhsta0
addr=$(ip -4 -o addr show)
case "$addr" in *192.168.24.245*|*192.168.24.250*|*10.98.*|*10.99.*|*10.255.255.*) exit 2;; esac
test ! -e '""" + STAGE + """' && test ! -L '""" + STAGE + """'
test ! -e '""" + READY + """' && test ! -e '""" + RELEASE + """' && test ! -e '""" + COMPLETED + """'
sh /tmp/vm-render/inventory.sh
"""


def release_command(*, if_absent: bool = False) -> str:
    path = shlex.quote(RELEASE)
    if if_absent:
        return (f"set -eu; umask 077; test ! -L {path}; "
                f"if test ! -e {path}; then printf 'release\\n' > {path}; fi")
    return (f"set -eu; umask 077; test ! -e {path} && test ! -L {path}; "
            f"printf 'release\\n' > {path}; "
            f"test \"$(stat -c '%u:%a:%h' {path})\" = 0:600:1")


def marker_cleanup_command(*, require_all: bool) -> str:
    command = "set -eu\n"
    for marker_path in (READY, RELEASE, COMPLETED):
        path = shlex.quote(marker_path)
        if require_all:
            command += f"test -f {path} && test ! -L {path}\n"
        command += (f"if test -e {path} || test -L {path}; then\n"
                    f"  test -f {path} && test ! -L {path}\n"
                    f"  test \"$(stat -c '%u:%a:%h' {path})\" = 0:600:1\n"
                    f"  rm {path}\n"
                    "fi\n"
                    f"test ! -e {path} && test ! -L {path}\n")
    return command


def run(out: Path) -> None:
    if out.exists() or out.is_symlink():
        raise RuntimeError("output_exists")
    out.mkdir(mode=0o700)
    trial = Trial(out)
    trial.event("host_begin")
    boot = trial.remote("boot", "cat /proc/sys/kernel/random/boot_id")
    if not re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", boot):
        raise RuntimeError("guest_boot_invalid")
    trial.remote("qemu-admission", qemu_admission_command())
    command = "sh /tmp/vm-render/create-ssh-loss-pause.sh"
    stdout_path = out / "caller.stdout"
    stderr_path = out / "caller.stderr"
    with stdout_path.open("xb") as stdout, stderr_path.open("xb") as stderr:
        caller, caller_start = checked_start(SSH + [command], stdin=subprocess.DEVNULL,
                                             stdout=stdout, stderr=stderr)
        (out / "caller-owner.txt").write_text(f"{caller.pid} {caller_start}\n")
        completed = False
        remote_drained = False
        guest_pid = 0
        guest_start = 0
        try:
            marker = ""
            for attempt in range(15):
                marker = trial.remote(f"ready-poll-{attempt}",
                                      f"test -f {READY} && cat {READY}", allow_fail=True)
                if marker:
                    break
                time.sleep(1)
            pieces = marker.split()
            if len(pieces) != 2 or not all(part.isdigit() for part in pieces):
                raise RuntimeError("remote_ready_missing")
            guest_pid, guest_start = map(int, pieces)
            (out / "guest-owner.txt").write_text(marker + "\n")
            trial.owner_readback("owner-before-loss", boot)
            current = proc_pair(caller.pid)
            if current is None or current[1] != caller_start or current[0] in {"Z", "X"}:
                raise RuntimeError("caller_identity_lost_before_fault")
            if os.getpgid(caller.pid) != caller.pid:
                raise RuntimeError("caller_group_mismatch")
            trial.event("host_ssh_sigkill_after_guest_owner")
            os.killpg(caller.pid, signal.SIGKILL)
            caller.wait(timeout=5)
            current = proc_pair(caller.pid)
            if current and current[1] == caller_start and current[0] not in {"Z", "X"}:
                raise RuntimeError("caller_survived_sigkill")
            (out / "caller.rc").write_text(str(caller.returncode) + "\n")
            trial.owner_readback("owner-after-loss", boot)
            remote_stat = trial.remote("guest-before-release",
                                       f"cat /proc/{guest_pid}/stat", allow_fail=True)
            if not remote_stat or not remote_stat.startswith(f"{guest_pid} ("):
                raise RuntimeError("guest_actor_died_before_release")
            close = remote_stat.rfind(") ")
            fields = remote_stat[close + 2:].split()
            if close < 0 or len(fields) < 20 or not fields[19].isdigit() or \
                    int(fields[19]) != guest_start or fields[0] in {"Z", "X"}:
                raise RuntimeError("guest_actor_identity_drift")
            trial.remote("release", release_command())
            completion = ""
            for attempt in range(12):
                completion = trial.remote(f"completion-poll-{attempt}",
                                          f"test -f {COMPLETED} && cat {COMPLETED}",
                                          allow_fail=True)
                if completion:
                    break
                time.sleep(1)
            if completion != "late-output-attempt":
                raise RuntimeError("remote_late_completion_missing")
            trial.event("guest_late_output_attempt_observed")
            trial.owner_readback("owner-after-release", boot)
            for attempt in range(12):
                remote_state = trial.remote(
                    f"remote-exit-poll-{attempt}",
                    f"if test ! -e /proc/{guest_pid}; then printf 'gone\\n'; "
                    f"else cat /proc/{guest_pid}/stat; fi")
                if remote_state == "gone":
                    break
                close = remote_state.rfind(") ")
                fields = remote_state[close + 2:].split() if close >= 0 else []
                if not remote_state.startswith(f"{guest_pid} (") or \
                        len(fields) < 20 or not fields[19].isdigit():
                    raise RuntimeError("remote_exit_stat_unreadable")
                if int(fields[19]) != guest_start or fields[0] in {"Z", "X"}:
                    break
                time.sleep(1)
            else:
                raise RuntimeError("remote_actor_not_drained")
            remote_drained = True
            trial.remote("retire", "sh /tmp/vm-render/retire.sh")
            trial.remote("marker-cleanup", marker_cleanup_command(require_all=True))
            service_json = shlex.quote(json.dumps({"name": SERVICE}, separators=(",", ":")))
            terminal = f"""set -eu
test ! -e {shlex.quote(STAGE)} && test ! -L {shlex.quote(STAGE)}
listing=$(ubus -S call service list {service_json})
test "$listing" = '{{}}'
sh /tmp/vm-render/inventory.sh
printf 'ssh_loss_terminal=verified\\n'
"""
            if not trial.remote("terminal", terminal).endswith("ssh_loss_terminal=verified"):
                raise RuntimeError("terminal_missing")
            trial.event("ssh_loss_fault=passed")
            completed = True
        finally:
            if caller.poll() is None:
                drain_group(caller)
            if not completed:
                # Best effort cannot convert a failed fault into pass.
                try:
                    trial.remote("finally-release", release_command(if_absent=True), allow_fail=True)
                    trial.remote("finally-retire", "sh /tmp/vm-render/retire.sh", allow_fail=True)
                    if remote_drained:
                        trial.remote("finally-marker-cleanup", marker_cleanup_command(
                            require_all=False), allow_fail=True)
                except Exception as error:
                    trial.event(f"finally_cleanup_unproven:{type(error).__name__}")
        if completed:
            (out / "RESULT.txt").write_text("inert_ssh_loss=passed\n")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: ssh-loss-host.py OUT_DIR")
    try:
        run(Path(sys.argv[1]))
    except BaseException as error:
        print(f"inert_ssh_loss_error={type(error).__name__}:{error}", file=sys.stderr)
        raise
