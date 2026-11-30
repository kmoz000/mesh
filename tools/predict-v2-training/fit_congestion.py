"""Fit a shadow-only congestion output head using independent field service outcomes."""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile

import numpy as np


ROOT = Path(__file__).resolve().parents[2]


def fit_head(payload, features, expected_logits, labels):
    """Keep both hidden layers bit-identical. Balance the two service outcomes."""
    params = np.frombuffer(payload, dtype="<i2").astype(np.int64)
    if params.size != 611:
        raise ValueError("unexpected V2 parameter count")
    h = features
    offset = 0
    for inputs, outputs in ((27, 16), (16, 8), (8, 3)):
        size = inputs * outputs
        weights = params[offset:offset + size].reshape(outputs, inputs)
        bias = params[offset + size:offset + size + outputs]
        offset += size + outputs
        logits = ((h @ weights.T) >> 8) + bias
        if outputs != 3:
            h = logits.clip(0, 32767)
    if not np.array_equal(logits, expected_logits):
        raise ValueError("hidden layer replay disagrees with the recorded frozen logits")

    counts = np.bincount(labels, minlength=2)
    if np.any(counts < 2):
        raise ValueError("need both independently observed congestion and healthy windows")
    weight = 0.5 / counts[labels]
    x = h / 256.0
    center = weight @ x
    # Clamp the scale to one fixed-point step for constant activations.
    scale = np.maximum(np.sqrt(weight @ ((x - center) ** 2)), 1 / 256)
    x = (x - center) / scale
    y = 2 * labels - 1
    # Fixed ridge penalty; no search against the field evaluation.
    coeff = np.linalg.solve(x.T @ (weight[:, None] * x) + np.eye(8), x.T @ (weight * y))
    coeff /= scale
    intercept = -(center @ coeff)
    # A single common scale preserves the zero decision boundary in Q8.8.
    gain = min(1.0, 120.0 / max(1.0, np.max(np.abs(coeff)), abs(intercept)))
    head = np.zeros((3, 8), dtype=np.int64)
    head[1] = np.rint(gain * 256 * coeff).astype(np.int64)
    bias = np.array([0, round(gain * 256 * intercept), -256], dtype=np.int64)
    updated = np.concatenate((params[:-27], head.ravel(), bias))
    return updated.astype("<i2").tobytes()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("rf", "service", "model", "output"):
        parser.add_argument("--" + name, type=Path, required=True)
    for name in ("source", "destination", "service-interface"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--service-stop-uptime-ms", type=float)
    parser.add_argument("--legacy-bundle", action="store_true",
                        help="reproduce the original untyped field experiment archive")
    args = parser.parse_args()
    paths = [p.resolve() for p in (args.rf, args.service, args.model)]
    if args.output.resolve() in paths:
        parser.error("output would overwrite a training input")
    trace, service, model = paths
    with tempfile.TemporaryDirectory() as tmpdir:
        tmp = Path(tmpdir)
        cmd = [sys.executable, str(ROOT / "tools/field-service-eval/evaluate.py"),
               "--outcome", "congestion", "--role", "development", "--provenance", "controlled",
               "--trace", str(trace), "--service", str(service), "--model", str(model),
               "--service-interface", args.service_interface, "--source", args.source,
               "--destination", args.destination, "--output", str(tmp / "labels.json")]
        if args.service_stop_uptime_ms is not None:
            cmd.extend(["--service-stop-uptime-ms", str(args.service_stop_uptime_ms)])
        subprocess.run(cmd, check=True, cwd=ROOT)
        report = json.loads((tmp / "labels.json").read_bytes())
        raw = trace.read_bytes()
        if trace.suffix == ".gz":
            raw = gzip.decompress(raw)
        if hashlib.sha256(raw).hexdigest() != report["rf_sha256"]:
            raise ValueError("RF training source changed")
        rows = [json.loads(line)["rf"] for line in raw.splitlines()]
        selected = [r for r in report["window_rows"] if r["outcome"] in ("positive", "negative")]
        rf = [rows[r["sequence"] - 1] for r in selected]
        labels = np.array([int(r["outcome"] == "positive") for r in selected])
        payload = model.read_bytes()[80:]
        if hashlib.sha256(payload).hexdigest() != report["model_sha256"]:
            raise ValueError("base model changed")
        trained = fit_head(payload, np.array([r["features_q8_8"] for r in rf]),
                           np.array([r["logits_q8_8"] for r in rf]), labels)
        weights = tmp / "weights"
        weights.write_bytes(trained)
        bundle = subprocess.check_output(["go", "run", "./tools/predict-v2-training",
                                          "-pack", str(weights)], cwd=ROOT)
        if not args.legacy_bundle:
            # V2 header flags, little endian: service head requires measured scope.
            bundle = bundle[:14] + (1).to_bytes(2, "little") + bundle[16:]
        with args.output.open("xb") as out:
            out.write(bundle)
    print(json.dumps({"base_weights_sha256": report["model_sha256"], "rf_sha256": report["rf_sha256"],
                      "service_sha256": report["service_sha256"], "development_windows": report["windows"],
                      "development_episodes": report["service_onsets"],
                      "bundle_sha256": hashlib.sha256(bundle).hexdigest()}, indent=2))


if __name__ == "__main__":
    main()
