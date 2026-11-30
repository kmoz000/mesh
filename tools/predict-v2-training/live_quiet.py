"""Score a quiet interval from predict-sample and an independently bound t2-probe."""
import argparse
from collections import Counter
import hashlib
import json
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "field-ai-capture"))
from audit import outage_events


def summarize(trace_path, probe_path, radio, device, peer, source, target):
    trace = trace_path.read_bytes()
    raw_probe = probe_path.read_bytes()
    samples = [json.loads(line) for line in trace.splitlines()]
    p = json.loads(raw_probe)
    if len(samples) < 8:
        raise ValueError("incomplete RF window")
    boot = samples[0]["kernel_boot_id"]
    if (p.get("boot_id_end") != boot or p.get("evidence_mode") != "adaptation_v1"
            or not all(p.get(k) is True for k in ("evidence_complete", "route_verified_start", "route_verified_end"))
            or (p["interface"], p["source"], p["target"]) != (device, source, target)
            or p["received"] != p["sent"] or p["late_replies"] != 0 or p["interval_ms"] != 100):
        raise ValueError("probe is incomplete, lossy or on a different path")
    events, start, end = outage_events(p, boot)
    if events or any(not 50 <= b["sent_uptime_ms"]-a["sent_uptime_ms"] <= 150
                     for a, b in zip(p["samples"], p["samples"][1:])):
        raise ValueError("outage or cadence gap")
    roots = set()
    classes = Counter()
    teacher_pairs = Counter()
    previous = 0
    for n, row in enumerate(samples, 1):
        rf, t, error = row["rf"], row["uptime_ms"], row["uptime_error_ms"]
        roots.add((row["ifindex"], rf["radio"], rf["schema_hash"], rf["model_sha256"]))
        if ((row["kernel_boot_id"], row["interface"], rf["peer"]) != (boot, radio, peer)
                or rf["trace_sequence"] != n or not 0 < error <= 1000
                or n > 1 and not 1500 <= t-previous <= 2500):
            raise ValueError("RF identity or timeline changed")
        previous = t
        if rf["score_available"] and t-error >= start+p["uptime_anchor_error_ms"] and t+10000+error <= end-p["uptime_anchor_error_ms"]:
            klass = rf["predicted_class"]
            if klass not in (0, 1, 2):
                raise ValueError("invalid V2 class")
            classes[klass] += 1
            if row.get("local_rules") is not None:
                rules = row["local_rules"]
                if rules["Severity"] not in (0, 1, 2) or not 0 <= rules["Triggered"] <= 63:
                    raise ValueError("invalid local deterministic rules")
                teacher_pairs[rules["Severity"], rules["Triggered"], klass] += 1
    if len(roots) != 1 or not classes:
        raise ValueError("no continuously attributable scored windows")
    ifindex, phy, schema, weights = roots.pop()
    return dict(radio_interface=radio, probe_interface=device, source=source, target=target, peer_mac=peer,
                boot_id=boot, ifindex=ifindex, phy=phy, schema_sha256=schema, weights_sha256=weights,
                rf_samples=len(samples), eligible_scored_windows=sum(classes.values()),
                classes=dict(sorted(classes.items())),
                rule_comparisons=[dict(rule_severity=severity, triggered_bits=bits, model_class=klass, windows=count)
                                  for (severity, bits, klass), count in sorted(teacher_pairs.items())],
                independent_received=p["received"],
                independent_sent=p["sent"], trace_sha256=hashlib.sha256(trace).hexdigest(),
                probe_sha256=hashlib.sha256(raw_probe).hexdigest())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("trace", type=Path)
    parser.add_argument("probe", type=Path)
    for key in ("radio", "device", "peer", "source", "target"):
        parser.add_argument("--"+key, required=True)
    args = parser.parse_args()
    print(json.dumps(summarize(args.trace, args.probe, args.radio, args.device,
                               args.peer, args.source, args.target), indent=2))
