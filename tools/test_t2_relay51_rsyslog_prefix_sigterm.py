#!/usr/bin/env python3
"""Hosted localhost SIGTERM fault for the inert prefix archiver stream."""
from __future__ import annotations

import argparse
import hashlib
import importlib.util
import os
from pathlib import Path
import re
import signal
import stat
import subprocess
import sys
import time

SOURCE_SHA = "2dd4fc4b871090cc1a05d9781002201e2842f2ed04f7ece320393e71f486fb53"
SENTINEL = "I_ACKNOWLEDGE_PREFIX_SIGTERM_LOCALHOST_ONLY\n"


def source_module():
    path = Path(__file__).with_name("t2-relay51-rsyslog-prefix-archive-v1.py")
    if hashlib.sha256(path.read_bytes()).hexdigest() != SOURCE_SHA:
        raise RuntimeError("source_pin")
    spec = importlib.util.spec_from_file_location("prefix_sigterm", path)
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    if module.LIVE_ADMISSION or module.ONE_SHOT_TOKEN is not None:
        raise RuntimeError("live_source_refused")
    return module


def proc_identity(pid: int) -> tuple[str, int] | None:
    path = Path(f"/proc/{pid}/stat")
    if not path.exists():
        return None
    raw = path.read_text()
    if not raw.startswith(f"{pid} (") or ") " not in raw:
        raise RuntimeError("proc_shape")
    fields = raw.rsplit(") ", 1)[1].split()
    if len(fields) < 20 or not re.fullmatch(r"[1-9][0-9]*", fields[19]):
        raise RuntimeError("proc_start")
    return fields[0], int(fields[19])


def exact_sleep(pid: int, start: int) -> bool:
    found = proc_identity(pid)
    if found is None or found[1] != start or found[0] in ("Z", "X"):
        return False
    try:
        raw = Path(f"/proc/{pid}/cmdline").read_bytes()
        return raw.rstrip(b"\0").split(b"\0") == [b"sleep", b"30"] and os.getpgid(pid) == pid
    except (FileNotFoundError, ProcessLookupError):
        return False


def wait_until(predicate, seconds: float) -> bool:
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.05)
    return predicate()


def child(out: Path, *, preowner: bool = False) -> int:
    module = source_module()
    module.install_interrupt_handlers()
    stem = "preowner" if preowner else "sleep"
    owner = out / (stem + ".pid")
    command = ("umask 077; printf '%s\\n' \"$$\" > " + str(owner)
               + "; exec sleep 30")

    class LocalCore:
        def ssh_argv(self, _key, _known, _command):
            return ["/bin/sh", "-c", command]

        @staticmethod
        def leader_owns_group(proc):
            try:
                return proc.poll() is None and os.getpgid(proc.pid) == proc.pid
            except ProcessLookupError:
                return False

        @staticmethod
        def group_absent(pgid):
            try:
                os.killpg(pgid, 0)
                return False
            except ProcessLookupError:
                return True

    sink = os.open(os.devnull, os.O_WRONLY)
    try:
        if preowner:
            real_popen = module.subprocess.Popen

            def signal_before_registration(*args, **kwargs):
                proc = real_popen(*args, **kwargs)
                if not wait_until(lambda: owner.exists(), 2):
                    proc.terminate()
                    proc.wait(timeout=3)
                    raise RuntimeError("preowner_receipt_missing")
                found = proc_identity(proc.pid)
                if found is None or not wait_until(lambda: exact_sleep(proc.pid, found[1]), 1):
                    proc.terminate()
                    proc.wait(timeout=3)
                    raise RuntimeError("preowner_identity")
                (out / "preowner.owner").write_text(f"{proc.pid} {found[1]}\n")
                os.kill(os.getpid(), signal.SIGTERM)
                return proc

            module.subprocess.Popen = signal_before_registration
        module.ssh_stream(LocalCore(), Path("."), Path("."), "local-only", sink,
                          exact_bytes=None, cap=0, evidence=out / ("preowner.stream" if preowner else "stream"),
                          timeout=40)
        (out / ("preowner.false-success" if preowner else "false-success")).write_text("unexpected\n")
        return 0
    except RuntimeError as exc:
        (out / ("preowner.error" if preowner else "child.error")).write_text(type(exc).__name__ + ":" + str(exc) + "\n")
        return 2
    finally:
        os.close(sink)


def run(out: Path) -> int:
    module = source_module()
    if module.LIVE_ADMISSION:
        raise RuntimeError("live_refused")
    owner = out / "sleep.pid"
    cmd = ["timeout", "-s", "TERM", "-k", "5", "2s", sys.executable,
           str(Path(__file__)), "child", "--out", str(out)]
    with (out / "timeout.stdout").open("wb") as stdout, (out / "timeout.stderr").open("wb") as stderr:
        timer = subprocess.Popen(cmd, stdout=stdout, stderr=stderr)
        sleep_fd = None
        sleep_pid = sleep_start = None
        try:
            if not wait_until(lambda: owner.exists(), 1.5):
                raise RuntimeError("sleep_owner_missing_before_timeout")
            raw = owner.read_text().strip()
            if not re.fullmatch(r"[1-9][0-9]*", raw):
                raise RuntimeError("sleep_owner_shape")
            sleep_pid = int(raw)
            found = proc_identity(sleep_pid)
            if found is None or not wait_until(lambda: exact_sleep(sleep_pid, found[1]), 1):
                raise RuntimeError("sleep_owner_identity")
            sleep_start = found[1]
            sleep_fd = os.pidfd_open(sleep_pid)
            if not exact_sleep(sleep_pid, sleep_start):
                raise RuntimeError("sleep_owner_changed")
            (out / "sleep.owner").write_text(f"{sleep_pid} {sleep_start}\n")
            rc = timer.wait(timeout=9)
            (out / "timeout.exit").write_text(str(rc) + "\n")
            if rc != 124 or not wait_until(lambda: not exact_sleep(sleep_pid, sleep_start), 3):
                raise RuntimeError("sigterm_drain_incomplete")
            if (out / "false-success").exists() or (out / "stream.exit").read_text() != "unresolved\n":
                raise RuntimeError("sigterm_false_success")
            if (out / "child.error").read_text() != "RuntimeError:host_interrupt\n":
                raise RuntimeError("sigterm_reason")
            (out / "terminal.txt").write_text(f"sleep={sleep_pid}:{sleep_start} absent\n")
            print("external_sigterm_exact_group_terminal=passed", flush=True)
            pre = subprocess.run([sys.executable, str(Path(__file__)), "preowner", "--out", str(out)],
                                 capture_output=True, timeout=10)
            (out / "preowner.exit").write_text(str(pre.returncode) + "\n")
            (out / "preowner.stdout").write_bytes(pre.stdout)
            (out / "preowner.stderr").write_bytes(pre.stderr)
            receipt = (out / "preowner.owner").read_text().split()
            if len(receipt) != 2 or not all(re.fullmatch(r"[1-9][0-9]*", x) for x in receipt):
                raise RuntimeError("preowner_owner_shape")
            pre_pid, pre_start = map(int, receipt)
            if (pre.returncode != 2 or exact_sleep(pre_pid, pre_start) or
                (out / "preowner.stream.exit").read_text() != "unresolved\n" or
                (out / "preowner.error").read_text() != "RuntimeError:host_interrupt\n" or
                (out / "preowner.false-success").exists()):
                raise RuntimeError("preowner_signal_drain")
            (out / "preowner.terminal").write_text(f"sleep={pre_pid}:{pre_start} absent\n")
            print("preowner_sigterm_exact_group_terminal=passed", flush=True)
            return 0
        finally:
            if sleep_pid is not None and sleep_start is None:
                # The PID receipt exists but /proc supplied no trustworthy
                # starttime. Do not signal that PID. Let the bounded timeout
                # run, then require read-only /proc absence; reuse or unreadable
                # state remains an explicit inconclusive failure.
                try:
                    timer.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    timer.kill()
                    timer.wait(timeout=5)
                if not wait_until(lambda: not Path(f"/proc/{sleep_pid}").exists(), 35):
                    (out / "no-start.unresolved").write_text(f"pid={sleep_pid}\n")
                    raise RuntimeError("no_start_process_unresolved")
                (out / "no-start.absent").write_text(f"pid={sleep_pid}\n")
            elif sleep_pid is None:
                try:
                    timer.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    timer.kill()
                    timer.wait(timeout=5)
                (out / "no-owner.unresolved").write_text("missing_exact_pid_start\n")
            elif timer.poll() is None:
                timer.kill()
                timer.wait(timeout=5)
            if sleep_fd is not None:
                if sleep_pid is not None and sleep_start is not None and exact_sleep(sleep_pid, sleep_start):
                    signal.pidfd_send_signal(sleep_fd, signal.SIGKILL)
                os.close(sleep_fd)
            if sleep_pid is not None and sleep_start is not None:
                if not wait_until(lambda: not exact_sleep(sleep_pid, sleep_start), 3):
                    raise RuntimeError("fixture_cleanup_unresolved")
            pre_receipt = out / "preowner.owner"
            if pre_receipt.exists():
                fields = pre_receipt.read_text().split()
                if len(fields) != 2 or not all(re.fullmatch(r"[1-9][0-9]*", x) for x in fields):
                    raise RuntimeError("preowner_cleanup_identity_unresolved")
                pre_pid, pre_start = map(int, fields)
                if exact_sleep(pre_pid, pre_start):
                    fd = os.pidfd_open(pre_pid)
                    try:
                        if exact_sleep(pre_pid, pre_start):
                            signal.pidfd_send_signal(fd, signal.SIGKILL)
                    finally:
                        os.close(fd)
                if not wait_until(lambda: not exact_sleep(pre_pid, pre_start), 3):
                    raise RuntimeError("preowner_cleanup_unresolved")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=("run", "child", "preowner"))
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    if args.out != Path(os.environ["RUNNER_TEMP"]).resolve() / "prefix-sigterm-fixture":
        raise RuntimeError("hosted_private_path")
    info = args.out.lstat()
    marker = args.out / "sentinel"
    mark_info = marker.lstat()
    if (not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or
        stat.S_IMODE(info.st_mode) != 0o700 or
        not stat.S_ISREG(mark_info.st_mode) or mark_info.st_uid != os.getuid() or
        stat.S_IMODE(mark_info.st_mode) != 0o600 or mark_info.st_nlink != 1 or
        marker.read_text() != SENTINEL):
        raise RuntimeError("sentinel")
    if args.mode == "child":
        return child(args.out)
    if args.mode == "preowner":
        return child(args.out, preowner=True)
    return run(args.out)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("sigterm_fixture_error=" + type(exc).__name__ + ":" + str(exc), file=sys.stderr)
        sys.exit(3)
