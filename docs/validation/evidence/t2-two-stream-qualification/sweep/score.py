"""Verify the prospectively selected offers, receiver totals, loaded RTTs and spatial streams."""
import json
from pathlib import Path
import re
import runpy
import sys

directory = Path(__file__).resolve().parent
replay = runpy.run_path(str(directory.parent / "score.py"))
reference = {"up": 1_916_000_000, "down": 1_874_000_000}


def evaluate(path):
    data = replay["Evidence"](path)
    admission = data.text("38-association")
    row = re.search(r"^(\S+) .*IEEE80211_MODE_11BEA_EHT160\s+2\s+2(?:\s|$)", admission, re.M)
    assert row and "[MFP]" in admission and "[AUTHORIZED]" in admission
    chosen = json.loads(data.text("repeat-offer.json"))
    passed = {direction: [] for direction in reference}
    windows = []
    for phase in ("p80", "p90", "p95", "repeat"):
        for direction, baseline in reference.items():
            if phase == "repeat":
                percent = max(passed[direction], default=65)
                purpose = "replication" if passed[direction] else "lower-offer fallback"
            else:
                percent = int(phase[1:])
                purpose = "sweep"
            pace = round(baseline * percent / 800)
            if phase == "repeat":
                assert chosen[direction] == pace
            for node in ("38", "39"):
                radio = data.text(f"{node}-{phase}-{direction}-before")
                assert "limit speed[1~10240]: 5000 Mbps" in radio
                assert "time slot[1~64]: 10 ms" in radio
                assert "time slot cnt[1~1000]: 10" in radio
            window = replay["score"](data, phase, direction, pace, row.group(1))
            if phase != "repeat" and window["loaded_p95_ms"] <= 10:
                passed[direction].append(percent)
            windows.append(dict(window, percent=percent, purpose=purpose,
                                offered_bps=8*pace, per_stream_bps=pace))
    return windows


if __name__ == "__main__":
    path = Path(sys.argv[1]) if len(sys.argv) > 1 else directory / "matched.tar.gz"
    print(json.dumps(evaluate(path), indent=2))
