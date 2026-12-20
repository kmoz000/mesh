#!/usr/bin/env python3
"""Time association-loss readbacks against independently observed T2 service loss."""

import hashlib
import itertools
import json
import re
import sys
from pathlib import Path


def read_rows(path):
    return [json.loads(line) for line in path.read_text().splitlines()]


def analyze(directory):
    raw = directory / "raw"
    inputs = ["censor.json", "raw/service.jsonl", "raw/link.log", "raw/rf.jsonl", "raw/identity"]
    expected = {name: h for h, name in
                (line.split(maxsplit=1) for line in (directory / "SHA256SUMS").read_text().splitlines())}
    digests = {name: hashlib.sha256((directory / name).read_bytes()).hexdigest() for name in inputs}
    if any(expected[name] != h for name, h in digests.items()):
        raise ValueError("capture digest mismatch")
    censor = json.loads((directory / "censor.json").read_text())
    boot = censor["station_boot_id"]
    cutoff = censor["analysis_service_stop_uptime_ms"]
    if boot not in (raw / "identity").read_text().splitlines():
        raise ValueError("radio identity boot mismatch")
    service = [r for r in read_rows(raw / "service.jsonl") if r["uptime_ms"] < cutoff]
    rf = [r for r in read_rows(raw / "rf.jsonl") if r["uptime_ms"] < cutoff]
    for i, row in enumerate(service):
        if (row["kernel_boot_id"] != boot or row["seq"] != i or row["scheduler_late_ms"] > 20
                or row["uptime_error_ms"] > 10 or row["source"] != "198.18.88.5"
                or row["destination"] != "198.18.88.4:5202" or row["interface"] != "cawlan5"):
            raise ValueError("invalid service clock or identity")
    for row in rf:
        if (row["kernel_boot_id"] != boot or row["interface"] != "csta5"
                or row["ifindex"] != 227 or row["rf"]["peer"] != "06:03:7f:12:46:46"):
            raise ValueError("invalid RF identity")
    # Each readback occurs between its printed header and the following header.
    # Bound its end using the next header, with an extra 20 ms at each edge
    # for the /proc/uptime read and the probe's independent clock bracket.
    parts = re.split(r"^--- uptime=([0-9.]+) utc_s=\d+\n", (raw / "link.log").read_text(), flags=re.M)
    snapshots = list(zip(parts[1::2], parts[2::2]))
    detector = []
    was_disconnected = False
    for (start, text), (end, _) in zip(snapshots, snapshots[1:]):
        lo, hi = round(1000 * float(start)) - 20, round(1000 * float(end)) + 20
        if hi >= cutoff:
            break
        disconnected = "Not connected." in text
        if disconnected:
            if not was_disconnected:
                detector.append((lo, hi))
        elif "Connected to 06:03:7f:12:46:46 (on csta5)" not in text:
            raise ValueError("unknown association observation")
        was_disconnected = disconnected
    episodes = []
    for ok, group in itertools.groupby(service, key=lambda r: r["echo_ok"]):
        rows = list(group)
        if ok or len(rows) < 3:
            continue
        first, last = rows[0], rows[-1]
        if first["seq"] == 0 or last["seq"]+1 >= len(service):
            continue
        onset = first["uptime_ms"]
        recovery = service[last["seq"] + 1]["uptime_ms"]
        history = [r for r in rf if onset-9980 <= r["uptime_ms"] <= onset-2020
                   and r["rf"]["score_available"] and r.get("local_rules")]
        gap = [x for x in detector if x[0] >= onset and x[1] < recovery]
        resumed = next((r["uptime_ms"] for r in rf if r["uptime_ms"] >= recovery
                        and r["rf"]["score_available"]), None)
        episodes.append({"onset_ms": onset, "first_echo_restored_ms": recovery, "failed_echoes": len(rows),
                         "eligible_preonset_rf": len(history),
                         "frozen_warnings": sum(r["rf"]["predicted_class"] > 0 for r in history),
                         "current_rule_warnings": sum(r["local_rules"]["Severity"] > 0 for r in history),
                         "no_alarm_warnings": 0,
                         "association_loss_detection_delay_ms_bracket": [[lo-onset, hi-onset] for lo, hi in gap],
                         "next_available_score_after_recovery_ms": resumed-recovery if resumed is not None else None})
    return {"inputs_sha256": digests, "verified_service_attempts": len(service), "distinct_disconnect_runs": len(detector),
            "disconnect_runs_matched_after_onset": sum(len(e["association_loss_detection_delay_ms_bracket"]) for e in episodes),
            "episodes": episodes}


if __name__ == "__main__":
    print(json.dumps(analyze(Path(sys.argv[1])), indent=2))
