#!/usr/bin/env python3
"""Compact temporal RF alarm experiment; synthetic data only, never on device.

Fit and evaluate are separate commands so the model can be committed before a
fresh world is generated. No feature uses future samples or scenario labels.
"""

import argparse
import hashlib
import json
import time
from pathlib import Path

import numpy as np

from refine import BUDGET_PER_DAY, COOLDOWN_TICKS, FADE_RECALL_MIN, LEAD_WINDOW_TICKS, episodes, incident_starts
from simulate import SCHEMA, TICK_SECONDS
from train import load_rows

FEATURES = ("rssi", "ema", "ema_drop_3", "ema_drop_6", "ema_drop_10",
            "retry", "failure", "tx_phy_fraction", "busy", "noise",
            "inactive", "duration_available")
TRAIN_SEED = 2317
THRESHOLDS = tuple(round(x, 2) for x in np.arange(0.05, 0.96, 0.05))


def temporal_features(sequence):
    result = []
    for i, row in enumerate(sequence):
        f = row["features"]
        ema = f[2]
        result.append([f[0], ema, *(sequence[max(0, i - lag)]["features"][2] - ema
                                     for lag in (3, 6, 10)),
                       f[3], f[4], f[5], f[12], f[13], f[9], f[16]])
    return np.asarray(result, dtype=np.float32)


def materialize(rows):
    grouped = episodes(rows)
    return grouped, np.concatenate([temporal_features(s) for s in grouped]), np.asarray(
        [r["imminent"] for s in grouped for r in s], dtype=np.float32)


def fit(x, y):
    """Deterministic weighted logistic model with 13 float32 parameters."""
    mean = x.mean(axis=0)
    scale = np.maximum(x.std(axis=0), 0.05)
    z = np.clip((x - mean) / scale, -8, 8)
    rng = np.random.default_rng(TRAIN_SEED)
    w = np.zeros(z.shape[1] + 1, dtype=np.float64)
    weight = min(30.0, float((len(y) - y.sum()) / y.sum()))
    for _ in range(30):
        for ids in np.array_split(rng.permutation(len(y)), max(1, len(y) // 2048)):
            xb, yb = z[ids], y[ids]
            p = 1 / (1 + np.exp(-np.clip(xb @ w[:-1] + w[-1], -30, 30)))
            error = (p - yb) * np.where(yb > 0, weight, 1)
            w[:-1] -= 0.025 * (xb.T @ error / len(ids) + 0.001 * w[:-1])
            w[-1] -= 0.025 * error.mean()
    return mean.astype(np.float32), scale.astype(np.float32), w.astype(np.float32), weight


def predict(x, model):
    z = np.clip((x - model["mean"]) / model["scale"], -8, 8)
    return 1 / (1 + np.exp(-np.clip(z @ model["weights"][:-1] + model["weights"][-1], -30, 30)))


def evaluate(grouped, scores, threshold, baseline=False):
    hits = false = events = exposure_ticks = 0
    leads = []
    scenarios = {}
    offset = 0
    for seq in grouped:
        local = scores[offset:offset + len(seq)]
        offset += len(seq)
        starts = incident_starts(seq)
        part = scenarios.setdefault(seq[0]["scenario"], {"events": 0, "hits": 0, "false_alarms": 0})
        alarms = []
        armed = True
        cooldown = -1
        healthy = 0
        for i in range(1, len(seq)):
            healthy = healthy + 1 if seq[i]["features"][0] > 0.35 else 0
            if not armed and healthy >= COOLDOWN_TICKS:
                armed = True
            if i < cooldown or seq[i]["outage"]:
                continue
            if armed and local[i] >= threshold and local[i - 1] >= threshold:
                alarms.append(i)
                cooldown = i + COOLDOWN_TICKS
                armed = False
        matched = set()
        for start in starts:
            eligible = [j for j, alarm in enumerate(alarms)
                        if j not in matched and start - LEAD_WINDOW_TICKS <= alarm < start]
            if eligible:
                j = min(eligible)
                matched.add(j)
                hits += 1
                part["hits"] += 1
                leads.append((start - alarms[j]) * TICK_SECONDS)
        misses = len(alarms) - len(matched)
        false += misses
        part["false_alarms"] += misses
        events += len(starts)
        part["events"] += len(starts)
        exposure_ticks += sum(not r["outage"] for r in seq)
    assert offset == len(scores)
    return {"events": events, "hits": hits, "outage_recall": round(hits / events, 5) if events else None,
            "false_alarms": false, "false_alarms_per_router_day": round(false * 86400 / (exposure_ticks * TICK_SECONDS), 4),
            "median_lead_seconds": float(np.median(leads)) if leads else None,
            "by_scenario": {key: dict(value, recall=round(value["hits"] / value["events"], 5)
                                      if value["events"] else None) for key, value in sorted(scenarios.items())}}


def rule_scores(grouped):
    # Previously frozen deterministic EMA rule from refine.py; same alarm policy.
    return np.asarray([int(i >= 3 and seq[i-3]["features"][2] - row["features"][2] >= 0.09
                           and row["features"][0] <= 0.35)
                       for seq in grouped for i, row in enumerate(seq)], dtype=np.float32)


def sha256(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def fit_command(args):
    data = load_rows(args.data)
    train_group, x, y = materialize(data["train"])
    dev_group, dx, _ = materialize(data["dev"])
    if not 0 < y.sum() < len(y):
        raise ValueError("training needs positive and negative samples")
    mean, scale, weights, positive_weight = fit(x, y)
    model = {"mean": mean, "scale": scale, "weights": weights}
    scores = predict(dx, model)
    curve = [(t, evaluate(dev_group, scores, t)) for t in THRESHOLDS]
    eligible = [(t, m) for t, m in curve if m["false_alarms_per_router_day"] <= BUDGET_PER_DAY]
    pool = eligible or curve
    threshold, chosen = max(pool, key=lambda item: (
        item[1]["by_scenario"]["fade"]["recall"] or 0,
        item[1]["outage_recall"] or 0,
        -item[1]["false_alarms_per_router_day"], item[0]))
    artifact = {"research_only": True, "schema": SCHEMA, "model": "temporal-logistic-12-v1",
                "feature_names": FEATURES, "mean": mean.tolist(), "scale": scale.tolist(),
                "weights": weights.tolist(), "threshold": threshold,
                "alarm": {"consecutive_ticks": 2, "cooldown_ticks": COOLDOWN_TICKS,
                          "rearm_healthy_ticks": COOLDOWN_TICKS, "lead_window_ticks": LEAD_WINDOW_TICKS},
                "training_seed": TRAIN_SEED, "training_rows": len(train_group) * len(train_group[0]),
                "positive_weight": positive_weight, "development_sha256": sha256(args.data),
                "development_seed": sorted({r["world_seed"] for r in data["train"] + data["dev"]}),
                "development_metrics": chosen,
                "development_rule": evaluate(dev_group, rule_scores(dev_group), 0.5),
                "selection": "fixed 0.05..0.95 threshold grid; maximize fade recall, then all recall under <=5 false alarms/router-day; fixed tie breaks",
                "deployment": "forbidden; synthetic research only"}
    args.model.parent.mkdir(parents=True, exist_ok=True)
    args.model.write_text(json.dumps(artifact, sort_keys=True, separators=(",", ":")) + "\n")
    print(json.dumps({"model": str(args.model), "threshold": threshold,
                      "development": chosen, "rule": artifact["development_rule"]}, sort_keys=True))


def evaluate_command(args):
    artifact = json.loads(args.model.read_text())
    if artifact["schema"] != SCHEMA or artifact["model"] != "temporal-logistic-12-v1" or tuple(artifact["feature_names"]) != FEATURES:
        raise ValueError("unsupported model or feature schema")
    data = load_rows(args.sealed_test)
    test = data["test"]
    test_seeds = {r["world_seed"] for r in test}
    if test_seeds & set(artifact["development_seed"]):
        raise ValueError("holdout seed overlaps development")
    grouped, x, _ = materialize(test)
    model = {k: np.asarray(artifact[k], dtype=np.float32) for k in ("mean", "scale", "weights")}
    start = time.perf_counter_ns()
    scores = predict(x, model)
    elapsed = time.perf_counter_ns() - start
    result = evaluate(grouped, scores, artifact["threshold"])
    rule = evaluate(grouped, rule_scores(grouped), 0.5)
    fade = result["by_scenario"]["fade"]["recall"] or 0
    passed = (result["false_alarms_per_router_day"] <= BUDGET_PER_DAY
              and fade >= FADE_RECALL_MIN and (result["median_lead_seconds"] or 0) >= 2)
    report = {"evidence": "synthetic simulation only", "research_only": True,
              "development_model_sha256": sha256(args.model), "sealed_world_sha256": sha256(args.sealed_test),
              "sealed_seed": sorted(test_seeds), "sealed_rows": len(test),
              "gate": {"max_false_alarms_per_router_day": BUDGET_PER_DAY,
                       "min_fade_recall": FADE_RECALL_MIN, "min_median_lead_seconds": 2},
              "synthetic_acceptance_passed": passed, "temporal_model": result,
              "frozen_deterministic_rule": rule,
              "model_float32_parameter_bytes": 4 * (len(FEATURES) * 3 + 1),
              "host_numpy_batch_ns_per_row": round(elapsed / len(x), 2),
              "latency_note": "host NumPy batch timing; not on-device inference latency",
              "limitation": "Invented RF formulas, no field qualification, no device deployment"}
    args.report.parent.mkdir(parents=True, exist_ok=True)
    args.report.write_text(json.dumps(report, sort_keys=True, indent=2) + "\n")
    print(json.dumps(report, sort_keys=True))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    fit_parser = sub.add_parser("fit")
    fit_parser.add_argument("--data", type=Path, required=True)
    fit_parser.add_argument("--model", type=Path, required=True)
    test_parser = sub.add_parser("evaluate")
    test_parser.add_argument("--model", type=Path, required=True)
    test_parser.add_argument("--sealed-test", type=Path, required=True)
    test_parser.add_argument("--report", type=Path, required=True)
    args = parser.parse_args()
    (fit_command if args.command == "fit" else evaluate_command)(args)


if __name__ == "__main__":
    main()
