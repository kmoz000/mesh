"""Group independently labelled outcomes by the six predeclared traffic blocks."""
import argparse
import json
import re
from pathlib import Path


def group(markers, rf, oracle, score):
    order = ["decoy", "decoy", "abrupt", "ramp", "ramp", "abrupt"]
    edges = []
    for line in markers.splitlines():
        hit = re.fullmatch(r"(\d+)-(decoy|abrupt|ramp)\.block-(start|end) utc=\d+ uptime=([\d.]+)", line)
        if hit:
            edges.append((int(hit[1]), hit[2], hit[3], round(float(hit[4])*1000)))
    if [(i, kind, edge) for i, kind, edge, _ in edges] != [
            (i, kind, edge) for i, kind in enumerate(order, 1) for edge in ("start", "end")]:
        raise ValueError("incomplete or reordered traffic blocks")
    if any(a[-1] >= b[-1] for a, b in zip(edges, edges[1:])):
        raise ValueError("non-monotonic traffic blocks")
    blocks = [(start[-1], end[-1], start[1]) for start, end in zip(edges[::2], edges[1::2])]

    def kind_at(t):
        return next((kind for start, end, kind in blocks if start <= t < end), "outside")

    rows = {row["rf"]["trace_sequence"]: row for row in rf}
    grouped = {kind: {"onsets_ms": [], "eligible_onsets_ms": [], "warned_onsets_ms": [],
                      "quiet_windows": 0, "quiet_warnings": 0}
               for kind in (*dict.fromkeys(order), "outside")}
    for onset in oracle["service_onset_uptime_ms"]:
        grouped[kind_at(onset)]["onsets_ms"].append(onset)
    for label in oracle["window_rows"] + oracle["unscored_service_windows"]:
        row = rows[label["sequence"]]
        if row["uptime_ms"] != label["uptime_ms"]:
            raise ValueError("RF/oracle clock mismatch")
        advice = row.get("native_service_congestion_advisory")
        if advice is None:
            continue
        if label["outcome"] == "negative":
            counts = grouped[kind_at(label["uptime_ms"])]
            counts["quiet_windows"] += 1
            counts["quiet_warnings"] += int(advice["warning"])
        if label["outcome"] == "positive":
            onset = label["onset_uptime_ms"]
            counts = grouped[kind_at(onset)]
            if onset not in counts["eligible_onsets_ms"]:
                counts["eligible_onsets_ms"].append(onset)
            if advice["warning"] and onset not in counts["warned_onsets_ms"]:
                counts["warned_onsets_ms"].append(onset)

    total = score["results"]["native"]
    for field, metric in [("eligible_onsets_ms", "eligible_episodes"), ("warned_onsets_ms", "warned_episodes"),
                          ("quiet_windows", "quiet_windows"), ("quiet_warnings", "false_warnings")]:
        values = [v[field] for v in grouped.values()]
        if sum(len(v) if isinstance(v, list) else v for v in values) != total[metric]:
            raise ValueError("block totals disagree with frozen scorer")
    return grouped


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("raw", type=Path)
    parser.add_argument("oracle", type=Path)
    parser.add_argument("score", type=Path)
    a = parser.parse_args()
    result = group((a.raw/"markers").read_text(), [json.loads(line) for line in (a.raw/"rf.jsonl").read_text().splitlines()],
                   json.loads(a.oracle.read_text()), json.loads(a.score.read_text()))
    print(json.dumps(result, indent=2))
