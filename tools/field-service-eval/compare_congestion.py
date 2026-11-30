"""Compare the live congestion head, a second frozen model and two baselines."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess

from evaluate import read_bytes


def comparisons(report, trace, reference_model, steady=None):
    if report.get("outcome") != "rolling_congestion":
        raise ValueError("expected a rolling congestion score")
    if hashlib.sha256(trace).hexdigest() != report["rf_sha256"]:
        raise ValueError("forecast rows and RF source do not match")
    rf = [json.loads(line)["rf"] for line in trace.splitlines()]
    rows = report["window_rows"]
    vectors = [rf[r["sequence"] - 1]["features_q8_8"] for r in rows]
    scored = subprocess.run(["go", "run", "./tools/field-v2-score", str(reference_model.resolve())],
                            input="".join(json.dumps({"features": f}) + "\n" for f in vectors),
                            cwd=Path(__file__).resolve().parents[2], capture_output=True,
                            text=True, check=True)
    reference = [int(line) for line in scored.stdout.splitlines()]
    if len(reference) != len(rows):
        raise ValueError("reference scorer returned an incomplete trace")
    scores = {
        "live_congestion_head": [r["scores"]["frozen"] for r in rows],
        "previous_frozen_model": reference,
        "traffic_present": [int(any(f[mask] and f[channel] >= 1 for channel, mask in
                                    ((11, 25), (12, 26)))) if f[25] or f[26] else None for f in vectors],
        "always_healthy": [0] * len(rows),
    }
    results = {}
    for name, forecasts in scores.items():
        eligible, warned, leads = set(), set(), {}
        negative = false = positive = hits = steady_negative = steady_false = 0
        for row, forecast in zip(rows, forecasts, strict=True):
            if forecast is None:
                continue
            warning = forecast >= 1
            if row["outcome"] == "positive":
                onset = row["onset_uptime_ms"]
                eligible.add(onset)
                positive += 1
                if warning:
                    hits += 1
                    warned.add(onset)
                    leads[onset] = max(leads.get(onset, 0), onset - row["uptime_ms"])
            elif row["outcome"] == "negative":
                negative += 1
                false += warning
                if steady and steady[0] <= row["uptime_ms"] < steady[1]:
                    steady_negative += 1
                    steady_false += warning
        results[name] = dict(eligible_episodes=len(eligible), episodes_warned=len(warned),
                             unobservable_episodes=report["service_onsets"]-len(eligible),
                             earliest_warning_lead_ms=[round(leads[k], 2) for k in sorted(leads)],
                             positive_windows=positive, positive_warnings=hits,
                             negative_windows=negative, false_warnings=false)
        if steady:
            results[name].update(steady_negative_windows=steady_negative, steady_false_warnings=steady_false)
    return dict(rf_sha256=report["rf_sha256"], service_sha256=report["service_sha256"],
                reference_bundle_sha256=hashlib.sha256(reference_model.read_bytes()).hexdigest(),
                live_weights_sha256=report["model_sha256"], windows=report["windows"],
                observed_episodes=report["service_onsets"], service_attempts=report["service_attempts"],
                models=results)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("score", "rf", "reference-model"):
        parser.add_argument("--" + name, required=True, type=Path)
    parser.add_argument("--markers", type=Path,
                        help="collection script's same-boot steady control boundaries")
    args = parser.parse_args()
    limits = None
    if args.markers:
        times = {}
        for line in read_bytes(args.markers).decode().splitlines():
            key, _, uptime = line.split()
            times[key] = float(uptime.removeprefix("uptime=")) * 1000
        limits = (times["steady-moderate.start"], times["steady-moderate.end.rc=0"])
    result = comparisons(json.loads(read_bytes(args.score)), read_bytes(args.rf),
                         args.reference_model, limits)
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
