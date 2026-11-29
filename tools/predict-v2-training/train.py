"""Fit once on synthetic episodes and evaluate a frozen integer V2 bundle."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import numpy as np

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "ai-game"))
from simulate import CAUSES, make_episode

TRAIN_SEED, TEST_SEED, INIT_SEED = 61521, 71343, 1024
TICKS = 120


def observations(exe, seed, episodes, csv, model=None, comparison=None):
    command = [str(exe)] + (["-model", str(model)] if model else [])
    if comparison is not None:
        command += ["-compare", str(comparison)]
    with csv.open("wb") as output, subprocess.Popen(command, stdin=subprocess.PIPE, stdout=output) as proc:
        for episode in range(episodes):
            for row in make_episode(seed, episode, TICKS, include_raw=True):
                point = dict(row["raw"])
                point.update({k: row[k] for k in ("episode", "tick", "outage", "imminent")})
                proc.stdin.write((json.dumps(point, separators=(",", ":")) + "\n").encode())
        proc.stdin.close()
        if proc.wait():
            raise RuntimeError("feature extraction or integer scoring failed")
    return np.loadtxt(csv, dtype=np.int32, delimiter=",")


def fit(matrix):
    selected = matrix[(matrix[:, 2] == 0) & (matrix[:, 1] < TICKS - 5)]
    x = selected[:, 4:].astype(np.float32) / 256
    y = selected[:, 3]
    counts = np.bincount(y, minlength=3)
    if np.any(counts == 0):
        raise ValueError("training set lacks a required class")
    freq_weight = np.sqrt(len(y) / (3 * counts)).astype(np.float32)
    rng = np.random.default_rng(INIT_SEED)
    weights = [rng.normal(0, (2 / i)**.5, (i, o)).astype(np.float32) for i, o in ((27, 16), (16, 8), (8, 3))]
    biases = [np.zeros(w.shape[1], dtype=np.float32) for w in weights]
    for _ in range(20):
        permutation = rng.permutation(len(y))
        for ids in np.array_split(permutation, max(1, len(y) // 256)):
            layers = [x[ids]]
            for w, b in zip(weights[:2], biases[:2]):
                layers.append(np.maximum(0, layers[-1] @ w + b))
            logits = layers[-1] @ weights[-1] + biases[-1]
            probs = np.exp(logits - logits.max(axis=1, keepdims=True))
            delta = probs / probs.sum(axis=1, keepdims=True)
            delta[np.arange(len(ids)), y[ids]] -= 1
            delta *= freq_weight[y[ids], None] / len(ids)
            for k in (2, 1, 0):
                grad_w, grad_b = layers[k].T @ delta, delta.sum(axis=0)
                if k:
                    delta = (delta @ weights[k].T) * (layers[k] > 0)
                weights[k] -= .04 * grad_w
                biases[k] -= .04 * grad_b
    flat = np.concatenate([a.ravel() for w, b in zip(weights, biases) for a in (w.T, b)])
    if len(flat) != 611 or not np.isfinite(flat).all() or np.max(np.abs(flat)) >= 127:
        raise ValueError("network cannot be quantized")
    return np.rint(flat * 256).astype("<i2").tobytes(), counts.tolist()


def metrics(rows):
    by = {k: dict(events=0, hits=0, false_alerts=0, late_alerts=0) for k in CAUSES}
    leads, exposure = [], 0
    for seq in np.split(rows, np.flatnonzero(np.diff(rows[:, 0])) + 1):
        ep = int(seq[0, 0])
        part = by[CAUSES[(ep // 10) % len(CAUSES)]]
        # At least two fully observed ticks before a qualifying onset.
        events = set()
        for i in range(2, len(seq)):
            if seq[i, 2] and not seq[i-1, 2]:
                events.add(int(seq[i, 1]))
        part["events"] += len(events)
        previous, next_alert = False, 0
        alerts = []
        for _, tick, outage, _, klass in seq:
            if tick >= TICKS - 5:
                break
            if not outage:
                exposure += 2
            failing = klass == 2
            if failing and previous and tick >= next_alert:
                alerts.append((int(tick), bool(outage)))
                next_alert = tick + 15
            previous = failing
        for alarm, during_outage in alerts:
            if during_outage:
                part["late_alerts"] += 1
                continue
            possible = sorted(t for t in events if 1 <= t - alarm <= 5)
            if possible:
                hit = possible[0]
                events.remove(hit)
                part["hits"] += 1
                leads.append(2 * (hit - alarm))
            else:
                part["false_alerts"] += 1
    false = sum(s["false_alerts"] for s in by.values())
    return dict(by_scenario=by, false_alerts=false, late_alerts=sum(s["late_alerts"] for s in by.values()),
                healthy_exposure_seconds=exposure,
                false_alerts_per_router_day=false * 86400 / exposure,
                median_warning_seconds=float(np.median(leads)) if leads else None)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--exe", type=Path, required=True)
    parser.add_argument("--work", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    args.work.mkdir(exist_ok=True, parents=True)
    args.out.mkdir(exist_ok=True, parents=True)
    train = observations(args.exe.resolve(), TRAIN_SEED, 1800, args.work / "train.csv")
    payload, counts = fit(train)
    raw = args.work / "weights.raw"
    raw.write_bytes(payload)
    bundle = args.out / "synthetic.bundle"
    bundle.write_bytes(subprocess.check_output([str(args.exe.resolve()), "-pack", str(raw)]))
    test = observations(args.exe.resolve(), TEST_SEED, 600, args.work / "test.csv", bundle)
    report = dict(train_seed=TRAIN_SEED, test_seed=TEST_SEED, init_seed=INIT_SEED,
                  numpy_version=np.__version__, train_episodes=1800, holdout_episodes=600,
                  ticks=TICKS, train_class_counts=counts, holdout_ready_rows=len(test),
                  bundle_sha256=hashlib.sha256(bundle.read_bytes()).hexdigest(),
                  payload_sha256=hashlib.sha256(payload).hexdigest(), **metrics(test))
    (args.out / "report.json").write_text(json.dumps(report, indent=2) + "\n")


if __name__ == "__main__":
    main()
