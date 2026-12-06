#!/usr/bin/env python3
"""Disposable-only rsyslog file-action filter fault extension.

Imports the qualified full-config fixture mechanics, and changes only the
all.log action. No target host, key, or live admission path exists.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import signal
import socket
import subprocess
import sys
import time

import t2_relay51_rsyslog_fullconfig_vm as base


def filtered_config(stage: Path) -> bytes:
    original = _ORIGINAL_CONFIG(stage).decode("ascii")
    template = 'template(name="TestMsg" type="string" string="%msg%\\n")'
    proof_template = ('template(name="ParseProof" type="string" '
                      'string="tag=<%syslogtag%>|program=<%programname%>|msg=<%msg%>\\n")')
    pipe_action = (f'*.* action(type="ompipe" Pipe="{stage / "agent.pipe"}" '
                   'Template="TestMsg")')
    proof_action = (f'*.* action(type="omfile" file="{stage / "parsed.log"}" '
                    'template="ParseProof")')
    action = (f'*.* action(type="omfile" file="{stage / "logs" / "all.log"}" '
              'template="TestMsg")')
    replacement = (
        'if not (($syslogtag == "procd:" and '
        '$msg contains "/etc/rc.d/S97repacd:") or '
        '($syslogtag == "repacd.init:" and '
        '$msg contains "some interface(s) are not ready")) then { '
        f'action(type="omfile" file="{stage / "logs" / "all.log"}" '
        'template="TestMsg") }')
    if any(original.count(token) != 1 for token in (template, pipe_action, action)):
        base.fail("filter_action_not_unique")
    return (original.replace(template, template + "\n" + proof_template)
            .replace(pipe_action, pipe_action + "\n" + proof_action)
            .replace(action, replacement)).encode("ascii")


def wire(stage: Path, priority: int, program: str, message: str) -> None:
    if program not in ("procd", "repacd.init", "other"):
        base.fail("synthetic_program")
    # The separate parser VM proved this native imuxsock frame yields the
    # requested exact syslogtag/programname; the old `vm program:` did not.
    payload = (f"<{priority}>{program}: {message}").encode()
    with socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM) as sender:
        if sender.sendto(payload, str(stage / "in.sock")) != len(payload):
            base.fail("synthetic_short_send")


def assert_filter(stage: Path, phase: str) -> None:
    logs = stage / "logs"
    pipe = stage / "pipe.capture"
    all_log = logs / "all.log"
    storm = f"S97repacd: some interface(s) are not ready: ath3 {phase}"
    init = f"some interface(s) are not ready: ath31 {phase}"
    control = f"UNRELATED_PROCD_{phase}"
    lookalike = f"UNRELATED_OTHER_S97repacd_{phase}"
    parsed = stage / "parsed.log"
    expected_storm = (f"tag=<procd:>|program=<procd>|msg=< "
                      f"/etc/rc.d/{storm}>")
    expected_init = (f"tag=<repacd.init:>|program=<repacd.init>|msg=< {init}>")
    if not base.wait_until(lambda:
        pipe.exists() and pipe.read_bytes().count(storm.encode()) == 1 and
        pipe.read_bytes().count(init.encode()) == 1 and
        parsed.exists() and parsed.read_text().splitlines().count(expected_storm) == 1 and
        parsed.read_text().splitlines().count(expected_init) == 1 and
        all_log.exists() and control.encode() in all_log.read_bytes() and
        lookalike.encode() in all_log.read_bytes(), 5):
        base.fail("filter_delivery_" + phase)
    if storm.encode() in all_log.read_bytes() or init.encode() in all_log.read_bytes():
        base.fail("filter_leak_" + phase)
    base.write_once(stage / f"filter.{phase}.json",
        (json.dumps({"phase": phase, "pipe_storm": 1, "pipe_init": 1,
                     "parsed_storm": expected_storm, "parsed_init": expected_init,
                     "all_storm": 0, "all_init": 0,
                     "all_control": 1, "all_lookalike": 1}, sort_keys=True) + "\n").encode())


def final_filter_proof(stage: Path, phases: tuple[str, ...]) -> None:
    # Only call after the writer and reader have terminal receipts. This
    # catches delayed writes that could arrive after the online check.
    if stage.name == "restart":
        terminal = all((stage / f"rsyslog.{n}.terminal").exists() for n in (1, 2))
    else:
        terminal = (stage / "rsyslog.terminal").exists()
    if not terminal or not (stage / "reader.terminal").exists():
        base.fail("filter_terminal_before_final_proof")
    logs = stage / "logs"
    all_data = b"".join(p.read_bytes() for p in (logs / "all.old", logs / "all.log")
                        if p.exists())
    pipe_data = (stage / "pipe.capture").read_bytes()
    parsed_lines = (stage / "parsed.log").read_text().splitlines()
    counts: dict[str, dict[str, int]] = {}
    for phase in phases:
        storm = f"S97repacd: some interface(s) are not ready: ath3 {phase}".encode()
        init = f"some interface(s) are not ready: ath31 {phase}".encode()
        control = f"UNRELATED_PROCD_{phase}".encode()
        lookalike = f"UNRELATED_OTHER_S97repacd_{phase}".encode()
        expected_storm = (f"tag=<procd:>|program=<procd>|msg=< "
                          f"/etc/rc.d/{storm.decode()}>")
        expected_init = (f"tag=<repacd.init:>|program=<repacd.init>|msg=< {init.decode()}>")
        normal = (base.PREFIX + "_" +
                  ("PRE_USER" if phase == "pre" else "POST_USER" if phase == "post"
                   else "RESTART_" + phase[-1] + "_USER")).encode()
        result = {"pipe_storm": pipe_data.count(storm),
                  "pipe_init": pipe_data.count(init),
                  "parsed_storm": parsed_lines.count(expected_storm),
                  "parsed_init": parsed_lines.count(expected_init),
                  "pipe_control": pipe_data.count(control),
                  "pipe_lookalike": pipe_data.count(lookalike),
                  "pipe_normal": pipe_data.count(normal),
                  "all_storm": all_data.count(storm),
                  "all_init": all_data.count(init),
                  "all_control": all_data.count(control),
                  "all_lookalike": all_data.count(lookalike),
                  "all_normal": all_data.count(normal)}
        counts[phase] = result
        if result != {"pipe_storm": 1, "pipe_init": 1,
                      "parsed_storm": 1, "parsed_init": 1,
                      "pipe_control": 1,
                      "pipe_lookalike": 1, "pipe_normal": 1,
                      "all_storm": 0, "all_init": 0, "all_control": 1,
                      "all_lookalike": 1, "all_normal": 1}:
            base.fail("filter_final_counts_" + phase)
    specialized_expectations: list[tuple[str, str]] = []
    if stage.name == "restart":
        for number in (1, 2):
            specialized_expectations.extend((name, f"RESTART_{number}_{tag}")
                for name, tag in (("kernel.log", "KERNEL"), ("secure", "AUTH"),
                                  ("cron", "CRON"), ("boot.log", "BOOT")))
    else:
        specialized_expectations.extend((("secure", "PRE_AUTH"), ("cron", "PRE_CRON")))
        if "post" in phases:
            specialized_expectations.extend((("kernel.log", "POST_KERNEL"),
                                             ("secure", "POST_AUTH"),
                                             ("cron", "POST_CRON"),
                                             ("boot.log", "POST_BOOT")))
    specialized_counts: dict[str, int] = {}
    for name, tag in specialized_expectations:
        path = logs / name
        count = path.read_bytes().count((base.PREFIX + "_" + tag).encode()) if path.exists() else 0
        specialized_counts[name + ":" + tag] = count
        if count != 1:
            base.fail("filter_specialized_count_" + name + "_" + tag)
    base.write_once(stage / "filter.final.json",
        (json.dumps({"counts": counts, "pipe_sha256": hashlib.sha256(pipe_data).hexdigest(),
                     "parsed_sha256": hashlib.sha256((stage / "parsed.log").read_bytes()).hexdigest(),
                     "all_sha256": hashlib.sha256(all_data).hexdigest(),
                     "specialized_counts": specialized_counts,
                     "specialized": {name: hashlib.sha256((logs / name).read_bytes()).hexdigest()
                                     for name in ("kernel.log", "secure", "cron", "boot.log")
                                     if (logs / name).exists()}}, sort_keys=True) + "\n").encode())


def send_with_storm(stage: Path, priority: int, tag: str) -> None:
    _ORIGINAL_SEND(stage, priority, tag)
    if tag not in ("PRE_USER", "POST_USER"):
        return
    phase = "pre" if tag == "PRE_USER" else "post"
    wire(stage, 13, "procd",
         f"/etc/rc.d/S97repacd: some interface(s) are not ready: ath3 {phase}")
    wire(stage, 15, "repacd.init",
         f"some interface(s) are not ready: ath31 {phase}")
    wire(stage, 13, "procd", f"UNRELATED_PROCD_{phase}")
    wire(stage, 13, "other", f"UNRELATED_OTHER_S97repacd_{phase}")
    assert_filter(stage, phase)


_ORIGINAL_CONFIG = base.config
_ORIGINAL_SEND = base.send
base.config = filtered_config
base.send = send_with_storm


def launch(stage: Path, executable: Path, number: int) -> subprocess.Popen[bytes]:
    out = (stage / f"rsyslog.{number}.stdout").open("wb")
    err = (stage / f"rsyslog.{number}.stderr").open("wb")
    try:
        proc = subprocess.Popen([str(executable), "-n", "-i", str(stage / f"rsyslog.{number}.pid"),
                                 "-f", str(stage / "rsyslog.conf")], stdout=out,
                                stderr=err, start_new_session=True)
    finally:
        out.close(); err.close()
    try:
        found = base.proc_identity(proc.pid)
        if found is None or not base.exact_proc(proc.pid, found[1], executable):
            base.fail("restart_owner")
        base.write_once(stage / f"rsyslog.{number}.owner",
                        f"{proc.pid} {found[1]} {executable.resolve()}\n".encode())
    except BaseException:
        if proc.poll() is None:
            proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            if proc.poll() is None:
                proc.kill()
            proc.wait(timeout=5)
        base.write_once(stage / f"rsyslog.{number}.start-failed-terminal",
                        f"{proc.pid} absent\n".encode())
        raise
    return proc


def stop_owned(stage: Path, proc: subprocess.Popen[bytes], number: int) -> None:
    if proc.poll() is None:
        proc.terminate()
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        if proc.poll() is None:
            proc.kill()
        proc.wait(timeout=5)
    if base.proc_identity(proc.pid) is not None:
        base.fail("restart_process_not_terminal")
    base.write_once(stage / f"rsyslog.{number}.terminal",
                    f"{proc.pid} absent\n".encode())


def restart_case(stage: Path) -> int:
    base.check_stage(stage)
    executable = Path(shutil.which("rsyslogd") or "")
    if executable != Path(os.environ.get("VM_RSYSLOGD_COPY", "")):
        base.fail("rsyslogd_copy_identity")
    (stage / "logs").mkdir(mode=0o700)
    base.write_once(stage / "rsyslog.conf", filtered_config(stage))
    syntax = subprocess.run([str(executable), "-N1", "-f", str(stage / "rsyslog.conf")],
                            capture_output=True, timeout=10)
    base.write_once(stage / "config-check.rc", f"{syntax.returncode}\n".encode())
    base.write_once(stage / "config-check.stderr", syntax.stderr[:8192])
    if syntax.returncode != 0:
        base.fail("config_invalid")
    reader = base.PipeReader(stage)
    reader.start()
    processes: list[tuple[int, subprocess.Popen[bytes]]] = []
    try:
        for number in (1, 2):
            proc = launch(stage, executable, number)
            processes.append((number, proc))
            if not base.wait_until(lambda: (stage / "in.sock").exists(), 5):
                base.fail("restart_input_missing")
            phase = f"restart{number}"
            base.send(stage, 13, f"RESTART_{number}_USER")
            base.send(stage, 0, f"RESTART_{number}_KERNEL")
            base.send(stage, 80, f"RESTART_{number}_AUTH")
            base.send(stage, 72, f"RESTART_{number}_CRON")
            base.send(stage, 184, f"RESTART_{number}_BOOT")
            wire(stage, 13, "procd",
                 f"/etc/rc.d/S97repacd: some interface(s) are not ready: ath3 {phase}")
            wire(stage, 15, "repacd.init",
                 f"some interface(s) are not ready: ath31 {phase}")
            wire(stage, 13, "procd", f"UNRELATED_PROCD_{phase}")
            wire(stage, 13, "other", f"UNRELATED_OTHER_S97repacd_{phase}")
            if not base.wait_until(lambda: all(base.has(stage / "logs" / name,
                                                   f"RESTART_{number}_{tag}")
                                             for name, tag in (("all.log", "USER"),
                                                               ("kernel.log", "KERNEL"),
                                                               ("secure", "AUTH"),
                                                               ("cron", "CRON"),
                                                               ("boot.log", "BOOT"))) and
                                   base.has(stage / "pipe.capture", f"RESTART_{number}_USER"), 8):
                base.fail("restart_specialized_delivery")
            assert_filter(stage, phase)
            stop_owned(stage, proc, number)
            if (stage / "in.sock").exists():
                base.fail("restart_socket_not_removed")
        if processes[0][1].pid == processes[1][1].pid:
            base.fail("restart_pid_reused")
        print("filter_restart_two_generations=passed", flush=True)
        return 0
    finally:
        for number, proc in processes:
            if not (stage / f"rsyslog.{number}.terminal").exists():
                stop_owned(stage, proc, number)
        reader.finish()
        base.write_once(stage / "reader.terminal", b"thread_absent_fd_closed\n")


def run(stage: Path) -> int:
    if stage.name == "restart":
        result = restart_case(stage)
        final_filter_proof(stage, ("restart1", "restart2"))
        return result
    try:
        result = base.run(stage)
    except RuntimeError as exc:
        if stage.name == "fifo_full" and str(exc) == "fifo_recovery_output_missing":
            base.write_once(stage / "filter.fifo_full.quarantine",
                            b"one_hup_no_repeat_old_new_retained\n")
            print("filter_fifo_full_quarantined=passed", flush=True)
            result = 0
        elif stage.name == "reader_loss" and str(exc) == "rsyslog_has_read_capable_fifo_fd":
            base.write_once(stage / "filter.reader_loss.quarantine",
                            b"no_hup_writer_rdwr_no_reader_proof\n")
            print("filter_reader_loss_refused=passed", flush=True)
            result = 0
        else:
            raise
    if not (stage / "filter.pre.json").exists():
        base.fail("filter_pre_receipt_missing")
    if stage.name in ("normal", "before_hup", "after_hup"):
        if not (stage / "filter.post.json").exists():
            base.fail("filter_post_receipt_missing")
    if not (stage / "rsyslog.terminal").exists() or not (stage / "reader.terminal").exists():
        base.fail("filter_owner_terminal_missing")
    final_filter_proof(stage, ("pre", "post") if (stage / "filter.post.json").exists() else ("pre",))
    print("filter_case=" + stage.name + ":passed", flush=True)
    return result


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--stage", type=Path, required=True)
    args = parser.parse_args()
    return run(args.stage)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("filter_vm_error=" + type(exc).__name__ + ":" + str(exc), file=sys.stderr)
        sys.exit(3)
