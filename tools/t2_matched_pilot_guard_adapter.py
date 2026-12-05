"""Pure parser for the pilot host's checked ubus/proc guard snapshots.

The existing pilot host does not import this module. Live admission stays off.
"""

import json
import re
from dataclasses import dataclass
from typing import Mapping

from t2_matched_pilot_guard_contract import AdmissionError, Owner, active_guard, owner_receipt


@dataclass(frozen=True)
class ProcSnapshot:
    raw: str
    read_ok: bool
    pid_dir_absent: bool = False


def proc_state(raw: str, pid: int) -> tuple[str, int]:
    if raw.count("\n") != 1 or not raw.endswith("\n") or "\r" in raw:
        raise AdmissionError("proc_one_line")
    pivot = raw.rfind(")")
    if pivot < 0 or not raw.startswith(f"{pid} ("):
        raise AdmissionError("proc_shape")
    fields = raw[pivot + 2:].split()
    if (len(fields) < 20 or fields[0] not in ("R", "S", "D", "I", "T", "t", "Z", "X", "x") or
            any(not re.fullmatch(r"-?[0-9]+", x) for x in fields[1:])):
        raise AdmissionError("proc_state")
    if not fields[19].isdigit() or int(fields[19]) <= 0:
        raise AdmissionError("proc_start")
    return fields[0], int(fields[19])


def exact_exit(snapshot: ProcSnapshot, pid: int, start: int) -> bool:
    if snapshot.pid_dir_absent:
        if snapshot.raw != "absent\n" or snapshot.read_ok:
            raise AdmissionError("proc_absence_receipt")
        return True
    if snapshot.read_ok is not True:
        raise AdmissionError("proc_read_failed")
    state, actual = proc_state(snapshot.raw, pid)
    return actual != start or state in ("Z", "X", "x")


def bind_active_snapshot(*, boot: str, nonce: str, role: str,
                         initial: str, ready: str, service_json: str,
                         proc_snapshot: ProcSnapshot,
                         watcher_history: tuple[str, ...],
                         procd_generations: tuple[str, ...],
                         prior_proc: Mapping[tuple[int, int], ProcSnapshot]) -> Owner:
    service_name = f"wmesh-matched-service-v1-{role}-{nonce}-watch"
    try:
        listing = json.loads(service_json)
        if not isinstance(listing, dict) or set(listing) != {service_name}:
            raise AdmissionError("service_set")
        instances = listing[service_name]["instances"]
        if set(instances) != {"instance1"}:
            raise AdmissionError("instance_set")
        instance = instances["instance1"]
        if instance["running"] is not True or type(instance["pid"]) is not int:
            raise AdmissionError("instance_state")
        command = instance["command"]
        if not isinstance(command, list) or not all(isinstance(x, str) for x in command):
            raise AdmissionError("instance_command")
    except (KeyError, TypeError, ValueError) as exc:
        raise AdmissionError("service_json") from exc
    if proc_snapshot.read_ok is not True or proc_snapshot.pid_dir_absent:
        raise AdmissionError("active_proc_read")
    state, start = proc_state(proc_snapshot.raw, instance["pid"])
    expected_prior = {
        (owner_receipt(raw, boot=boot, nonce=nonce).pid,
         owner_receipt(raw, boot=boot, nonce=nonce).start)
        for raw in watcher_history[:-1]
    }
    if set(prior_proc) != expected_prior:
        raise AdmissionError("prior_proc_set")
    exits = {key: exact_exit(prior_proc[key], *key) for key in expected_prior}
    return active_guard(
        boot=boot, nonce=nonce, initial=initial, ready=ready, role=role,
        service_pid=instance["pid"], service_command=tuple(command),
        observed_pid=instance["pid"], observed_start=start, observed_state=state,
        watcher_history=watcher_history, procd_generations=procd_generations,
        exact_exits=exits,
    )
