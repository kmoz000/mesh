#!/usr/bin/env python3
"""Audit field RF coverage and derive independent traffic-outage labels.

Labels describe source-bound ICMP path loss, not a proven RF root cause.
No model accuracy or production eligibility is inferred from this output.
"""

import argparse
import json
import os
from pathlib import Path


def load_capture(path):
    rows = [json.loads(line) for line in Path(path).read_text().splitlines() if line.strip()]
    if not rows or rows[0].get("kind") != "header" or rows[0].get("schema") != 1 or \
            rows[0].get("source") != "wmeshd-agent-status" or rows[0].get("clock") != "proc_uptime":
        raise ValueError("invalid field capture header")
    header, samples = rows[0], rows[1:]
    if not header.get("kernel_boot_id") or not samples:
        raise ValueError("capture lacks boot ID or samples")
    last = -1
    for n, row in enumerate(samples, 1):
        if row.get("kind") != "status" or row.get("sequence") != n or row.get("captured_uptime_ms", -1) <= last:
            raise ValueError("capture sequence or uptime invalid")
        last = row["captured_uptime_ms"]
        if row.get("error") is None:
            status = row.get("status")
            if not isinstance(status, dict) or status.get("role") != "agent" or \
                    status.get("node_id") != row.get("node_id") or status.get("boot") != row.get("agent_boot"):
                raise ValueError("captured status identity mismatch")
    return header, samples


def outage_events(probe, boot):
    if probe.get("boot_id") != boot or probe.get("timing_valid") is not True or \
            probe.get("scheduler_misses") != 0 or probe.get("transmitted") != probe.get("sent"):
        raise ValueError("independent probe invalid or from another boot")
    samples = probe.get("samples", [])
    if len(samples) < 3:
        raise ValueError("independent probe too short")
    last = -1
    for n, s in enumerate(samples, 1):
        if s.get("sequence") != n or s.get("sent_uptime_ms", -1) <= last or s.get("error"):
            raise ValueError("probe sequence, time or transmission invalid")
        last = s["sent_uptime_ms"]
    events, run = [], []
    for s in samples:
        if "reply_uptime_ms" not in s:
            run.append(s)
        else:
            if len(run) >= 3:
                events.append({"start_ms": run[0]["sent_uptime_ms"],
                               "recovered_ms": s["reply_uptime_ms"], "missed_probes": len(run)})
            run = []
    if len(run) >= 3:
        raise ValueError("probe ended during an uncensored outage")
    return events, samples[0]["sent_uptime_ms"], samples[-1]["sent_uptime_ms"]


def audit(capture, probe=None):
    header, rows = capture
    valid = [r for r in rows if not r.get("error")]
    missing_duration = sum(any(not link.get("tx_duration_available") or not link.get("rx_duration_available")
                               for link in r["status"].get("link_telemetry", [])) for r in valid)
    complete = sum(any(link.get("model_sample_complete") for link in r["status"].get("link_telemetry", []))
                   for r in valid)
    result = {"kernel_boot_id": header["kernel_boot_id"], "samples": len(rows),
              "valid_status_samples": len(valid), "invalid_status_samples": len(rows) - len(valid),
              "samples_with_missing_duration": missing_duration,
              "samples_with_complete_v1_model_input": complete,
              "node_ids": sorted({r["node_id"] for r in valid}),
              "agent_boots": sorted({r["agent_boot"] for r in valid}),
              "field_model_accuracy_qualified": False}
    if probe is None:
        return result, []
    events, start, end = outage_events(probe, header["kernel_boot_id"])
    labels = []
    for row in valid:
        at = row["captured_uptime_ms"]
        if at < start or at + 12000 > end:
            continue
        links = row["status"].get("link_telemetry", [])
        if len(links) != 1 or not links[0].get("peer_mac"):
            continue  # path loss cannot be assigned to an ambiguous MLO/multi-peer link
        future = [e for e in events if 2000 <= e["start_ms"] - at <= 10000]
        near = [e for e in events if -2000 <= e["start_ms"] - at < 2000 or
                10000 < e["start_ms"] - at <= 12000 or e["start_ms"] <= at < e["recovered_ms"]]
        if near:
            continue
        labels.append({"node_id": row["node_id"], "agent_boot": row["agent_boot"],
                       "kernel_boot_id": header["kernel_boot_id"], "uptime_ms": at,
                       "status_sha256": row["status_sha256"], "peer_mac": links[0]["peer_mac"],
                       "traffic_outage_within_2_to_10_s": bool(future),
                       "model_sample_complete": bool(links[0].get("model_sample_complete")),
                       "link_telemetry": links[0]})
    result["independent_probe_outage_events"] = len(events)
    result["labelled_rows"] = len(labels)
    result["positive_rows"] = sum(r["traffic_outage_within_2_to_10_s"] for r in labels)
    result["negative_rows"] = len(labels) - result["positive_rows"]
    result["label_limit"] = "ICMP path-loss precursor; multi-link cause and model accuracy unverified"
    return result, labels


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("capture", help="field-ai-capture JSONL")
    parser.add_argument("--probe", help="same-router t2-probe JSON")
    parser.add_argument("--labels-output", help="new JSONL for independently labelled rows")
    args = parser.parse_args()
    if args.labels_output and not args.probe:
        parser.error("--labels-output requires --probe")
    probe = json.loads(Path(args.probe).read_text()) if args.probe else None
    report, labels = audit(load_capture(args.capture), probe)
    if args.labels_output:
        fd = os.open(args.labels_output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as stream:
            for row in labels:
                stream.write(json.dumps(row, separators=(",", ":")) + "\n")
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
