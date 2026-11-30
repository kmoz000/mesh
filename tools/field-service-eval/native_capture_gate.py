#!/usr/bin/env python3
"""Preflight a T2 AP-side native-demand capture before labels or model scoring.

This checks observable input capability and same-clock service coverage. It does
not infer a missing byte counter from negotiated PHY rate or fit a model.
"""
import argparse
import hashlib
import json
import re
from pathlib import Path

from evaluate import congestion_coverage, read_bytes, validate_service
from native_demand import ARCHIVED_FIXED_PROFILE, features


def check(rf_path, service_path, ap_info_path, peer, source, destination, *,
          transfer=False, service_interface=None):
    rf_raw, service_raw = read_bytes(rf_path), read_bytes(service_path)
    rows = [json.loads(line) for line in rf_raw.splitlines() if line.strip()]
    if len(rows) < 8:
        raise ValueError("fewer than eight RF observations")
    first = rows[0]
    identity = (first.get("kernel_boot_id"), first.get("interface"),
                first.get("ifindex"), first.get("rf", {}).get("radio"), peer)
    boot, interface, ifindex, radio, _ = identity
    if not all((boot, interface, ifindex, isinstance(radio, int), peer)):
        raise ValueError("incomplete AP identity")
    if not ap_info_path:
        raise ValueError("AP role receipt required: save `iw dev AP_IF info` at capture start")
    info = read_bytes(ap_info_path).decode()
    if not (re.search(rf"(?m)^Interface {re.escape(interface)}$", info) and
            re.search(rf"(?m)^\s*ifindex {ifindex}$", info) and
            re.search(r"(?m)^\s*type AP$", info)):
        raise ValueError("AP role/interface/ifindex not independently verified")
    geometry = re.findall(r"(?m)^\s*channel \d+ \((\d+) MHz\), width: (\d+) MHz", info)
    limits = re.findall(r"(?m)^\s*limit speed\[1~10240\]: (\d+) Mbps\s*$", info)
    if len(geometry) != 1 or len(limits) != 1:
        raise ValueError("ambiguous or missing radio geometry or scheduler evidence")
    frequency, width = map(int, geometry[0])
    limit = int(limits[0])
    if not (frequency and width and 1 <= limit <= 10240):
        raise ValueError("invalid observed radio profile")
    if not transfer and (frequency, width, limit) != (5745, 80, 30):
        raise ValueError("frozen 5745/80 native 30 Mbps profile not verified")
    if not re.search(rf"(?m)^Station {re.escape(peer)} \(on {re.escape(interface)}\)$", info):
        raise ValueError("AP peer not independently verified")
    previous = None
    counters = {}
    valid_intervals = 0
    for row in rows:
        rf = row.get("rf", {})
        if (row.get("kernel_boot_id"), row.get("interface"), row.get("ifindex"),
                rf.get("radio"), rf.get("peer")) != identity:
            raise ValueError("AP or peer identity changed")
        seq, now = rf.get("trace_sequence"), row.get("uptime_ms")
        if not isinstance(seq, int) or not isinstance(now, int):
            raise ValueError("missing native sequence/time")
        if row.get("uptime_error_ms", 999) > 10:
            raise ValueError("RF clock uncertainty exceeds 10 ms")
        if previous and (seq != previous[0] + 1 or not 1500 <= now - previous[1] <= 2500):
            raise ValueError("RF cadence/sequence break; split at association boundary")
        traffic = row.get("station_traffic")
        if previous:
            if not isinstance(traffic, dict) or not 1_500_000_000 <= traffic.get("interval_ns", 0) <= 2_500_000_000:
                raise ValueError("native AP byte interval missing")
            for direction in ("tx", "rx"):
                counter = traffic.get(direction)
                if not isinstance(counter, dict) or not all(k in counter for k in
                        ("counter_bytes", "counter_bits", "delta_bytes", "bits_per_second")):
                    raise ValueError(f"native AP {direction} byte counter missing")
                bits = counter["counter_bits"]
                if bits not in (32, 64) or not isinstance(counter["counter_bytes"], int):
                    raise ValueError(f"invalid native AP {direction} counter")
                if not isinstance(counter["delta_bytes"], int) or counter["delta_bytes"] < 0:
                    raise ValueError(f"invalid native AP {direction} delta")
                if direction in counters:
                    expected = (counter["counter_bytes"] - counters[direction]) % (1 << bits)
                    if counter["delta_bytes"] != expected:
                        raise ValueError(f"native AP {direction} byte delta disagrees with counter")
                counters[direction] = counter["counter_bytes"]
            valid_intervals += 1
        previous = seq, now
    archived = hashlib.sha256(rf_raw).hexdigest() in ARCHIVED_FIXED_PROFILE
    if transfer or not archived:
        for row in rows:
            context = row.get("native_context") or {}
            if (context.get("ap") is not True or context.get("frequency_mhz") != frequency
                    or context.get("width_mhz") != width):
                raise ValueError("per-sample native context did not verify the observed AP channel/width")
            advice = row.get("native_service_congestion_advisory")
            if transfer and advice is not None and advice.get("local_scheduler_limit_mbps") != limit:
                raise ValueError("emitted scheduler limit disagrees with independent AP readback")
    vectors = features(rows, archived=archived, strict=True)  # Checks each byte-derived rate and causal lag.
    if not vectors:
        raise ValueError("no warmed contiguous bidirectional native forecast rows")
    probes = validate_service(service_raw, boot, service_interface or interface, source, destination, congestion=True)
    if any(p["echo_ok"] and (not p.get("connected") or p.get("reply_bytes") != 1024)
           for p in probes):
        raise ValueError("successful service attempt lacks independent 1 KiB echo")
    ready = [r for r in rows if r["rf"].get("trace_sequence") in vectors]
    covered = sum(congestion_coverage(probes, r["uptime_ms"], r["uptime_ms"] + 12000) for r in ready)
    if covered == 0:
        raise ValueError("no same-boot 12-second independently observed service future")
    return {"status": "capable_for_frozen_native_demand_scoring", "role": "AP",
            "boot_id": boot, "interface": interface, "ifindex": ifindex,
            "frequency_mhz": frequency, "width_mhz": width, "local_scheduler_limit_mbps": limit,
            "service_interface": service_interface or interface, "radio": radio, "peer": peer, "rf_rows": len(rows),
            "native_intervals": valid_intervals, "warmed_rows": len(vectors),
            "service_attempts": len(probes), "covered_warmed_rows": covered,
            "rf_sha256": hashlib.sha256(rf_raw).hexdigest(),
            "service_sha256": hashlib.sha256(service_raw).hexdigest()}


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--rf", type=Path, required=True)
    p.add_argument("--service", type=Path, required=True)
    p.add_argument("--ap-info", type=Path, required=True)
    p.add_argument("--peer", required=True)
    p.add_argument("--source", required=True)
    p.add_argument("--destination", required=True)
    p.add_argument("--transfer", action="store_true", help="verify independently observed AP geometry for a transfer holdout")
    p.add_argument("--service-interface", help="bound service device when the AP is bridged")
    args = p.parse_args()
    try:
        print(json.dumps(check(args.rf, args.service, args.ap_info,
                               args.peer, args.source, args.destination, transfer=args.transfer,
                               service_interface=args.service_interface), sort_keys=True))
    except (ValueError, KeyError, TypeError) as exc:
        p.exit(2, f"native capture refused: {exc}\n")
