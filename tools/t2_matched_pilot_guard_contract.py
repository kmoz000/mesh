"""Offline admission checks for the matched service pilot and procd guard.

This module never opens a device connection. The pilot remains disabled until a
separate, reviewed wiring change supplies checked device snapshots.
"""

from dataclasses import dataclass
import re
from typing import Mapping

LIVE_ADMISSION = False
BOOT = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\Z")
NONCE = re.compile(r"[0-9a-f]{32}\Z")
DECIMAL = re.compile(r"[1-9][0-9]*\Z")
ROLES = ("root", "relay")
HEALTH = ("root", "39", "wired51")


class AdmissionError(ValueError):
    pass


@dataclass(frozen=True)
class Owner:
    boot: str
    nonce: str
    pid: int
    start: int


def owner_receipt(raw: str, *, boot: str, nonce: str) -> Owner:
    if not re.fullmatch(r"[^\s]+ [^\s]+ [1-9][0-9]* [1-9][0-9]*\n", raw):
        raise AdmissionError("owner_raw")
    fields = raw[:-1].split(" ")
    if len(fields) != 4 or not BOOT.fullmatch(fields[0]) or not NONCE.fullmatch(fields[1]):
        raise AdmissionError("owner_shape")
    if fields[:2] != [boot, nonce] or not all(DECIMAL.fullmatch(x) for x in fields[2:]):
        raise AdmissionError("owner_identity")
    return Owner(fields[0], fields[1], int(fields[2]), int(fields[3]))


def active_guard(*, boot: str, nonce: str, initial: str, ready: str,
                 role: str, service_pid: int, service_command: tuple[str, ...],
                 observed_pid: int, observed_start: int, observed_state: str,
                 watcher_history: tuple[str, ...],
                 procd_generations: tuple[str, ...],
                 exact_exits: Mapping[tuple[int, int], bool]) -> Owner:
    """Bind procd's exact watcher to its receipt and a checked /proc read."""
    first = owner_receipt(initial, boot=boot, nonce=nonce)
    current = owner_receipt(ready, boot=boot, nonce=nonce)
    if (not watcher_history or watcher_history[0] != initial or
            watcher_history[-1] != ready or watcher_history != procd_generations or
            len(set(watcher_history)) != len(watcher_history)):
        raise AdmissionError("active_generation_archive")
    if role not in ROLES:
        raise AdmissionError("role")
    expected = ("/bin/sh", f"/tmp/wmesh-matched-service-v1-{role}-{nonce}/guard.sh",
                "watch", role, nonce)
    if service_command != expected or service_pid != current.pid:
        raise AdmissionError("procd_owner")
    if ((observed_pid, observed_start) != (current.pid, current.start) or
            observed_state not in ("R", "S", "D", "I")):
        raise AdmissionError("watcher_proc")
    for raw in watcher_history[:-1]:
        prior = owner_receipt(raw, boot=boot, nonce=nonce)
        if prior.pid == current.pid and prior.start != current.start:
            raise AdmissionError("watcher_pid_reuse")
        if exact_exits.get((prior.pid, prior.start)) is not True:
            raise AdmissionError("prior_watcher_not_exited")
    return current


def terminal_guard(*, boot: str, nonce: str, receipts: Mapping[str, str],
                   role: str, arm: str, watcher_history: tuple[str, ...],
                   procd_generations: tuple[str, ...],
                   service_absent: bool, exact_exits: Mapping[tuple[int, int], bool],
                   stopped: bool, disarmed: bool, quarantine: bool, active: bool) -> None:
    """Require all recorded watcher generations and child PIDs to have exited."""
    if role == "root" and arm in ("A", "B", "C"):
        expected_children = ("0", "rtt")
    elif role == "relay" and arm in ("A", "B", "C"):
        expected_children = {"A": ("6",), "B": ("5",), "C": ("6", "5")}[arm]
    else:
        raise AdmissionError("role_arm")
    required = ("watch.initial", "watch.ready", "watch.pre-stop", "watch.post-stop") + tuple(
        f"child.{band}.owner" for band in expected_children)
    if not service_absent or not stopped or not disarmed or quarantine or active:
        raise AdmissionError("terminal_state")
    for name in required:
        if name not in receipts:
            raise AdmissionError("missing_receipt:" + name)
    if set(receipts) != set(required):
        raise AdmissionError("receipt_set")
    if (not watcher_history or watcher_history[0] != receipts["watch.initial"] or
            watcher_history[-1] != receipts["watch.post-stop"]):
        raise AdmissionError("watcher_history")
    if watcher_history != procd_generations or len(set(watcher_history)) != len(watcher_history):
        raise AdmissionError("procd_generation_archive")
    for raw in watcher_history:
        owner = owner_receipt(raw, boot=boot, nonce=nonce)
        if exact_exits.get((owner.pid, owner.start)) is not True:
            raise AdmissionError("historical_watcher_not_exited")
    for name, raw in receipts.items():
        if not (name in required or re.fullmatch(r"child\.(?:0|5|6|rtt)\.owner", name)):
            raise AdmissionError("unexpected_receipt")
        owner = owner_receipt(raw, boot=boot, nonce=nonce)
        if exact_exits.get((owner.pid, owner.start)) is not True:
            raise AdmissionError("process_not_proven_exited:" + name)


def three_health_callbacks(samples: Mapping[str, Mapping[str, object]], *, now_mono_ns: int) -> None:
    """Check the three existing monitor callbacks at each lifecycle boundary."""
    if set(samples) != set(HEALTH):
        raise AdmissionError("health_set")
    for host in HEALTH:
        item = samples[host]
        stamp = item.get("mono_ns")
        if (type(stamp) is not int or stamp > now_mono_ns or
                now_mono_ns - stamp > 7_000_000_000 or
                item.get("good_streak", 0) < 2 or
                item.get("latched_bad") is not False or
                item.get("alive") is not True):
            raise AdmissionError("health:" + host)


def artifact_and_cpu(*, expected_sha: str, observed_sha: str,
                     expected_boot: str, observed_boot: str, pid: int, start: int,
                     sample_pid_before: int, sample_start_before: int,
                     sample_pid_after: int, sample_start_after: int,
                     elf_machine: str, elf_interpreter: bool, executable: bool,
                     runtime_exit: int, begin_mono_ns: int, end_mono_ns: int,
                     cpu_ticks_before: int, cpu_ticks_after: int, ticks_per_second: int,
                     output_bytes: int, output_cap: int) -> None:
    """Gate read-only T2 ABI smoke and per-process resource receipts.

    Caller must obtain these from an independently bounded no-load smoke. The
    policy is deliberately conservative until hardware measurements are reviewed.
    """
    if not re.fullmatch(r"[0-9a-f]{64}", expected_sha) or observed_sha != expected_sha:
        raise AdmissionError("binary_sha")
    if (not BOOT.fullmatch(expected_boot) or observed_boot != expected_boot or
            type(pid) is not int or pid <= 0 or type(start) is not int or start <= 0 or
            (sample_pid_before, sample_start_before) != (pid, start) or
            (sample_pid_after, sample_start_after) != (pid, start)):
        raise AdmissionError("runtime_identity")
    if elf_machine != "AArch64" or elf_interpreter or not executable or runtime_exit != 0:
        raise AdmissionError("abi")
    if (not all(type(x) is int for x in (begin_mono_ns, end_mono_ns,
                                         cpu_ticks_before, cpu_ticks_after, ticks_per_second)) or
            begin_mono_ns <= 0 or end_mono_ns <= begin_mono_ns or
            cpu_ticks_before < 0 or cpu_ticks_after < cpu_ticks_before or ticks_per_second <= 0):
        raise AdmissionError("runtime_sample")
    elapsed_ns = end_mono_ns - begin_mono_ns
    cpu_ticks = cpu_ticks_after - cpu_ticks_before
    if (elapsed_ns > 5_000_000_000 or cpu_ticks * 1000 > 250 * ticks_per_second or
            not 0 <= output_bytes <= output_cap <= 131072):
        raise AdmissionError("resource_budget")
