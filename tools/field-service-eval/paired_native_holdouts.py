"""Reproduce paired frozen congestion forecasts from the archived physical T2 traces."""
import json
import subprocess
import tarfile
from pathlib import Path

from evaluate import digest, evaluate_congestion, read_bytes, validate_service
from evaluate_native_v2 import logit
from native_demand import ARCHIVED_FIXED_PROFILE, features, service_windows


ROOT = Path(__file__).resolve().parents[2]
EVIDENCE = ROOT / "docs/validation/evidence"
NATIVE = EVIDENCE / "t2-native-demand-5g"
RC = EVIDENCE / "t2-native-demand-rc-cohort-2026-11-30"
RC_ORACLE = EVIDENCE / "t2-native-demand-rc-independent-score-2026-11-30/oracle.json"
PROSPECTIVE = EVIDENCE / "t2-native-demand-v2-prospective-2026-11-30"
MODEL_SHA = "ec22bde8cb9c3c2e1a6feb057190df7c224e6139cafca92611a89cb418ed3a65"


def capture(directory):
    return (read_bytes(directory / "rf.jsonl.gz"), read_bytes(directory / "service.jsonl.gz"))


def sessions():
    for name, folder, oracle in (
            ("development", NATIVE / "development", NATIVE / "development/oracle.json.gz"),
            ("historical_first", NATIVE / "holdout", NATIVE / "holdout/oracle.json.gz"),
            ("historical_rc", RC, RC_ORACLE)):
        yield name, *capture(folder), json.loads(read_bytes(oracle))
    with tarfile.open(PROSPECTIVE / "capture.tgz") as archive:
        yield ("prospective_v2", archive.extractfile("raw/rf.jsonl").read(),
               archive.extractfile("raw/service.jsonl").read(),
               json.loads((PROSPECTIVE / "oracle.json").read_bytes()))


def independent_windows(rf, service, archived, role):
    if (digest(rf), digest(service)) != (archived["rf_sha256"], archived["service_sha256"]):
        raise ValueError("capture differs from archived RF/service hashes")
    p = archived["provenance"]
    if archived["role"] != role or p["kind"] != "controlled" or archived["outcome"] != "rolling_congestion":
        raise ValueError("unexpected cohort role or outcome")
    replay = json.loads(subprocess.run(
        ["go", "run", "./tools/field-v2-score", "internal/predict/rule_student.bundle", "current-rules-rows"],
        input=rf, stdout=subprocess.PIPE, cwd=ROOT, check=True).stdout)
    attempts = validate_service(service, replay["boot"], p["service_interface"], p["service_source"],
                                p["service_destination"], congestion=True)
    raw = [json.loads(line) for line in rf.splitlines()]
    # Include all raw service attempts (even development's fixture teardown)
    # when proving no test interval intersects data available during fitting.
    start = min(raw[0]["uptime_ms"] - raw[0]["uptime_error_ms"],
                min(x["uptime_ms"] - x["uptime_error_ms"] for x in attempts))
    end = max(raw[-1]["uptime_ms"] + raw[-1]["uptime_error_ms"],
              max(x["uptime_ms"] + x["elapsed_ms"] + x["uptime_error_ms"] for x in attempts))
    stop = p.get("service_stop_uptime_ms")
    qualified = [x for x in attempts if stop is None or x["uptime_ms"] < stop]
    oracle = evaluate_congestion(replay, qualified, role, p)

    def labels(rows):
        return [(x["sequence"], x["uptime_ms"], x["outcome"], x.get("onset_uptime_ms")) for x in rows]

    if labels(oracle["window_rows"]) != labels(archived["window_rows"]) or (
            oracle["service_onset_uptime_ms"] != archived["service_onset_uptime_ms"]):
        raise ValueError("recomputed service labels differ from archived oracle")
    return raw, oracle, (replay["boot"], start, end)


def paired(rows, vectors, model):
    events, quiet = {}, []
    censored = 0
    for row in rows:
        if row["sequence"] not in vectors:
            continue
        x, rate = vectors[row["sequence"]]
        pair = (logit(model, x) >= model["threshold"], rate >= model["native_load_threshold_mbps"])
        if row["outcome"] == "positive":
            seen = events.setdefault(row["onset_uptime_ms"], [False, False])
            for i, warned in enumerate(pair):
                seen[i] |= warned
        elif row["outcome"] == "negative":
            quiet.append(pair)
        else:
            censored += 1

    def table(observations):
        values = list(map(tuple, observations))
        return {"both": values.count((True, True)), "model_only": values.count((True, False)),
                "rule_only": values.count((False, True)), "neither": values.count((False, False))}

    return {"eligible_episodes": table(events.values()), "quiet_windows": table(quiet),
            "censored_forecast_windows": censored, "warmed_forecasts": len(vectors)}


def main():
    data = (ROOT / "internal/predict/native_demand_v2.json").read_bytes()
    if digest(data) != MODEL_SHA:
        raise ValueError("model differs from prospective freeze")
    model = json.loads(data)
    out = {"model_sha256": MODEL_SHA, "sessions": {}}
    used_hashes = set()
    previous = None
    for name, rf, service, archived in sessions():
        training = name == "development"
        hashes = (digest(rf), digest(service))
        if training and hashes != (model["development_rf_sha256"], model["development_service_sha256"]):
            raise ValueError("development identity differs from model")
        if used_hashes.intersection(hashes):
            raise ValueError("duplicate development/evaluation material")
        used_hashes.update(hashes)
        raw, oracle, interval = independent_windows(rf, service, archived, "development" if training else "holdout")
        if previous and (interval[0] != previous[0] or interval[1] <= previous[2]):
            raise ValueError("these captures must be time-disjoint on the recorded common boot")
        previous = interval
        attrs = {"rf_sha256": hashes[0], "service_sha256": hashes[1], "boot": interval[0],
                 "capture_uptime_ms": list(interval[1:]), "echo_attempts_scored": oracle["service_attempts"]}
        if not training:
            vectors = features(raw, archived=hashes[0] in ARCHIVED_FIXED_PROFILE, strict=True)
            attrs.update(paired(service_windows(oracle), vectors, model))
        out["sessions"][name] = attrs
    held_out = [attrs for attrs in out["sessions"].values() if "eligible_episodes" in attrs]
    out["combined_held_out"] = {
        metric: {key: sum(run[metric][key] for run in held_out) for key in held_out[0][metric]}
        for metric in ("eligible_episodes", "quiet_windows")
    }
    print(json.dumps(out, indent=2))


if __name__ == "__main__":
    main()
