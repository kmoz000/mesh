#!/usr/bin/env python3
"""Measure sampled client traffic interruption around observed BSSID changes."""

import argparse
import json
import math
import re
from pathlib import Path


def percentile(values, fraction):
    if not values:
        return None
    ordered = sorted(values)
    return round(ordered[max(0, math.ceil(fraction * len(ordered)) - 1)], 3)


def read_jsonl(path):
    rows = [json.loads(line) for line in Path(path).read_text().splitlines() if line.strip()]
    if not rows or rows[0].get("kind") != "header" or rows[0].get("schema") != 1:
        raise ValueError("association watch lacks schema-1 header")
    header, samples = rows[0], rows[1:]
    if header.get("clock") != "CLOCK_BOOTTIME" or not header.get("boot_id") or not samples:
        raise ValueError("association watch lacks comparable boot uptime")
    interval = header.get("interval_ms")
    if not isinstance(interval, (int, float)) or interval <= 0:
        raise ValueError("invalid association poll interval")
    for i, s in enumerate(samples):
        if s.get("kind") != "link" or s.get("sequence") != i + 1 or s.get("error"):
            raise ValueError("association watch has missing or failed poll")
        if s.get("scheduler_late_ms", interval) >= interval or s.get("poll_duration_ms", interval) >= interval:
            raise ValueError("association poll missed its interval")
        if i and s["uptime_ms"] <= samples[i - 1]["uptime_ms"]:
            raise ValueError("association uptime is not increasing")
    return header, samples


def validate_probe(probe, boot_id):
    samples = probe.get("samples", [])
    interval = probe.get("interval_ms")
    if probe.get("boot_id") != boot_id or probe.get("timing_valid") is not True or probe.get("scheduler_misses", 1) != 0:
        raise ValueError("probe is invalid or from another client boot")
    if not probe.get("source") or not probe.get("target") or not isinstance(interval, (int, float)) or interval <= 0:
        raise ValueError("probe lacks source, target or interval")
    if len(samples) < 3:
        raise ValueError("probe has too few samples")
    for i, s in enumerate(samples):
        if s.get("sequence") != i + 1 or "sent_uptime_ms" not in s:
            raise ValueError("probe sequence or uptime missing")
        if i and s["sent_uptime_ms"] <= samples[i - 1]["sent_uptime_ms"]:
            raise ValueError("probe uptime is not increasing")
        if "reply_uptime_ms" in s and s["reply_uptime_ms"] < s["sent_uptime_ms"]:
            raise ValueError("reply predates send")
    return samples, interval


def detect_roams(watch):
    """Return old/new BSSID transitions confirmed by two consecutive polls."""
    events = []
    old = None
    old_at = None
    old_since = None
    pending = None
    for i, s in enumerate(watch):
        bssid = s.get("bssid")
        if bssid is not None and (not isinstance(bssid, str) or
                               re.fullmatch(r"(?:[0-9a-f]{2}:){5}[0-9a-f]{2}", bssid) is None):
            raise ValueError("invalid BSSID")
        if old is None:
            if bssid is not None:
                old, old_at, old_since = bssid, s["uptime_ms"], s["uptime_ms"]
            continue
        if pending is None:
            if bssid == old:
                old_at = s["uptime_ms"]
                continue
            if old_at - old_since < 1000:
                raise ValueError("roam lacks one second of stable old BSSID")
            pending = {"old_bssid": old, "last_old_ms": old_at, "first_change_ms": s["uptime_ms"],
                       "new_bssid": bssid, "first_new_ms": s["uptime_ms"] if bssid else None}
        else:
            if bssid == old:
                pending = None  # reconnection to the same BSS is not a roam
                old_at = s["uptime_ms"]
                continue
            if bssid is not None and bssid != pending["new_bssid"]:
                pending["new_bssid"], pending["first_new_ms"] = bssid, s["uptime_ms"]
            elif bssid is not None and bssid == pending["new_bssid"]:
                pending["confirmed_ms"] = s["uptime_ms"]
                events.append(pending)
                old, old_at, old_since, pending = bssid, s["uptime_ms"], s["uptime_ms"], None
    if pending is not None:
        raise ValueError("association transition did not complete within capture")
    return events


def longest_loss_run(samples):
    longest, current = [], []
    for s in samples:
        if "reply_uptime_ms" not in s:
            current.append(s)
        else:
            if len(current) > len(longest):
                longest = current
            current = []
    if len(current) > len(longest):
        longest = current
    return longest


def analyze(probe, watch_header, watch, min_trials=10):
    samples, interval = validate_probe(probe, watch_header["boot_id"])
    if probe.get("interface") != watch_header.get("interface"):
        raise ValueError("probe is not bound to the observed Wi-Fi interface")
    events = detect_roams(watch)
    trials = []
    max_poll_duration = max(s["poll_duration_ms"] for s in watch)
    for n, event in enumerate(events, 1):
        start, end = event["last_old_ms"], event["confirmed_ms"]
        if samples[0]["sent_uptime_ms"] > start - 1000 or samples[-1]["sent_uptime_ms"] < end + 2000:
            raise ValueError(f"roam {n} lacks 1 s pre- and 2 s post-traffic coverage")
        if watch[-1]["uptime_ms"] < end + 2000:
            raise ValueError(f"roam {n} lacks 2 s post-association observation")
        if n > 1 and start - events[n - 2]["confirmed_ms"] < 2000:
            raise ValueError("roam windows overlap")
        window = [s for s in samples if start - 1000 <= s["sent_uptime_ms"] <= end + 2000]
        phase = [s for s in samples if start <= s["sent_uptime_ms"] <= end + 2000]
        if not phase:
            raise ValueError(f"roam {n} has no traffic samples")
        missing = longest_loss_run(phase)
        recovery = None
        if missing:
            later = next((s for s in phase if s["sent_uptime_ms"] > missing[-1]["sent_uptime_ms"]
                          and "reply_uptime_ms" in s), None)
            if later is None:
                raise ValueError(f"roam {n} has no observed traffic recovery")
            recovery = round(later["reply_uptime_ms"] - missing[0]["sent_uptime_ms"], 3)
        rtts = [s["rtt_ms"] for s in window if "reply_uptime_ms" in s and "rtt_ms" in s]
        trials.append({"trial": n, **event,
                       "association_event_uncertainty_ms": round(event["first_change_ms"] - start +
                                                                 max_poll_duration, 3),
                       "probe_sent": len(window), "probe_lost": sum("reply_uptime_ms" not in s for s in window),
                       "longest_missing_samples": len(missing),
                       "longest_missing_ms_estimate": round(len(missing) * interval, 3),
                       "recovery_from_first_missing_ms": recovery,
                       "rtt_p50_ms": percentile(rtts, .50), "rtt_p95_ms": percentile(rtts, .95),
                       "rtt_p99_ms": percentile(rtts, .99)})
    observed = [t["recovery_from_first_missing_ms"] for t in trials
                if t["recovery_from_first_missing_ms"] is not None]
    return {"measurement": "same-client association polling plus source- and device-bound ICMP",
            "timebase": "same Linux boot CLOCK_BOOTTIME / proc uptime",
            "boot_id": watch_header["boot_id"], "source": probe["source"], "target": probe["target"],
            "association_interface": watch_header["interface"],
            "trial_count": len(trials), "meets_min_trial_count": len(trials) >= min_trials,
            "trials_with_observed_probe_loss": len(observed),
            "recovery_p50_ms_observed_loss_only": percentile(observed, .50),
            "recovery_p95_ms_observed_loss_only": percentile(observed, .95),
            "recovery_max_ms_observed_loss_only": max(observed, default=None),
            "trials": trials,
            "limits": "BSSID changes are bounded by poll intervals; ICMP can miss shorter outages. No RF or client throughput is inferred."}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("probe", help="t2-probe JSON from the roaming client")
    parser.add_argument("watch", help="watch.py JSONL from the same client boot")
    parser.add_argument("--min-trials", type=int, default=10)
    args = parser.parse_args()
    if args.min_trials < 1:
        parser.error("--min-trials must be positive")
    header, samples = read_jsonl(args.watch)
    result = analyze(json.loads(Path(args.probe).read_text()), header, samples, args.min_trials)
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
