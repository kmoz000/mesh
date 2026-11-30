"""Replay the matched TCP and firmware evidence from this directory."""
import gzip
import json
import re
import runpy
import tarfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
measure = runpy.run_path(str(HERE.parent / "t2-balanced-goodput" / "report.py"))["measure"]


def read_histogram(path, peer):
    with gzip.open(path, "rt") as f:
        text = f.read()
    if re.findall(r"^mac_addr = (\S+)", text, re.M) != [peer] or "histogram_exit=0" not in text:
        return {}
    rows = re.findall(r"^((?:rx|tx)_(?:nss|mcs)) = (.+)$", text, re.M)
    return {name: dict((int(k), int(v)) for k, v in re.findall(r"(\d+):(\d+)", row))
            for name, row in rows}


def radio(slot, side, peer):
    before, after = (read_histogram(HERE / f"{slot}.{side}.{when}.hist.gz", peer)
                     for when in ("before", "after"))
    out = {}
    for name in sorted(before.keys() & after.keys()):
        if before[name].keys() != after[name].keys():
            continue
        delta = {k: after[name][k] - value for k, value in before[name].items()}
        if min(delta.values()) < 0 or sum(delta.values()) == 0:
            continue
        out[name] = delta
    return out


def replay():
    results = {}
    for slot in ("a1", "b1", "b2", "a2"):
        archive = HERE / f"{slot}.tgz"
        block = 131072 if slot.startswith("a") else 32768
        with tarfile.open(archive) as files:
            for port in range(5202, 5206):
                data = json.load(files.extractfile(f"{slot}.{port}.json"))
                assert data["start"]["test_start"]["blksize"] == block
        result = measure(archive, 1200000000)
        result["block_bytes"] = block
        result["qualified_window"] = (result["probes_received"] == 160
                                      and result["loaded_p95_ms"] <= 10
                                      and result["sender_tcp_retransmits"] == 0
                                      and result["counterflow"]["sender_tcp_retransmits"] == 0)
        result["radio_histogram_deltas"] = {
            "root": radio(slot, "root", "00:03:7f:12:1b:1b"),
            "relay": radio(slot, "relay", "02:03:7f:12:dd:df"),
        }
        results[slot] = result
    return results


if __name__ == "__main__":
    print(json.dumps(replay(), indent=2))
