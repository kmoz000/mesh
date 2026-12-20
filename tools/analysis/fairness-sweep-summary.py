#!/usr/bin/env python3
"""Summarize saved T2 bidirectional iperf and phase-labeled probe JSON."""

import argparse
from datetime import datetime
import json
import math
from pathlib import Path
import re


RUNS = ("base1", "s70", "s60", "s80", "base2", "confirm", "confirm-unpaced")
PHASES = {"confirm": ("confirm_load_start", "confirm_load_end"),
          "confirm-unpaced": ("confirm_unpaced_start", "confirm_unpaced_end")}


def timestamp(text):
    return datetime.fromisoformat(text.replace("Z", "+00:00"))


def percentile(values, pct):
    ordered = sorted(values)
    return ordered[min(len(ordered) - 1, math.ceil(len(ordered) * pct / 100) - 1)]


def iperf(path):
    data = json.loads(path.read_text())
    if "error" in data or not data.get("end", {}).get("streams"):
        raise ValueError(f"invalid iperf result: {path}")
    by_direction = {}
    for outgoing, name in ((True, "relay_to_root_mbps"), (False, "root_to_relay_mbps")):
        streams = [s for s in data["end"]["streams"] if s["sender"]["sender"] is outgoing]
        if len(streams) != 4:
            raise ValueError(f"expected four {name} streams: {path}")
        by_direction[name] = round(sum(s["receiver"]["bits_per_second"] for s in streams) / 1e6, 3)
    by_direction["aggregate_mbps"] = round(sum(by_direction.values()), 3)
    by_direction["retransmits"] = sum(s["sender"].get("retransmits", 0) for s in data["end"]["streams"])
    return by_direction


def phases(path):
    found = {}
    for line in path.read_text().splitlines():
        match = re.fullmatch(r"phase=(\S+) utc=(\S+)", line)
        if match:
            found[match[1]] = timestamp(match[2])
    for start, end in PHASES.values():
        if start not in found or end not in found or found[start] >= found[end]:
            raise ValueError("missing or reversed phase marker")
    return found


def probes(path, marker):
    data = json.loads(path.read_text())
    if not data.get("timing_valid") or data.get("scheduler_misses") != 0 or data.get("late_replies") != 0:
        raise ValueError(f"invalid probe timing: {path}")
    if data["sent"] != data["transmitted"] or data["sent"] != data["received"] or data["sent"] != len(data["samples"]):
        raise ValueError(f"incomplete probe: {path}")
    result = {"sent": data["sent"], "received": data["received"], "boot_id": data["boot_id"]}
    for run, (start, end) in PHASES.items():
        samples = [s for s in data["samples"] if marker[start] <= timestamp(s["sent_at"]) < marker[end]]
        if len(samples) < 140 or any("rtt_ms" not in s for s in samples):
            raise ValueError(f"insufficient {run} probes: {path}")
        rtt = [s["rtt_ms"] for s in samples]
        result[run] = {"samples": len(samples), "p50_rtt_ms": round(percentile(rtt, 50), 3),
                       "p95_rtt_ms": round(percentile(rtt, 95), 3),
                       "p99_rtt_ms": round(percentile(rtt, 99), 3),
                       "max_rtt_ms": round(max(rtt), 3)}
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    args = parser.parse_args()
    root = args.directory
    mark = phases(root / "wmesh-fairness-confirm-phases.txt")
    output = {"one_way_mbps": {}, "runs": {}, "probes": {}}
    for name in ("up", "down"):
        data = json.loads((root / f"{name}-separate.json").read_text())
        output["one_way_mbps"][name] = round(data["end"]["sum_received"]["bits_per_second"] / 1e6, 3)
    for run in RUNS:
        output["runs"][run] = iperf(root / f"wmesh-fairness-{run}.json")
    for role in ("root", "relay"):
        output["probes"][role] = probes(root / f"{role}-confirm-probe.json", mark)
    print(json.dumps(output, indent=2))


if __name__ == "__main__":
    main()
