#!/usr/bin/env python3
"""Hosted Linux loopback OpenSSH faults; no T2 address or key is accepted."""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import pwd
import re
import resource
import shlex
import signal
import socket
import stat
import subprocess
import sys
import threading
import time

SOURCE_SHA = "a7b225a4c7ccab7bcab8c38cf171203da1bc80de1976f63d0c62f27a83f9a9a7"
SENTINEL = "I_ACKNOWLEDGE_LOOPBACK_SSH_FAULTS_ONLY"
SIZE = 64 * 1024 * 1024


def source_module():
    path = Path(__file__).with_name("t2-relay51-rsyslog-prefix-archive-v1.py")
    if hashlib.sha256(path.read_bytes()).hexdigest() != SOURCE_SHA:
        raise RuntimeError("archive_source_pin")
    spec = importlib.util.spec_from_file_location("prefix_archive", path)
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    if module.LIVE_ADMISSION:
        raise RuntimeError("archive_live_enabled")
    return module


def private_file(path: Path) -> None:
    info = path.lstat()
    if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or
        stat.S_IMODE(info.st_mode) != 0o600 or info.st_nlink != 1):
        raise RuntimeError("fixture_file_identity:" + path.name)


def proc_identity(pid: int) -> tuple[str, int] | None:
    path = Path(f"/proc/{pid}/stat")
    if not path.exists():
        return None
    raw = path.read_text()
    if not raw.startswith(f"{pid} (") or ") " not in raw:
        raise RuntimeError("fixture_proc_shape")
    fields = raw.rsplit(") ", 1)[1].split()
    if len(fields) < 20 or not fields[19].isdigit() or int(fields[19]) <= 0:
        raise RuntimeError("fixture_proc_start")
    return fields[0], int(fields[19])


def same_live(pid: int, start: int) -> bool:
    found = proc_identity(pid)
    return found is not None and found[1] == start and found[0] not in ("Z", "X")


def exact_remote_head(pid: int, start: int) -> bool:
    if not same_live(pid, start):
        return False
    try:
        argv = Path(f"/proc/{pid}/cmdline").read_bytes().rstrip(b"\0").split(b"\0")
    except FileNotFoundError:
        return False
    return argv == [b"head", b"-c", str(SIZE).encode(), b"/dev/zero"]


def exact_local_ssh(pid: int, start: int, pgid: int) -> bool:
    if pid != pgid or not same_live(pid, start):
        return False
    try:
        argv = Path(f"/proc/{pid}/cmdline").read_bytes().rstrip(b"\0").split(b"\0")
        return argv[:2] == [b"ssh", b"-F"] and os.getpgid(pid) == pgid
    except (FileNotFoundError, ProcessLookupError):
        return False


def read_ssh_owner(path: Path) -> tuple[int, int, int] | None:
    if not path.exists():
        return None
    private_file(path)
    fields = path.read_text().split()
    if len(fields) != 3 or not all(re.fullmatch(r"[1-9][0-9]*", x) for x in fields):
        raise RuntimeError("caller_ssh_owner_shape")
    return tuple(map(int, fields))


def read_remote_owner(path: Path) -> tuple[int, int] | None:
    if not path.exists():
        return None
    private_file(path)
    fields = path.read_text().split()
    if len(fields) != 2 or not all(re.fullmatch(r"[1-9][0-9]*", x) for x in fields):
        raise RuntimeError("caller_remote_owner_shape")
    return tuple(map(int, fields))


def save(path: Path, data: str) -> None:
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    try:
        os.fchmod(fd, 0o600)
        raw = data.encode("ascii")
        if os.write(fd, raw) != len(raw):
            raise RuntimeError("fixture_write_short")
        os.fsync(fd)
    finally:
        os.close(fd)


def wait_until(predicate, seconds: float) -> bool:
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return predicate()


class LoopbackCore:
    def __init__(self, module, *, key: Path, known: Path, port: int, user: str):
        real = module.core_module()
        self.leader_owns_group = real.leader_owns_group
        self.group_absent = real.group_absent
        self.key, self.known, self.port, self.user = key, known, port, user

    def ssh_argv(self, _key, _known, command: str) -> list[str]:
        return ["ssh", "-F", "/dev/null", "-i", str(self.key),
                "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
                "-o", "StrictHostKeyChecking=yes",
                "-o", f"UserKnownHostsFile={self.known}",
                "-o", "ControlMaster=no", "-o", "ControlPath=none",
                "-o", "ConnectTimeout=3", "-p", str(self.port),
                f"{self.user}@127.0.0.1", command]


def child_call(module, core, out: Path) -> None:
    real_popen = module.subprocess.Popen
    owner_path = out / "caller.ssh.owner"

    def receipted_popen(*args, **kwargs):
        proc = real_popen(*args, **kwargs)
        identity = proc_identity(proc.pid)
        if identity is None or identity[0] not in ("R", "S", "I"):
            raise RuntimeError("ssh_owner_missing")
        save(owner_path, f"{proc.pid} {identity[1]} {os.getpgid(proc.pid)}\n")
        return proc

    module.subprocess.Popen = receipted_popen
    remote_pid = out / "caller.remote.pid"
    command = ("/bin/sh -c " + shlex.quote(
        f"umask 077; printf '%s\\n' \"$$\" > {shlex.quote(str(remote_pid))}; "
        f"exec head -c {SIZE} /dev/zero"))
    sink = os.open(os.devnull, os.O_WRONLY)
    try:
        module.ssh_stream(core, Path("."), Path("."), command, sink,
                          exact_bytes=SIZE, cap=SIZE, evidence=out / "caller",
                          timeout=120)
        save(out / "caller.false_complete", "unexpected\n")
    finally:
        os.close(sink)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=("run", "child"))
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--key", type=Path, required=True)
    parser.add_argument("--known", type=Path, required=True)
    parser.add_argument("--sentinel", type=Path, required=True)
    parser.add_argument("--port", type=int, required=True)
    parser.add_argument("--user", required=True)
    args = parser.parse_args()
    if (socket.gethostbyname("localhost") != "127.0.0.1" or
        args.port != 22229 or args.user != pwd.getpwuid(os.getuid()).pw_name):
        raise RuntimeError("loopback_identity")
    for path in (args.key, args.known, args.sentinel):
        private_file(path)
    if args.sentinel.read_text() != SENTINEL + "\n":
        raise RuntimeError("loopback_sentinel")
    info = args.out.lstat()
    if (not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or
        stat.S_IMODE(info.st_mode) != 0o700):
        raise RuntimeError("fixture_output_identity")
    module = source_module()
    core = LoopbackCore(module, key=args.key, known=args.known, port=args.port, user=args.user)
    if args.mode == "child":
        child_call(module, core, args.out)
        return 0

    # Real local SSH authentication before any fault; destination is fixed to
    # loopback by LoopbackCore and ephemeral known_hosts.
    check = subprocess.run(core.ssh_argv(None, None, "true"), capture_output=True, timeout=10)
    save(args.out / "auth.rc", str(check.returncode) + "\n")
    save(args.out / "auth.stderr", check.stderr.decode("utf-8", "replace"))
    if check.returncode != 0:
        raise RuntimeError("loopback_auth")

    full = os.open(os.devnull, os.O_WRONLY)
    try:
        started = time.monotonic()
        total, _ = module.ssh_stream(core, args.key, args.known,
                                     f"head -c {SIZE} /dev/zero", full,
                                     exact_bytes=SIZE, cap=SIZE,
                                     evidence=args.out / "paced", timeout=120)
        elapsed = time.monotonic() - started
    finally:
        os.close(full)
    if total != SIZE or elapsed < SIZE / module.PREFIX_RATE_BYTES_PER_SECOND - 0.2:
        raise RuntimeError("paced_transfer_rate")
    maxrss_kib = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    save(args.out / "paced.summary",
         f"bytes={total}\nelapsed_ms={int(elapsed*1000)}\nmaxrss_kib={maxrss_kib}\n"
         "read_chunk_cap_bytes=65536\n")
    print("loopback_64mib_paced=passed", flush=True)

    alarm = threading.Event()
    timer = threading.Timer(0.5, alarm.set)
    partial = args.out / "alarm.partial"
    fd = os.open(partial, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    try:
        timer.start()
        try:
            module.ssh_stream(core, args.key, args.known, f"head -c {SIZE} /dev/zero",
                              fd, exact_bytes=SIZE, cap=SIZE, evidence=args.out / "alarm",
                              timeout=120, abort_event=alarm)
        except RuntimeError as exc:
            if str(exc) != "target_health_alarm":
                raise
        else:
            raise RuntimeError("health_alarm_false_complete")
    finally:
        timer.cancel()
        os.close(fd)
    partial_size = partial.stat().st_size
    if not 0 <= partial_size < SIZE:
        raise RuntimeError("health_alarm_partial_bound")
    save(args.out / "alarm.summary", f"partial_bytes={partial_size}\n")
    partial.unlink()
    print("loopback_health_abort=passed", flush=True)

    command = [sys.executable, str(Path(__file__)), "child", "--out", str(args.out),
               "--key", str(args.key), "--known", str(args.known),
               "--sentinel", str(args.sentinel), "--port", str(args.port),
               "--user", args.user]
    caller = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              start_new_session=True)
    ssh_fd = remote_fd = None
    ssh_owner: tuple[int, int, int] | None = None
    remote_owner: tuple[int, int] | None = None
    completed = False
    try:
        owner = args.out / "caller.ssh.owner"
        remote = args.out / "caller.remote.pid"
        if not wait_until(lambda: owner.exists() and remote.exists(), 10):
            raise RuntimeError("caller_owner_receipts_missing")
        ssh_owner = read_ssh_owner(owner)
        assert ssh_owner is not None
        ssh_pid, ssh_start, ssh_pgid = ssh_owner
        private_file(remote)
        remote_fields = remote.read_text().split()
        if len(remote_fields) != 1 or not re.fullmatch(r"[1-9][0-9]*", remote_fields[0]):
            raise RuntimeError("caller_remote_pid_shape")
        remote_pid = int(remote_fields[0])
        remote_identity = proc_identity(remote_pid)
        if (not exact_local_ssh(ssh_pid, ssh_start, ssh_pgid) or
            remote_identity is None or not exact_remote_head(remote_pid, remote_identity[1])):
            raise RuntimeError("caller_owner_not_live")
        ssh_fd = os.pidfd_open(ssh_pid)
        remote_fd = os.pidfd_open(remote_pid)
        if (not exact_local_ssh(ssh_pid, ssh_start, ssh_pgid) or
            not exact_remote_head(remote_pid, remote_identity[1])):
            raise RuntimeError("caller_owner_changed")
        remote_owner = (remote_pid, remote_identity[1])
        save(args.out / "caller.remote.owner", f"{remote_pid} {remote_identity[1]}\n")
        os.kill(caller.pid, signal.SIGKILL)
        caller.wait(timeout=5)
        if not wait_until(lambda: not same_live(ssh_pid, ssh_start) and
                          not same_live(remote_pid, remote_identity[1]) and
                          core.group_absent(ssh_pgid), 10):
            raise RuntimeError("caller_loss_remote_unresolved")
        if (args.out / "caller.false_complete").exists():
            raise RuntimeError("caller_loss_false_complete")
        save(args.out / "caller.terminal", f"ssh={ssh_pid}:{ssh_start}\nremote={remote_pid}:{remote_identity[1]}\n")
        completed = True
    finally:
        if caller.poll() is None:
            os.kill(caller.pid, signal.SIGKILL)
            caller.wait(timeout=5)
        # An early receipt failure can still leave the direct SSH child. Read
        # its durable owner record and signal only an exact live PID/start/cmd.
        if ssh_owner is None:
            ssh_owner = read_ssh_owner(args.out / "caller.ssh.owner")
        if remote_owner is None:
            remote_owner = read_remote_owner(args.out / "caller.remote.owner")
        if ssh_owner is not None:
            pid, start, pgid = ssh_owner
            if exact_local_ssh(pid, start, pgid):
                if ssh_fd is None:
                    ssh_fd = os.pidfd_open(pid)
                if exact_local_ssh(pid, start, pgid):
                    signal.pidfd_send_signal(ssh_fd, signal.SIGKILL)
            if not wait_until(lambda: not same_live(pid, start) and core.group_absent(pgid), 10):
                raise RuntimeError("caller_ssh_cleanup_unresolved")
        if remote_owner is not None:
            pid, start = remote_owner
            if exact_remote_head(pid, start):
                if remote_fd is None:
                    remote_fd = os.pidfd_open(pid)
                if exact_remote_head(pid, start):
                    signal.pidfd_send_signal(remote_fd, signal.SIGKILL)
            if not wait_until(lambda: not same_live(pid, start), 10):
                raise RuntimeError("caller_remote_cleanup_unresolved")
        if not completed:
            if ssh_owner is None or remote_owner is None:
                save(args.out / "caller.cleanup", "process_identity_unresolved\n")
            else:
                save(args.out / "caller.cleanup", "exact_owned_processes_terminal\n")
        for fd in (ssh_fd, remote_fd):
            if fd is not None:
                os.close(fd)
        for stream in (caller.stdout, caller.stderr):
            if stream is not None:
                stream.close()
    print("loopback_caller_loss_terminal=passed", flush=True)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("loopback_fault_error=" + type(exc).__name__ + ":" + str(exc), file=sys.stderr)
        sys.exit(2)
