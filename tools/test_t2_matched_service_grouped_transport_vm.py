#!/usr/bin/env python3
"""Disposable localhost SSH caller-loss/stop-order diagnostic. No T2 endpoint."""
from __future__ import annotations

import os
import json
from pathlib import Path
import signal
import subprocess
import sys
import time

SSH = ["ssh", "-p", "2222", "-o", "StrictHostKeyChecking=no",
       "-o", "UserKnownHostsFile=/dev/null", "-o", "BatchMode=yes",
       "-o", "ControlMaster=no", "-o", "ControlPath=none", "root@127.0.0.1"]
GUEST = "/tmp/tools/test_t2_matched_service_grouped_vm.sh"
GUARD = "/tmp/tools/t2-matched-service-guard-v1.sh"
INIT = "/tmp/tools/t2-matched-service-v1-root.init"
ARTIFACT = Path("vm-artifacts/transport")


def start(pid: int) -> int | None:
    if not Path(f"/proc/{pid}").exists():
        return None
    raw = Path(f"/proc/{pid}/stat").read_text()
    prefix, sep, suffix = raw.rpartition(") ")
    fields = suffix.split()
    if not sep or not prefix.startswith(f"{pid} (") or len(fields) < 20 or \
       not fields[19].isdigit() or fields[0] not in ("R", "S", "D", "T", "Z", "X"):
        raise RuntimeError("local_ssh_proc_invalid")
    return int(fields[19])


def drain(proc: subprocess.Popen[bytes], expected: int) -> None:
    if proc.poll() is not None:
        proc.wait(timeout=2)
        return
    if start(proc.pid) != expected:
        raise RuntimeError("local_ssh_identity_changed")
    if os.getpgid(proc.pid) != proc.pid:
        raise RuntimeError("local_ssh_group_changed")
    os.killpg(proc.pid, signal.SIGTERM)
    try:
        proc.wait(timeout=2)
    except subprocess.TimeoutExpired:
        if start(proc.pid) != expected:
            raise RuntimeError("local_ssh_identity_changed_before_kill")
        if os.getpgid(proc.pid) != proc.pid:
            raise RuntimeError("local_ssh_group_changed_before_kill")
        os.killpg(proc.pid, signal.SIGKILL)
        proc.wait(timeout=2)


def remote(command: str, *, timeout: float = 12) -> subprocess.CompletedProcess[bytes]:
    proc = subprocess.Popen(SSH + [command], stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, start_new_session=True)
    expected = None
    try:
        expected = start(proc.pid)
        if expected is None:
            raise RuntimeError("ssh_exited_before_identity")
        stdout, stderr = proc.communicate(timeout=timeout)
        return subprocess.CompletedProcess(proc.args, proc.returncode, stdout, stderr)
    except BaseException:
        if proc.poll() is None:
            if expected is None:
                # This exact unreaped Popen leader owns its new group.
                if os.getpgid(proc.pid) != proc.pid:
                    raise RuntimeError("early_ssh_group_changed")
                os.killpg(proc.pid, signal.SIGKILL)
                proc.wait(timeout=2)
            else:
                drain(proc, expected)
        raise


def must(command: str, label: str, *, timeout: float = 12) -> bytes:
    result = remote(command, timeout=timeout)
    if result.returncode:
        raise RuntimeError(f"{label}:rc={result.returncode}:stderr={result.stderr[:256]!r}")
    return result.stdout


def wait_guest(command: str, label: str, *, seconds: int = 20) -> None:
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        if remote(command, timeout=6).returncode == 0:
            return
        time.sleep(0.5)
    raise RuntimeError(label)


def case(label: str, trial: str, *, caller_loss: bool) -> None:
    out = f"/tmp/t2-matched-grouped-transport-{label}"
    stage = f"/tmp/wmesh-matched-service-v1-root-{trial}"
    state = f"/tmp/run/wmesh-matched-service-v1-root-{trial}"
    service = f"wmesh-matched-service-v1-root-{trial}-watch"
    local = ARTIFACT / label
    local.mkdir(parents=True, exist_ok=False)
    setup_command = f"sh {GUEST} {GUARD} {INIT} {out} transport {trial}"
    with (local / "setup.stdout").open("wb") as stdout, \
         (local / "setup.stderr").open("wb") as stderr:
        setup = subprocess.Popen(SSH + [setup_command], stdout=stdout,
                                 stderr=stderr, start_new_session=True)
        setup_start = None
        try:
            setup_start = start(setup.pid)
            if setup_start is None:
                raise RuntimeError("setup_ssh_identity")
            wait_guest(f"test -f {out}/host.ready", "guest_setup_not_ready", seconds=35)
            owner = must(f"cat {state}/transact.owner", "transaction_owner")
            (local / "transact.owner").write_bytes(owner)
            parts = owner.decode().split()
            if len(parts) != 5 or parts[1] != trial or parts[2] != "root" or \
               not all(p.isdigit() for p in parts[3:]):
                raise RuntimeError("transaction_owner_shape")
            # The guest has armed the VM-only pause before commit approval.
            commit_command = f"{stage}/guard.sh commit root {trial}"
            with (local / "commit.stdout").open("wb") as commit_out, \
                 (local / "commit.stderr").open("wb") as commit_err:
                commit = subprocess.Popen(SSH + [commit_command], stdout=commit_out,
                                          stderr=commit_err, start_new_session=True)
                commit_start = None
                try:
                    commit_start = start(commit.pid)
                    if commit_start is None:
                        raise RuntimeError("commit_ssh_identity")
                    (local / "commit.ssh.owner").write_text(f"{commit.pid} {commit_start}\n")
                    wait_guest(f"test -f {state}/commit.after-approval.entered",
                               "approval_pause_missing")
                    (local / "approval.json").write_bytes(must(
                        f"cat {state}/launch.approved", "approval_receipt"))
                    if caller_loss:
                        drain(commit, commit_start)
                        if start(commit.pid) == commit_start:
                            raise RuntimeError("local_commit_ssh_not_gone")
                        if (local / "commit.stdout").read_bytes():
                            raise RuntimeError("lost_caller_had_success_stdout")
                    # Simulates host health BAD or unknown reply: stop takes
                    # the actor's transaction lock while commit is paused.
                    (local / "stop.stdout").write_bytes(must(
                        f"{stage}/guard.sh stop root {trial}", "exact_stop", timeout=18))
                    must(f"rm {('/tmp/wmesh-matched-service-v1-vm-pause-after-approval')}",
                         "release_vm_pause")
                    if not caller_loss:
                        if commit.wait(timeout=15) == 0:
                            raise RuntimeError("commit_succeeded_after_health_stop")
                finally:
                    if commit.poll() is None:
                        if commit_start is None:
                            if os.getpgid(commit.pid) != commit.pid:
                                raise RuntimeError("early_commit_group_changed")
                            os.killpg(commit.pid, signal.SIGKILL)
                            commit.wait(timeout=2)
                        else:
                            drain(commit, commit_start)
            must(f"test ! -e {state}/launch.target; "
                 f"test ! -e {state}/launch.0.intent; "
                 f"test ! -e {state}/launch.rtt.intent", "no_late_launch")
            must(f"touch {out}/host.reap", "request_exact_reap")
            wait_guest(f"test -f {out}/host.reaped", "exact_reap_missing")
            (local / "verify.stdout").write_bytes(must(
                f"{stage}/guard.sh verify root {trial}", "verify"))
            (local / "disarm.stdout").write_bytes(must(
                f"{stage}/guard.sh disarm root {trial}", "disarm"))
            service_json = must(f"ubus -S call service list '{{\"name\":\"{service}\"}}'",
                                "service_terminal")
            (local / "service.json").write_bytes(service_json)
            if service_json.strip() != b"{}":
                raise RuntimeError("service_present")
            (local / "transaction.proc").write_bytes(must(
                f"if test -d /proc/{parts[3]}; then cat /proc/{parts[3]}/stat; "
                f"else echo absent; fi", "transaction_proc"))
            must(f"test -f {state}/stopped; test -f {state}/disarmed; "
                 f"test ! -e {state}/quarantine; "
                 f"test ! -e /proc/{parts[3]}", "terminal_state")
            (local / "state.tar").write_bytes(must(
                f"tar -cf - -C /tmp/run wmesh-matched-service-v1-root-{trial}",
                "state_archive", timeout=20))
            must(f"touch {out}/host.done", "release_setup")
            if setup.wait(timeout=20):
                raise RuntimeError("setup_network_restore_failed")
            print(f"grouped_{label}=passed", flush=True)
        finally:
            if setup.poll() is None:
                if setup_start is None:
                    if os.getpgid(setup.pid) != setup.pid:
                        raise RuntimeError("early_setup_group_changed")
                    os.killpg(setup.pid, signal.SIGKILL)
                    setup.wait(timeout=2)
                else:
                    drain(setup, setup_start)


def replacement_case() -> None:
    """Pause immediately before name-stop; replace with same command/new PID."""
    label = "same_command_replacement"
    trial = "80808080808080808080808080808080"
    out = f"/tmp/t2-matched-grouped-transport-{label}"
    stage = f"/tmp/wmesh-matched-service-v1-root-{trial}"
    state = f"/tmp/run/wmesh-matched-service-v1-root-{trial}"
    service = f"wmesh-matched-service-v1-root-{trial}-watch"
    pause_disarm = "/tmp/wmesh-matched-service-v1-vm-pause-before-procd-stop"
    pause_initial = "/tmp/wmesh-matched-service-v1-vm-pause-before-initial"
    local = ARTIFACT / label
    local.mkdir(parents=True, exist_ok=False)
    setup_command = f"sh {GUEST} {GUARD} {INIT} {out} transport {trial}"
    with (local / "setup.stdout").open("wb") as stdout, \
         (local / "setup.stderr").open("wb") as stderr:
        setup = subprocess.Popen(SSH + [setup_command], stdout=stdout,
                                 stderr=stderr, start_new_session=True)
        setup_start = None
        try:
            setup_start = start(setup.pid)
            if setup_start is None:
                raise RuntimeError("replacement_setup_identity")
            wait_guest(f"test -f {out}/host.ready", "replacement_not_ready", seconds=35)
            owner = must(f"cat {state}/transact.owner", "replacement_owner")
            (local / "transact.owner").write_bytes(owner)
            parts = owner.decode().split()
            if len(parts) != 5 or parts[1:3] != [trial, "root"] or \
               not all(p.isdigit() for p in parts[3:]):
                raise RuntimeError("replacement_owner_shape")
            (local / "stop.stdout").write_bytes(must(
                f"{stage}/guard.sh stop root {trial}", "replacement_stop", timeout=18))
            must(f"touch {out}/host.reap", "replacement_reap")
            wait_guest(f"test -f {out}/host.reaped", "replacement_reap_missing")
            (local / "verify.stdout").write_bytes(must(
                f"{stage}/guard.sh verify root {trial}", "replacement_verify"))
            query = f"ubus -S call service list '{{\"name\":\"{service}\"}}'"
            before_raw = must(query, "replacement_before_service")
            (local / "before.service.json").write_bytes(before_raw)
            before = json.loads(before_raw)[service]["instances"]["instance1"]
            command = ["/bin/sh", f"{stage}/guard.sh", "watch", "root", trial]
            if before.get("running") is not True or before.get("command") != command:
                raise RuntimeError("replacement_before_command")
            old_pid = before.get("pid")
            if not isinstance(old_pid, int) or old_pid <= 1:
                raise RuntimeError("replacement_old_pid")
            (local / "before.watch.proc").write_bytes(must(
                f"cat /proc/{old_pid}/stat", "replacement_before_proc"))
            must(f"touch {pause_disarm}", "arm_disarm_pause")
            with (local / "first-disarm.stdout").open("wb") as disarm_out, \
                 (local / "first-disarm.stderr").open("wb") as disarm_err:
                disarm = subprocess.Popen(
                    SSH + [f"{stage}/guard.sh disarm root {trial}"],
                    stdout=disarm_out, stderr=disarm_err, start_new_session=True)
                disarm_start = None
                try:
                    disarm_start = start(disarm.pid)
                    if disarm_start is None:
                        raise RuntimeError("replacement_disarm_ssh_identity")
                    wait_guest(f"test -f {state}/disarm.before-procd-stop.entered",
                               "replacement_disarm_pause_missing")
                    must(f"touch {pause_initial}", "arm_new_watcher_pause")
                    must(f"{stage}/{service} restart", "replace_same_command", timeout=18)
                    end = time.monotonic() + 15
                    after_raw = b""
                    while time.monotonic() < end:
                        after_raw = must(query, "replacement_after_service")
                        try:
                            after = json.loads(after_raw)[service]["instances"]["instance1"]
                        except (KeyError, TypeError):
                            time.sleep(0.5)
                            continue
                        if after.get("running") is True and after.get("command") == command \
                           and isinstance(after.get("pid"), int) and after["pid"] != old_pid:
                            break
                        time.sleep(0.5)
                    else:
                        raise RuntimeError("same_command_new_pid_not_observed")
                    (local / "after.service.json").write_bytes(after_raw)
                    new_pid = after["pid"]
                    (local / "after.watch.proc").write_bytes(must(
                        f"cat /proc/{new_pid}/stat", "replacement_after_proc"))
                    must(f"rm {pause_disarm}", "release_disarm_pause")
                    if disarm.wait(timeout=12) == 0:
                        raise RuntimeError("disarm_stopped_replacement_by_name")
                    # Refusal must preserve the exact replacement until the
                    # fixture explicitly stops it under disposable VM control.
                    preserved = must(query, "replacement_preserved_service")
                    (local / "preserved.service.json").write_bytes(preserved)
                    current = json.loads(preserved)[service]["instances"]["instance1"]
                    if current.get("pid") != new_pid or current.get("command") != command:
                        raise RuntimeError("replacement_not_preserved")
                    must(f"cat /proc/{new_pid}/stat", "replacement_not_live")
                finally:
                    if disarm.poll() is None:
                        if disarm_start is None:
                            if os.getpgid(disarm.pid) != disarm.pid:
                                raise RuntimeError("early_disarm_group_changed")
                            os.killpg(disarm.pid, signal.SIGKILL)
                            disarm.wait(timeout=2)
                        else:
                            drain(disarm, disarm_start)
            must(f"{stage}/{service} stop", "stop_vm_replacement", timeout=18)
            must(f"rm {pause_initial}", "release_new_watcher_pause")
            wait_guest(f"test \"$(ubus -S call service list '{{\"name\":\"{service}\"}}')\" = '{{}}'",
                       "replacement_service_not_absent")
            wait_guest(f"test ! -e /proc/{new_pid}",
                       "replacement_exact_pid_not_drained")
            (local / "final-disarm.stdout").write_bytes(must(
                f"{stage}/guard.sh disarm root {trial}", "replacement_final_disarm"))
            must(f"test -f {state}/disarmed; test ! -e {state}/quarantine; "
                 f"test ! -e /proc/{parts[3]}", "replacement_terminal")
            (local / "state.tar").write_bytes(must(
                f"tar -cf - -C /tmp/run wmesh-matched-service-v1-root-{trial}",
                "replacement_state_archive", timeout=20))
            must(f"touch {out}/host.done", "replacement_release_setup")
            if setup.wait(timeout=20):
                raise RuntimeError("replacement_setup_restore_failed")
            print("grouped_same_command_replacement_rejected=passed", flush=True)
        finally:
            if setup.poll() is None:
                if setup_start is None:
                    if os.getpgid(setup.pid) != setup.pid:
                        raise RuntimeError("replacement_setup_group_changed")
                    os.killpg(setup.pid, signal.SIGKILL)
                    setup.wait(timeout=2)
                else:
                    drain(setup, setup_start)


def main() -> int:
    if len(sys.argv) != 1:
        raise RuntimeError("arguments")
    ARTIFACT.mkdir(parents=True, exist_ok=False)
    case("ssh_caller_loss", "60606060606060606060606060606060", caller_loss=True)
    case("health_stop_during_commit", "70707070707070707070707070707070",
         caller_loss=False)
    replacement_case()
    return 0


def cli() -> int:
    try:
        return main()
    except BaseException as exc:
        ARTIFACT.mkdir(parents=True, exist_ok=True)
        (ARTIFACT / "failure.txt").write_text(
            f"inconclusive; no terminal claim; VM stage/service may remain\n"
            f"{type(exc).__name__}: {exc}\n")
        # Failure diagnostics are read-only. An unknown caller/remote owner
        # must not trigger a second name-based procd stop or a replay.
        for label, trial in (("ssh_caller_loss", "60606060606060606060606060606060"),
                             ("health_stop_during_commit", "70707070707070707070707070707070")):
            state = f"/tmp/run/wmesh-matched-service-v1-root-{trial}"
            service = f"wmesh-matched-service-v1-root-{trial}-watch"
            for name, command in (
                ("service.json", f"ubus -S call service list '{{\"name\":\"{service}\"}}'"),
                ("state.tar", f"test ! -d {state} || tar -cf - -C /tmp/run "
                              f"wmesh-matched-service-v1-root-{trial}"),
                ("pause.txt", "ls -ldn /tmp/wmesh-matched-service-v1-vm-pause-after-approval "
                              "/tmp/wmesh-matched-service-v1-vm-pause-before-approval 2>&1"),
            ):
                try:
                    result = remote(command, timeout=8)
                    dest = ARTIFACT / label
                    dest.mkdir(parents=True, exist_ok=True)
                    (dest / f"failure-{name}").write_bytes(result.stdout[:65536])
                    (dest / f"failure-{name}.rc").write_text(f"{result.returncode}\n")
                    (dest / f"failure-{name}.stderr").write_bytes(result.stderr[:4096])
                except BaseException as diagnostic_error:
                    (ARTIFACT / f"failure-{label}-{name}.error").write_text(
                        f"{type(diagnostic_error).__name__}: {diagnostic_error}\n")
        print(f"grouped_transport_error={type(exc).__name__}:{exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(cli())
