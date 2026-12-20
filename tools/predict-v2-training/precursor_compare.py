"""Calibrate on a development world and evaluate exactly once on a fresh world."""
import argparse
import hashlib
import json
from pathlib import Path

import numpy as np
from precursor_fit import DEV_SEED, HOLDOUT_SEED, PER_SEED
from train import metrics, observations

FROZEN_SHA = "7c39c50f96254c9d0a80261172634cf07d15a0158dcfb5ee06aa19c8b876eff4"
BUDGET = 5
DISABLED = 2**31 - 1
MARGINS = [1, 16, 32, 64, 128, 256, 384, 512, 768, 1024, 1536, 2048, 4096, DISABLED]
SYSTEMS = {"frozen": (4, MARGINS), "precursor": (5, MARGINS), "rules": (6, [1, 2, DISABLED])}


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def evaluate(rows, column, threshold):
    scored = rows[:, :5].copy()
    scored[:, 4] = 2 * (rows[:, column] >= threshold)
    return metrics(scored)


def select(rows, column, thresholds):
    # Both models and the teacher compete on the same observable episodes.
    options = []
    for threshold in thresholds:
        result = evaluate(rows, column, threshold)
        if result["false_alerts_per_router_day"] <= BUDGET:
            hits = result["by_scenario"]["fade"]["hits"]
            options.append((hits, -result["false_alerts"], -threshold, threshold, result))
    _, _, _, threshold, result = max(options, key=lambda item: item[:3])
    return threshold, result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["calibrate", "evaluate"])
    parser.add_argument("exe", type=Path)
    parser.add_argument("frozen", type=Path)
    parser.add_argument("work", type=Path)
    args = parser.parse_args()
    candidate = args.work / "precursor.bundle"
    fit = json.loads((args.work / "fit.json").read_text())
    if digest(args.frozen) != FROZEN_SHA or digest(candidate) != fit["candidate_sha256"]:
        raise ValueError("model digest mismatch")
    sealed = args.work / "operating-points.json"
    if args.mode == "calibrate":
        seed = DEV_SEED
        if sealed.exists():
            raise ValueError("operating points already frozen")
        report = dict(fit=fit, frozen_sha256=FROZEN_SHA, false_alert_budget_per_day=BUDGET)
    else:
        seed = HOLDOUT_SEED
        report = json.loads(sealed.read_text())
        if report["fit"] != fit or report["frozen_sha256"] != FROZEN_SHA:
            raise ValueError("operating points belong to different trained weights")
    csv = args.work / f"comparison-{seed}.csv"
    if csv.exists():
        raise ValueError("use a fresh work directory for an independent reproduction")
    rows = observations(args.exe, seed, PER_SEED, csv, args.frozen, candidate)
    shared = rows[rows[:, 6] >= 0]
    if len(np.unique(shared[:, 0])) != PER_SEED // 2:
        raise ValueError("unexpected common teacher coverage")
    stage = dict(seed=seed, scored_file_sha256=digest(csv), all_windows=len(rows),
                 shared_windows=len(shared), shared_episodes=PER_SEED // 2, systems={})
    for name, (column, grid) in SYSTEMS.items():
        if args.mode == "calibrate":
            threshold, outcome = select(shared, column, grid)
        else:
            threshold = report["development"]["systems"][name]["threshold"]
            outcome = evaluate(shared, column, threshold)
        stage["systems"][name] = dict(threshold=threshold, shared=outcome)
        if args.mode == "evaluate":
            # Report uncapped operating points too, including the live rule severity.
            native = 2 if name == "rules" else 1
            stage["systems"][name]["shared_native"] = evaluate(shared, column, native)
            if name != "rules":
                stage["systems"][name]["all_episodes"] = evaluate(rows, column, threshold)
    if args.mode == "calibrate":
        report["development"] = stage
        output = sealed
    else:
        report["sealed"] = stage
        output = args.work / "synthetic-result.json"
    output.write_text(json.dumps(report, indent=2, sort_keys=True) + "\n")


if __name__ == "__main__":
    main()
