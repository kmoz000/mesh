#!/usr/bin/env python3
"""Disposable Linux VM model of relay .51 rsyslog's five files and FIFO.

Never contact or modify a T2. The fixture requires an exact hosted-runner stage
under RUNNER_TEMP and has no live-admission or target SSH path.
"""
from __future__ import annotations

import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import pwd
import re
import select
import shlex
import shutil
import signal
import socket
import stat
import subprocess
import sys
import threading
import time
import types

SENTINEL = "I_ACKNOWLEDGE_DISPOSABLE_RSYSLOG_VM_ONLY\n"
FILES = ("all.log", "kernel.log", "secure", "cron", "boot.log")
PIPE = "agent.pipe"
PREFIX = "T2RSYSLOGVM"
POLL = 0.05


def fail(reason: str) -> None:
    raise RuntimeError(reason)


def check_stage(path: Path) -> None:
    runner_temp = Path(os.environ["RUNNER_TEMP"]).resolve()
    if (path.parent != runner_temp / "rsyslog-fullconfig-fixture" or
        path.name not in ("normal", "before_hup", "after_hup", "unknown_hup",
                          "ssh_before_hup", "ssh_after_hup")):
        fail("stage_path")
    parent = path.parent.lstat()
    if (not stat.S_ISDIR(parent.st_mode) or parent.st_uid != os.getuid() or
        stat.S_IMODE(parent.st_mode) != 0o700):
        fail("fixture_parent_identity")
    info = path.lstat()
    marker = path / "sentinel"
    mark = marker.lstat()
    if (not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or
        stat.S_IMODE(info.st_mode) != 0o700 or
        not stat.S_ISREG(mark.st_mode) or mark.st_uid != os.getuid() or
        stat.S_IMODE(mark.st_mode) != 0o600 or mark.st_nlink != 1 or
        marker.read_text() != SENTINEL):
        fail("stage_sentinel")
    if sys.platform != "linux" or not Path("/proc/self/fd").is_dir():
        fail("linux_proc_required")
    boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
    if boot == "93863bf9-8cc2-4707-9277-6dede153739b":
        fail("target_boot_refused")
    net = subprocess.run(["ip", "-4", "-o", "addr", "show"], capture_output=True,
                         timeout=3)
    if (net.returncode != 0 or len(net.stdout) > 16384 or
        b"10.255.255." in net.stdout or b"192.168.24." in net.stdout or
        re.search(rb"\b(?:wmbh[0-9]+|ath[0-9]+|eth5)\b", net.stdout)):
        fail("target_network_refused")
    try:
        ifnames = {child.name for child in Path("/sys/class/net").iterdir()}
    except OSError as exc:
        raise RuntimeError("interface_inventory_unreadable") from exc
    if any(re.fullmatch(r"(?:wmbh[0-9]+|ath[0-9]+|eth5)", name) for name in ifnames):
        fail("target_interface_refused")


def write_once(path: Path, raw: bytes) -> None:
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    try:
        os.fchmod(fd, 0o600)
        if os.write(fd, raw) != len(raw):
            fail("short_receipt")
        os.fsync(fd)
    finally:
        os.close(fd)
    dirfd = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(dirfd)
    finally:
        os.close(dirfd)


def wait_until(predicate, seconds: float) -> bool:
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if predicate():
            return True
        time.sleep(POLL)
    return predicate()


def proc_identity(pid: int) -> tuple[str, int] | None:
    path = Path(f"/proc/{pid}/stat")
    if not path.exists():
        return None
    raw = path.read_text()
    if not raw.startswith(f"{pid} (") or ") " not in raw:
        fail("proc_stat_shape")
    fields = raw.rsplit(") ", 1)[1].split()
    if len(fields) < 20 or not re.fullmatch(r"[1-9][0-9]*", fields[19]):
        fail("proc_start")
    return fields[0], int(fields[19])


def exact_proc(pid: int, start: int, executable: Path) -> bool:
    found = proc_identity(pid)
    if found is None or found[1] != start or found[0] not in ("R", "S", "I"):
        return False
    try:
        return Path(os.readlink(f"/proc/{pid}/exe")) == executable.resolve()
    except FileNotFoundError:
        return False


def fd_identities(pid: int) -> dict[int, tuple[int, int, int]]:
    folder = Path(f"/proc/{pid}/fd")
    if not folder.is_dir():
        fail("fd_dir_unreadable")
    result: dict[int, tuple[int, int, int]] = {}
    for child in folder.iterdir():
        if not child.name.isdigit():
            fail("fd_name")
        info = child.stat()
        result[int(child.name)] = (info.st_dev, info.st_ino, info.st_mode)
    return result


def count_inode(pid: int, info: os.stat_result) -> int:
    return sum(1 for dev, ino, _ in fd_identities(pid).values()
               if dev == info.st_dev and ino == info.st_ino)


def file_receipt(path: Path) -> dict[str, int | str]:
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_size > 1_048_576:
        fail("file_type_" + path.name)
    with path.open("rb") as source:
        prefix = source.read(info.st_size)
    if len(prefix) != info.st_size:
        fail("file_short_read_" + path.name)
    return {"dev": info.st_dev, "ino": info.st_ino, "size": info.st_size,
            "prefix_sha256": hashlib.sha256(prefix).hexdigest(),
            "prefix_bytes": len(prefix)}


def assert_stable_file(path: Path, old: dict[str, int | str]) -> None:
    now = file_receipt(path)
    if (now["dev"] != old["dev"] or now["ino"] != old["ino"] or
        now["size"] < old["size"]):
        fail("nonrotated_inode_or_size_" + path.name)
    with path.open("rb") as source:
        prefix = source.read(int(old["prefix_bytes"]))
    if hashlib.sha256(prefix).hexdigest() != old["prefix_sha256"]:
        fail("nonrotated_prefix_" + path.name)


def config(stage: Path) -> bytes:
    logs = stage / "logs"
    sock = stage / "in.sock"
    rows = [f'global(workDirectory="{stage}")',
            'module(load="imuxsock" SysSock.Use="off")',
            f'input(type="imuxsock" Socket="{sock}")',
            'module(load="builtin:ompipe")',
            'template(name="TestMsg" type="string" string="%msg%\\n")',
            f'*.* action(type="ompipe" Pipe="{stage / PIPE}" Template="TestMsg")',
            f'*.* action(type="omfile" file="{logs / "all.log"}" template="TestMsg")',
            f'kern.* action(type="omfile" file="{logs / "kernel.log"}" template="TestMsg")',
            f'authpriv.* action(type="omfile" file="{logs / "secure"}" template="TestMsg")',
            f'cron.* action(type="omfile" file="{logs / "cron"}" template="TestMsg")',
            f'local7.* action(type="omfile" file="{logs / "boot.log"}" template="TestMsg")']
    return ("\n".join(rows) + "\n").encode("ascii")


def send(stage: Path, priority: int, tag: str) -> None:
    if not re.fullmatch(r"[A-Z0-9_]+", tag):
        fail("tag")
    payload = f"<{priority}>Dec  6 04:00:00 vm t2fixture: {PREFIX}_{tag}".encode("ascii")
    with socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM) as sender:
        sender.sendto(payload, str(stage / "in.sock"))


def has(path: Path, tag: str) -> bool:
    return path.exists() and (PREFIX + "_" + tag).encode() in path.read_bytes()


def start_transition_producer(stage: Path) -> tuple[threading.Thread, threading.Event, list[BaseException]]:
    """Send on the old inode after rename and continue through the HUP marker."""
    stop = threading.Event()
    errors: list[BaseException] = []

    def loop() -> None:
        try:
            if not wait_until(lambda: (stage / "handoff.renamed").exists() or stop.is_set(), 8):
                fail("producer_rename_timeout")
            if stop.is_set():
                return
            send(stage, 13, "MID_USER_0")
            if not wait_until(lambda: has(stage / "logs" / "all.old", "MID_USER_0") or
                              stop.is_set(), 5):
                fail("producer_old_write_missing")
            if stop.is_set():
                return
            write_once(stage / "producer.old", b"MID_USER_0\n")
            for index in range(1, 121):
                if stop.wait(0.05):
                    return
                if (stage / "handoff.hup.sent").exists():
                    send(stage, 13, "MID_AFTER_HUP")
                    write_once(stage / "producer.after_hup", b"MID_AFTER_HUP\n")
                    return
                send(stage, 13, f"MID_USER_{index}")
            fail("producer_hup_timeout")
        except BaseException as exc:
            errors.append(exc)

    thread = threading.Thread(target=loop, daemon=True)
    thread.start()
    return thread, stop, errors


class PipeReader:
    def __init__(self, stage: Path):
        self.stage = stage
        self.stop = threading.Event()
        self.error: BaseException | None = None
        self.thread: threading.Thread | None = None
        self.fd: int | None = None

    def start(self) -> None:
        path = self.stage / PIPE
        os.mkfifo(path, 0o600)
        self.fd = os.open(path, os.O_RDWR | os.O_NONBLOCK | os.O_NOFOLLOW)
        sink = self.stage / "pipe.capture"

        def loop():
            try:
                out = os.open(sink, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
                try:
                    while not self.stop.wait(0.05):
                        ready, _, _ = select.select([self.fd], [], [], 0)
                        if ready:
                            chunk = os.read(self.fd, 4096)
                            if chunk:
                                if os.write(out, chunk) != len(chunk):
                                    fail("pipe_short_write")
                    os.fsync(out)
                finally:
                    os.close(out)
            except BaseException as exc:
                self.error = exc

        self.thread = threading.Thread(target=loop, daemon=True)
        self.thread.start()

    def finish(self) -> None:
        self.stop.set()
        if self.thread is not None:
            self.thread.join(timeout=3)
            if self.thread.is_alive():
                fail("pipe_reader_stuck")
        if self.fd is not None:
            os.close(self.fd)
            self.fd = None
        if self.error is not None:
            raise self.error


def handoff(stage: Path, *, pid: int, start: int, executable: Path,
            old_info: os.stat_result, pause: str | None = None) -> None:
    """Single output handoff with immutable phases; recovery never re-HUPs."""
    lock = stage / "decision.lock"
    lockfd = os.open(lock, os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    try:
        os.fchmod(lockfd, 0o600)
        fcntl.flock(lockfd, fcntl.LOCK_EX)
        _handoff_locked(stage, pid=pid, start=start, executable=executable,
                        old_info=old_info, pause=pause)
    finally:
        os.close(lockfd)


def _handoff_locked(stage: Path, *, pid: int, start: int, executable: Path,
                    old_info: os.stat_result, pause: str | None) -> None:
    logs = stage / "logs"
    active = logs / "all.log"
    old = logs / "all.old"
    if not exact_proc(pid, start, executable):
        fail("writer_identity")
    intent = stage / "handoff.intent"
    renamed = stage / "handoff.renamed"
    hup_intent = stage / "handoff.hup.intent"
    hup_sent = stage / "handoff.hup.sent"
    if not intent.exists():
        if old.exists() or renamed.exists() or hup_intent.exists() or hup_sent.exists():
            fail("handoff_history")
        write_once(intent, f"{pid} {start} {old_info.st_dev}:{old_info.st_ino}\n".encode())
    elif intent.read_text() != f"{pid} {start} {old_info.st_dev}:{old_info.st_ino}\n":
        fail("handoff_intent_mismatch")
    if not renamed.exists():
        if not active.exists() or old.exists():
            fail("rename_ambiguous")
        if (active.stat().st_dev, active.stat().st_ino) != (old_info.st_dev, old_info.st_ino):
            fail("rename_identity")
        os.rename(active, old)
        write_once(renamed, f"{old_info.st_dev}:{old_info.st_ino}\n".encode())
    elif (not old.exists() or old.stat().st_dev != old_info.st_dev or
          old.stat().st_ino != old_info.st_ino or
          (active.exists() and (not hup_sent.exists() or
           (active.stat().st_dev, active.stat().st_ino) ==
           (old_info.st_dev, old_info.st_ino)))):
        fail("renamed_identity")
    if stage.name in ("normal", "before_hup", "after_hup",
                      "ssh_before_hup", "ssh_after_hup") and not wait_until(
            lambda: (stage / "producer.old").exists(), 5):
        fail("producer_old_receipt_missing")
    if pause == "before_hup":
        write_once(stage / "pause.before_hup", b"ready\n")
        while True:
            time.sleep(1)
    if hup_intent.exists() and not hup_sent.exists():
        fail("hup_signal_unknown_quarantine")
    if not hup_sent.exists():
        write_once(hup_intent, f"{pid} {start}\n".encode())
        if pause == "unknown_hup":
            write_once(stage / "pause.unknown_hup", b"ready\n")
            while True:
                time.sleep(1)
        if not exact_proc(pid, start, executable):
            fail("writer_changed_before_hup")
        fd = os.pidfd_open(pid)
        try:
            if not exact_proc(pid, start, executable):
                fail("writer_changed_after_pidfd")
            signal.pidfd_send_signal(fd, signal.SIGHUP)
        finally:
            os.close(fd)
        write_once(hup_sent, f"{pid} {start}\n".encode())
    elif (hup_sent.read_text() != f"{pid} {start}\n" or
          hup_intent.read_text() != f"{pid} {start}\n"):
        fail("hup_receipt_mismatch")
    if pause == "after_hup":
        write_once(stage / "pause.after_hup", b"ready\n")
        while True:
            time.sleep(1)
    if stage.name in ("normal", "before_hup", "after_hup",
                      "ssh_before_hup", "ssh_after_hup") and not wait_until(
            lambda: (stage / "producer.after_hup").exists(), 5):
        fail("producer_after_hup_receipt_missing")
    if not wait_until(lambda: exact_proc(pid, start, executable) and
                      count_inode(pid, old_info) == 0, 8):
        fail("old_writer_fd_not_closed")
    closed = stage / "handoff.old_closed"
    expected = f"{old_info.st_dev}:{old_info.st_ino}\n".encode()
    if closed.exists():
        if closed.read_bytes() != expected:
            fail("old_closed_receipt_mismatch")
    else:
        write_once(closed, expected)


def worker(stage: Path, pause: str) -> int:
    check_stage(stage)
    owner = proc_identity(os.getpid())
    if owner is None or owner[0] not in ("R", "S", "I"):
        fail("transport_owner_identity")
    boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
    write_once(stage / "transport.owner",
               f"{boot} {stage.name} {os.getpid()} {owner[1]} {pause}\n".encode())
    fields = (stage / "rsyslog.owner").read_text().split()
    if (len(fields) != 3 or not fields[0].isdigit() or
        not fields[1].isdigit() or not Path(fields[2]).is_absolute()):
        fail("worker_owner_receipt")
    pid, start = int(fields[0]), int(fields[1])
    before = json.loads((stage / "before.json").read_text())
    old = before["all.log"]
    handoff(stage, pid=pid, start=start, executable=Path(fields[2]),
            old_info=types.SimpleNamespace(st_dev=old["dev"], st_ino=old["ino"]),
            pause=pause)
    fail("paused_worker_returned")


def inject_caller_loss(stage: Path, pause: str, *, pid: int, start: int,
                       executable: Path, old_info: os.stat_result) -> bool:
    command = [sys.executable, str(Path(__file__)), "--stage", str(stage),
               "--mode", "worker", "--pause", pause]
    with (stage / ("caller." + pause + ".stdout")).open("wb") as out, \
         (stage / ("caller." + pause + ".stderr")).open("wb") as err:
        caller = subprocess.Popen(command, stdout=out, stderr=err, start_new_session=True)
    try:
        marker = stage / ("pause." + pause)
        if not wait_until(lambda: marker.exists() or caller.poll() is not None, 5):
            fail("caller_pause_timeout")
        found = proc_identity(caller.pid)
        if (not marker.exists() or found is None or found[0] not in ("R", "S", "I") or
            os.getpgid(caller.pid) != caller.pid):
            fail("caller_not_paused")
        identity = found[1]
        raw_argv = Path(f"/proc/{caller.pid}/cmdline").read_bytes()
        argv = raw_argv.rstrip(b"\0").split(b"\0")
        if (argv[-4:] != [b"--mode", b"worker", b"--pause", pause.encode()] or
            str(stage).encode() not in argv):
            fail("caller_command_identity")
        fd = os.pidfd_open(caller.pid)
        try:
            current = proc_identity(caller.pid)
            if (current is None or current[1] != identity or
                current[0] not in ("R", "S", "I") or os.getpgid(caller.pid) != caller.pid):
                fail("caller_pidfd_identity")
            signal.pidfd_send_signal(fd, signal.SIGKILL)
        finally:
            os.close(fd)
        rc = caller.wait(timeout=5)
        if rc != -signal.SIGKILL:
            fail("caller_kill_receipt")
        write_once(stage / ("caller." + pause + ".killed"),
                   f"{caller.pid} {identity} {-signal.SIGKILL}\n".encode())
    finally:
        if caller.poll() is None:
            caller.kill()
            caller.wait(timeout=5)
    if pause == "unknown_hup":
        try:
            handoff(stage, pid=pid, start=start, executable=executable, old_info=old_info)
        except RuntimeError as exc:
            if str(exc) != "hup_signal_unknown_quarantine":
                raise
            write_once(stage / "unknown_hup.quarantine", b"no_repeat_signal\n")
            print("unknown_hup_quarantine=passed", flush=True)
            return False
        fail("unknown_hup_false_success")
    handoff(stage, pid=pid, start=start, executable=executable, old_info=old_info)
    print("caller_loss_" + pause + "_recovered=passed", flush=True)
    return True


def ssh_material() -> tuple[Path, Path, str, int]:
    runner_temp = Path(os.environ["RUNNER_TEMP"]).resolve()
    private = runner_temp / "rsyslog-ssh-private"
    key, known = private / "client", private / "known_hosts"
    for path in (key, known):
        info = path.lstat()
        if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or
            stat.S_IMODE(info.st_mode) != 0o600 or info.st_nlink != 1):
            fail("ssh_material_identity")
    if (not stat.S_ISDIR(private.lstat().st_mode) or
        stat.S_IMODE(private.lstat().st_mode) != 0o700 or
        private.lstat().st_uid != os.getuid()):
        fail("ssh_private_identity")
    user = os.environ.get("VM_SSH_USER", "")
    if (not re.fullmatch(r"[a-z_][a-z0-9_-]*", user) or
            user != pwd.getpwuid(os.getuid()).pw_name):
        fail("ssh_user_identity")
    port = 22229
    if os.environ.get("VM_SSH_PORT") != str(port):
        fail("ssh_port")
    known_rows = known.read_text().splitlines()
    if (len(known_rows) != 1 or
            re.fullmatch(r"\[127\.0\.0\.1\]:22229 ssh-ed25519 [A-Za-z0-9+/=]+",
                         known_rows[0]) is None):
        fail("ssh_known_host")
    return key, known, user, port


def transport_owner(stage: Path, pause: str) -> tuple[int, int]:
    rows = (stage / "transport.owner").read_text().split()
    boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
    if (len(rows) != 5 or rows[0] != boot or rows[1] != stage.name or
        not re.fullmatch(r"[1-9][0-9]*", rows[2]) or
        not re.fullmatch(r"[1-9][0-9]*", rows[3]) or rows[4] != pause):
        fail("transport_owner_shape")
    return int(rows[2]), int(rows[3])


def exact_transport_worker(stage: Path, pause: str, pid: int, start: int) -> bool:
    if not exact_proc(pid, start, Path(sys.executable)):
        return False
    argv = Path(f"/proc/{pid}/cmdline").read_bytes().rstrip(b"\0").split(b"\0")
    return argv[-6:] == [b"--stage", str(stage).encode(), b"--mode", b"worker",
                         b"--pause", pause.encode()]


def old_worker_absent(pid: int, start: int) -> bool:
    try:
        os.stat(f"/proc/{pid}")
    except FileNotFoundError:
        return True
    found = proc_identity(pid)
    if found is None:
        fail("transport_proc_unreadable")
    return found[1] != start


def local_group_absent(pgid: int) -> bool:
    for child in Path("/proc").iterdir():
        if not child.name.isdigit():
            continue
        try:
            raw = (child / "stat").read_text()
        except FileNotFoundError:
            continue
        fields = raw.rsplit(") ", 1)[-1].split()
        if len(fields) < 20 or not fields[2].isdigit():
            fail("local_group_proc_shape")
        if int(fields[2]) == pgid and fields[0] not in ("Z", "X"):
            return False
    return True


def terminate_owned_transport(stage: Path, pause: str, owner: tuple[int, int]) -> None:
    if old_worker_absent(*owner):
        return
    if not exact_transport_worker(stage, pause, *owner):
        fail("ssh_remote_changed")
    remote_fd = os.pidfd_open(owner[0])
    try:
        if not exact_transport_worker(stage, pause, *owner):
            fail("ssh_remote_pidfd_changed")
        signal.pidfd_send_signal(remote_fd, signal.SIGKILL)
    finally:
        os.close(remote_fd)
    if not wait_until(lambda: old_worker_absent(*owner), 5):
        fail("ssh_remote_not_absent")


def inject_ssh_caller_loss(stage: Path, pause: str, *, pid: int, start: int,
                           executable: Path, old_info: os.stat_result) -> bool:
    key, known, user, port = ssh_material()
    remote = ("RUNNER_TEMP=" + shlex.quote(os.environ["RUNNER_TEMP"]) + " exec " +
              " ".join(shlex.quote(part) for part in
                       [sys.executable, "-B", str(Path(__file__)), "--stage", str(stage),
                        "--mode", "worker", "--pause", pause]))
    command = ["ssh", "-F", "/dev/null", "-T", "-i", str(key),
               "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes",
               "-o", "StrictHostKeyChecking=yes", "-o", f"UserKnownHostsFile={known}",
               "-o", "ControlMaster=no", "-o", "ControlPath=none",
               "-o", "ConnectTimeout=3", "-p", str(port),
               f"{user}@127.0.0.1", remote]
    with (stage / ("ssh." + pause + ".stdout")).open("wb") as out, \
         (stage / ("ssh." + pause + ".stderr")).open("wb") as err:
        caller = subprocess.Popen(command, stdout=out, stderr=err, start_new_session=True)
    ssh_start: int | None = None
    remote_owner: tuple[int, int] | None = None
    try:
        found = proc_identity(caller.pid)
        if found is None or found[0] not in ("R", "S", "I") or os.getpgid(caller.pid) != caller.pid:
            fail("ssh_caller_identity")
        ssh_start = found[1]
        write_once(stage / ("ssh." + pause + ".owner"),
                   f"{caller.pid} {ssh_start} {caller.pid}\n".encode())
        marker = stage / ("pause." + pause)
        if not wait_until(lambda: marker.exists() or caller.poll() is not None, 8):
            fail("ssh_pause_timeout")
        if not marker.exists() or caller.poll() is not None:
            fail("ssh_worker_not_paused")
        remote_owner = transport_owner(stage, pause)
        if not exact_transport_worker(stage, pause, *remote_owner):
            fail("ssh_remote_worker_identity")
        ssh_argv = Path(f"/proc/{caller.pid}/cmdline").read_bytes().rstrip(b"\0").split(b"\0")
        current = proc_identity(caller.pid)
        if (ssh_argv != [part.encode() for part in command] or
            current is None or current[1] != ssh_start or
            current[0] not in ("R", "S", "I") or
            os.getpgid(caller.pid) != caller.pid):
            fail("ssh_local_argv_changed")
        if pause == "before_hup":
            if (not (stage / "handoff.renamed").exists() or
                (stage / "handoff.hup.intent").exists()):
                fail("ssh_before_phase")
        elif pause == "after_hup":
            if (not (stage / "handoff.hup.sent").exists() or
                (stage / "handoff.hup.sent").read_text() != f"{pid} {start}\n"):
                fail("ssh_after_phase")
        fd = os.pidfd_open(caller.pid)
        try:
            if proc_identity(caller.pid) is None or proc_identity(caller.pid)[1] != ssh_start:
                fail("ssh_local_pidfd_identity")
            signal.pidfd_send_signal(fd, signal.SIGKILL)
        finally:
            os.close(fd)
        if caller.wait(timeout=5) != -signal.SIGKILL:
            fail("ssh_local_kill_receipt")
        if not wait_until(lambda: old_worker_absent(caller.pid, ssh_start) and
                          local_group_absent(caller.pid), 5):
            fail("ssh_local_group_not_absent")
        time.sleep(0.1)
        if not local_group_absent(caller.pid):
            fail("ssh_local_group_reappeared")
        # SSH loss can leave the remote transaction running. It is not a
        # recovery owner; terminate it only by its independently pinned VM PID.
        terminate_owned_transport(stage, pause, remote_owner)
        write_once(stage / ("ssh." + pause + ".terminal"),
                   f"local {caller.pid} {ssh_start} absent\nremote {remote_owner[0]} {remote_owner[1]} absent\n".encode())
    finally:
        if caller.poll() is None:
            caller.kill()
            caller.wait(timeout=5)
        if remote_owner is None and (stage / "transport.owner").exists():
            remote_owner = transport_owner(stage, pause)
        if remote_owner is not None:
            terminate_owned_transport(stage, pause, remote_owner)
    # No second mutator can overlap this recovery; before-HUP may signal once,
    # whereas after-HUP must consume the existing durable sent receipt.
    handoff(stage, pid=pid, start=start, executable=executable, old_info=old_info)
    print("ssh_caller_loss_" + pause + "_recovered=passed", flush=True)
    return True


def run(stage: Path) -> int:
    check_stage(stage)
    executable = Path(shutil.which("rsyslogd") or "")
    if not executable.is_file():
        fail("rsyslogd_missing")
    if executable != Path(os.environ.get("VM_RSYSLOGD_COPY", "")):
        fail("rsyslogd_copy_identity")
    logs = stage / "logs"
    logs.mkdir(mode=0o700)
    cfg = stage / "rsyslog.conf"
    write_once(cfg, config(stage))
    direct = subprocess.run(["/bin/cat", str(cfg)], capture_output=True, timeout=3)
    info = cfg.lstat()
    dac = {"uid": info.st_uid, "mode": stat.S_IMODE(info.st_mode),
           "nlink": info.st_nlink, "runner_uid": os.getuid(),
           "runner_can_read": os.access(cfg, os.R_OK),
           "cat_rc": direct.returncode,
           "cat_matches": direct.stdout == cfg.read_bytes(),
           "parent_mode": stat.S_IMODE(stage.lstat().st_mode),
           "parent_uid": stage.lstat().st_uid}
    write_once(stage / "config-dac.json", (json.dumps(dac, sort_keys=True) + "\n").encode())
    if not dac["runner_can_read"] or direct.returncode != 0 or not dac["cat_matches"]:
        fail("config_dac_unreadable")
    reader = PipeReader(stage)
    reader.start()
    proc: subprocess.Popen[bytes] | None = None
    proc_start: int | None = None
    producer: tuple[threading.Thread, threading.Event, list[BaseException]] | None = None
    try:
        syntax = subprocess.run([str(executable), "-N1", "-f", str(cfg)],
                                capture_output=True, timeout=10)
        write_once(stage / "config-check.rc", f"{syntax.returncode}\n".encode())
        write_once(stage / "config-check.stderr", syntax.stderr[:8192])
        if syntax.returncode != 0:
            fail("config_invalid")
        with (stage / "rsyslog.stdout").open("wb") as out, (stage / "rsyslog.stderr").open("wb") as err:
            proc = subprocess.Popen([str(executable), "-n", "-i", str(stage / "rsyslog.pid"),
                                     "-f", str(cfg)], stdout=out, stderr=err,
                                    start_new_session=True)
        found = proc_identity(proc.pid)
        if found is None or not exact_proc(proc.pid, found[1], executable):
            fail("writer_start")
        confinement = Path(f"/proc/{proc.pid}/attr/current").read_text().strip()
        write_once(stage / "rsyslog.confinement", (confinement + "\n").encode())
        if confinement != "unconfined":
            fail("rsyslog_not_unconfined")
        start = found[1]
        proc_start = start
        write_once(stage / "rsyslog.owner", f"{proc.pid} {start} {executable.resolve()}\n".encode())
        if not wait_until(lambda: (stage / "in.sock").exists(), 5):
            fail("input_socket_missing")
        send(stage, 13, "PRE_USER")
        send(stage, 80, "PRE_AUTH")
        send(stage, 72, "PRE_CRON")
        expected = (("all.log", "PRE_USER"), ("secure", "PRE_AUTH"),
                    ("cron", "PRE_CRON"), ("pipe.capture", "PRE_USER"))
        if not wait_until(lambda: all(has((stage if name == "pipe.capture" else logs) / name, tag)
                                  for name, tag in expected), 8):
            fail("initial_routing")
        if any((logs / name).exists() for name in ("kernel.log", "boot.log")):
            fail("lazy_outputs_open")
        before = {name: file_receipt(logs / name) for name in ("all.log", "secure", "cron")}
        pipe_info = (stage / PIPE).lstat()
        if not stat.S_ISFIFO(pipe_info.st_mode) or count_inode(proc.pid, pipe_info) != 1:
            fail("pipe_fd_identity")
        for name in before:
            if count_inode(proc.pid, (logs / name).stat()) != 1:
                fail("open_file_fd_identity_" + name)
        write_once(stage / "before.json", (json.dumps(before, sort_keys=True) + "\n").encode())
        old_info = (logs / "all.log").stat()
        n = old_info.st_size
        old_prefix = (logs / "all.log").read_bytes()
        write_once(stage / "prefix.bin", old_prefix)
        write_once(stage / "prefix.sha", (hashlib.sha256(old_prefix).hexdigest() + "\n").encode())
        if stage.name != "unknown_hup":
            producer = start_transition_producer(stage)
        if stage.name == "normal":
            handoff(stage, pid=proc.pid, start=start, executable=executable, old_info=old_info)
        elif stage.name in ("ssh_before_hup", "ssh_after_hup"):
            inject_ssh_caller_loss(stage, stage.name.removeprefix("ssh_"),
                                   pid=proc.pid, start=start, executable=executable,
                                   old_info=old_info)
        else:
            if not inject_caller_loss(stage, stage.name, pid=proc.pid, start=start,
                                      executable=executable, old_info=old_info):
                return 0
        if producer is not None:
            producer[0].join(timeout=3)
            if producer[0].is_alive() or producer[2]:
                fail("producer_not_terminal_or_failed")
        send(stage, 13, "POST_USER")
        send(stage, 0, "POST_KERNEL")
        send(stage, 80, "POST_AUTH")
        send(stage, 72, "POST_CRON")
        send(stage, 184, "POST_BOOT")
        if not wait_until(lambda: has(logs / "all.log", "POST_USER") and
                          has(logs / "kernel.log", "POST_KERNEL") and
                          has(logs / "secure", "POST_AUTH") and
                          has(logs / "cron", "POST_CRON") and
                          has(logs / "boot.log", "POST_BOOT") and
                          has(stage / "pipe.capture", "POST_USER"), 8):
            fail("post_hup_routing")
        active = file_receipt(logs / "all.log")
        if active["dev"] == before["all.log"]["dev"] and active["ino"] == before["all.log"]["ino"]:
            fail("new_all_inode")
        for name in FILES:
            if count_inode(proc.pid, (logs / name).stat()) != 1:
                fail("post_hup_fd_identity_" + name)
        for name in ("secure", "cron"):
            assert_stable_file(logs / name, before[name])
        if (stage / PIPE).stat().st_ino != pipe_info.st_ino or count_inode(proc.pid, pipe_info) != 1:
            fail("pipe_changed")
        old = logs / "all.old"
        if count_inode(proc.pid, old_info) != 0:
            fail("old_fd_reopened")
        old_data = old.read_bytes()
        if old_data[:n] != old_prefix:
            fail("old_prefix_changed")
        if stage.name != "unknown_hup" and (len(old_data) <= n or
                (PREFIX + "_MID_USER_0").encode() not in old_data[n:]):
            fail("old_delta_not_exercised")
        if producer is not None:
            new_data = (logs / "all.log").read_bytes()
            pipe_data = (stage / "pipe.capture").read_bytes()
            old_token = (PREFIX + "_MID_USER_0").encode()
            after_token = (PREFIX + "_MID_AFTER_HUP").encode()
            delivery = {
                "old_before_hup": old_data.count(old_token),
                "new_before_hup": new_data.count(old_token),
                "pipe_before_hup": pipe_data.count(old_token),
                "old_after_hup": old_data.count(after_token),
                "new_after_hup": new_data.count(after_token),
                "pipe_after_hup": pipe_data.count(after_token),
            }
            write_once(stage / "message-delivery.json",
                       (json.dumps(delivery, sort_keys=True) + "\n").encode())
            if (delivery["old_before_hup"] != 1 or
                    delivery["new_before_hup"] != 0 or
                    delivery["pipe_before_hup"] != 1 or
                    delivery["old_after_hup"] + delivery["new_after_hup"] != 1 or
                    delivery["pipe_after_hup"] != 1):
                fail("tagged_delivery_mismatch")
        write_once(stage / "old.delta", old_data[n:])
        write_once(stage / "old.complete.sha", (hashlib.sha256(old_data).hexdigest() + "\n").encode())
        write_once(stage / "terminal.json", (json.dumps({"old_bytes": len(old_data),
                    "old_sha256": hashlib.sha256(old_data).hexdigest(),
                    "new": active, "nonrotated": before}, sort_keys=True) + "\n").encode())
        print("fullconfig_hup_old_inode_preserved=" + stage.name + ":passed", flush=True)
        if producer is not None:
            print("active_producer_old_delta=" + stage.name + ":passed", flush=True)
            print("mid_after_hup_exact_delivery=" + stage.name + ":passed", flush=True)
        return 0
    finally:
        producer_stuck = False
        if producer is not None:
            producer[1].set()
            producer[0].join(timeout=3)
            producer_stuck = producer[0].is_alive()
        if proc is not None:
            found = proc_identity(proc.pid)
            if found is not None and found[0] not in ("Z", "X"):
                try:
                    proc.terminate()
                except ProcessLookupError:
                    pass
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                if proc.poll() is None:
                    proc.kill()
                proc.wait(timeout=5)
            if proc_identity(proc.pid) is not None:
                fail("rsyslog_process_not_terminal")
            if proc_start is not None:
                write_once(stage / "rsyslog.terminal",
                           f"{proc.pid} {proc_start} absent\n".encode())
        reader.finish()
        write_once(stage / "reader.terminal", b"thread_absent_fd_closed\n")
        if producer_stuck:
            fail("producer_thread_stuck")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--stage", type=Path, required=True)
    parser.add_argument("--mode", choices=("run", "worker"), default="run")
    parser.add_argument("--pause", choices=("before_hup", "after_hup", "unknown_hup"))
    args = parser.parse_args()
    if args.mode == "worker":
        if args.stage.name not in (args.pause, "ssh_" + args.pause):
            fail("worker_pause_mismatch")
        return worker(args.stage, args.pause)
    if args.pause is not None:
        fail("run_pause_forbidden")
    return run(args.stage)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("fullconfig_vm_error=" + type(exc).__name__ + ":" + str(exc), file=sys.stderr)
        sys.exit(3)
