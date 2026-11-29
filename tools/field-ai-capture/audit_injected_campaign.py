#!/usr/bin/env python3
"""Classify a guarded deauthentication capture without treating injections as AI labels."""

import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import re

from audit import audit, load_capture, outage_events


MARKER = re.compile(
    r"^root_trial_(\d+)_(fault_command|association_down) "
    r"boot=(\S+) uptime_s=([0-9.]+) utc=(\S+)$"
)


def utc(value):
    parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if parsed.tzinfo is None or parsed.utcoffset() != timezone.utc.utcoffset(parsed):
        raise ValueError("event timestamp is not UTC")
    return parsed


def read_faults(path, expected_trials=10):
    markers = {}
    for line in Path(path).read_text().splitlines():
        match = MARKER.fullmatch(line)
        if not match:
            continue
        trial, kind, boot, uptime, at = match.groups()
        key = (int(trial), kind)
        if key in markers:
            raise ValueError("duplicate fault marker")
        markers[key] = (boot, float(uptime), utc(at))
    trials = sorted(n for n, kind in markers if kind == "fault_command")
    if expected_trials < 1 or trials != list(range(1, expected_trials+1)) or len(markers) != 2*expected_trials:
        amount = "ten" if expected_trials == 10 else str(expected_trials)
        raise ValueError(f"campaign lacks {amount} fault and association-down pairs")
    boots = {boot for boot, _, _ in markers.values()}
    if len(boots) != 1:
        raise ValueError("root boot changed during campaign")
    previous = None
    for n in trials:
        command, down = markers[n, "fault_command"], markers[n, "association_down"]
        if not (0 <= down[1] - command[1] <= 5) or \
                abs((down[2] - command[2]).total_seconds()) > 5:
            raise ValueError("fault/down marker pair has invalid timing")
        if previous is not None and command[1] <= previous:
            raise ValueError("fault markers are not monotonic")
        previous = command[1]
    return {n: markers[n, "fault_command"][2] for n in trials}, boots.pop()


def sha256(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def campaign_audit(capture_path, probe_path, root_events_path):
    capture = load_capture(capture_path)
    if capture[0].get("role", "agent") != "agent":
        raise ValueError("campaign needs a relay agent capture")
    probe = json.loads(Path(probe_path).read_text())
    report, labels = audit(capture, probe)
    events, _, _ = outage_events(probe, capture[0]["kernel_boot_id"])
    faults, root_boot = read_faults(root_events_path)
    if root_boot == capture[0]["kernel_boot_id"]:
        raise ValueError("root and relay boot identities are ambiguous")
    first = utc(capture[1][0]["captured_at"])
    last = utc(capture[1][-1]["captured_at"])
    if not (first < min(faults.values()) and max(faults.values()) < last):
        raise ValueError("faults fall outside relay capture")
    matched, offsets_ms = [], []
    for event in events:
        start = utc(event["start_utc"])
        trial, delta = min(((trial, abs((start - at).total_seconds()))
                            for trial, at in faults.items()), key=lambda pair: pair[1])
        if delta > 2 or trial in matched:
            raise ValueError("probe outage cannot be attributed to one injected fault")
        matched.append(trial)
        offsets_ms.append(round(delta * 1000))
    if report["positive_rows"] != sum(x["traffic_outage_within_2_to_10_s"] for x in labels):
        raise ValueError("positive label count disagrees with rows")
    return {
        "capture_sha256": sha256(capture_path),
        "probe_sha256": sha256(probe_path),
        "root_events_sha256": sha256(root_events_path),
        "relay_boot_id": capture[0]["kernel_boot_id"],
        "root_boot_id": root_boot,
        "fault_commands": len(faults),
        "three_miss_probe_outages": len(events),
        "outages_matched_to_injections": len(matched),
        "matched_trial_numbers": matched,
        "outage_to_fault_utc_offset_ms": offsets_ms,
        "local_send_errors_during_probe": report["independent_probe_local_send_errors"],
        "precursor_rows_for_injected_outages": report["positive_rows"],
        "natural_positive_rows_qualified": 0,
        "field_model_accuracy_qualified": False,
        "reason": "forced AP deauthentication has no natural RF precursor; no model inference or held-out natural fault cohort",
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("capture")
    parser.add_argument("probe")
    parser.add_argument("root_events")
    args = parser.parse_args()
    print(json.dumps(campaign_audit(args.capture, args.probe, args.root_events), indent=2))


if __name__ == "__main__":
    main()
