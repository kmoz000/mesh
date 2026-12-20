#!/usr/bin/env python3
"""Split an opt-in predict-sample gap trace into replayable RF sessions.

The original input remains the audit record. This tool only validates and
separates contiguous RF runs; missing-peer rows are retained in the manifest.
"""

import argparse
import hashlib
import json
from pathlib import Path


def split(raw):
    rows = [json.loads(line) for line in raw.splitlines() if line.strip()]
    if not rows:
        raise ValueError("empty trace")
    sessions, gaps, current = [], [], []
    boot = interface = peer = ifindex = None
    previous_time = None
    for index, row in enumerate(rows, 1):
        if row.get("sample_index") != index:
            raise ValueError("noncontiguous sample index")
        if not row.get("kernel_boot_id") or not row.get("interface"):
            raise ValueError("missing identity")
        if boot is None:
            boot, interface = row["kernel_boot_id"], row["interface"]
        if (row["kernel_boot_id"], row["interface"]) != (boot, interface):
            raise ValueError("boot or interface changed")
        now = row.get("uptime_ms")
        if not isinstance(now, (int, float)) or not 0 <= row.get("uptime_error_ms", -1) <= 1000:
            raise ValueError("invalid sample clock")
        if previous_time is not None and not 1500 <= now - previous_time <= 2500:
            raise ValueError("missing or late sample interval")
        previous_time = now
        if row.get("kind") == "missing_peer":
            if row.get("rf") is not None or row.get("reason") not in (
                "interface_read_error", "interface_unavailable", "interface_mode_unavailable",
                "station_read_error", "peer_rssi_unavailable"
            ):
                raise ValueError("invalid gap row")
            gap_peer = row.get("peer")
            if gap_peer is not None:
                if not isinstance(gap_peer, str) or not gap_peer or (peer is not None and gap_peer != peer):
                    raise ValueError("gap peer changed or empty")
                peer = gap_peer
            gap_ifindex = row.get("ifindex")
            if not isinstance(gap_ifindex, int) or gap_ifindex < 0:
                raise ValueError("invalid gap ifindex")
            if ifindex is not None and gap_ifindex not in (0, ifindex):
                raise ValueError("gap ifindex changed")
            if ifindex is None and gap_ifindex > 0:
                ifindex = gap_ifindex
            if current:
                sessions.append(current)
                current = []
            gaps.append(row)
            continue
        if row.get("kind") not in (None, "rf"):
            raise ValueError("unknown row kind")
        rf = row.get("rf")
        if not isinstance(rf, dict) or rf.get("type") != "predict_v2_shadow":
            raise ValueError("invalid RF row")
        if row.get("ifindex", 0) <= 0 or not rf.get("peer"):
            raise ValueError("missing RF identity")
        if ifindex is None:
            ifindex = row["ifindex"]
        if peer is None:
            peer = rf["peer"]
        if (row["ifindex"], rf["peer"]) != (ifindex, peer):
            raise ValueError("peer or ifindex changed")
        if rf.get("trace_sequence") != len(current) + 1:
            raise ValueError("RF history did not reset at segment boundary")
        if len(current) < 7 and rf.get("score_available"):
            raise ValueError("forecast made before eight fresh RF samples")
        current.append(row)
    if current:
        sessions.append(current)
    return {"boot": boot, "interface": interface, "peer": peer,
            "ifindex": ifindex, "sample_count": len(rows), "gaps": gaps,
            "sessions": sessions, "input_sha256": hashlib.sha256(raw).hexdigest()}


def write_split(raw, output):
    result = split(raw)
    output.mkdir(parents=True, exist_ok=False)
    manifest = {key: value for key, value in result.items() if key != "sessions"}
    manifest["sessions"] = []
    for number, session in enumerate(result["sessions"], 1):
        name = f"rf-{number:03}.jsonl"
        content = b"".join(json.dumps(row, separators=(",", ":")).encode() + b"\n" for row in session)
        (output / name).write_bytes(content)
        manifest["sessions"].append({"path": name, "rows": len(session),
                                     "first_sample_index": session[0]["sample_index"],
                                     "last_sample_index": session[-1]["sample_index"],
                                     "sha256": hashlib.sha256(content).hexdigest(),
                                     "replayable": len(session) >= 8})
    (output / "manifest.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
    return manifest


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("trace", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    write_split(args.trace.read_bytes(), args.output)


if __name__ == "__main__":
    main()
