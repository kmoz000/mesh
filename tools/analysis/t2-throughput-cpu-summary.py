#!/usr/bin/env python3
"""Summarize one source-bound T2 iperf/probe/CPU snapshot bundle."""

import argparse
import json
import math
from datetime import datetime, timezone
from pathlib import Path


def percentile(values, fraction):
    if not values:
        return None
    values = sorted(values)
    return round(values[math.ceil(len(values) * fraction) - 1], 3)


def cpu_rows(path):
    rows = {}
    for line in path.read_text().splitlines():
        columns = line.split()
        if columns and columns[0].startswith("cpu") and columns[0][3:].isdigit():
            rows[columns[0]] = tuple(map(int, columns[1:8]))
    return rows


def cpu_delta(before, after):
    result = {}
    for core, old in cpu_rows(before).items():
        new = cpu_rows(after)[core]
        delta = [b - a for a, b in zip(old, new)]
        total = sum(delta)
        result[core] = {"busy_pct": round(100 * (total - delta[3] - delta[4]) / total, 2),
                        "system_pct": round(100 * delta[2] / total, 2),
                        "softirq_pct": round(100 * delta[6] / total, 2)}
    return result


def netdev_delta(before, after, interface):
    def counters(path):
        for line in path.read_text().splitlines():
            if line.strip().startswith(interface + ":"):
                values = list(map(int, line.split(":", 1)[1].split()))
                return dict(zip(("rx_bytes", "rx_packets", "rx_errors", "rx_dropped",
                                 "tx_bytes", "tx_packets", "tx_errors", "tx_dropped"),
                                (values[0], values[1], values[2], values[3],
                                 values[8], values[9], values[10], values[11])))
        raise ValueError(f"missing interface {interface} in {path}")
    old, new = counters(before), counters(after)
    return {name: new[name] - value for name, value in old.items()}


def probe_stats(path, start, end):
    data = json.loads(path.read_text())
    if data.get("timing_valid") is not True or data.get("scheduler_misses") != 0:
        raise ValueError(f"invalid probe: {path}")
    before = [s for s in data["samples"] if datetime.fromisoformat(s["sent_at"]) < start]
    samples = [s for s in data["samples"] if start <= datetime.fromisoformat(s["sent_at"]) <= end]
    after = [s for s in data["samples"] if datetime.fromisoformat(s["sent_at"]) > end]
    rtts = [s["rtt_ms"] for s in samples if "rtt_ms" in s and "reply_at" in s]
    pre_rtts = [s["rtt_ms"] for s in before if "rtt_ms" in s and "reply_at" in s]
    post_rtts = [s["rtt_ms"] for s in after if "rtt_ms" in s and "reply_at" in s]
    return {"interface": data.get("interface"), "source": data["source"],
            "target": data["target"], "whole_sent": data["sent"],
            "whole_received": data["received"], "whole_timing_valid": data["timing_valid"],
            "loaded_sent": len(samples), "loaded_received": len(rtts),
            "loaded_rtt_p50_ms": percentile(rtts, .50),
            "loaded_rtt_p95_ms": percentile(rtts, .95),
            "loaded_rtt_p99_ms": percentile(rtts, .99),
            "pre_sent": len(before), "pre_received": len(pre_rtts),
            "pre_rtt_p50_ms": percentile(pre_rtts, .50),
            "pre_rtt_p95_ms": percentile(pre_rtts, .95),
            "post_sent": len(after), "post_received": len(post_rtts),
            "post_rtt_p50_ms": percentile(post_rtts, .50),
            "post_rtt_p95_ms": percentile(post_rtts, .95)}


def summarize(directory):
    first, last = directory.joinpath("tp-iperf-window.txt").read_text().splitlines()
    start = datetime.strptime(first, "%a %b %d %H:%M:%S UTC %Y").replace(tzinfo=timezone.utc)
    end = datetime.strptime(last, "%a %b %d %H:%M:%S UTC %Y").replace(tzinfo=timezone.utc)
    iperf = json.loads(directory.joinpath("tp-relay-iperf.json").read_text())
    received = iperf["end"]["sum_received"]
    sent = iperf["end"]["sum_sent"]
    return {
        "window_utc": [start.isoformat(), end.isoformat()],
        "iperf_receiver_bps": round(received["bits_per_second"]),
        "iperf_receiver_seconds": round(received["seconds"], 3),
        "iperf_sender_retransmits": sent.get("retransmits"),
        "probe": {name: probe_stats(directory / f"tp-{name}.json", start, end)
                  for name in ("root-radio", "relay-radio", "root-mgmt", "relay-mgmt")},
        "root_cpu_before_to_during": cpu_delta(directory / "tp-root-before.txt", directory / "tp-root-during.txt"),
        "root_cpu_before_to_after": cpu_delta(directory / "tp-root-before.txt", directory / "tp-root-after.txt"),
        "relay_cpu_before_to_after": cpu_delta(directory / "tp-relay-before.txt", directory / "tp-relay-after.txt"),
        "radio_netdev_before_to_after": {
            "root_wmbh0": netdev_delta(directory / "tp-root-before.txt", directory / "tp-root-after.txt", "wmbh0"),
            "relay_wmbhsta0": netdev_delta(directory / "tp-relay-before.txt", directory / "tp-relay-after.txt", "wmbhsta0"),
        },
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    args = parser.parse_args()
    print(json.dumps(summarize(args.directory), indent=2))
