#!/usr/bin/env python3
"""Run repeatable client-to-wired-server TCP and latency measurements."""

import argparse
import hashlib
import ipaddress
import json
import math
import subprocess
import time
from datetime import datetime, timezone
from pathlib import Path


def percentile(values, fraction):
    if not values:
        return None
    ordered = sorted(values)
    return round(ordered[max(0, math.ceil(fraction * len(ordered)) - 1)], 3)


def parse_iperf(data, *, server=None, port=None, minimum_seconds=None,
                source=None, streams=None, reverse=None):
    if data.get("error") or not isinstance(data.get("end"), dict):
        raise ValueError("iperf3 did not complete")
    start = data.get("start", {})
    connections = start.get("connected", [])
    profile = start.get("test_start", {})
    if server is not None:
        if profile.get("protocol") != "TCP" or not connections or any(
                entry.get("remote_host") != server or entry.get("remote_port") != port
                for entry in connections):
            raise ValueError("iperf3 did not measure TCP to the requested server and port")
    if source is not None and (not connections or any(c.get("local_host") != source for c in connections)):
        raise ValueError("iperf3 stream used the wrong client address")
    if streams is not None and (profile.get("num_streams") != streams or len(connections) != streams):
        raise ValueError("iperf3 stream count differs from the requested profile")
    if reverse is not None and profile.get("reverse") != int(reverse):
        raise ValueError("iperf3 direction differs from the requested profile")
    if server is not None and profile.get("target_bitrate", 0) != 0:
        raise ValueError("paced iperf3 data cannot qualify peak TCP goodput")
    end = data["end"]
    received = end.get("sum_received", {})
    sent = end.get("sum_sent", {})
    bps = received.get("bits_per_second")
    seconds = received.get("seconds")
    if type(bps) not in (int, float) or not math.isfinite(bps) or bps <= 0 or \
            type(seconds) not in (int, float) or not math.isfinite(seconds) or seconds < 1:
        raise ValueError("iperf3 lacks valid receiver goodput and duration")
    # Clients can round the receiver interval slightly below the requested time.
    if minimum_seconds is not None and (
            data.get("start", {}).get("test_start", {}).get("duration", 0) < minimum_seconds or
            seconds + .001 < minimum_seconds):
        raise ValueError("iperf3 receiver did not cover the requested duration")
    retransmits = sent.get("retransmits")
    if retransmits is not None and (type(retransmits) is not int or retransmits < 0):
        raise ValueError("iperf3 has invalid TCP retransmits")
    return {"receiver_gbps": bps / 1e9, "receiver_seconds": round(seconds, 3),
            "sender_tcp_retransmits": retransmits}


def parse_probe(data, source, target, expected_interval_ms=100, expected_interface=None, expected_slots=None):
    samples = data.get("samples", [])
    if data.get("source") != source or data.get("target") != target or \
            data.get("timing_valid") is not True or data.get("scheduler_misses") != 0 or \
            data.get("interval_ms") != expected_interval_ms or len(samples) < 10 or \
            (expected_interface is not None and data.get("interface") != expected_interface):
        raise ValueError("concurrent traffic probe is missing or timing-invalid")
    if expected_slots is not None and (len(samples) != expected_slots or
            data.get("sent") != expected_slots or data.get("transmitted") != expected_slots or
            any(s.get("error") for s in samples)):
        raise ValueError("traffic probe did not transmit the full requested window")
    seqs = [s.get("sequence") for s in samples]
    if seqs != list(range(1, len(samples) + 1)):
        raise ValueError("traffic probe has missing sequence slots")
    if any("reply_uptime_ms" in s and "rtt_ms" not in s for s in samples):
        raise ValueError("traffic probe has replies without RTT samples")
    rtts = [s["rtt_ms"] for s in samples if "reply_uptime_ms" in s]
    if expected_slots is not None and (data.get("received") != len(rtts) or
            data.get("lost") != expected_slots - len(rtts) or
            any(type(rtt) not in (int, float) or not math.isfinite(rtt) or rtt < 0
                for rtt in rtts)):
        raise ValueError("traffic probe reply accounting is inconsistent")
    return {"probe_sent": len(samples), "probe_lost": len(samples) - len(rtts),
            "loss_pct": round(100 * (len(samples) - len(rtts)) / len(samples), 3),
            "rtt_p50_ms": percentile(rtts, .50), "rtt_p95_ms": percentile(rtts, .95),
            "rtt_p99_ms": percentile(rtts, .99), "boot_id": data.get("boot_id")}


def read_link(interface):
    result = subprocess.run(["iw", "dev", interface, "link"], capture_output=True,
                            text=True, timeout=5, check=False)
    if result.returncode != 0 or "Connected to " not in result.stdout:
        raise ValueError("client is not associated on the requested interface")
    return result.stdout


def read_wifi_route(interface, source, target):
    """Attest that a bound client flow actually leaves via its Wi-Fi device."""
    try:
        address = ipaddress.IPv4Address(source)
        ipaddress.IPv4Address(target)
    except ipaddress.AddressValueError as exc:
        raise ValueError("client source and target must be IPv4 addresses") from exc
    if not interface or any(c not in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-"
                            for c in interface):
        raise ValueError("invalid client interface")
    addresses = subprocess.run(["ip", "-j", "-4", "addr", "show", "dev", interface],
                               capture_output=True, text=True, timeout=5, check=True)
    interfaces = json.loads(addresses.stdout)
    if len(interfaces) != 1 or interfaces[0].get("ifname") != interface or \
            not any(item.get("family") == "inet" and item.get("local") == str(address)
                    for item in interfaces[0].get("addr_info", [])):
        raise ValueError("source IPv4 address is not assigned to client Wi-Fi interface")
    route = subprocess.run(["ip", "-j", "-4", "route", "get", target, "from", source],
                           capture_output=True, text=True, timeout=5, check=True)
    entries = json.loads(route.stdout)
    if len(entries) != 1 or entries[0].get("dev") != interface or \
            entries[0].get("type") in ("blackhole", "unreachable", "prohibit"):
        raise ValueError("bound client route does not use the associated Wi-Fi interface")
    return {"source": source, "target": target, "dev": entries[0]["dev"],
            "gateway": entries[0].get("gateway"), "route": entries[0]}


def route_identity(routes):
    return {name: (entry["source"], entry["target"], entry["dev"], entry["gateway"],
                   entry["route"].get("prefsrc"), entry["route"].get("table"))
            for name, entry in routes.items()}


def run_one(args, output_dir, direction, streams, attempt):
    stem = f"{direction}-p{streams}-run{attempt:02d}"
    before = read_link(args.interface)
    routes_before = {"server": read_wifi_route(args.interface, args.source, args.server),
                     "probe": read_wifi_route(args.interface, args.source, args.probe_target)}
    probe_path = output_dir / f"{stem}-probe.json"
    iperf_path = output_dir / f"{stem}-iperf.json"
    probe_cmd = [args.probe_bin, "-source", args.source, "-target", args.probe_target,
                 "-interface", args.interface,
                 "-interval", "100ms", "-duration", f"{args.seconds + 4}s",
                 "-wait", "1s", "-output", str(probe_path)]
    iperf_cmd = ["iperf3", "-c", args.server, "-B", args.source, "-p", str(args.port),
                 "-P", str(streams), "-t", str(args.seconds), "-J"]
    if direction == "server-to-client":
        iperf_cmd.append("-R")
    started = datetime.now(timezone.utc).isoformat()
    probe = subprocess.Popen(probe_cmd, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE,
                             text=True)
    try:
        time.sleep(.5)
        result = subprocess.run(iperf_cmd, capture_output=True, text=True,
                                timeout=args.seconds + 20, check=False)
        iperf_path.write_text(result.stdout)
        if result.returncode != 0:
            raise ValueError(f"iperf3 failed: {result.stderr.strip()[:240]}")
        iperf = parse_iperf(json.loads(result.stdout), server=args.server, port=args.port,
                            minimum_seconds=args.seconds, source=args.source, streams=streams,
                            reverse=(direction == "server-to-client"))
        stderr = probe.communicate(timeout=args.seconds + 10)[1]
        if probe.returncode != 0:
            raise ValueError(f"traffic probe failed: {stderr.strip()[:240]}")
        latency = parse_probe(json.loads(probe_path.read_text()), args.source, args.probe_target,
                              expected_interface=args.interface, expected_slots=(args.seconds + 4) * 10)
        after = read_link(args.interface)
        if before.splitlines()[0] != after.splitlines()[0]:
            raise ValueError("client BSSID changed during a throughput run")
        routes_after = {"server": read_wifi_route(args.interface, args.source, args.server),
                        "probe": read_wifi_route(args.interface, args.source, args.probe_target)}
        (output_dir / f"{stem}-routes.json").write_text(
            json.dumps({"before": routes_before, "after": routes_after}, indent=2) + "\n")
        if route_identity(routes_before) != route_identity(routes_after):
            raise ValueError("client server or probe route changed during throughput run")
        (output_dir / f"{stem}-link-before.txt").write_text(before)
        (output_dir / f"{stem}-link-after.txt").write_text(after)
        return {"direction": direction, "streams": streams, "attempt": attempt,
                "started_utc": started, **iperf, **latency,
                "raw_iperf": iperf_path.name, "raw_probe": probe_path.name,
                "raw_routes": f"{stem}-routes.json"}
    finally:
        if probe.poll() is None:
            probe.terminate()
            try:
                probe.communicate(timeout=2)
            except subprocess.TimeoutExpired:
                probe.kill()
                probe.communicate()


def throughput_by_direction(runs):
    groups = {}
    for run in runs:
        groups.setdefault((run["direction"], run["streams"]), []).append(run["receiver_gbps"])
    return [{"direction": direction, "streams": streams, "run_count": len(rates),
             "receiver_min_gbps": min(rates), "receiver_median_gbps": percentile(rates, .50),
             "receiver_max_gbps": max(rates)}
            for (direction, streams), rates in sorted(groups.items())]


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--interface", required=True)
    p.add_argument("--source", required=True, help="client Wi-Fi IPv4 address")
    p.add_argument("--server", required=True, help="wired iperf3 server IPv4 address")
    p.add_argument("--probe-target", required=True, help="independent wired latency target IPv4")
    p.add_argument("--probe-bin", required=True, help="built tools/t2-probe binary")
    p.add_argument("--port", type=int, default=5201)
    p.add_argument("--seconds", type=int, default=30)
    p.add_argument("--repeats", type=int, default=5)
    p.add_argument("--scenario", required=True, choices=("direct-root", "client-relay", "two-hop"))
    p.add_argument("--metadata", required=True, help="JSON of client, AP, firmware and actual radio capability")
    p.add_argument("--wired-baseline-json", required=True,
                   help="raw iperf3 JSON from the independent wired path")
    p.add_argument("--target-gbps", type=float, default=0, help="optional scenario-specific floor")
    p.add_argument("--output-dir", required=True)
    args = p.parse_args()
    if args.seconds < 10 or args.repeats < 1 or args.port < 1 or args.port > 65535 or \
            not math.isfinite(args.target_gbps) or args.target_gbps < 0:
        p.error("invalid duration, repeats, port or target")
    baseline_raw = Path(args.wired_baseline_json).read_bytes()
    baseline = parse_iperf(json.loads(baseline_raw), server=args.server, port=args.port,
                           minimum_seconds=args.seconds)
    if baseline["receiver_gbps"] <= args.target_gbps:
        p.error("wired baseline must exceed the target for at least the run duration")
    metadata = json.loads(Path(args.metadata).read_text())
    if not isinstance(metadata, dict) or not metadata.get("client") or not metadata.get("ap") or \
            not metadata.get("radio"):
        p.error("metadata must name client, AP and observed radio capability")
    output = Path(args.output_dir)
    output.mkdir(parents=True, exist_ok=False)
    (output / "wired-baseline-iperf.json").write_bytes(baseline_raw)
    runs = []
    try:
        for direction in ("client-to-server", "server-to-client"):
            for streams in (1, 8):
                for attempt in range(1, args.repeats + 1):
                    runs.append(run_one(args, output, direction, streams, attempt))
    except Exception as exc:
        (output / "failure.json").write_text(json.dumps({"error": str(exc), "completed_runs": runs}, indent=2))
        raise
    summary = {"scenario": args.scenario, "metadata": metadata, "source": args.source,
               "server": args.server, "probe_target": args.probe_target,
               "wired_baseline_gbps": baseline["receiver_gbps"],
               "wired_baseline_sha256": hashlib.sha256(baseline_raw).hexdigest(),
               "target_gbps": args.target_gbps or None, "run_count": len(runs),
               "runs": runs, "all_runs_meet_target": (all(r["receiver_gbps"] >= args.target_gbps
                                                     for r in runs) if args.target_gbps else None),
               "throughput_by_direction": throughput_by_direction(runs),
               "receiver_min_gbps": min(r["receiver_gbps"] for r in runs),
               "receiver_median_gbps": percentile([r["receiver_gbps"] for r in runs], .50),
               "limits": "Router-to-router and PHY rates do not substitute for this client goodput result."}
    (output / "summary.json").write_text(json.dumps(summary, indent=2) + "\n")
    print(json.dumps({"output": str(output), "run_count": len(runs),
                      "receiver_min_gbps": summary["receiver_min_gbps"],
                      "all_runs_meet_target": summary["all_runs_meet_target"]}))


if __name__ == "__main__":
    main()
