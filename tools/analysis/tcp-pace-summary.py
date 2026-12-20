#!/usr/bin/env python3
"""Summarize one T2 TCP pacing sweep from saved iperf3 and ICMP JSON."""

import json
import pathlib
import statistics
from datetime import datetime, timezone


BASE = pathlib.Path(__file__).resolve().parents[2] / "raw/tcp-pace-20261129"
NAMES = ("unpaced1", "pace100M", "pace150M", "pace200M", "unpaced2")


def percentile(values, fraction):
    values = sorted(values)
    return values[min(len(values) - 1, int(fraction * len(values)))]


probes = {
    side: json.loads((BASE / side / f"tcp-pace-{side}-probe.json").read_text())
    for side in ("root", "relay")
}
for side, probe in probes.items():
    print(
        f"{side} probe: {probe['received']}/{probe['transmitted']} replies, "
        f"timing_valid={probe['timing_valid']}, "
        f"scheduler_misses={probe['scheduler_misses']}, "
        f"late_replies={probe['late_replies']}"
    )

print("name,relay_to_root_mbps,root_to_relay_mbps,retransmits,relay_cpu_pct,root_cpu_pct,root_probe_p99_ms,relay_probe_p99_ms")
for name in NAMES:
    test = json.loads((BASE / "relay" / f"tcp-pace-{name}.json").read_text())
    streams = test["end"]["streams"]
    forward = sum(s["receiver"]["bits_per_second"] for s in streams if s["sender"]["sender"])
    reverse = sum(s["receiver"]["bits_per_second"] for s in streams if not s["sender"]["sender"])
    retrans = sum(s["sender"].get("retransmits", 0) for s in streams)
    start = test["start"]["timestamp"]["timesecs"]
    duration = test["start"]["test_start"]["duration"]
    p99 = []
    for probe in probes.values():
        rtts = [
            sample["rtt_ms"]
            for sample in probe["samples"]
            if start <= datetime.fromisoformat(sample["sent_at"].replace("Z", "+00:00")).timestamp() < start + duration
            and sample.get("rtt_ms") is not None
        ]
        p99.append(percentile(rtts, 0.99) if rtts else float("nan"))
    cpu = test["end"]["cpu_utilization_percent"]
    print(
        f"{name},{forward/1e6:.1f},{reverse/1e6:.1f},{retrans},"
        f"{cpu['host_total']:.1f},{cpu['remote_total']:.1f},{p99[0]:.2f},{p99[1]:.2f}"
    )
