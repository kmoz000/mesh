#!/usr/bin/env python3
"""Hosted-only localhost SSH caller-loss continuation for disposable QEMU."""
from __future__ import annotations

import os
import re
from pathlib import Path
import signal
import subprocess
import sys
import time

PORT = "2222"
NONCE = "00000000000000000000000000000006"
STAGE = f"/tmp/wmesh-matched-clock-abi-{NONCE}"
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


def exact_gone_query(pid: str, first: str) -> str:
    if not re.fullmatch(r"[1-9][0-9]*", pid) or not re.fullmatch(r"[1-9][0-9]*", first):
        raise RuntimeError("invalid_exact_process_receipt")
    return (
        f"if [ -e /proc/{pid} ]; then "
        f"raw=$(cat /proc/{pid}/stat) || exit 2; "
        f"case \"$raw\" in '{pid} ('*') '*) :;; *) exit 2;; esac; "
        f"rest=${{raw##*) }}; set -- $rest; [ $# -ge 20 ] || exit 2; "
        f"state=$1; shift 19; case $1 in ''|*[!0-9]*) exit 2;; esac; "
        f"[ \"$1\" != {first} ] || [ \"$state\" = Z ] || [ \"$state\" = X ]; "
        f"fi"
    )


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
    caller_cmd = f"{STAGE}/guardian.sh transact root {NONCE}"
    with (artifact / "caller.stdout").open("wb") as stdout, \
         (artifact / "caller.stderr").open("wb") as stderr:
        caller = subprocess.Popen(SSH + [caller_cmd], stdout=stdout, stderr=stderr,
                                  start_new_session=True)
        start = None
        try:
            start = proc_start(caller.pid)
            if start is None:
                raise RuntimeError("caller_identity_missing")
            wait_remote(f"test -f {STAGE}/vm.transact.entered", "transact_not_entered")
            owner = must(f"cat {STAGE}/transact.owner", "transact_owner")
            (artifact / "transact.owner").write_bytes(owner)
            fields = owner.decode("ascii").split()
            boot = must('cat /proc/sys/kernel/random/boot_id', 'boot').decode("ascii").strip()
            if len(fields) != 4 or fields[:2] != [boot, NONCE] or \
               not all(re.fullmatch(r"[1-9][0-9]*", x) for x in fields[2:]) or \
               owner != f"{boot} {NONCE} {fields[2]} {fields[3]}\n".encode():
                raise RuntimeError("transact_owner_shape")
            remote_pid, remote_start = fields[2:]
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
    if (artifact / "caller.stdout").read_bytes():
        raise RuntimeError("lost_caller_false_success_output")
    # The VM pause itself holds the remote actor alive. Recheck its exact
    # owner and pause, release ONLY that VM marker, then observe the existing
    # actor. No second stop/disarm mutator is launched on a lost SSH reply.
    if must(f"cat {STAGE}/transact.owner", "owner_recheck") != owner:
        raise RuntimeError("remote_transact_owner_changed")
    pause_gate = (
        f"test -f {STAGE}/vm.pause.transact && test ! -L {STAGE}/vm.pause.transact && "
        f"listing=$(ls -ldn {STAGE}/vm.pause.transact) && set -- $listing && "
        f"[ \"$1\" = -rw------- ] && [ \"$2\" = 1 ] && "
        f"[ \"$3\" = 0 ] && [ \"$4\" = 0 ] && "
        f"deadline=$(cat {STAGE}/deadline) && "
        f"read -r uptime rest < /proc/uptime && now=${{uptime%%.*}} && "
        f"case $deadline in ''|*[!0-9]*) exit 2;; esac; "
        f"case $now in ''|*[!0-9]*) exit 2;; esac; "
        f"[ $((deadline-now)) -ge 25 ]"
    )
    (artifact / "pause-deadline-gate.txt").write_bytes(must(pause_gate, "pause_deadline_gate"))
    live_query = (
        f"raw=$(cat /proc/{remote_pid}/stat) || exit 2; "
        f"case \"$raw\" in '{remote_pid} ('*') '*) :;; *) exit 2;; esac; "
        f"rest=${{raw##*) }}; set -- $rest; [ $# -ge 20 ] || exit 2; "
        f"state=$1; shift 19; case $1 in ''|*[!0-9]*) exit 2;; esac; "
        f"[ \"$1\" = {remote_start} ] && "
        f"{{ [ \"$state\" = S ] || [ \"$state\" = R ]; }}"
    )
    must(live_query, "remote_transact_owner_not_live")
    (artifact / "release-pause.txt").write_bytes(must(f"rm {STAGE}/vm.pause.transact", "release_pause"))
    wait_remote(exact_gone_query(remote_pid, remote_start),
                "remote_transact_still_live", 30)
    (artifact / "transact-terminal.proc").write_bytes(
        must(f"if [ -e /proc/{remote_pid} ]; then cat /proc/{remote_pid}/stat; else echo absent; fi", "transact_terminal_proc")
    )
    receipt = must(f"cat {STAGE}/transact.receipt", "transact_receipt")
    (artifact / "transact.receipt").write_bytes(receipt)
    watch = must(f"cat {STAGE}/watch.ready", "watch_ready")
    (artifact / "watch.ready").write_bytes(watch)
    watch_fields = watch.decode("ascii").split()
    if len(watch_fields) != 4 or watch_fields[:2] != fields[:2] or not all(x.isdigit() for x in watch_fields[2:]):
        raise RuntimeError("watch_receipt_shape")
    wp, ws = watch_fields[2:]
    if receipt != f"{fields[0]} {NONCE} root {wp} {ws}\n".encode():
        raise RuntimeError("transact_receipt_mismatch")
    disarmed = must(f"cat {STAGE}/disarmed", "disarmed_receipt")
    (artifact / "disarmed").write_bytes(disarmed)
    if disarmed != f"{fields[0]} {NONCE} {wp} {ws}\n".encode():
        raise RuntimeError("disarmed_receipt_mismatch")
    service_json = must(f"ubus -S call service list '{{\"name\":\"{SERVICE}\"}}'", "service")
    (artifact / "terminal.service.json").write_bytes(service_json)
    if service_json.strip() != b"{}":
        raise RuntimeError("service_not_absent")
    for name in ("terminal.watch.proc", "terminal.stop-client.proc",
                 "terminal.child.root-udp.proc", "terminal.child.root-rtt.proc"):
        (artifact / name).write_bytes(must(f"cat {STAGE}/{name}", name))
    must(f"test ! -e {STAGE}/quarantine; test ! -L {STAGE}/quarantine", "no_quarantine")
    wait_remote(exact_gone_query(wp, ws), "watch_still_live", 5)
    for child in ("root-udp", "root-rtt"):
        raw = must(f"cat {STAGE}/child.{child}.owner", f"{child}_owner")
        (artifact / f"child.{child}.owner").write_bytes(raw)
        parts = raw.decode("ascii").split()
        if len(parts) != 4 or parts[:2] != fields[:2] or not all(x.isdigit() for x in parts[2:]):
            raise RuntimeError(f"{child}_owner_shape")
        cp, cs = parts[2:]
        exit_code = must(f"cat {STAGE}/child.{child}.exit", f"{child}_exit")
        (artifact / f"child.{child}.exit").write_bytes(exit_code)
        if exit_code != b"0\n":
            raise RuntimeError(f"{child}_nonzero")
        wait_remote(exact_gone_query(cp, cs), f"{child}_still_live", 5)
    state_tar = must(f"tar -cf - -C /tmp wmesh-matched-clock-abi-{NONCE}", "state_tar")
    (artifact / "stage.tar").write_bytes(state_tar)
    must(f"rm {STAGE}/{SERVICE}; rm -r {STAGE}; test ! -e {STAGE}", "retire")
    print("clock_target_ssh_caller_loss=passed")
    return 0


def failure_cleanup() -> None:
    # Failure artifact collection is read-only. A lost SSH reply can leave the
    # remote grouped transaction live; never start a competing stop/disarm.
    artifact = Path("target-artifacts/ssh-loss")
    artifact.mkdir(parents=True, exist_ok=True)
    commands = (
        ("failure-owner", f"test ! -e {STAGE}/transact.owner || cat {STAGE}/transact.owner"),
        ("failure-service", f"ubus -S call service list '{{\"name\":\"{SERVICE}\"}}'"),
        ("failure-stage", f"test ! -e {STAGE} || tar -cf - -C /tmp wmesh-matched-clock-abi-{NONCE}"),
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
