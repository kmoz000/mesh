#!/usr/bin/env python3
"""Disposable-only external kill/deadline checks for the hole-punch fixture."""

import argparse
import atexit
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import time

ACTIVE_CHILD = None


def cleanup_owned_child():
    global ACTIVE_CHILD
    child = ACTIVE_CHILD
    if child is None:
        return
    if child.poll() is None:
        try:
            os.kill(child.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        try:
            child.wait(timeout=3)
        except subprocess.TimeoutExpired:
            print("fault_cleanup_unresolved_actor=1", file=sys.stderr)
    ACTIVE_CHILD = None


atexit.register(cleanup_owned_child)


def start_from_stat(raw):
    end = raw.rfind(")")
    fields = raw[end + 2 :].split()
    if end < 0 or len(fields) < 20 or not fields[19].isdecimal() or int(fields[19]) == 0:
        raise RuntimeError("proc_stat_unknown")
    return int(fields[19])


def exact_live(pid, start, read=None):
    if read is None:
        read = lambda p: Path(p).read_text(encoding="ascii")
    try:
        raw = read(f"/proc/{pid}/stat")
    except FileNotFoundError:
        return False
    return start_from_stat(raw) == start


def owner(path, count):
    words = path.read_text(encoding="ascii").split()
    if len(words) != count or any(not x.isdecimal() or int(x) <= 0 for x in words):
        raise RuntimeError("owner_unknown")
    return [int(x) for x in words]


def audit_terminal(stage):
    actor_pid, actor_start = owner(stage / "actor.owner", 2)
    if exact_live(actor_pid, actor_start):
        raise RuntimeError("actor_still_live")
    if (stage / "writer.owner").exists():
        writer_pid, writer_start, _fd = owner(stage / "writer.owner", 3)
        if exact_live(writer_pid, writer_start):
            raise RuntimeError("writer_still_live")
        if (stage / "writer.terminal").read_text(encoding="ascii") != "0\n":
            raise RuntimeError("writer_terminal_missing_or_abnormal")
    print("exact_processes_terminal=1")


def wait_file(path, seconds=15):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if path.is_file():
            return
        time.sleep(0.02)
    raise RuntimeError("phase_timeout")


def wait_absent(pid, start, seconds=4):
    end = time.monotonic() + seconds
    absent = 0
    while time.monotonic() < end:
        if exact_live(pid, start):
            absent = 0
        else:
            absent += 1
            if absent >= 2:
                return
        time.sleep(0.05)
    raise RuntimeError("exact_process_lingered")


def test_proc_unknown():
    for reader in (lambda _p: "malformed", lambda _p: (_ for _ in ()).throw(PermissionError("unreadable"))):
        try:
            exact_live(123, 456, reader)
        except (RuntimeError, PermissionError):
            continue
        raise RuntimeError("proc_unknown_false_absence")


def main():
    global ACTIVE_CHILD
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    parser.add_argument("--stage", required=True, type=Path)
    parser.add_argument("--archive", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--phase", choices=("pre-owner", "post-punch", "timeout-post-punch"), required=True)
    args = parser.parse_args()
    test_proc_unknown()
    phase = "post-punch" if args.phase == "timeout-post-punch" else args.phase
    command = [sys.executable, str(Path(__file__).with_name("t2_relay51_holepunch_vm.py")), "--stage", str(args.stage), "--archive", str(args.archive), "--scale-mib", "16", "--vm-pause", phase]
    with (args.out / f"{args.phase}.stdout").open("wb") as stdout, (args.out / f"{args.phase}.stderr").open("wb") as stderr:
        child = subprocess.Popen(command, stdout=stdout, stderr=stderr, start_new_session=True)
        ACTIVE_CHILD = child
        pid = child.pid  # Direct unreaped child: PID cannot be reused before wait.
        start = start_from_stat(Path(f"/proc/{pid}/stat").read_text(encoding="ascii"))
        (args.out / f"{args.phase}.caller-owner").write_text(f"{pid} {start}\n", encoding="ascii")
        marker = args.stage / f"vm.pause.{phase}"
        wait_file(marker)
        if owner(marker, 2) != [pid, start] or not exact_live(pid, start):
            raise RuntimeError("phase_identity")
        if phase == "pre-owner":
            if (args.stage / "actor.owner").exists() or (args.stage / "all.log.synthetic").exists():
                raise RuntimeError("pre_owner_mutation")
        else:
            if owner(args.stage / "actor.owner", 2) != [pid, start]:
                raise RuntimeError("actor_owner_mismatch")
            writer_pid, writer_start, _fd = owner(args.stage / "writer.owner", 3)
            if not exact_live(writer_pid, writer_start):
                raise RuntimeError("writer_not_live_before_kill")
            if not (args.stage / "chunk.0000.intent").is_file() or (args.stage / "chunk.0000.done").exists():
                raise RuntimeError("punch_window_wrong")
        if args.phase == "timeout-post-punch":
            deadline = time.monotonic() + 2
            while time.monotonic() < deadline:
                if child.poll() is not None:
                    raise RuntimeError("actor_exited_before_deadline")
                time.sleep(0.05)
        # Direct unreaped child: signal cannot hit a reused PID.
        os.kill(pid, signal.SIGKILL)
        try:
            rc = child.wait(timeout=3)
        except subprocess.TimeoutExpired:
            raise RuntimeError("actor_not_reaped")
        if rc != -signal.SIGKILL:
            raise RuntimeError("actor_wrong_terminal")
        ACTIVE_CHILD = None
        wait_absent(pid, start)
        if phase != "pre-owner":
            wait_absent(writer_pid, writer_start)
            if (args.stage / "chunk.0000.done").exists() or (args.stage / "punch.complete").exists():
                raise RuntimeError("false_complete_after_kill")
            if not (args.archive / "archive.complete").is_file():
                raise RuntimeError("archive_lost_on_kill")
        (args.out / f"{args.phase}.terminal.json").write_text(json.dumps({"actor_pid": pid, "actor_start": start, "actor_rc": rc, "phase": phase, "writer_pid": writer_pid if phase != "pre-owner" else None, "writer_start": writer_start if phase != "pre-owner" else None, "archive_retained": True}, sort_keys=True) + "\n", encoding="ascii")
        print(f"fault={args.phase} quarantined=1")


if __name__ == "__main__":
    sys.exit(main())
