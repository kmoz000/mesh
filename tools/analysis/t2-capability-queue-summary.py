#!/usr/bin/env python3
"""Score one captured T2 A/B/A campaign against its predeclared gates."""
from __future__ import annotations

import datetime as dt
import json
from pathlib import Path
import re
import sys

def timestamp(value: str) -> float:
    return dt.datetime.fromisoformat(value.replace("Z", "+00:00")).timestamp()

def pct(values: list[float], fraction: float) -> float | None:
    if not values:
        return None
    ordered = sorted(values)
    return ordered[min(len(ordered) - 1, int(fraction * len(ordered)))]

def load(path: Path):
    return json.loads(path.read_text())

def main(base: Path) -> dict:
    rows = {}
    for triplet in range(1, 4):
        for phase in ("a1", "b", "a2"):
            label = f"t{triplet}-{phase}"
            data = load(base / f"{label}.json")
            streams = data["end"]["streams"]
            forward = sum(s["receiver"]["bits_per_second"] for s in streams if s["sender"]["sender"]) / 1e6
            reverse = sum(s["receiver"]["bits_per_second"] for s in streams if not s["sender"]["sender"]) / 1e6
            start = float(data["start"]["timestamp"]["timesecs"])
            duration = float(data["start"]["test_start"]["duration"])
            rows[label] = {"forward_mbps": forward, "reverse_mbps": reverse, "aggregate_mbps": forward + reverse,
                           "weak_mbps": min(forward, reverse), "retransmits": sum(s["sender"].get("retransmits", 0) for s in streams),
                           "start": start, "end": start + duration}

    probes = {}
    probe_valid = True
    for side in ("root", "relay"):
        for path in ("radio", "overlay"):
            name = f"{side}-{path}"
            data = load(base / f"{name}.json")
            validity = {k: data.get(k) for k in ("sent", "transmitted", "received", "lost", "timing_valid", "scheduler_misses", "late_replies")}
            probes[name] = validity
            if validity["sent"] != validity["transmitted"] or validity["lost"] != 0 or validity["timing_valid"] is not True or validity["scheduler_misses"] != 0:
                probe_valid = False
            for label, row in rows.items():
                rtts = [s["rtt_ms"] for s in data["samples"] if row["start"] <= timestamp(s["sent_at"]) < row["end"] and s.get("rtt_ms") is not None]
                row[name] = {"count": len(rtts), "p95_ms": pct(rtts, 0.95), "p99_ms": pct(rtts, 0.99)}
                if len(rtts) < 0.95 * 10 * (row["end"] - row["start"]):
                    probe_valid = False

    qsdk_lines = [json.loads(line) for line in (base / "root-qsdk.jsonl").read_text().splitlines() if line.strip()]
    qsdk_valid = True
    qsdk = {}
    for label, row in rows.items():
        windows = [d["window"] for d in qsdk_lines if d["kind"] == "delta" and row["start"] <= timestamp(d["at"]) < row["end"]]
        stations = [s for w in windows for s in w["stations"]]
        qsdk[label] = {"windows": len(windows), "valid_bytes": sum(bool(s.get("bytes_valid")) for s in stations),
                       "valid_drops": sum(bool(s.get("drops_valid")) for s in stations),
                       "tx_dropped_packets": sum(s.get("tx_dropped_packets", 0) for s in stations),
                       "rx_dropped_packets": sum(s.get("rx_dropped_packets", 0) for s in stations),
                       "valid_quota": sum(bool(s.get("quota_valid")) for s in stations),
                       "tx_driver_bytes": sum(s.get("tx_driver_bytes", 0) for s in stations),
                       "rx_driver_bytes": sum(s.get("rx_driver_bytes", 0) for s in stations)}
        if (len(windows) < 0.95 * 2 * (row["end"] - row["start"]) or len(stations) != len(windows)
                or any(not s.get("drops_valid") or s.get("mac") != "00:03:7f:12:1b:1b" or s.get("bssid") != "02:03:7f:12:dd:df" for s in stations)
                or qsdk[label]["tx_dropped_packets"] or qsdk[label]["rx_dropped_packets"]):
            qsdk_valid = False
    cfgs = [d["config"] for d in qsdk_lines if d["kind"] == "config"]
    if not cfgs or any(c != cfgs[0] for c in cfgs):
        qsdk_valid = False

    host_samples = {}
    host_valid = True
    for side in ("root", "relay"):
        raw = (base / f"{side}-host-sample.txt").read_text()
        starts = re.findall(r"^SAMPLE (\d+) uptime=([\d.]+)$", raw, flags=re.M)
        ends = re.findall(r"^END_SAMPLE (\d+)$", raw, flags=re.M)
        if starts:
            duration = float(starts[-1][1]) - float(starts[0][1])
            coverage = len(starts) / (1 + duration * 2) if duration >= 0 else 0
        else:
            duration, coverage = 0, 0
        host_samples[side] = {"starts": len(starts), "ends": len(ends), "duration_s": duration, "cadence_coverage": coverage}
        if len(starts) != len(ends) or not 0.95 <= coverage <= 1.05 or duration < max(r["end"] for r in rows.values()) - min(r["start"] for r in rows.values()):
            host_valid = False

    # Snapshot invariants were checked by the runner before each load and
    # after; an abort or missing snapshot fails the diagnostic gate.
    labels = ["pre", "post"] + list(rows)
    snapshots_valid = not (base / "abort.txt").exists() and all((base / f"state-{label}-{side}.txt").exists() for label in labels for side in ("root", "relay"))
    triplets = {}
    for i in range(1, 4):
        a1, b, a2 = (rows[f"t{i}-{x}"] for x in ("a1", "b", "a2"))
        throughput = b["weak_mbps"] >= 1.25 * max(a1["weak_mbps"], a2["weak_mbps"]) and b["aggregate_mbps"] >= 0.95 * min(a1["aggregate_mbps"], a2["aggregate_mbps"])
        latency = all(b[n][p] is not None and a1[n][p] is not None and a2[n][p] is not None and b[n][p] <= 1.10 * max(a1[n][p], a2[n][p]) for n in probes for p in ("p95_ms", "p99_ms"))
        triplets[str(i)] = {"throughput_pass": throughput, "latency_pass": latency, "combined_pass": throughput and latency}
    gate = {"snapshots": snapshots_valid, "probe": probe_valid, "qsdk": qsdk_valid, "host": host_valid,
            "all_three_triplets": len(rows) == 9, "all_triplets_combined": all(t["combined_pass"] for t in triplets.values())}
    return {"source": str(base), "diagnostic_valid": all(gate[k] for k in ("snapshots", "probe", "qsdk", "host", "all_three_triplets")),
            "followup_actuator_qualified": all(gate.values()), "gate": gate, "triplets": triplets, "rows": rows,
            "probes": probes, "qsdk": qsdk, "host_samples": host_samples, "qsdk_config": cfgs}

if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: t2-capability-queue-summary.py RAW_DIR")
    print(json.dumps(main(Path(sys.argv[1])), indent=2))
