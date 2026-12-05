"""Host-side checker for the disposable procd A→B→C raw archive."""

import argparse
import json
from pathlib import Path

from t2_matched_pilot_guard_contract import (
    AdmissionError, active_guard, owner_receipt, terminal_guard,
    three_health_callbacks,
)


def checked_proc(raw: str, pid: int) -> tuple[str, int]:
    pivot = raw.rfind(")")
    if pivot < 0 or not raw.startswith(f"{pid} ("):
        raise AdmissionError("proc_shape")
    fields = raw[pivot + 2:].split()
    if len(fields) < 20 or fields[0] not in ("R", "S", "D", "I", "T", "t", "Z", "X", "x"):
        raise AdmissionError("proc_state")
    if not fields[19].isdigit() or int(fields[19]) <= 0:
        raise AdmissionError("proc_start")
    return fields[0], int(fields[19])


def proves_exit(raw: str, pid: int, start: int) -> bool:
    if raw == "absent\n":
        return True
    state, current_start = checked_proc(raw, pid)
    return current_start != start or state in ("Z", "X", "x")


def check(directory: Path) -> None:
    first = (directory / "A.watch.ready").read_text()
    parts = first.rstrip("\n").split(" ")
    if len(parts) != 4:
        raise AdmissionError("first_receipt")
    boot, nonce = parts[:2]
    observed: list[str] = []
    history: list[str] = []
    exact_exits = {}
    for line in (directory / "exact-exits.txt").read_text().splitlines():
        pair = line.split(" ")
        if len(pair) != 2 or not all(x.isdigit() and int(x) > 0 for x in pair):
            raise AdmissionError("exit_archive")
        key = (int(pair[0]), int(pair[1]))
        if key in exact_exits:
            raise AdmissionError("duplicate_exit")
        exact_exits[key] = True
    for position, label in enumerate("ABC"):
        raw = (directory / f"{label}.watch.ready").read_text()
        owner = owner_receipt(raw, boot=boot, nonce=nonce)
        history.append(raw)
        service = json.loads((directory / f"{label}.service.json").read_text())
        instance = service[f"wmesh-matched-service-v1-relay-{nonce}-watch"]["instances"]["instance1"]
        if instance.get("running") is not True:
            raise AdmissionError("instance_not_running")
        state, start = checked_proc((directory / f"{label}.proc.stat").read_text(), instance["pid"])
        observed.append(f"{boot} {nonce} {instance['pid']} {start}\n")
        phase_exits: dict[tuple[int, int], bool] = {}
        if position:
            prior_lines = (directory / f"{label}.prior-exit").read_text().splitlines()
            if len(prior_lines) != position:
                raise AdmissionError("phase_exit_count")
            for prior_raw, prior_line in zip(observed[:-1], prior_lines):
                prior = owner_receipt(prior_raw, boot=boot, nonce=nonce)
                if prior_line != f"{prior.pid} {prior.start}":
                    raise AdmissionError("phase_exit_identity")
                if not proves_exit((directory / f"{label}.prior.{prior.pid}.stat").read_text(),
                                   prior.pid, prior.start):
                    raise AdmissionError("phase_prior_still_live")
                phase_exits[(prior.pid, prior.start)] = True
        active_guard(boot=boot, nonce=nonce,
                     initial=(directory / "watch.initial").read_text() if position else raw,
                     ready=raw, role="relay", service_pid=instance["pid"],
                     service_command=tuple(instance["command"]),
                     observed_pid=owner.pid, observed_start=start, observed_state=state,
                     watcher_history=tuple(history[:position + 1]),
                     procd_generations=tuple(observed[:position + 1]),
                     exact_exits=phase_exits)
    if tuple(observed) != tuple(history):
        raise AdmissionError("independent_generation_mismatch")
    if (directory / "procd-generations.txt").read_text().splitlines(keepends=True) != observed:
        raise AdmissionError("procd_log_mismatch")
    if (directory / "watcher-history.txt").read_text().splitlines(keepends=True) != history:
        raise AdmissionError("watcher_log_mismatch")
    receipts = {name: (directory / name).read_text() for name in
                ("watch.initial", "watch.ready", "watch.pre-stop", "watch.post-stop",
                 "child.6.owner")}
    if json.loads((directory / "terminal-service.json").read_text()) != {}:
        raise AdmissionError("terminal_service")
    for pid, start in exact_exits:
        if not proves_exit((directory / f"terminal.{pid}.stat").read_text(), pid, start):
            raise AdmissionError("terminal_proc_still_live")
    markers = (directory / "terminal-markers.txt").read_text()
    if markers != "active=absent\nquarantine=absent\nstopped=present\ndisarmed=present\n":
        raise AdmissionError("terminal_markers")
    stage = f"/tmp/wmesh-matched-service-v1-relay-{nonce} 0:700\n"
    if (directory / "terminal-stage.txt").read_text() != stage:
        raise AdmissionError("terminal_stage")
    stopped = (directory / "stopped").is_file() and "stopped=present\n" in markers
    disarmed = (directory / "disarmed").is_file() and "disarmed=present\n" in markers
    quarantine = "quarantine=absent\n" not in markers
    active = "active=absent\n" not in markers
    terminal_guard(boot=boot, nonce=nonce, receipts=receipts, role="relay", arm="A",
                   watcher_history=tuple(history), procd_generations=tuple(observed),
                   service_absent=True, exact_exits=exact_exits,
                   stopped=stopped, disarmed=disarmed,
                   quarantine=quarantine, active=active)
    try:
        terminal_guard(boot=boot, nonce=nonce, receipts=receipts, role="relay", arm="A",
                       watcher_history=(history[0], history[2]),
                       procd_generations=tuple(observed), service_absent=True,
                       exact_exits=exact_exits, stopped=stopped, disarmed=disarmed,
                       quarantine=quarantine, active=active)
    except AdmissionError:
        pass
    else:
        raise AdmissionError("missing_middle_generation_accepted")
    try:
        checked_proc("malformed proc stat", int(history[1].split()[2]))
    except AdmissionError:
        pass
    else:
        raise AdmissionError("malformed_proc_accepted")
    health = {host: {"mono_ns": 10_000_000_000, "good_streak": 2,
                     "latched_bad": False, "alive": True}
              for host in ("root", "39", "wired51")}
    three_health_callbacks(health, now_mono_ns=11_000_000_000)
    health["wired51"]["latched_bad"] = True
    try:
        three_health_callbacks(health, now_mono_ns=11_000_000_000)
    except AdmissionError:
        pass
    else:
        raise AdmissionError("cleanup_health_fault_accepted")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("archive_dir", type=Path)
    check(parser.parse_args().archive_dir)
    print("pilot_guard_vm_archive=passed")
