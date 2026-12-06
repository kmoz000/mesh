#!/usr/bin/env python3
"""Disposable-only parser property receipt for captured-shape rsyslog input."""
from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys

import t2_relay51_rsyslog_fullconfig_vm as base


def send(stage: Path, raw: bytes) -> None:
    with socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM) as sock:
        if sock.sendto(raw, str(stage / "in.sock")) != len(raw):
            base.fail("parser_short_send")


def run(stage: Path) -> int:
    base.check_stage(stage)
    executable = Path(shutil.which("rsyslogd") or "")
    if executable != Path(os.environ.get("VM_RSYSLOGD_COPY", "")):
        base.fail("parser_executable")
    cfg = stage / "rsyslog.conf"
    content = (
        f'global(workDirectory="{stage}")\n'
        'module(load="imuxsock" SysSock.Use="off")\n'
        f'input(type="imuxsock" Socket="{stage / "in.sock"}")\n'
        'template(name="Parsed" type="string" '
        'string="tag=<%syslogtag%>|program=<%programname%>|msg=<%msg%>\\n")\n'
        f'*.* action(type="omfile" file="{stage / "parsed.log"}" template="Parsed")\n')
    base.write_once(cfg, content.encode())
    check = subprocess.run([str(executable), "-N1", "-f", str(cfg)],
                           capture_output=True, timeout=10)
    base.write_once(stage / "config-check.rc", f"{check.returncode}\n".encode())
    base.write_once(stage / "config-check.stderr", check.stderr[:8192])
    if check.returncode != 0:
        base.fail("parser_config_invalid")
    out = (stage / "rsyslog.stdout").open("wb")
    err = (stage / "rsyslog.stderr").open("wb")
    try:
        proc = subprocess.Popen([str(executable), "-n", "-i", str(stage / "rsyslog.pid"),
                                 "-f", str(cfg)], stdout=out, stderr=err,
                                start_new_session=True)
    finally:
        out.close(); err.close()
    try:
        found = base.proc_identity(proc.pid)
        if found is None or not base.exact_proc(proc.pid, found[1], executable):
            base.fail("parser_owner")
        base.write_once(stage / "rsyslog.owner",
                        f"{proc.pid} {found[1]} {executable.resolve()}\n".encode())
        if not base.wait_until(lambda: (stage / "in.sock").exists(), 5):
            base.fail("parser_socket")
        inputs = (
            b"<13>Dec  6 04:00:00 vm procd: /etc/rc.d/S97repacd: PARSE_WITH_VM",
            b"<13>procd: /etc/rc.d/S97repacd: PARSE_NO_HEADER",
            b"<13>Dec  6 04:00:00 procd: /etc/rc.d/S97repacd: PARSE_NO_VM",
            b"<15>repacd.init: some interface(s) are not ready: PARSE_INIT",
        )
        for raw in inputs:
            send(stage, raw)
        parsed = stage / "parsed.log"
        markers = (b"PARSE_WITH_VM", b"PARSE_NO_HEADER", b"PARSE_NO_VM", b"PARSE_INIT")
        if not base.wait_until(lambda: parsed.exists() and
                               all(parsed.read_bytes().count(marker) == 1
                                   for marker in markers), 5):
            base.fail("parser_messages_missing")
    finally:
        if proc.poll() is None:
            proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            if proc.poll() is None:
                proc.kill()
            proc.wait(timeout=5)
        if base.proc_identity(proc.pid) is not None:
            base.fail("parser_not_terminal")
        base.write_once(stage / "rsyslog.terminal", f"{proc.pid} absent\n".encode())
    lines = (stage / "parsed.log").read_text().splitlines()
    markers_text = tuple(marker.decode() for marker in markers)
    matches = {marker: [line for line in lines if marker in line]
               for marker in markers_text}
    if any(len(rows) != 1 for rows in matches.values()):
        base.fail("parser_final_count")
    base.write_once(stage / "parsed.final.json",
                    (json.dumps(matches, sort_keys=True) + "\n").encode())
    print("parser_property_receipt=passed", flush=True)
    return 0


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--stage", type=Path, required=True)
    return run(parser.parse_args().stage)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("parse_vm_error=" + type(exc).__name__ + ":" + str(exc), file=sys.stderr)
        sys.exit(3)
