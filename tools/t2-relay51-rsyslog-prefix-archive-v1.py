#!/usr/bin/env python3
"""Read-only, pinned old-inode prefix archive. No rotation or device writes."""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import selectors
import shutil
import signal
import stat
import subprocess
import sys
import threading
import time

LIVE_ADMISSION = False
ONE_SHOT_TOKEN = None  # Set only with a separately reviewed live admission.
PRIVATE_PARENT = Path("/Users/kimo/.local/state/wmesh-rsyslog-archives")
KEY_PATH = Path("/Users/kimo/.ssh/wantastic_t2_lab_rsa")
CORE_SHA = "8867b9b434ecabd77c99139b4b8379e76c00d7153a97aeb1fd4143aa33b2085e"
MAX_PREFIX = 900 * 1024 * 1024
DISK_MARGIN = 128 * 1024 * 1024
MAX_STDERR = 4096
SSH_WALL = 900
PREFIX_RATE_BYTES_PER_SECOND = 2_000_000
ADMIT_FREE_KIB = 65536
ABORT_FREE_KIB = 49152
MAX_LOG_BYTES_PER_SECOND = 4096
MAX_HEALTH_GAP_SECONDS = 45
HOST_ABORT = threading.Event()
DECIMAL = re.compile(r"0|[1-9][0-9]*\Z")
BOOT = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\Z")


def core_module():
    path = Path(__file__).with_name("t2-relay51-rsyslog-recovery-host.py")
    if hashlib.sha256(path.read_bytes()).hexdigest() != CORE_SHA:
        raise RuntimeError("core_source_pin")
    spec = importlib.util.spec_from_file_location("rsyslog_core", path)
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def checked_preflight_command(core) -> str:
    old = "if pidof logrotate >/dev/null 2>&1; then exit 45; fi"
    new = ("command -v pidof >/dev/null 2>&1 || exit 45\n"
           "if matches=$(pidof logrotate 2>/dev/null); then exit 45; "
           "else rc=$?; [ \"$rc\" -eq 1 ] && [ -z \"$matches\" ] || exit 45; fi")
    if core.PREFLIGHT.count(old) != 1:
        raise RuntimeError("core_preflight_source_changed")
    return core.PREFLIGHT.replace(old, new)


def exact_int(raw: str, *, min_value: int = 0) -> int:
    if not DECIMAL.fullmatch(raw) or int(raw) < min_value:
        raise RuntimeError("invalid_integer_pin")
    return int(raw)


def require_local_room(free_bytes: int, prefix_bytes: int) -> None:
    if (prefix_bytes <= 0 or prefix_bytes > MAX_PREFIX or
        free_bytes < prefix_bytes + DISK_MARGIN):
        raise RuntimeError("local_disk_margin")


def require_not_aborted(remote_alarm: threading.Event | None = None) -> None:
    if HOST_ABORT.is_set():
        raise RuntimeError("host_interrupt")
    if remote_alarm is not None and remote_alarm.is_set():
        raise RuntimeError("target_health_alarm")


def install_interrupt_handlers() -> None:
    def interrupt(_signum, _frame):
        # Returning from the handler avoids an unowned child if a signal arrives
        # inside Popen, before the caller receives its process handle.
        HOST_ABORT.set()
    for signum in (signal.SIGTERM, signal.SIGINT):
        signal.signal(signum, interrupt)


def claim_one_shot(parent: Path, out: Path, token: str, boot: str,
                   pins: dict[str, int]) -> Path:
    if (not re.fullmatch(r"[0-9a-f]{32}", token) or
        out != parent / ("prefix-" + token)):
        raise RuntimeError("one_shot_path_pin")
    claim = parent / ("prefix-" + token + ".attempt")
    payload = (json.dumps({"boot": boot, "out": out.name, "pins": pins,
                           "status": "attempted", "token": token}, sort_keys=True)
               + "\n").encode("ascii")
    parent_fd = os.open(parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        info = os.fstat(parent_fd)
        if (not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or
            stat.S_IMODE(info.st_mode) != 0o700):
            raise RuntimeError("one_shot_parent_identity")
        fd = os.open(claim.name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW,
                     0o600, dir_fd=parent_fd)
        try:
            os.fchmod(fd, 0o600)
            if os.write(fd, payload) != len(payload):
                raise RuntimeError("one_shot_claim_short_write")
            os.fsync(fd)
        finally:
            os.close(fd)
        os.fsync(parent_fd)
    finally:
        os.close(parent_fd)
    return claim


def save_receipt(path: Path, raw: bytes) -> None:
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    try:
        os.fchmod(fd, 0o600)
        if os.write(fd, raw) != len(raw):
            raise RuntimeError("receipt_short_write")
        os.fsync(fd)
    finally:
        os.close(fd)


def commit_complete(dirfd: int, path: Path, payload: bytes) -> None:
    save_receipt(path, payload)
    os.fsync(dirfd)
    # An interrupt after the durable record is still reported inconclusive to
    # the caller; offline review may later validate the immutable receipt.
    require_not_aborted()


def settle_group(core, proc: subprocess.Popen[bytes], deadline: float) -> None:
    absent = 0
    while time.monotonic() < deadline:
        if core.group_absent(proc.pid):
            absent += 1
            if absent == 2:
                require_not_aborted()
                return
        else:
            absent = 0
        time.sleep(0.1)
    raise RuntimeError("ssh_proxy_group_unresolved")


def ssh_stream(core, key: Path, known: Path, command: str, sink: int,
               *, exact_bytes: int | None, cap: int, evidence: Path,
               timeout: int = SSH_WALL,
               abort_event: threading.Event | None = None) -> tuple[int, bytes]:
    """Stream stdout to an fd; pace the large prefix at at most 2 MB/s."""
    require_not_aborted(abort_event)
    proc = subprocess.Popen(core.ssh_argv(key, known, command),
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            start_new_session=True)
    selector = selectors.DefaultSelector()
    total = 0
    stderr = bytearray()
    rc: int | None = None
    try:
        assert proc.stdout is not None and proc.stderr is not None
        selector.register(proc.stdout, selectors.EVENT_READ, "out")
        selector.register(proc.stderr, selectors.EVENT_READ, "err")
        deadline = time.monotonic() + timeout
        while selector.get_map():
            require_not_aborted(abort_event)
            left = deadline - time.monotonic()
            if left <= 0:
                raise RuntimeError("ssh_stream_timeout")
            for event, _ in selector.select(min(left, 1.0)):
                chunk = os.read(event.fileobj.fileno(), 65536)
                if not chunk:
                    selector.unregister(event.fileobj)
                    continue
                if event.data == "err":
                    stderr.extend(chunk)
                    if len(stderr) > MAX_STDERR:
                        raise RuntimeError("ssh_stderr_cap")
                else:
                    total += len(chunk)
                    if total > cap:
                        raise RuntimeError("ssh_stdout_cap")
                    offset = 0
                    while offset < len(chunk):
                        written = os.write(sink, chunk[offset:])
                        if written <= 0:
                            raise RuntimeError("archive_short_write")
                        offset += written
                    if exact_bytes is not None and cap > 32768:
                        # No credit accumulates during SSH setup or stalls.
                        # At most one 64 KiB read can precede the next pause.
                        time.sleep(len(chunk) / PREFIX_RATE_BYTES_PER_SECOND)
                        require_not_aborted(abort_event)
                        if time.monotonic() >= deadline:
                            raise RuntimeError("ssh_stream_timeout")
        left = deadline - time.monotonic()
        require_not_aborted(abort_event)
        if left <= 0:
            raise RuntimeError("ssh_exit_timeout")
        while proc.poll() is None:
            require_not_aborted(abort_event)
            if time.monotonic() >= deadline:
                raise RuntimeError("ssh_exit_timeout")
            time.sleep(0.1)
        rc = proc.returncode
        require_not_aborted(abort_event)
        settle_group(core, proc, min(deadline, time.monotonic() + 5))
        require_not_aborted(abort_event)
        if rc != 0:
            raise RuntimeError(f"ssh_remote_rc_{rc}")
        if exact_bytes is not None and total != exact_bytes:
            raise RuntimeError("archive_byte_count")
        return total, bytes(stderr)
    except BaseException:
        # A departed SSH leader's PGID is never signaled; its uncertain proxy
        # tail makes the transaction inconclusive. A live leader still owns it.
        if core.leader_owns_group(proc):
            try:
                os.killpg(proc.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
            try:
                proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                if core.leader_owns_group(proc):
                    os.killpg(proc.pid, signal.SIGKILL)
                proc.wait(timeout=2)
        raise
    finally:
        selector.close()
        for stream in (proc.stdout, proc.stderr):
            if stream is not None:
                stream.close()
        save_receipt(evidence.with_suffix(".stderr"), bytes(stderr))
        save_receipt(evidence.with_suffix(".exit"),
                     (str(rc) if rc is not None else "unresolved").encode() + b"\n")


def remote_fd_command(*, boot: str, pid: int, start: int, fd: int,
                      dev: int, ino: int, size: int, digest_only: bool) -> str:
    # All substituted values have been validated as UUID/decimal. fd 3 holds
    # the opened old inode across the shell-to-head handoff.
    body = ("set -eu\n"
            "command -v head >/dev/null 2>&1 && command -v stat >/dev/null 2>&1 && "
            "command -v sha256sum >/dev/null 2>&1 || exit 30\n"
            "set -- $SSH_CONNECTION\n"
            "[ \"$#\" -eq 4 ] && [ \"$1\" = 192.168.24.250 ] && "
            "[ \"$3\" = 192.168.24.245 ] && [ \"$4\" = 22001 ] || exit 31\n"
            f"[ \"$(cat /proc/sys/kernel/random/boot_id)\" = {boot} ] || exit 32\n"
            f"raw=$(cat /proc/{pid}/stat) || exit 33\n"
            f"case \"$raw\" in '{pid} ('*') '*) :;; *) exit 34;; esac\n"
            "tail=${raw##*) }; set -- $tail; [ \"$#\" -ge 20 ] || exit 35; shift 19\n"
            f"[ \"$1\" = {start} ] || exit 36\n"
            f"[ \"$(stat -Lc '%d:%i' /proc/{pid}/fd/{fd})\" = {dev}:{ino} ] || exit 37\n"
            f"exec 3</proc/{pid}/fd/{fd} || exit 38\n"
            f"[ \"$(stat -Lc '%d:%i' /proc/self/fd/3)\" = {dev}:{ino} ] || exit 39\n"
            f"[ \"$(stat -Lc '%d:%i' /tmp/log/all.log)\" = {dev}:{ino} ] || exit 40\n")
    if digest_only:
        return body + f"head -c {size} <&3 | sha256sum\n"
    return body + f"exec head -c {size} <&3\n"


def pin_preflight(core, raw: bytes, *, boot: str, dev: int, ino: int,
                  pid: int, start: int, fd: int) -> tuple[dict[str, str], int]:
    receipt = core.parse_preflight(raw)
    state, observed_start = core.parse_proc_stat(receipt["writer_stat"], pid)
    fields = receipt["log_stat"].split(":")
    if (receipt["boot"] != boot or int(receipt["writer_pid"]) != pid or
        observed_start != start or int(receipt["writer_fd"]) != fd or
        int(fields[0]) != dev or int(fields[1]) != ino or state not in "RSI"):
        raise RuntimeError("pinned_writer_inode_changed")
    return receipt, int(fields[2])


def health_command(boot: str, dev: int, ino: int) -> str:
    return ("set -eu\n"
            "set -- $SSH_CONNECTION\n"
            "[ \"$#\" -eq 4 ] && [ \"$1\" = 192.168.24.250 ] && "
            "[ \"$3\" = 192.168.24.245 ] && [ \"$4\" = 22001 ] || exit 71\n"
            f"[ \"$(cat /proc/sys/kernel/random/boot_id)\" = {boot} ] || exit 72\n"
            f"[ \"$(stat -Lc '%d:%i' /tmp/log/all.log)\" = {dev}:{ino} ] || exit 73\n"
            "dfout=$(df -k /tmp) || exit 74\n"
            "free=$(printf '%s\\n' \"$dfout\" | awk 'NR==2 {if ($6==\"/tmp\" && $4 ~ /^[0-9]+$/) print $4; else exit 1} END {if (NR!=2) exit 1}') || exit 75\n"
            "case \"$free\" in ''|*[!0-9]*) exit 76;; esac\n"
            "size=$(stat -Lc '%s' /tmp/log/all.log) || exit 77\n"
            "case \"$size\" in ''|*[!0-9]*) exit 78;; esac\n"
            "printf 'free_kib=%s\\nsize=%s\\n' \"$free\" \"$size\"\n")


def parse_health(raw: bytes) -> tuple[int, int]:
    try:
        text = raw.decode("ascii")
    except UnicodeDecodeError as exc:
        raise RuntimeError("health_encoding") from exc
    if not re.fullmatch(r"free_kib=(0|[1-9][0-9]*)\nsize=(0|[1-9][0-9]*)\n", text):
        raise RuntimeError("health_shape")
    a, b = text.splitlines()
    return int(a.split("=", 1)[1]), int(b.split("=", 1)[1])


def health_slope(before: tuple[float, int, int], after: tuple[float, int, int],
                 *, min_free_kib: int) -> None:
    elapsed = after[0] - before[0]
    if (elapsed <= 0 or elapsed > MAX_HEALTH_GAP_SECONDS or
        after[1] < min_free_kib or after[2] < before[2] or
        (after[2] - before[2]) / elapsed > MAX_LOG_BYTES_PER_SECOND):
        raise RuntimeError("target_free_or_growth_alarm")


class TargetHealth:
    def __init__(self, core, key: Path, known: Path, out: Path,
                 *, boot: str, dev: int, ino: int):
        self.core, self.key, self.known, self.out = core, key, known, out
        self.command = health_command(boot, dev, ino)
        self.stop = threading.Event()
        self.alarm = threading.Event()
        self.thread: threading.Thread | None = None
        self.previous: tuple[float, int, int] | None = None
        self.index = 0

    def sample(self) -> tuple[float, int, int]:
        name = f"health-{self.index:03d}"
        self.index += 1
        path = self.out / (name + ".stdout")
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
        try:
            os.fchmod(fd, 0o600)
            ssh_stream(self.core, self.key, self.known, self.command, fd,
                       exact_bytes=None, cap=128, evidence=self.out / name, timeout=20)
            os.fsync(fd)
        finally:
            os.close(fd)
        free, size = parse_health(path.read_bytes())
        return time.monotonic(), free, size

    def admit(self) -> None:
        first = self.sample()
        if first[1] < ADMIT_FREE_KIB:
            raise RuntimeError("target_initial_free_floor")
        self.stop.wait(15)
        second = self.sample()
        health_slope(first, second, min_free_kib=ADMIT_FREE_KIB)
        self.previous = second

    def start(self) -> None:
        def loop():
            try:
                while not self.stop.wait(30):
                    current = self.sample()
                    assert self.previous is not None
                    health_slope(self.previous, current, min_free_kib=ABORT_FREE_KIB)
                    self.previous = current
            except BaseException:
                self.alarm.set()
        self.thread = threading.Thread(target=loop, daemon=True)
        self.thread.start()

    def finish(self) -> None:
        self.stop.set()
        if self.thread is not None:
            self.thread.join(timeout=25)
            if self.thread.is_alive():
                self.alarm.set()
        if self.alarm.is_set():
            raise RuntimeError("target_health_monitor_alarm")
        if self.previous is not None:
            current = self.sample()
            health_slope(self.previous, current, min_free_kib=ABORT_FREE_KIB)
            self.previous = current


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--key", type=Path, required=True)
    parser.add_argument("--known-hosts", type=Path, required=True)
    parser.add_argument("--known-hosts-sha256", required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--boot", required=True)
    for name in ("dev", "ino", "pid", "start", "fd"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args()
    if not LIVE_ADMISSION:
        raise RuntimeError("read_only_archive_not_admitted")
    if ONE_SHOT_TOKEN is None:
        raise RuntimeError("one_shot_token_not_issued")
    if args.key != KEY_PATH:
        raise RuntimeError("key_path_pin")
    if args.out.parent != PRIVATE_PARENT or args.out.name != "prefix-" + ONE_SHOT_TOKEN:
        raise RuntimeError("private_output_path_pin")
    parent_stat = PRIVATE_PARENT.lstat()
    if (not stat.S_ISDIR(parent_stat.st_mode) or parent_stat.st_uid != os.getuid() or
        stat.S_IMODE(parent_stat.st_mode) != 0o700):
        raise RuntimeError("private_output_parent")
    if not BOOT.fullmatch(args.boot):
        raise RuntimeError("boot_pin")
    pins = {name: exact_int(getattr(args, name), min_value=1)
            for name in ("dev", "ino", "pid", "start", "fd")}
    core = core_module()
    core.validate_inputs(args.key, args.known_hosts, args.known_hosts_sha256)
    if args.out.exists() or args.out.is_symlink():
        raise RuntimeError("out_collision")
    claim_one_shot(PRIVATE_PARENT, args.out, ONE_SHOT_TOKEN, args.boot, pins)
    args.out.mkdir(mode=0o700)
    if stat.S_IMODE(args.out.stat().st_mode) != 0o700:
        raise RuntimeError("out_mode")
    dirfd = os.open(args.out, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    health: TargetHealth | None = None
    try:
        require_not_aborted()
        def preflight(label: str) -> tuple[dict[str, str], int]:
            rawfd = os.open(args.out / (label + ".stdout"),
                            os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
            try:
                os.fchmod(rawfd, 0o600)
                ssh_stream(core, args.key, args.known_hosts, checked_preflight_command(core),
                           rawfd, exact_bytes=None, cap=32768,
                           evidence=args.out / label, timeout=30)
                os.fsync(rawfd)
            finally:
                os.close(rawfd)
            raw = (args.out / (label + ".stdout")).read_bytes()
            return pin_preflight(core, raw, boot=args.boot, **pins)

        before, n = preflight("before")
        require_local_room(shutil.disk_usage(args.out).free, n)
        health = TargetHealth(core, args.key, args.known_hosts, args.out,
                              boot=args.boot, dev=pins["dev"], ino=pins["ino"])
        health.admit()
        health.start()
        prefix = args.out / "prefix.bin"
        fd = os.open(prefix, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
        try:
            os.fchmod(fd, 0o600)
            command = remote_fd_command(boot=args.boot, size=n, **pins, digest_only=False)
            ssh_stream(core, args.key, args.known_hosts, command, fd,
                       exact_bytes=n, cap=n, evidence=args.out / "prefix",
                       timeout=SSH_WALL, abort_event=health.alarm)
            os.fsync(fd)
        finally:
            os.close(fd)
        after, after_size = preflight("after")
        core.require_stable_pair(before, after)
        if after_size < n:
            raise RuntimeError("old_inode_shrank")
        digest_path = args.out / "remote-prefix-sha.stdout"
        fd = os.open(digest_path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
        try:
            os.fchmod(fd, 0o600)
            command = remote_fd_command(boot=args.boot, size=n, **pins, digest_only=True)
            ssh_stream(core, args.key, args.known_hosts, command, fd,
                       exact_bytes=None, cap=128, evidence=args.out / "remote-prefix-sha",
                       timeout=SSH_WALL, abort_event=health.alarm)
            os.fsync(fd)
        finally:
            os.close(fd)
        final, final_size = preflight("final")
        core.require_stable_pair(after, final)
        if final_size < n:
            raise RuntimeError("old_inode_shrank_after_hash")
        remote = digest_path.read_text("ascii")
        if not re.fullmatch(r"[0-9a-f]{64}  -\n", remote):
            raise RuntimeError("remote_digest_shape")
        local = hashlib.sha256()
        with prefix.open("rb") as source:
            while chunk := source.read(1024 * 1024):
                local.update(chunk)
        if prefix.stat().st_size != n or local.hexdigest() != remote[:64]:
            raise RuntimeError("prefix_digest_mismatch")
        health.finish()
        health = None
        require_not_aborted()
        hashes = []
        for path in sorted(args.out.iterdir()):
            if path.name == "prefix.bin":
                digest = local.hexdigest()
            else:
                if path.stat().st_size > 32768:
                    raise RuntimeError("unexpected_large_receipt")
                digest = hashlib.sha256(path.read_bytes()).hexdigest()
            hashes.append(f"{digest}  {path.name}\n")
        manifest = "".join(hashes).encode("ascii")
        save_receipt(args.out / "SHA256SUMS", manifest)
        # Publish completion only after every raw file and the manifest have
        # been fsynced and their directory entries committed.
        os.fsync(dirfd)
        require_not_aborted()
        result = {"boot": args.boot, "writer_pid": pins["pid"],
                  "writer_start": pins["start"], "fd": pins["fd"],
                  "dev": pins["dev"], "ino": pins["ino"],
                  "prefix_bytes": n, "prefix_sha256": local.hexdigest(),
                  "manifest_sha256": hashlib.sha256(manifest).hexdigest(),
                  "claim": "old_inode_prefix_bytes_only"}
        commit_complete(dirfd, args.out / "archive.complete.json",
                        (json.dumps(result, sort_keys=True) + "\n").encode("ascii"))
    finally:
        try:
            if health is not None:
                health.finish()
        finally:
            os.close(dirfd)
    require_not_aborted()
    print("read_only_prefix_archived=true")
    return 0


if __name__ == "__main__":
    try:
        install_interrupt_handlers()
        sys.exit(main())
    except Exception as exc:
        print("prefix_archive_error=" + type(exc).__name__ + ":" + str(exc), file=sys.stderr)
        sys.exit(2)
