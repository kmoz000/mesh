#!/usr/bin/env python3
"""Offline synthetic-only MLP training and episode-level evaluation."""

import argparse
import gzip
import hashlib
import json
import math
from pathlib import Path

import numpy as np

from simulate import FEATURES, FORMULAS, HORIZON_TICKS, SCHEMA, TICK_SECONDS

LEAD_WINDOW_TICKS = 15  # credit a warning at most 30 seconds before outage


def load_rows(path):
    opener = gzip.open if path.suffix == ".gz" else open
    rows = {part: [] for part in ("train", "dev", "test")}
    with opener(path, "rt", encoding="utf-8") as source:
        for line in source:
            row = json.loads(line)
            if row.get("schema") != SCHEMA or len(row.get("features", [])) != len(FEATURES):
                raise ValueError("dataset schema or feature count mismatch")
            part = row["split"]
            if part not in rows or row["imminent"] not in (0, 1) or row["outage"] not in (0, 1):
                raise ValueError("invalid split or label")
            rows[part].append(row)
    if any(not part for part in rows.values()):
        raise ValueError("train, dev and test episodes are all required")
    train_ids = {(r["world_seed"], r["episode"]) for r in rows["train"]}
    dev_ids = {(r["world_seed"], r["episode"]) for r in rows["dev"]}
    test_ids = {(r["world_seed"], r["episode"]) for r in rows["test"]}
    if train_ids & dev_ids or train_ids & test_ids or dev_ids & test_ids:
        raise ValueError("episode leakage across splits")
    return rows


def arrays(rows):
    x = np.asarray([r["features"] for r in rows], dtype=np.float32)
    y = np.asarray([r["imminent"] for r in rows], dtype=np.float32)[:, None]
    if not np.isfinite(x).all() or (x < -1).any() or (x > 1).any():
        raise ValueError("nonfinite or out-of-range features")
    return x, y


def initialize(rng):
    return {
        "w1": (rng.standard_normal((20, 16)).astype(np.float32) * np.sqrt(2 / 20)),
        "b1": np.zeros((1, 16), dtype=np.float32),
        "w2": (rng.standard_normal((16, 8)).astype(np.float32) * np.sqrt(2 / 16)),
        "b2": np.zeros((1, 8), dtype=np.float32),
        "w3": (rng.standard_normal((8, 1)).astype(np.float32) * np.sqrt(2 / 8)),
        "b3": np.zeros((1, 1), dtype=np.float32),
    }


def predict(x, p):
    a = np.maximum(0, x @ p["w1"] + p["b1"])
    b = np.maximum(0, a @ p["w2"] + p["b2"])
    z = np.clip(b @ p["w3"] + p["b3"], -30, 30)
    return 1 / (1 + np.exp(-z))


def train(x, y, seed, epochs, batch):
    if y.sum() == 0 or y.sum() == len(y):
        raise ValueError("training requires both labels")
    rng = np.random.default_rng(seed)
    p = initialize(rng)
    m = {k: np.zeros_like(v) for k, v in p.items()}
    v = {k: np.zeros_like(v) for k, v in p.items()}
    positive_weight = min(30.0, float((len(y) - y.sum()) / y.sum()))
    step = 0
    for _ in range(epochs):
        for ids in np.array_split(rng.permutation(len(y)), max(1, math.ceil(len(y) / batch))):
            xb, yb = x[ids], y[ids]
            z1 = xb @ p["w1"] + p["b1"]
            a1 = np.maximum(z1, 0)
            z2 = a1 @ p["w2"] + p["b2"]
            a2 = np.maximum(z2, 0)
            output = 1 / (1 + np.exp(-np.clip(a2 @ p["w3"] + p["b3"], -30, 30)))
            dz3 = (output - yb) * np.where(yb == 1, positive_weight, 1) / len(ids)
            grad = {"w3": a2.T @ dz3, "b3": dz3.sum(axis=0, keepdims=True)}
            dz2 = (dz3 @ p["w3"].T) * (z2 > 0)
            grad["w2"], grad["b2"] = a1.T @ dz2, dz2.sum(axis=0, keepdims=True)
            dz1 = (dz2 @ p["w2"].T) * (z1 > 0)
            grad["w1"], grad["b1"] = xb.T @ dz1, dz1.sum(axis=0, keepdims=True)
            step += 1
            for k in p:
                m[k] = 0.9 * m[k] + 0.1 * grad[k]
                v[k] = 0.999 * v[k] + 0.001 * grad[k] * grad[k]
                p[k] -= 0.001 * (m[k] / (1 - 0.9 ** step)) / (np.sqrt(v[k] / (1 - 0.999 ** step)) + 1e-8)
    return p, positive_weight


def episode_metrics(rows, probs, threshold):
    # Two positive samples plus a 30 s cooldown mirror a bounded on-device hint.
    by_episode = {}
    for row, prob in zip(rows, probs):
        by_episode.setdefault(row["episode"], []).append((row, float(prob)))
    events = hits = false_alarms = 0
    leads = []
    by_cause = {}
    for episode in by_episode.values():
        episode.sort(key=lambda x: x[0]["tick"])
        cause = episode[0][0]["scenario"]
        cause_counts = by_cause.setdefault(cause, {"events": 0, "hits": 0, "false_alarms": 0})
        raw_starts = [i for i, (row, _) in enumerate(episode) if row["outage"] and (i == 0 or not episode[i - 1][0]["outage"])]
        starts = []
        for onset in raw_starts:
            if not starts or onset - starts[-1] >= LEAD_WINDOW_TICKS:
                starts.append(onset)  # one incident for flaps within 30 seconds
        events += len(starts)
        cause_counts["events"] += len(starts)
        alarms = []
        cooldown = -1
        for i in range(1, len(episode)):
            if i < cooldown or episode[i][0]["outage"]:
                continue
            if episode[i][1] >= threshold and episode[i - 1][1] >= threshold:
                alarms.append(i)
                cooldown = i + 15
        matched = set()
        for start in starts:
            eligible = [a for a in alarms if start - LEAD_WINDOW_TICKS <= a < start and a not in matched]
            if eligible:
                a = min(eligible)
                matched.add(a)
                hits += 1
                cause_counts["hits"] += 1
                leads.append((start - a) * TICK_SECONDS)
        false_alarms += len(alarms) - len(matched)
        cause_counts["false_alarms"] += len(alarms) - len(matched)
    exposure_days = sum(not r["outage"] for r in rows) * TICK_SECONDS / 86400
    return dict(outage_events=events, predicted_events=hits,
                outage_recall=round(hits / events, 5) if events else None,
                false_alarms=false_alarms,
                alarm_precision=round(hits / (hits + false_alarms), 5) if hits + false_alarms else None,
                false_alarms_per_router_day=round(false_alarms / exposure_days, 4),
                median_lead_seconds=round(float(np.median(leads)), 2) if leads else None,
                by_scenario={k: dict(**v, recall=round(v["hits"] / v["events"], 5) if v["events"] else None)
                             for k, v in sorted(by_cause.items())})


def choose_threshold(rows, probs):
    choices = [(float(x), episode_metrics(rows, probs, float(x))) for x in np.arange(0.1, 0.96, 0.05)]
    # Predeclare a synthetic false-alarm budget; maximize event recall within it.
    eligible = [x for x in choices if x[1]["false_alarms_per_router_day"] <= 5]
    if eligible:
        return max(eligible, key=lambda x: (x[1]["outage_recall"] or 0, -x[1]["false_alarms_per_router_day"]))
    return min(choices, key=lambda x: (x[1]["false_alarms_per_router_day"], -(x[1]["outage_recall"] or 0)))


def curve(rows, probs):
    return [{"threshold": round(float(x), 3), **episode_metrics(rows, probs, float(x))}
            for x in np.arange(0.1, 0.96, 0.05)]


def deterministic_rule_score(row):
    """Research proxy for the six current rules using game feature units."""
    f = row["features"]
    return float(f[1] < -12 / 30 or f[3] > 0.4 or f[4] > 0.1 or
                 f[5] < 0.25 or f[9] > 0.4 or f[0] <= 25 / 70)


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--data", type=Path, required=True)
    ap.add_argument("--sealed-test", type=Path, required=True,
                    help="a separately seeded game world; only its test episodes are read")
    ap.add_argument("--report", type=Path, required=True)
    ap.add_argument("--model", type=Path, required=True)
    ap.add_argument("--seed", type=int, default=913)
    ap.add_argument("--epochs", type=int, default=50)
    ap.add_argument("--batch", type=int, default=2048)
    args = ap.parse_args()
    if args.epochs < 1 or args.batch < 16:
        ap.error("epochs >= 1 and batch >= 16 required")
    rows = load_rows(args.data)
    sealed = load_rows(args.sealed_test)
    development_seeds = {r["world_seed"] for part in ("train", "dev") for r in rows[part]}
    sealed_seeds = {r["world_seed"] for r in sealed["test"]}
    if development_seeds & sealed_seeds:
        raise ValueError("sealed test world reuses a development seed")
    x_train, y_train = arrays(rows["train"])
    p, weight = train(x_train, y_train, args.seed, args.epochs, args.batch)
    dev_probs = predict(arrays(rows["dev"])[0], p)[:, 0]
    threshold, dev_result = choose_threshold(rows["dev"], dev_probs)
    test_probs = predict(arrays(sealed["test"])[0], p)[:, 0]
    test_result = episode_metrics(sealed["test"], test_probs, threshold)
    rule_dev = episode_metrics(rows["dev"], [deterministic_rule_score(r) for r in rows["dev"]], 0.5)
    rule_test = episode_metrics(sealed["test"],
                                [deterministic_rule_score(r) for r in sealed["test"]], 0.5)
    descriptor = json.dumps(dict(schema=SCHEMA, features=FEATURES, formulas=FORMULAS,
                                 tick_seconds=TICK_SECONDS,
                                 horizon_ticks=HORIZON_TICKS, lead_window_ticks=LEAD_WINDOW_TICKS),
                            sort_keys=True, separators=(",", ":"))
    schema_hash = hashlib.sha256(descriptor.encode()).hexdigest()
    artifact = dict(research_only=True, schema=SCHEMA, schema_sha256=schema_hash,
                    architecture="20-16-8-1", seed=args.seed, epochs=args.epochs,
                    weights={k: v.tolist() for k, v in p.items()})
    bounds = dict(false_alarms_per_router_day_max=5.0,
                  predictable_fade_recall_min=0.5, median_lead_seconds_min=2.0)
    fade = test_result["by_scenario"]["fade"]
    passed = (test_result["false_alarms_per_router_day"] <= bounds["false_alarms_per_router_day_max"] and
              (fade["recall"] or 0) >= bounds["predictable_fade_recall_min"] and
              (test_result["median_lead_seconds"] or 0) >= bounds["median_lead_seconds_min"])
    report = dict(evidence="synthetic simulation only", schema=SCHEMA, schema_sha256=schema_hash,
                  world_seeds=dict(development=sorted(development_seeds), sealed_test=sorted(sealed_seeds)),
                  rows={"train": len(rows["train"]), "dev": len(rows["dev"]),
                        "sealed_test": len(sealed["test"])}, train_positive=int(y_train.sum()),
                  positive_class_weight=round(weight, 3), threshold=round(threshold, 3),
                  synthetic_acceptance_bounds=bounds, synthetic_acceptance_passed=passed,
                  development_budget_met=dev_result["false_alarms_per_router_day"] <= 5.0,
                  dev=dev_result, dev_curve=curve(rows["dev"], dev_probs),
                  deterministic_rule_baseline=dict(dev=rule_dev, held_out_test=rule_test,
                      approximation="six wmeshd thresholds mapped to synthetic feature units; not Go CheckRules"),
                  held_out_test=test_result, held_out_test_curve=curve(sealed["test"], test_probs),
                  limitation="No T2 field accuracy or deployable wmeshd model bundle")
    args.model.parent.mkdir(parents=True, exist_ok=True)
    args.report.parent.mkdir(parents=True, exist_ok=True)
    args.model.write_text(json.dumps(artifact, sort_keys=True, separators=(",", ":")) + "\n")
    args.report.write_text(json.dumps(report, sort_keys=True, indent=2) + "\n")
    print(json.dumps({k: report[k] for k in ("schema", "schema_sha256", "threshold",
                                             "synthetic_acceptance_passed", "development_budget_met",
                                             "dev", "held_out_test", "deterministic_rule_baseline")},
                     sort_keys=True))


if __name__ == "__main__":
    main()
