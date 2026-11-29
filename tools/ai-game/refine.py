#!/usr/bin/env python3
"""Development-only tuning of a research alarm; fresh-seed synthetic evaluation."""

import argparse
import hashlib
import json
from pathlib import Path

import numpy as np

from simulate import SCHEMA, TICK_SECONDS
from train import load_rows

COOLDOWN_TICKS = 15
LEAD_WINDOW_TICKS = 15
BUDGET_PER_DAY = 5.0
FADE_RECALL_MIN = 0.5


def sha256(path):
    with path.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def episodes(rows):
    grouped = {}
    for row in rows:
        grouped.setdefault((row["world_seed"], row["episode"]), []).append(row)
    for sequence in grouped.values():
        sequence.sort(key=lambda r: r["tick"])
    return list(grouped.values())


def incident_starts(sequence):
    """A fresh outage needs 30 clean seconds since the previous outage tick."""
    starts = []
    previous_outage = -COOLDOWN_TICKS - 1
    for i, row in enumerate(sequence):
        if row["outage"]:
            if i - previous_outage > COOLDOWN_TICKS:
                starts.append(i)
            previous_outage = i
    return starts


def trend_scores(sequence, lag, drop, rssi_ceiling):
    ema = [row["features"][2] for row in sequence]
    return [int(i >= lag and ema[i - lag] - ema[i] >= drop and
                row["features"][0] <= rssi_ceiling)
            for i, row in enumerate(sequence)]


def evaluate(grouped, lag, drop, rssi_ceiling):
    hits = false_alarms = total = exposure = 0
    leads = []
    by_scenario = {}
    for sequence in grouped:
        scenario = sequence[0]["scenario"]
        part = by_scenario.setdefault(scenario, dict(events=0, hits=0, false_alarms=0))
        starts = incident_starts(sequence)
        scores = trend_scores(sequence, lag, drop, rssi_ceiling)
        alarms = []
        cooldown = -1
        armed = True
        healthy_ticks = 0
        for i in range(1, len(sequence)):
            healthy_ticks = healthy_ticks + 1 if sequence[i]["features"][0] > rssi_ceiling else 0
            if not armed and healthy_ticks >= COOLDOWN_TICKS:
                armed = True
            if i < cooldown or sequence[i]["outage"]:
                continue
            if armed and scores[i] and scores[i - 1]:
                alarms.append(i)
                cooldown = i + COOLDOWN_TICKS
                armed = False
        matched = set()
        for start in starts:
            eligible = [i for i, alarm in enumerate(alarms)
                        if i not in matched and start - LEAD_WINDOW_TICKS <= alarm < start]
            if eligible:
                alarm_index = min(eligible)
                matched.add(alarm_index)
                hits += 1
                part["hits"] += 1
                leads.append((start - alarms[alarm_index]) * TICK_SECONDS)
        misses = len(alarms) - len(matched)
        false_alarms += misses
        part["false_alarms"] += misses
        total += len(starts)
        part["events"] += len(starts)
        exposure += sum(not row["outage"] for row in sequence) * TICK_SECONDS / 86400
    return dict(outage_events=total, predicted_events=hits,
                outage_recall=round(hits / total, 5) if total else None,
                false_alarms=false_alarms,
                false_alarms_per_router_day=round(false_alarms / exposure, 4),
                alarm_precision=round(hits / (hits + false_alarms), 5) if hits + false_alarms else None,
                median_lead_seconds=round(float(np.median(leads)), 2) if leads else None,
                by_scenario={name: dict(**part, recall=round(part["hits"] / part["events"], 5)
                                               if part["events"] else None)
                             for name, part in sorted(by_scenario.items())})


def candidates():
    # Fixed search space, scored on development episodes only.
    for lag in (3, 4, 5, 6, 8):
        for drop in (0.03, 0.04, 0.05, 0.06, 0.07, 0.08, 0.09, 0.10, 0.12):
            for ceiling in (0.35, 0.45, 0.55, 0.65, 1.0):
                yield lag, drop, ceiling


def choose(grouped):
    curve = []
    for lag, drop, ceiling in candidates():
        metrics = evaluate(grouped, lag, drop, ceiling)
        curve.append(dict(lag=lag, drop=drop, rssi_ceiling=ceiling, metrics=metrics))
    eligible = [item for item in curve if item["metrics"]["false_alarms_per_router_day"] <= BUDGET_PER_DAY]
    pool = eligible or curve
    selected = max(pool, key=lambda item: (
        item["metrics"]["by_scenario"]["fade"]["recall"] or 0,
        item["metrics"]["outage_recall"] or 0,
        -item["metrics"]["false_alarms_per_router_day"],
        -item["lag"], -item["drop"], -item["rssi_ceiling"]))
    return selected, curve


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--data", required=True, type=Path)
    parser.add_argument("--sealed-test", required=True, type=Path)
    parser.add_argument("--report", required=True, type=Path)
    args = parser.parse_args()
    if args.data.resolve() == args.sealed_test.resolve():
        parser.error("development and sealed paths must differ")
    development = load_rows(args.data)
    selected, curve = choose(episodes(development["dev"]))
    # No candidate or threshold changes after this line: open the unseen seed once.
    sealed = load_rows(args.sealed_test)
    development_seeds = {r["world_seed"] for split in ("train", "dev") for r in development[split]}
    test_seeds = {r["world_seed"] for r in sealed["test"]}
    if development_seeds & test_seeds or 20261201 in test_seeds:
        raise ValueError("sealed test must use a fresh seed")
    params = {key: selected[key] for key in ("lag", "drop", "rssi_ceiling")}
    test = evaluate(episodes(sealed["test"]), **params)
    fade_recall = test["by_scenario"]["fade"]["recall"] or 0
    passed = test["false_alarms_per_router_day"] <= BUDGET_PER_DAY and fade_recall >= FADE_RECALL_MIN and (test["median_lead_seconds"] or 0) >= 2
    descriptor = dict(schema=SCHEMA, algorithm="ema-decline-and-rssi-v1", params=params,
                      two_positive_ticks=True, cooldown_ticks=COOLDOWN_TICKS,
                      rearm_after_healthy_ticks=COOLDOWN_TICKS,
                      incident_clean_ticks=COOLDOWN_TICKS, lead_window_ticks=LEAD_WINDOW_TICKS)
    report = dict(evidence="synthetic simulation only", research_only=True,
                  development_world_seed=sorted(development_seeds), sealed_world_seed=sorted(test_seeds),
                  development_sha256=sha256(args.data), sealed_sha256=sha256(args.sealed_test),
                  descriptor=descriptor,
                  descriptor_sha256=hashlib.sha256(json.dumps(descriptor, sort_keys=True, separators=(",", ":")).encode()).hexdigest(),
                  selection="maximize fade recall then total recall subject to <=5 false alarms per simulated router-day on development; fixed grid and tie-breaks",
                  development=selected["metrics"], sealed_test=test,
                  development_budget_met=bool([item for item in curve if item["metrics"]["false_alarms_per_router_day"] <= BUDGET_PER_DAY]),
                  synthetic_acceptance_passed=passed, development_curve=curve,
                  limitation="Invented RF/traffic formulas; no field qualification or device deployment")
    args.report.parent.mkdir(parents=True, exist_ok=True)
    args.report.write_text(json.dumps(report, indent=2, sort_keys=True) + "\n")
    print(json.dumps({key: report[key] for key in ("descriptor", "development", "sealed_test", "synthetic_acceptance_passed")}, sort_keys=True))


if __name__ == "__main__":
    main()
