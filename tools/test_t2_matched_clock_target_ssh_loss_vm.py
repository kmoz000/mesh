#!/usr/bin/env python3
"""Hosted-only localhost SSH caller-loss continuation for disposable QEMU."""
from __future__ import annotations

import os
from pathlib import Path
import signal
import subprocess
import sys
import time

PORT = "2222"
NONCE = "00000000000000000000000000000006"
STAGE = f"/tmp/wmesh-matched-clock-target-{NONCE}"
SERVICE = f"wmesh-clock-abi-root-{NONCE}-watch"
OUT = "/tmp/clock-target-ssh-fixture"
SSH = [
    "ssh", "-p", PORT, "-o", "StrictHostKeyChecking=no",
    "-o", "UserKnownHostsFile=/dev/null", "-o", "BatchMode=yes",
    "-o", "ControlMaster=no", "-o", "ControlPath=none",
    "root@127.0.0.1",
]


def proc_start(pid: int) -> int | None:
    path = Path(f"/proc/{pid}")
    if not path.exists():
        return None
    raw = (path / "stat").read_text()
    prefix, sep, suffix = raw.rpartition(") ")
    if not sep or not prefix.startswith(f"{pid} ("):
        raise RuntimeError("ssh_proc_malformed")
    fields = suffix.split()
    if len(fields) < 20 or not fields[19].isdigit():
        raise RuntimeError("ssh_proc_malformed")
    return int(fields[19])


def drain(proc: subprocess.Popen[bytes], start: int) -> None:
    if proc.poll() is not None:
        proc.wait(timeout=2)
        return
    try:
        same = proc_start(proc.pid) == start
    except (OSError, RuntimeError):
        same = False
    if not same:
        if proc.poll() is None:
            os.killpg(proc.pid, signal.SIGKILL)
            proc.wait(timeout=2)
        raise RuntimeError("ssh_identity_unknown")
    os.killpg(proc.pid, signal.SIGTERM)
    try:
        proc.wait(timeout=2)
    except subprocess.TimeoutExpired:
        try:
            same = proc_start(proc.pid) == start
        except (OSError, RuntimeError):
            same = False
        if not same:
            if proc.poll() is None:
                os.killpg(proc.pid, signal.SIGKILL)
                proc.wait(timeout=2)
            raise RuntimeError("ssh_identity_unknown")
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=2)


def remote(command: str, timeout: float = 15) -> subprocess.CompletedProcess[bytes]:
    proc = subprocess.Popen(SSH + [command], stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, start_new_session=True)
    start = None
    try:
        start = proc_start(proc.pid)
        if start is None:
            raise RuntimeError("ssh_exited_before_identity")
        stdout, stderr = proc.communicate(timeout=timeout)
        return subprocess.CompletedProcess(proc.args, proc.returncode, stdout, stderr)
    except BaseException:
        if start is not None:
            drain(proc, start)
        elif proc.poll() is None:
            # This exact Popen child owns its newly created process group.
            os.killpg(proc.pid, signal.SIGKILL)
            proc.wait(timeout=2)
        raise


def must(command: str, label: str, timeout: float = 15) -> bytes:
    result = remote(command, timeout)
    if result.returncode != 0:
        raise RuntimeError(f"{label}:rc={result.returncode}:stderr={result.stderr[:200]!r}")
    return result.stdout


def wait_remote(command: str, label: str, limit: float = 12) -> None:
    end = time.monotonic() + limit
    while time.monotonic() < end:
        if remote(command, 5).returncode == 0:
            return
        time.sleep(0.5)
    raise RuntimeError(label)


def main() -> int:
    if len(sys.argv) != 6:
        raise RuntimeError("args")
    leaf, udp, rtt, guard, template = sys.argv[1:]
    artifact = Path("target-artifacts/ssh-loss")
    artifact.mkdir(parents=True, exist_ok=True)
    setup = (
        f"sh /tmp/tools/test_t2_matched_clock_target_vm.sh {leaf} {udp} "
        f"{rtt} {guard} {template} {OUT} ssh-setup"
    )
    (artifact / "setup.txt").write_bytes(must(setup, "setup", 25))
    caller_cmd = (
        f"{STAGE}/guardian.sh ready root {NONCE} && "
        f"printf 'started\\n' > {OUT}/caller.started && sleep 30"
    )
    with (artifact / "caller.stdout").open("wb") as stdout, \
         (artifact / "caller.stderr").open("wb") as stderr:
        caller = subprocess.Popen(SSH + [caller_cmd], stdout=stdout, stderr=stderr,
                                  start_new_session=True)
        start = None
        try:
            start = proc_start(caller.pid)
            if start is None:
                raise RuntimeError("caller_identity_missing")
            wait_remote(f"test -f {OUT}/caller.started", "caller_not_started")
            (artifact / "caller.owner").write_text(f"{caller.pid} {start}\n")
            drain(caller, start)
        finally:
            if caller.poll() is None:
                if start is None:
                    os.killpg(caller.pid, signal.SIGKILL)
                    caller.wait(timeout=2)
                else:
                    drain(caller, start)
    if proc_start(caller.pid) == start:
        raise RuntimeError("caller_still_live")
    (artifact / "reconnected.ready").write_bytes(
        must(f"{STAGE}/guardian.sh ready root {NONCE}", "reconnect"))
    (artifact / "stop.txt").write_bytes(
        must(f"{STAGE}/guardian.sh stop root {NONCE}", "stop"))
    wait_remote(f"test -f {STAGE}/stopped", "stopped_missing")
    (artifact / "verify.txt").write_bytes(
        must(f"{STAGE}/guardian.sh verify root {NONCE}", "verify"))
    (artifact / "disarm.txt").write_bytes(
        must(f"{STAGE}/guardian.sh disarm root {NONCE}", "disarm"))
    service_json = must(f"ubus -S call service list '{{\"name\":\"{SERVICE}\"}}'", "service")
    (artifact / "terminal.service.json").write_bytes(service_json)
    if service_json.strip() != b"{}":
        raise RuntimeError("service_not_absent")
    for name in ("terminal.watch.proc", "terminal.stop-client.proc",
                 "terminal.child.root-udp.proc", "terminal.child.root-rtt.proc"):
        (artifact / name).write_bytes(must(f"cat {STAGE}/{name}", name))
    must(f"test -f {STAGE}/disarmed; test ! -e {STAGE}/quarantine", "terminal")
    state_tar = must(f"tar -cf - -C /tmp wmesh-matched-clock-target-{NONCE}", "state_tar")
    (artifact / "stage.tar").write_bytes(state_tar)
    must(f"rm {STAGE}/{SERVICE}; rm -r {STAGE}; test ! -e {STAGE}", "retire")
    print("clock_target_ssh_caller_loss=passed")
    return 0


def failure_cleanup() -> None:
    artifact = Path("target-artifacts/ssh-loss")
    artifact.mkdir(parents=True, exist_ok=True)
    commands = (
        ("cleanup-stop", f"test -x {STAGE}/guardian.sh && {STAGE}/guardian.sh stop root {NONCE}"),
        ("cleanup-disarm", f"test -x {STAGE}/guardian.sh && {STAGE}/guardian.sh disarm root {NONCE}"),
        ("cleanup-service", f"ubus -S call service list '{{\"name\":\"{SERVICE}\"}}'"),
        ("cleanup-stage", f"test ! -e {STAGE} || tar -cf - -C /tmp wmesh-matched-clock-target-{NONCE}"),
    )
    for label, command in commands:
        try:
            result = remote(command, 12)
            (artifact / f"{label}.rc").write_text(f"{result.returncode}\n")
            (artifact / f"{label}.stdout").write_bytes(result.stdout[:65536])
            (artifact / f"{label}.stderr").write_bytes(result.stderr[:4096])
        except Exception as exc:
            (artifact / f"{label}.error").write_text(f"{type(exc).__name__}: {exc}\n")


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except Exception as exc:
        print(f"clock_target_ssh_loss_error={exc}", file=sys.stderr)
        failure_cleanup()
        raise SystemExit(2)
