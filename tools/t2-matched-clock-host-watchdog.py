#!/usr/bin/env python3
"""Local one-shot clock-host supervisor. No target command runs before owner sync.

The watchdog owns an unreaped Popen child, pins its kernel start time and new
process group, and limits the host's active lifetime while the watchdog is
runnable. Watchdog SIGSTOP or D-state can defeat its timer. A killed host never
proves remote cleanup: the device guardian and its terminal receipts do that.
"""

import argparse
import ctypes
import hashlib
import json
import os
from pathlib import Path
import signal
import stat
import subprocess
import sys
import time

HOST_SHA = "b803796c8d00696496d19db5e7bbb074751b754d6488d12ddcde3a815627cb80"
RUN_TOKEN = "a7a5f99f61fa6729b084f9fc9c192208"
MAX_WALL = 900
GATE = ("import os,sys; fd=int(sys.argv[1]); b=os.read(fd,1); os.close(fd); "
        "sys.exit(83) if b!=b'G' else os.execv(sys.executable,sys.argv[2:])")


class WatchError(Exception):
    pass


class BSDInfo(ctypes.Structure):
    # Darwin sys/proc_info.h: struct proc_bsdinfo, MAXCOMLEN=16.
    _fields_ = [("flags", ctypes.c_uint32), ("status", ctypes.c_uint32),
                ("xstatus", ctypes.c_uint32), ("pid", ctypes.c_uint32),
                ("ppid", ctypes.c_uint32), ("uid", ctypes.c_uint32),
                ("gid", ctypes.c_uint32), ("ruid", ctypes.c_uint32),
                ("rgid", ctypes.c_uint32), ("svuid", ctypes.c_uint32),
                ("svgid", ctypes.c_uint32), ("reserved", ctypes.c_uint32),
                ("comm", ctypes.c_char * 16), ("name", ctypes.c_char * 32),
                ("nfiles", ctypes.c_uint32), ("pgid", ctypes.c_uint32),
                ("pjobc", ctypes.c_uint32), ("tdev", ctypes.c_uint32),
                ("tpgid", ctypes.c_uint32), ("nice", ctypes.c_int32),
                ("start_sec", ctypes.c_uint64), ("start_usec", ctypes.c_uint64)]


def kernel_birth(pid: int) -> tuple[int, int, int]:
    """Return (start seconds/ticks, fractional usec/0, pgid); fail closed."""
    if sys.platform == "darwin":
        info = BSDInfo()
        lib = ctypes.CDLL("/usr/lib/libproc.dylib", use_errno=True)
        lib.proc_pidinfo.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_uint64,
                                     ctypes.c_void_p, ctypes.c_int]
        lib.proc_pidinfo.restype = ctypes.c_int
        n = lib.proc_pidinfo(pid, 3, 0, ctypes.byref(info), ctypes.sizeof(info))
        if n != ctypes.sizeof(info) or info.pid != pid or info.start_sec == 0:
            raise WatchError("kernel_birth_unreadable")
        return int(info.start_sec), int(info.start_usec), int(info.pgid)
    if sys.platform == "linux":
        raw = Path(f"/proc/{pid}/stat").read_text("ascii")
        fields = raw[raw.rfind(")") + 2:].split()
        if len(fields) < 20 or not fields[19].isdigit() or not fields[2].isdigit():
            raise WatchError("kernel_birth_shape")
        start, pgid = int(fields[19]), int(fields[2])
        if start <= 0:
            raise WatchError("kernel_birth_zero")
        return start, 0, pgid
    raise WatchError("unsupported_host_os")


def private_write(directory: Path, name: str, value: dict) -> None:
    payload = (json.dumps(value, sort_keys=True, separators=(",", ":")) + "\n").encode()
    fd = os.open(directory / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    try:
        written = 0
        while written < len(payload):
            n = os.write(fd, payload[written:])
            if n <= 0:
                raise WatchError("receipt_write_short")
            written += n
        os.fsync(fd)
    finally:
        os.close(fd)
    dfd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(dfd)
    finally:
        os.close(dfd)


def exact_child(process: subprocess.Popen, birth: tuple[int, int, int]) -> bool:
    if process.poll() is not None:
        return False
    try:
        return kernel_birth(process.pid) == birth and birth[2] == process.pid
    except (OSError, WatchError):
        return False


def group_absent(pgid: int) -> bool:
    try:
        os.killpg(pgid, 0)
    except ProcessLookupError:
        return True
    return False


def stop_exact(process: subprocess.Popen, birth: tuple[int, int, int]) -> str:
    if exact_child(process, birth):
        os.killpg(process.pid, signal.SIGKILL)
    elif process.poll() is None:
        return "unknown_child_identity_no_signal"
    try:
        process.wait(timeout=5)
    except subprocess.TimeoutExpired:
        return "child_not_reaped"
    return "verified_local_terminal" if group_absent(process.pid) else "local_group_unresolved"


def validate_host(host: Path, args: list[str], receipt_dir: Path) -> None:
    info = host.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o022:
        raise WatchError("host_file_owner_mode")
    if hashlib.sha256(host.read_bytes()).hexdigest() != HOST_SHA:
        raise WatchError("host_source_sha")
    if args.count("--run-token") != 1 or args.index("--run-token") + 1 >= len(args) or args[args.index("--run-token") + 1] != RUN_TOKEN:
        raise WatchError("run_token")
    if args.count("--out") != 1 or args.index("--out") + 1 >= len(args):
        raise WatchError("out_argument")
    out = Path(args[args.index("--out") + 1])
    if not out.is_absolute() or receipt_dir != Path(str(out) + ".watchdog") or out.exists():
        raise WatchError("out_receipt_path")


def supervise(command: list[str], receipt_dir: Path, seconds: int) -> int:
    """The owner receipt is durable before the child gate receives G."""
    receipt_dir.mkdir(mode=0o700)
    if receipt_dir.is_symlink() or receipt_dir.stat().st_uid != os.getuid() or receipt_dir.stat().st_mode & 0o777 != 0o700:
        raise WatchError("receipt_dir_owner_mode")
    stdout = os.open(receipt_dir / "host.stdout", os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    stderr = os.open(receipt_dir / "host.stderr", os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    read_fd, write_fd = os.pipe()
    process = None
    birth = None
    started = time.monotonic()
    terminal = "not_started"
    exit_code = None
    try:
        bootstrap = [sys.executable, "-c", GATE, str(read_fd), *command]
        watched = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)
        oldmask = signal.pthread_sigmask(signal.SIG_BLOCK, watched)
        try:
            process = subprocess.Popen(bootstrap, pass_fds=(read_fd,), start_new_session=True,
                                       stdin=subprocess.DEVNULL, stdout=stdout, stderr=stderr)
        finally:
            signal.pthread_sigmask(signal.SIG_SETMASK, oldmask)
        os.close(read_fd); read_fd = -1
        birth = kernel_birth(process.pid)
        if birth[2] != process.pid or process.poll() is not None:
            raise WatchError("child_group_identity")
        private_write(receipt_dir, "owner.json", {"pid": process.pid, "pgid": process.pid,
                      "start": [birth[0], birth[1]], "started_mono_ns": time.monotonic_ns(),
                      "deadline_mono_ns": int((started + seconds) * 1e9), "host_command": command,
                      "classification": "local_owner_only_remote_unresolved"})
        if not exact_child(process, birth):
            raise WatchError("child_identity_before_release")
        os.write(write_fd, b"G"); os.close(write_fd); write_fd = -1
        try:
            exit_code = process.wait(timeout=max(0.001, started + seconds - time.monotonic()))
        except subprocess.TimeoutExpired:
            terminal = "host_deadline_expired"
            raise WatchError(terminal)
        terminal = "verified_local_terminal" if group_absent(process.pid) else "local_group_unresolved"
        if terminal != "verified_local_terminal":
            raise WatchError(terminal)
        return exit_code
    except BaseException:
        if process is not None:
            if birth is not None:
                terminal = stop_exact(process, birth)
            else:
                # Gate was never released. Closing its writer below makes the
                # bootstrap exit 83; never signal an unproven process group.
                if write_fd >= 0:
                    os.close(write_fd); write_fd = -1
                try:
                    process.wait(timeout=5)
                    terminal = ("verified_unreleased_gate_terminal" if group_absent(process.pid)
                                else "unreleased_gate_group_unresolved")
                except subprocess.TimeoutExpired:
                    terminal = "unreleased_gate_child_unresolved_no_signal"
        raise
    finally:
        if read_fd >= 0:
            os.close(read_fd)
        if write_fd >= 0:
            os.close(write_fd)
        os.close(stdout); os.close(stderr)
        private_write(receipt_dir, "terminal.json", {"pid": process.pid if process else None,
                      "exit_code": exit_code, "local_terminal": terminal,
                      "remote_terminal": "unresolved_requires_device_guardian_receipts",
                      "finished_mono_ns": time.monotonic_ns()})


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--host", required=True, type=Path)
    parser.add_argument("--receipt-dir", required=True, type=Path)
    parser.add_argument("--wall-seconds", type=int, default=300)
    parser.add_argument("host_args", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    if not 1 <= args.wall_seconds <= MAX_WALL or not args.receipt_dir.is_absolute():
        raise WatchError("watchdog_bound_or_path")
    host_args = args.host_args[1:] if args.host_args[:1] == ["--"] else args.host_args
    validate_host(args.host, host_args, args.receipt_dir)
    watched = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)
    old_handlers = {sig: signal.getsignal(sig) for sig in watched}
    def interrupted(signum: int, _frame: object) -> None:
        raise WatchError("watchdog_signal_" + signal.Signals(signum).name)
    for sig in watched:
        signal.signal(sig, interrupted)
    try:
        return supervise([sys.executable, str(args.host), *host_args], args.receipt_dir, args.wall_seconds)
    except BaseException as exc:
        print("clock_watchdog_error=" + type(exc).__name__ + ":" + str(exc), file=sys.stderr)
        return 2
    finally:
        for sig, handler in old_handlers.items():
            signal.signal(sig, handler)


if __name__ == "__main__":
    raise SystemExit(main())
