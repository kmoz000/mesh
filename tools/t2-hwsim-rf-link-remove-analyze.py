#!/usr/bin/env python3
"""Summarize bounded hwsim RF suppression probes with strict phase edges."""

import json
import re
import sys
from pathlib import Path


def markers(path: Path) -> dict[str, int]:
    result = {}
    for line in path.read_text().splitlines():
        match = re.match(r"([A-Z_]+) (\d+)", line)
        if match:
            result[match.group(1)] = int(match.group(2))
    return result


def summarize(directory: Path) -> None:
    data = json.loads((directory / "probe.json").read_text())
    marks = markers(directory / "markers.txt")
    start = data["started_uptime_ms"]
    end = start + data["sent"] * data["interval_ms"]
    drop_start = marks["RF_DROP_START"]
    drop_end = marks["RF_DROP_END"]
    phases = [("baseline", start, drop_start - 100)]
    if "LINK_REMOVE_REQUEST" in marks:
        command = marks["LINK_REMOVE_REQUEST"]
        phases += [
            ("suppressed_before_remove", drop_start + 100, command - 100),
            ("suppressed_after_remove", marks["SURVIVOR_BEACON_REFRESH"] + 100, drop_end - 100),
        ]
    else:
        phases.append(("suppressed", drop_start + 100, drop_end - 100))
    phases.append(("common_late", drop_start + 2100, drop_end - 100))
    phases.append(("restored", drop_end + 100, end))

    print(directory.name, f"total={data['received']}/{data['sent']}")
    for name, first, last in phases:
        samples = [s for s in data["samples"] if first <= s["sent_uptime_ms"] < last]
        replies = [
            s for s in samples
            if s.get("reply_uptime_ms") is not None and s["reply_uptime_ms"] < last
        ]
        rtts = sorted(s["rtt_ms"] for s in replies)
        p95 = f"{rtts[int(.95 * (len(rtts) - 1))]:.3f}" if rtts else "NA"
        print(f"  {name}: {len(replies)}/{len(samples)} replies, p95={p95} ms")


if __name__ == "__main__":
    for arg in sys.argv[1:]:
        summarize(Path(arg))
