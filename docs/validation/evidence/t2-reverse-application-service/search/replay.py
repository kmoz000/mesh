"""Recompute the adaptive descent and verify every captured slot is used."""
import json
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT.parent))
from score import score


def replay(directory):
    results = []
    for offer in (1680000000, 1344000000, 1075200000, 860160000, 688128000):
        passing = 0
        while passing < 2 and len(results) < 7:
            slot = f"s{len(results)}"
            result = score(slot, directory / (slot + ".tgz"), offer // 8, offer * 98 // 100)
            results.append(dict(slot=slot, offer_bps=offer, **result))
            if not result["qualified"]:
                break
            passing += 1
        if passing == 2 or len(results) == 7:
            break
    if len(list(directory.glob("s[0-9].tgz"))) != len(results):
        raise ValueError("unexpected number of captured windows")
    return results


if __name__ == "__main__":
    print(json.dumps(replay(ROOT), indent=2))
