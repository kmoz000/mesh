"""Fit a synthetic-only V2 ablation without unobservable abrupt-warning targets."""
import argparse
from pathlib import Path
import subprocess
import hashlib
import json

import numpy as np
from train import CAUSES, fit, observations

TRAIN_SEEDS = (392731, 514819)
DEV_SEED = 675239
HOLDOUT_SEED = 846091
PER_SEED = 600


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("exe", type=Path)
    parser.add_argument("work", type=Path)
    args = parser.parse_args()
    args.work.mkdir(exist_ok=True, parents=True)
    matrices = [
        observations(args.exe, seed, PER_SEED, args.work / f"train-{seed}.csv")
        for seed in TRAIN_SEEDS
    ]
    rows = np.concatenate(matrices)
    abrupt = (rows[:, 0] // 10) % len(CAUSES) == CAUSES.index("abrupt_loss")
    unobservable = abrupt & (rows[:, 2] == 0) & (rows[:, 3] == 2)
    payload, counts = fit(rows[~unobservable])
    weights = args.work / "precursor.raw"
    weights.write_bytes(payload)
    bundle = subprocess.check_output([str(args.exe), "-pack", str(weights)])
    (args.work / "precursor.bundle").write_bytes(bundle)
    result = {
        "train_seeds": TRAIN_SEEDS, "development_seed": DEV_SEED,
        "sealed_seed": HOLDOUT_SEED, "episodes_per_seed": PER_SEED,
        "excluded_abrupt_warning_rows": int(unobservable.sum()),
        "train_class_counts": counts, "numpy": np.__version__,
        "candidate_sha256": hashlib.sha256(bundle).hexdigest(),
    }
    (args.work / "fit.json").write_text(json.dumps(result, indent=2) + "\n")


if __name__ == "__main__":
    main()
