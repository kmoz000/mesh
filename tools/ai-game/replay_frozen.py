"""Replay three frozen research alarms together on an independently seeded world."""
import argparse
import hashlib
import json
from pathlib import Path

import numpy as np

import refine
import temporal
import train
from simulate import CAUSES, make_episode


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--seed", type=int, required=True)
    parser.add_argument("--episodes", type=int, default=1200)
    parser.add_argument("--ticks", type=int, default=180)
    parser.add_argument("--artifacts", type=Path, required=True)
    args = parser.parse_args()
    if args.episodes < 60 or args.ticks < 40:
        parser.error("need at least 60 episodes and 40 ticks")
    files = ("research-model.json", "report.json", "temporal-model.json",
             "temporal-report.json", "refined-report.json")
    hashes = {}
    models = {}
    for name in files:
        raw = (args.artifacts / name).read_bytes()
        hashes[name] = hashlib.sha256(raw).hexdigest()
        models[name] = json.loads(raw)
    temporal_model = models["temporal-model.json"]
    rule = models["refined-report.json"]
    previous = set(temporal_model["development_seed"] + rule["development_world_seed"]
                   + rule["sealed_world_seed"] + models["temporal-report.json"]["sealed_seed"])
    for seeds in models["report.json"]["world_seeds"].values():
        previous.update(seeds)
    if args.seed in previous:
        parser.error("seed already used for model development or testing")
    grouped = [list(make_episode(args.seed, i, args.ticks)) for i in range(args.episodes)]
    rows = [row for seq in grouped for row in seq]
    dense = {k: np.asarray(v, dtype=np.float32)
             for k, v in models["research-model.json"]["weights"].items()}
    probs = train.predict(train.arrays(rows)[0], dense)[:, 0]
    model = {k: np.asarray(temporal_model[k], dtype=np.float32)
             for k in ("mean", "scale", "weights")}
    scores = np.concatenate([temporal.predict(temporal.temporal_features(seq), model) for seq in grouped])
    results = dict(
        research_mlp=train.episode_metrics(rows, probs, models["report.json"]["threshold"]),
        temporal=temporal.evaluate(grouped, scores, temporal_model["threshold"]),
        deterministic=refine.evaluate(grouped, **rule["descriptor"]["params"]))
    for metrics in results.values():
        assert set(metrics["by_scenario"]) == set(CAUSES)
    print(json.dumps(dict(seed=args.seed, episodes=args.episodes, ticks=args.ticks, rows=len(rows),
                          evidence="synthetic replay of frozen research models",
                          source_sha256=hashes, results=results), indent=2))


if __name__ == "__main__":
    main()
