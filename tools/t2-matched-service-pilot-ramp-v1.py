#!/usr/bin/env python3
"""Append-only, source-only schedule for the 18-arm matched-service pilot.

Live admission and the device health-probe implementation are intentionally
absent. A separately reviewed coordinator must supply them before T2 use.
"""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import time
from typing import Callable


RATES = (5, 25, 50, 100, 150, 192)
ARMS = ("A", "B", "C")
WASHOUT_SECONDS = 20
IDLE_PROBES = 5
HOST_SHA = "f461ea8efa987f8b4c363ed49ee287dbb7d27e1edb4a61b2fe335da9ff204ecf"
LIVE_ADMISSION = False
TRIAL = re.compile(r"[0-9a-f]{32}\Z")


class RampError(RuntimeError):
    pass


def sha(raw: bytes) -> str:
    return hashlib.sha256(raw).hexdigest()


def read_json(path: Path) -> dict:
    if path.is_symlink() or not path.is_file() or path.stat().st_size > 1_048_576:
        raise RampError(f"receipt_missing_or_large:{path.name}")
    value = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(value, dict):
        raise RampError(f"receipt_shape:{path.name}")
    return value


def validate_arm(path: Path, arm: str, rate: int, used_trials: set[str]) -> dict:
    result = read_json(path / "result.json")
    if result != {"exit": 0, "outcome": "pilot_arm_feasibility_complete_no_comparison_claim",
                  "errors": []}:
        raise RampError("host_incomplete_or_health_alarm")
    events = path / "events.jsonl"
    if events.is_symlink() or not events.is_file() or events.stat().st_size > 1_048_576:
        raise RampError("events_missing_or_large")
    lines = events.read_text(encoding="utf-8").splitlines()
    if not lines:
        raise RampError("manifest_missing")
    manifest = json.loads(lines[0])
    trial = manifest.get("trial")
    if (manifest.get("kind"), manifest.get("arm"), manifest.get("rate")) != (
            "manifest", arm, rate) or not isinstance(trial, str) or not TRIAL.fullmatch(trial) or \
            trial in used_trials:
        raise RampError("manifest_or_namespace_replay")
    evidence = read_json(path / "arm-result.json")
    udp, rtt = evidence.get("udp"), evidence.get("rtt")
    if not isinstance(udp, dict) or not isinstance(rtt, dict):
        raise RampError("evidence_shape")
    sent, skipped, received = (udp.get(k) for k in ("sent", "skipped", "received"))
    if any(type(v) is not int for v in (sent, skipped, received)) or \
       sent <= 0 or skipped < 0 or received < 0 or received > sent:
        raise RampError("udp_count_shape")
    interval = 9_600_000 // rate
    epochs = 10_000_000_000 // interval
    if sent + skipped != epochs or sent * 100 < epochs * 95:
        raise RampError("sender_below_95_percent")
    if received * 100 < sent * 95:
        raise RampError("receiver_loss_over_5_percent")
    eligible = received * 1000 >= sent * 995
    if udp.get("comparison_delivery_eligible") is not eligible:
        raise RampError("delivery_flag_mismatch")
    p95 = rtt.get("p95_ns")
    if not isinstance(p95, dict) or set(p95) != {"idle", "load", "post"} or \
       any(type(p95[k]) is not int or p95[k] <= 0 for k in p95):
        raise RampError("rtt_p95_missing")
    used_trials.add(trial)
    return {"trial": trial, "sent": sent, "received": received,
            "delivery_995": eligible, "idle_p95_ns": p95["idle"],
            "load_p95_ns": p95["load"]}


class Ledger:
    def __init__(self, root: Path) -> None:
        if root.exists() or root.is_symlink():
            raise RampError("ramp_namespace_exists_no_replay")
        root.mkdir(mode=0o700)
        if root.stat().st_mode & 0o077:
            raise RampError("ramp_directory_mode")
        self.root = root
        fd = os.open(root / "ledger.jsonl",
                     os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_APPEND, 0o600)
        self.file = os.fdopen(fd, "w", encoding="utf-8")
        self.previous = "0" * 64
        self.append("created", rates=list(RATES), arms=list(ARMS),
                    washout_s=WASHOUT_SECONDS, idle_probes=IDLE_PROBES)

    def append(self, kind: str, **fields: object) -> None:
        record = {"kind": kind, "prev": self.previous, "utc_ns": time.time_ns(), **fields}
        raw = json.dumps(record, sort_keys=True, separators=(",", ":"))
        self.previous = sha(raw.encode())
        self.file.write(raw + "\n")
        self.file.flush()
        os.fsync(self.file.fileno())
        directory = os.open(self.root, os.O_RDONLY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)

    def close(self) -> None:
        self.file.close()


class Ramp:
    def __init__(self, root: Path, run_arm: Callable[[str, int, Path], int],
                 idle_probe: Callable[[], dict], *, clock: Callable[[], float] = time.monotonic,
                 sleep: Callable[[float], None] = time.sleep) -> None:
        self.ledger = Ledger(root)
        self.run_arm, self.idle_probe = run_arm, idle_probe
        self.clock, self.sleep = clock, sleep
        self.used_trials: set[str] = set()

    def washout(self, previous_end: float) -> None:
        deadline = previous_end + WASHOUT_SECONDS
        while self.clock() < deadline:
            self.sleep(min(1.0, deadline - self.clock()))
        self.ledger.append("washout_complete", elapsed_s=self.clock() - previous_end)
        for index in range(IDLE_PROBES):
            receipt = self.idle_probe()
            if not isinstance(receipt, dict) or receipt.get("healthy") is not True or \
               receipt.get("hosts") != {"root": True, "39": True, "wired51": True}:
                raise RampError("idle_management_probe_failed")
            self.ledger.append("idle_probe", index=index, receipt=receipt)
            if index + 1 < IDLE_PROBES:
                self.sleep(1.0)

    def run(self) -> int:
        previous_end: float | None = None
        completed: dict[int, dict[str, dict]] = {}
        try:
            for rate in RATES:
                completed[rate] = {}
                for arm in ARMS:
                    if previous_end is not None:
                        self.washout(previous_end)
                    token = secrets.token_hex(16)
                    arm_path = self.ledger.root / f"rate-{rate}-{arm}-{token}"
                    if arm_path.exists() or arm_path.is_symlink():
                        raise RampError("arm_namespace_collision")
                    self.ledger.append("arm_intent", rate=rate, arm=arm,
                                       namespace=arm_path.name)
                    rc = self.run_arm(arm, rate, arm_path)
                    previous_end = self.clock()
                    if rc != 0:
                        raise RampError(f"arm_host_exit:{rc}")
                    evidence = validate_arm(arm_path, arm, rate, self.used_trials)
                    completed[rate][arm] = evidence
                    self.ledger.append("arm_complete", rate=rate, arm=arm,
                                       namespace=arm_path.name, evidence=evidence)
            qualified = [rate for rate in RATES if
                         all(completed[rate][arm]["delivery_995"] for arm in ARMS) and
                         any(completed[rate][arm]["load_p95_ns"] * 4 >=
                             completed[rate][arm]["idle_p95_ns"] * 5
                             for arm in ("A", "B"))]
            self.ledger.append("pilot_complete", arms=18,
                               selected_rate_mbps=max(qualified) if qualified else None,
                               comparison_claim=False)
            return 0
        except Exception as exc:
            self.ledger.append("pilot_aborted", reason=f"{type(exc).__name__}:{exc}")
            return 2
        finally:
            self.ledger.close()


def main() -> int:
    # Even with correct source pins, this module cannot perform a live run.
    # A later version needs reviewed direct health probes and host lifecycle.
    if not LIVE_ADMISSION:
        print("source-only pilot ramp: live admission disabled", file=sys.stderr)
        return 2
    raise RampError("no_live_runner_implemented")


if __name__ == "__main__":
    raise SystemExit(main())
