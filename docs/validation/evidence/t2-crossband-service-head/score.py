#!/usr/bin/env python3
"""Replay a fixed 6 GHz head on archived 5 GHz station telemetry and independent echoes."""
import json
import subprocess
import sys
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(ROOT / "tools/field-service-eval"))
from evaluate import digest, evaluate, evaluate_congestion, validate_service

EVIDENCE = ROOT / "docs/validation/evidence"
CAPTURE = EVIDENCE / "t2-ai5-controlled-root-2026-11-30"
BASE = EVIDENCE / "v2-trained/synthetic.bundle"
HEAD = EVIDENCE / "t2-congestion-transfer-2026-11-30/congestion.bundle"
EXPECTED_HEAD = "be28803442a2e3a0db11c023719cfc6d7d9f5fb2ff3f694911f09d5350c4ff4e"


def predict(bundle, rows, verify_recording=False):
    command = ["go", "run", "./tools/field-v2-score", str(bundle)]
    if verify_recording:
        command.append("current-rules-rows")
    output = subprocess.run(command, cwd=ROOT, input=rows, capture_output=True, check=True)
    if verify_recording:
        return json.loads(output.stdout)
    return [json.loads(line) for line in output.stdout.splitlines()]


def summarize(evaluation, scores):
    episodes = evaluation["service_onset_uptime_ms"]
    eligible = set()
    results = {}
    for name in ('transfer', 'original', 'traffic', 'healthy', 'always_warn'):
        warned = {}
        warnings = Counter()
        counts = Counter()
        for row in evaluation["window_rows"]:
            outcome = row["outcome"]
            score = scores[row["uptime_ms"]][name]
            if outcome not in ("negative", "positive") or score is None:
                continue
            counts[outcome] += 1
            if score > 0:
                warnings[outcome] += 1
            if outcome == "positive":
                onset = row["onset_uptime_ms"]
                eligible.add(onset)
                if score > 0:
                    warned.setdefault(onset, row["uptime_ms"])
        results[name] = dict(positive_windows=counts["positive"],
                             positive_warnings=warnings["positive"],
                             negative_windows=counts["negative"],
                             false_warnings=warnings["negative"],
                             episode_leads_ms=[round(onset-warned[onset], 2)
                                               if onset in warned else None for onset in episodes])
    return dict(service_onsets_uptime_ms=episodes, windows=evaluation["windows"],
                episodes_with_eligible_rf=len(eligible), forecasts=results)


def main():
    if digest(HEAD.read_bytes()) != EXPECTED_HEAD:
        raise ValueError("expected frozen 6 GHz transfer model")
    labels = json.loads((CAPTURE / "censor.json").read_text())
    cutoff = labels["analysis_service_stop_uptime_ms"]
    service = (CAPTURE / "raw/service.jsonl").read_bytes()
    boot = labels["station_boot_id"]
    probes = validate_service(service, boot, "cawlan5", "198.18.88.5", "198.18.88.4:5202", True)
    included = [r for r in probes if r["uptime_ms"] < cutoff]
    # The official evaluators require verified per-row identity and ordinal.
    # Reset the Go rule student for each association segment; concatenate only
    # independently scored observations for the same boot and exact peer.
    all_rows = []
    scores = {}
    manifests = {}
    for path in sorted((CAPTURE / "raw").glob("predict-*.jsonl")):
        raw = path.read_bytes()
        manifests[path.name] = dict(sha256=digest(raw), rows=len(raw.splitlines()))
        if not raw:
            continue
        replay = predict(BASE, raw, verify_recording=True)
        recorded = [json.loads(line) for line in raw.splitlines()]
        if replay["raw_trace_sha256"] != digest(raw) or any(
            row["kernel_boot_id"] != boot or row["interface"] != "csta5" or row["ifindex"] != 227
            or row["rf"]["peer"] != "06:03:7f:12:46:46" for row in recorded
        ):
            raise ValueError("station identity or content differs from archived topology")
        available = [row for row in recorded if row["rf"]["score_available"]]
        inputs = b"".join(json.dumps({"features": row["rf"]["features_q8_8"]}).encode()+b"\n"
                          for row in available)
        for row, cls in zip(available, predict(HEAD, inputs), strict=True):
            rf = row["rf"]
            v = rf["features_q8_8"]
            traffic = int(any(v[m] and v[i] >= 1 for i, m in ((11, 25), (12, 26))))
            scores[row["uptime_ms"]] = dict(transfer=cls, original=rf["predicted_class"],
                                           traffic=traffic if v[25] or v[26] else None, healthy=0, always_warn=1)
        all_rows.extend(replay["rows"])
    if any(a["uptime_ms"] >= b["uptime_ms"] for a, b in zip(all_rows, all_rows[1:])):
        raise ValueError("segments out of monotonic order")
    if set(scores) != {r["uptime_ms"] for r in all_rows if r["scored"]}:
        raise ValueError("native recording and checked replay disagree on coverage")
    replay.update(rows=all_rows)
    provenance = dict(service_sha256=digest(service), service_stop_uptime_ms=cutoff)
    metrics = {}
    for key, measure in (("rolling_congestion", evaluate_congestion), ("abrupt_outage", evaluate)):
        metrics[key] = summarize(measure(replay, included, "holdout", provenance), scores)
    result = dict(segments=manifests, service_sha256=digest(service), baseline_sha256=digest(BASE.read_bytes()),
                  head_sha256=EXPECTED_HEAD, service_cutoff_uptime_ms=cutoff, included_probes=len(included),
                  total_probes=len(probes), warmup_rows=len(all_rows)-len(scores), scored_rows=len(scores),
                  failed_echoes=sum(not p["echo_ok"] for p in included),
                  slow_successful_echoes=sum(p["echo_ok"] and p["elapsed_ms"] > 10 for p in included),
                  transfer_classes_all_scored=dict(Counter(row["transfer"] for row in scores.values())),
                  metrics=metrics)
    print(json.dumps(result, indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
