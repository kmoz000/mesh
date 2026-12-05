"""Strict reader for root-clock A/B/C ICMP RTT receipts.

Every scheduled probe has a row. Missing echoes are losses and never enter
latency percentiles as zeroes. The receipt itself carries no route proof.
"""

import csv
import math
import re
from io import StringIO

EPOCHS = 600
INTERVAL_NS = 50_000_000
MIN_SEND_GAP_NS = 47_500_000
IDLE_NS = 10_000_000_000
HEADER = [
    "index", "phase", "path", "planned_mono_ns", "sent_mono_ns",
    "reply_mono_ns", "rtt_ns", "status",
]
READY = re.compile(
    r"# ready=1 arm=([ABC]) epochs=600 rate_pps=20 payload_bytes=64 "
    r"ifindex=([1-9][0-9]*) load_start_mono_ns=([1-9][0-9]*)"
)
STATUSES = {"ok", "loss", "missed_epoch", "interrupted"}


def band(arm: str, index: int) -> int:
    return 6 if arm == "A" else 5 if arm == "B" else 5 if index & 1 else 6


def percentile(values: list[int], percent: float) -> int | None:
    if not values:
        return None
    ordered = sorted(values)
    return ordered[math.ceil(percent * len(ordered)) - 1]


def summarize(receipt: str, *, process_exit: int) -> dict:
    if not isinstance(process_exit, int) or isinstance(process_exit, bool):
        raise ValueError("process_exit_required")
    lines = receipt.splitlines()
    if len(lines) != EPOCHS + 2:
        raise ValueError("receipt_row_count")
    ready = READY.fullmatch(lines[0])
    if not ready:
        raise ValueError("ready_receipt")
    arm, ifindex, load_start = ready.groups()
    load_start = int(load_start)
    reader = csv.reader(StringIO("\n".join(lines[1:]) + "\n"))
    if next(reader) != HEADER:
        raise ValueError("csv_header")
    buckets = {
        phase: {"scheduled": 0, "replies": 0, "loss": 0,
                "rtt_ns": [], "band_5": 0, "band_6": 0}
        for phase in ("idle", "load", "post")
    }
    interrupted_rows = 0
    missed_rows = 0
    last_sent = -1
    for expected_index, cells in enumerate(reader):
        if len(cells) != len(HEADER):
            raise ValueError("csv_columns")
        index, phase, path, planned, sent, reply, rtt, status = cells
        if not all(re.fullmatch(r"-?[0-9]+", value)
                   for value in (index, path, planned, sent, reply, rtt)):
            raise ValueError("numeric_field")
        index, path, planned, sent, reply, rtt = map(
            int, (index, path, planned, sent, reply, rtt))
        expected_phase = ("idle", "load", "post")[expected_index // 200]
        expected_planned = load_start - IDLE_NS + expected_index * INTERVAL_NS
        if (index != expected_index or phase != expected_phase or
            path != band(arm, index) or planned != expected_planned or
            status not in STATUSES):
            raise ValueError("schedule_identity")
        if sent >= 0:
            if last_sent >= 0 and sent - last_sent < MIN_SEND_GAP_NS:
                raise ValueError("send_pacing")
            last_sent = sent
        if status == "ok":
            if (sent < planned or reply <= sent or reply - sent != rtt or
                rtt > 1_000_000_000):
                raise ValueError("rtt_identity")
            buckets[phase]["rtt_ns"].append(rtt)
            buckets[phase]["replies"] += 1
        elif status == "loss":
            if sent < planned or reply != -1 or rtt != -1:
                raise ValueError("loss_identity")
        elif status == "missed_epoch":
            if sent != -1 or reply != -1 or rtt != -1:
                raise ValueError("missed_identity")
            missed_rows += 1
        elif reply != -1 or rtt != -1:  # interrupted
            raise ValueError("interrupted_identity")
        elif status == "interrupted":
            interrupted_rows += 1
        bucket = buckets[phase]
        bucket["scheduled"] += 1
        bucket[f"band_{path}"] += 1
        bucket["loss"] += status != "ok"
    complete = process_exit == 0 and interrupted_rows == 0 and missed_rows == 0
    for bucket in buckets.values():
        values = bucket.pop("rtt_ns")
        bucket["p50_ns"] = percentile(values, 0.50)
        bucket["p95_ns"] = percentile(values, 0.95)
        bucket["p99_ns"] = percentile(values, 0.99)
        bucket["eligible_199_of_200"] = complete and bucket["replies"] >= 199
    return {"arm": arm, "ifindex": int(ifindex),
            "load_start_mono_ns": load_start, "process_exit": process_exit,
            "complete": complete, "interrupted_rows": interrupted_rows,
            "missed_epoch_rows": missed_rows, "phases": buckets}
