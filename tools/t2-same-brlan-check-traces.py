#!/usr/bin/env python3
"""Fail closed on malformed or lossy raw 100 ms same-br-lan client probes."""

import json
import sys
from pathlib import Path


def check(path: Path, source: str, target: str, duration_seconds: int) -> dict:
    data = json.loads(path.read_text())
    samples = data["samples"]
    expected = duration_seconds * 10
    if (data.get("source") != source or data.get("target") != target or
            data.get("interval_ms") != 100 or data.get("timing_valid") is not True or
            data.get("scheduler_misses") != 0 or not data.get("boot_id") or
            not expected - 1 <= len(samples) <= expected + 1 or
            data.get("sent") != len(samples) or
            data.get("transmitted") != len(samples) or data.get("received") != len(samples) or
            data.get("lost") != 0):
        raise ValueError(f"{path}: invalid timing, endpoints, count, or loss")
    for seq, sample in enumerate(samples, 1):
        if sample.get("sequence") != seq or not sample.get("reply_at") or sample.get("error"):
            raise ValueError(f"{path}: missing or malformed reply at sequence {seq}")
    rtt = sorted(float(s["rtt_ms"]) for s in samples)
    span_ms = float(samples[-1]["sent_uptime_ms"]) - float(samples[0]["sent_uptime_ms"])
    if span_ms < duration_seconds * 1000 - 200:
        raise ValueError(f"{path}: samples did not span the requested duration")
    if any(x < 0 for x in rtt):
        raise ValueError(f"{path}: negative RTT")
    return {"source": source, "target": target, "sent": len(samples),
            "received": len(samples), "lost": 0, "interval_ms": 100,
            "rtt_p50_ms": rtt[len(rtt) // 2],
            "rtt_p95_ms": rtt[min(len(rtt) - 1, int(len(rtt) * .95))],
            "rtt_max_ms": rtt[-1], "boot_id": data["boot_id"]}


def main() -> None:
    if len(sys.argv) != 4 or sys.argv[3] not in ("10", "60"):
        raise SystemExit("usage: checker CLIENT_JSON ROOT_JSON 10|60")
    duration_seconds = int(sys.argv[3])
    out = [check(Path(sys.argv[1]), "192.168.201.10", "10.98.98.1", duration_seconds),
           check(Path(sys.argv[2]), "10.98.98.1", "192.168.201.10", duration_seconds)]
    print(json.dumps(out, indent=2))


if __name__ == "__main__":
    main()
