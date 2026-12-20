"""Summarize one contiguous, probe-labelled quiet field interval."""
import argparse
from collections import Counter
import hashlib
import json
from pathlib import Path


def rows(path):
    return [json.loads(line) for line in path.read_text().splitlines()]


def summary(labels_path, scores_path, report_path):
    report = json.loads(report_path.read_text())
    labels = rows(labels_path)
    if not labels or any(r["traffic_outage_within_2_to_10_s"] is not False for r in labels):
        raise ValueError("expected only independently labelled negative rows")
    identity = {(r["kernel_boot_id"], r["node_id"], r["agent_boot"], r["peer_mac"]) for r in labels}
    if len(identity) != 1:
        raise ValueError("ambiguous field capture")
    boot, _, agent_boot, _ = identity.pop()
    if (boot, agent_boot) != (report["header_boot"], report["agent_boot"]):
        raise ValueError("probe labels and scored capture have different boots")
    keys = {(r["capture_uptime_ms"], r["peer_mac"]) for r in labels}
    scored = [r for r in rows(scores_path) if "class" in r and
              (r["uptime_ms"], r["link"].split("/")[1]) in keys]
    if len(scored) < 2 or len({(r["link"], r["generation"]) for r in scored}) != 1:
        raise ValueError("expected one continuously scored link")
    if any(b["sequence"] != a["sequence"] + 1 for a, b in zip(scored, scored[1:])):
        raise ValueError("score sequence discontinuity")
    alerts, next_alert, previous = 0, 0, False
    for r in scored:
        failing = r["class"] == 2
        if failing and previous and r["sequence"] >= next_alert:
            alerts += 1
            next_alert = r["sequence"] + 15
        previous = failing
    return {"source_sha256": report["source_sha256"], "model_weights_sha256": report["model_weights_sha256"],
            "scored_quiet_rows": len(scored), "classes": dict(sorted(Counter(r["class"] for r in scored).items())),
            "first_sequence":scored[0]["sequence"], "last_sequence":scored[-1]["sequence"],
            "elapsed_seconds":(scored[-1]["uptime_ms"] - scored[0]["uptime_ms"])/1000,
            "false_alerts":alerts, "scores_sha256":hashlib.sha256(scores_path.read_bytes()).hexdigest(),
            "labels_sha256":hashlib.sha256(labels_path.read_bytes()).hexdigest()}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("labels", type=Path)
    parser.add_argument("scores", type=Path)
    parser.add_argument("report", type=Path)
    args = parser.parse_args()
    print(json.dumps(summary(args.labels, args.scores, args.report), indent=2))
