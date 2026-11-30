"""Replay the development-only native operating point on later physical cohorts."""
import hashlib
import json
import math
from pathlib import Path

from native_demand import inputs


ROOT = Path(__file__).resolve().parents[2]
EVIDENCE = ROOT / "docs/validation/evidence"
COHORTS = (
    ("development", EVIDENCE / "t2-native-demand-5g/development/rf.jsonl.gz",
     EVIDENCE / "t2-native-demand-5g/development/oracle.json.gz"),
    ("first_holdout", EVIDENCE / "t2-native-demand-5g/holdout/rf.jsonl.gz",
     EVIDENCE / "t2-native-demand-5g/holdout/oracle.json.gz"),
    ("later_rc_cohort", EVIDENCE / "t2-native-demand-rc-cohort-2026-11-30/rf.jsonl.gz",
     EVIDENCE / "t2-native-demand-rc-independent-score-2026-11-30/oracle.json"),
)


def logit(model, vector):
    return model["intercept"] + sum(a*b for a, b in zip(model["coefficients"], vector))


def counts(oracle, vectors, model, threshold):
    eligible = set()
    warned = {}
    positive = quiet = positive_warnings = false_warnings = 0
    for row in oracle["window_rows"]:
        item = vectors.get(row["sequence"])
        if item is None:
            continue
        vector, demand = item
        warning = demand >= threshold if model is None else logit(model, vector) >= threshold
        if row["outcome"] == "positive":
            positive += 1
            onset = row["onset_uptime_ms"]
            eligible.add(onset)
            if warning:
                positive_warnings += 1
                warned[onset] = max(warned.get(onset, 0), onset-row["uptime_ms"])
        elif row["outcome"] == "negative":
            quiet += 1
            false_warnings += warning
    return dict(episodes_warned=len(warned), eligible_episodes=len(eligible),
                positive_warnings=positive_warnings, positive_windows=positive,
                false_warnings=false_warnings, quiet_windows=quiet,
                lead_ms=[round(v, 3) for _, v in sorted(warned.items())])


def main():
    old_path = ROOT / "internal/predict/native_demand_v1.json"
    new_path = ROOT / "internal/predict/native_demand_v2.json"
    old, new = json.loads(old_path.read_text()), json.loads(new_path.read_text())
    for key in ("features", "intercept", "coefficients", "native_load_threshold_mbps",
                "development_rf_sha256", "development_service_sha256"):
        if old[key] != new[key]:
            raise ValueError(f"v2 changed frozen {key}")
    data = []
    for name, rfpath, oraclepath in COHORTS:
        rows, oracle, vectors = inputs(rfpath, oraclepath)
        if oracle["role"] != ("development" if name == "development" else "holdout"):
            raise ValueError(f"wrong cohort role: {name}")
        if name != "development" and (oracle["rf_sha256"] == old["development_rf_sha256"] or
                                      oracle["service_sha256"] == old["development_service_sha256"]):
            raise ValueError("training data reused as holdout")
        data.append((name, rows, oracle, vectors))
    _, _, development, dev_vectors = data[0]
    negative = [logit(old, dev_vectors[row["sequence"]][0]) for row in development["window_rows"]
                if row["outcome"] == "negative" and row["sequence"] in dev_vectors]
    if not negative:
        raise ValueError("no development quiet windows")
    threshold = float(math.ceil(max(negative)))
    if new["threshold"] != threshold or new["development_quiet_max_logit"] != max(negative):
        raise ValueError("v2 operating point is not development-derived")
    output = dict(model_sha256=hashlib.sha256(new_path.read_bytes()).hexdigest(),
                  threshold=threshold, development_quiet_max_logit=max(negative), cohorts={})
    for name, rows, oracle, vectors in data:
        output["cohorts"][name] = dict(
            role=oracle["role"], rf_sha256=oracle["rf_sha256"],
            service_sha256=oracle["service_sha256"], all_rf_rows=len(rows),
            forecast_rows=len(vectors), windows=oracle["windows"],
            original=counts(oracle, vectors, old, old["threshold"]),
            conservative=counts(oracle, vectors, new, new["threshold"]),
            deterministic_total_rate=counts(oracle, vectors, None, old["native_load_threshold_mbps"]),
        )
    print(json.dumps(output, indent=2))


if __name__ == "__main__":
    main()
