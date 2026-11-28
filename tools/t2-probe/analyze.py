#!/usr/bin/env python3
"""Summarize a t2-probe JSON trace and optional UTC fault event markers."""

import argparse
import json
import re
from datetime import datetime
from pathlib import Path


def timestamp(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def milliseconds(delta):
    return round(delta.total_seconds() * 1000, 3)


def link_classification(events):
    # AP ENABLED state and interface UP do not prove two associated MLO links.
    links = events.get("baseline_associated_links")
    if links is None:
        return "unknown"
    return "two_link" if links >= 2 else "not_two_link"


def analyze_restarts(path, restart_log):
    """Align same-router restart markers and traffic using boot uptime."""
    data = json.loads(Path(path).read_text())
    if data.get("timing_valid") is False:
        raise ValueError("probe scheduler missed a deadline; trace is invalid")
    samples = data["samples"]
    boot_id = data.get("boot_id")
    if not boot_id or not samples or any("sent_uptime_ms" not in s for s in samples):
        raise ValueError("probe lacks monotonic uptime fields")
    sent = [s["sent_uptime_ms"] for s in samples]
    if any(b <= a for a, b in zip(sent, sent[1:])):
        raise ValueError("probe uptime does not increase")
    lines = Path(restart_log).read_text().splitlines()
    if any(line.startswith("FAIL ") for line in lines):
        raise ValueError("restart log contains a failed trial")
    fields = {}
    starts, ready = {}, {}
    for line in lines:
        words = line.split()
        if not words:
            continue
        values = dict(word.split("=", 1) for word in words if "=" in word)
        if len(words) == 1:
            fields.update(values)
        if words[0].startswith("trial="):
            starts[int(values["trial"])] = float(values["restart_uptime_ms"])
        elif words[0] == "PASS":
            ready[int(values["trial"])] = float(values["ready_uptime_ms"])
    if fields.get("router_boot_id") != boot_id:
        raise ValueError("probe and restart markers are from different boots")
    count = int(fields.get("trials", "0"))
    if count < 1 or set(starts) != set(range(1, count + 1)) or set(ready) != set(starts):
        raise ValueError("restart log lacks a complete numbered trial set")
    if "finished_at" not in fields:
        raise ValueError("restart log lacks completion marker")
    trials = []
    for n in range(1, count + 1):
        start, end = starts[n], ready[n]
        if end < start or not sent[0] < start or not sent[-1] > end:
            raise ValueError(f"trial {n} is not covered by the probe")
        window = [s for s in samples if start <= s["sent_uptime_ms"] <= end]
        if not window:
            raise ValueError(f"trial {n} has no traffic samples")
        lost = sum("reply_uptime_ms" not in s for s in window)
        trials.append({
            "trial": n, "restart_uptime_ms": start, "ready_uptime_ms": end,
            "ready_after_restart_ms": end - start,
            "probe_sends_during_restart": len(window), "lost_during_restart": lost,
        })
    return {
        "probe": str(path), "restart_log": str(restart_log),
        "timebase": "same-router boot uptime", "boot_id": boot_id,
        "uptime_anchor_error_ms": data.get("uptime_anchor_error_ms"),
        "trials": trials,
        "total_probe_sent": len(samples),
        "total_probe_lost": sum("reply_uptime_ms" not in s for s in samples),
    }


def analyze_probe(path, events):
    data = json.loads(Path(path).read_text())
    if data.get("timing_valid") is False:
        raise ValueError("probe scheduler missed a deadline; trace is invalid")
    samples = data["samples"]
    interval = data["interval_ms"]
    if not samples:
        raise ValueError("probe has no samples")
    if any(s["sequence"] != i + 1 for i, s in enumerate(samples)):
        raise ValueError("probe sequences are not contiguous from 1")
    runs = []
    run_start = None
    for i, sample in enumerate(samples):
        if "reply_at" not in sample:
            if run_start is None:
                run_start = i
        elif run_start is not None:
            runs.append((run_start, i - 1))
            run_start = None
    if run_start is not None:
        runs.append((run_start, len(samples) - 1))
    longest = max(runs, key=lambda r: r[1] - r[0] + 1, default=None)
    lost = sum("reply_at" not in s for s in samples)
    resumed = None if longest is None else next((i for i in range(longest[1] + 1, len(samples)) if "reply_at" in samples[i]), None)
    result = {
        "probe": str(path),
        "target": data["target"],
        "interval_ms": interval,
        "sent": len(samples),
        "received": len(samples) - lost,
        "lost": lost,
        "loss_percent": round(100 * lost / len(samples), 3),
        "longest_no_reply_run": 0 if longest is None else longest[1] - longest[0] + 1,
        "longest_no_reply_ms_estimate": 0 if longest is None else round((longest[1] - longest[0] + 1) * interval, 3),
        "longest_no_reply_start_seq": None if longest is None else longest[0] + 1,
        "longest_no_reply_end_seq": None if longest is None else longest[1] + 1,
        "first_reply_after_longest_run_seq": None if resumed is None else resumed + 1,
        "recovery_from_first_missing_ms": None if resumed is None else milliseconds(timestamp(samples[resumed]["reply_at"]) - timestamp(samples[longest[0]]["sent_at"])),
        "baseline_link_classification": link_classification(events),
        "fault": None,
    }
    if "fault_start_at" in events:
        start = timestamp(events["fault_start_at"])
        end = timestamp(events["fault_end_at"]) if events.get("fault_end_at") else None
        first_after = next((i for i, s in enumerate(samples) if timestamp(s["sent_at"]) >= start), None)
        in_window = first_after is not None and timestamp(samples[-1]["sent_at"]) >= start
        first_missing = next((i for i in range(first_after, len(samples)) if "reply_at" not in samples[i]), None) if in_window else None
        first_recovered = next((i for i in range(first_missing + 1, len(samples)) if "reply_at" in samples[i]), None) if first_missing is not None else None
        result["fault"] = {
            "start_at": events["fault_start_at"],
            "end_at": events.get("fault_end_at"),
            "covered_by_probe": in_window,
            "first_missing_seq_after_fault": None if first_missing is None else first_missing + 1,
            "first_recovered_seq": None if first_recovered is None else first_recovered + 1,
            "recovery_from_first_missing_ms": None if first_recovered is None else milliseconds(timestamp(samples[first_recovered]["reply_at"]) - timestamp(samples[first_missing]["sent_at"])),
            "recovery_from_fault_start_ms": None if first_recovered is None else milliseconds(timestamp(samples[first_recovered]["reply_at"]) - start),
            "recovered_while_fault_active": None if first_recovered is None or end is None else timestamp(samples[first_recovered]["reply_at"]) < end,
        }
    return result


def analyze_legacy(path):
    text = Path(path).read_text()
    count = re.search(r"ping_count=(\d+)", text)
    if not count:
        raise ValueError("legacy log lacks ping_count")
    sent = int(count.group(1))
    replies = {int(n) for n in re.findall(r"\bseq=(\d+)\b", text)}
    if any(n < 0 or n >= sent for n in replies):
        raise ValueError("legacy reply sequence outside ping_count")
    runs = []
    start = None
    for n in range(sent):
        if n not in replies:
            if start is None:
                start = n
        elif start is not None:
            runs.append((start, n - 1))
            start = None
    if start is not None:
        runs.append((start, sent - 1))
    longest = max(runs, key=lambda r: r[1] - r[0] + 1, default=None)
    return {
        "legacy_log": str(path), "interval_ms": 1000, "sent": sent,
        "received": len(replies), "lost": sent - len(replies),
        "loss_percent": round(100 * (sent - len(replies)) / sent, 3),
        "longest_no_reply_run": 0 if longest is None else longest[1] - longest[0] + 1,
        "longest_no_reply_ms_estimate": 0 if longest is None else (longest[1] - longest[0] + 1) * 1000,
        "longest_no_reply_start_seq": None if longest is None else longest[0],
        "longest_no_reply_end_seq": None if longest is None else longest[1],
        "first_reply_after_gap_seq": None if longest is None or longest[1] + 1 not in replies else longest[1] + 1,
        "baseline_link_classification": "unknown",
        "recovery_from_fault_start_ms": None,
        "recovery_note": "No synchronized ping-start timestamp; uptime fault markers cannot give an exact recovery time.",
    }


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("traces", nargs="+", help="t2-probe JSON or legacy fault .txt logs")
    p.add_argument("--events", help="JSON with UTC fault_start_at, optional fault_end_at and baseline_associated_links")
    p.add_argument("--restart-log", help="same-router restart log with boot ID and monotonic uptime markers")
    args = p.parse_args()
    if args.restart_log:
        if args.events or len(args.traces) != 1 or args.traces[0].endswith(".txt"):
            p.error("--restart-log requires exactly one JSON probe and no --events")
        print(json.dumps(analyze_restarts(args.traces[0], args.restart_log), indent=2))
        return
    events = json.loads(Path(args.events).read_text()) if args.events else {}
    results = [analyze_legacy(path) if path.endswith(".txt") else analyze_probe(path, events) for path in args.traces]
    print(json.dumps(results, indent=2))


if __name__ == "__main__":
    main()
