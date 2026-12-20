#!/usr/bin/env python3
"""Score a bounded A-to-B leaf handoff from the archived private leaf directory."""
import argparse
import json
import math
from pathlib import Path


def score(directory):
    trace = json.loads((directory / "handoff.json").read_text())
    if (trace["source"], trace["target"], trace["interface"]) != ("198.18.56.2", "198.18.56.1", "ca-behind"):
        raise ValueError("wrong endpoint binding")
    if (trace["interval_ms"], trace["sent"], trace["transmitted"]) != (50, 160, 160):
        raise ValueError("incomplete transmission schedule")
    if not trace["timing_valid"] or trace["scheduler_misses"] or trace["late_replies"]:
        raise ValueError("invalid probe timing")
    margin = trace["uptime_anchor_error_ms"] + 10  # centisecond event timestamps
    if not 10 <= margin <= 50:
        raise ValueError("unbounded uptime anchor")
    def mark(name):
        boot, uptime = (directory / name).read_text().split()
        if not boot or boot != trace["boot_id"]:
            raise ValueError("markers must share the probe boot")
        value = float(uptime) * 1000
        if not math.isfinite(value):
            raise ValueError("invalid kernel uptime")
        return value
    move, ready = mark("handoff-move"), mark("handoff-b")
    if ready <= move:
        raise ValueError("invalid handoff ordering")
    samples = trace["samples"]
    if len(samples) != trace["sent"] or any(s["sequence"] != i for i, s in enumerate(samples, 1)):
        raise ValueError("incomplete probe sequences")
    replies = sorted(s["reply_uptime_ms"] for s in samples if "reply_uptime_ms" in s)
    if len(replies) != trace["received"] or trace["sent"] - len(replies) != trace["lost"]:
        raise ValueError("inconsistent receipt counts")
    if any("error" in s or not math.isfinite(s["sent_uptime_ms"]) or
           ("reply_uptime_ms" in s and (not math.isfinite(s["reply_uptime_ms"]) or s["reply_uptime_ms"] < s["sent_uptime_ms"]))
           for s in samples):
        raise ValueError("invalid sample timing or send failure")
    pre = [s for s in samples if s.get("reply_uptime_ms", math.inf) < move - margin]
    post = [s for s in samples if s["sent_uptime_ms"] > ready + margin and "reply_uptime_ms" in s]
    if len(pre) < 3 or len(post) < 3:
        raise ValueError("too few confirmed pre/post handoff replies")
    gaps = [(a, b) for a, b in zip(replies, replies[1:]) if a <= ready + margin and b >= move - margin]
    if not gaps:
        raise ValueError("handoff gap not covered")
    return {"interval_ms": trace["interval_ms"], "probes": len(samples), "received": len(replies),
            "confirmed_pre_move_replies": len(pre), "confirmed_post_b_service_replies": len(post),
            "longest_missing_sequence_run": trace["longest_no_reply_run"],
            "max_reply_gap_during_handoff_ms": round(max(b - a for a, b in gaps), 3),
            "max_reply_gap_full_run_ms": round(max(b - a for a, b in zip(replies, replies[1:])), 3)}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    print(json.dumps(score(parser.parse_args().directory), indent=2))
