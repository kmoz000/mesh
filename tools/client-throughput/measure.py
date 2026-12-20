#!/usr/bin/env python3
"""Run repeatable client-to-wired-server TCP and latency measurements."""

import argparse
import hashlib
import ipaddress
import json
import math
import subprocess
import time
import uuid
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
    if server is not None and any(section.get("target_bitrate", 0) != 0 for section in (start, profile)):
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


def boot_clock():
    """Bound BOOTTIME minus MONOTONIC, so a suspend cannot hide in a run."""
    boot_id = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
    first = time.monotonic_ns()
    boot = time.clock_gettime_ns(time.CLOCK_BOOTTIME)
    last = time.monotonic_ns()
    return {"id": boot_id, "boot_ns": boot, "offset_low_ns": boot - last,
            "offset_high_ns": boot - first}


def finite(value):
    return type(value) in (int, float) and math.isfinite(value)


def loaded_probe(probe, tcp, clock):
    """Caller has already validated the TCP profile and full probe accounting."""
    before, after = clock["before_probe"], clock["after_probe"]
    boot_id = before["id"]
    try:
        uid = uuid.UUID(boot_id)
    except (ValueError, TypeError, AttributeError):
        raise ValueError("invalid Linux boot ID") from None
    if uid.int == 0 or str(uid) != boot_id or not (
            boot_id == after["id"] == probe.get("boot_id") == probe.get("boot_id_end", boot_id)):
        raise ValueError("load and probe clocks have different or invalid boot IDs")
    drift = (after["offset_high_ns"] - before["offset_low_ns"]) / 1e6
    if not 0 <= drift <= 2:
        raise ValueError("suspend or ambiguous Linux boot clock during measurement")
    a, b = clock["before_iperf_ns"] / 1e6, clock["after_iperf_ns"] / 1e6
    if not before["boot_ns"] / 1e6 <= a < b <= after["boot_ns"] / 1e6:
        raise ValueError("invalid iperf3 process time bounds")
    durations = []
    for name in ("sum_sent", "sum_received"):
        summary = tcp["end"].get(name, {})
        sec, end = summary.get("seconds"), summary.get("end")
        if summary.get("start") != 0 or not finite(sec) or not finite(end) or sec <= 0 or (
                abs(sec - end) > .001 or sec * 1000 > b - a + 1):
            raise ValueError("invalid iperf3 transfer interval for loaded probes")
        durations.append(min(sec, end))
    # A transfer of length D anywhere within [a,b] always covers [b-D,a+D].
    # Bound both endpoints inward by 1 ms for iperf's duration precision.
    duration = min(*durations, tcp["start"]["test_start"]["duration"]) * 1000 - 1
    start, stop = b - duration, a + duration
    anchor, err = probe.get("started_uptime_ms"), probe.get("uptime_anchor_error_ms")
    if not finite(anchor) or not finite(err) or not 10 <= err <= 50 or not (
            before["boot_ns"] / 1e6 - err <= anchor <= after["boot_ns"] / 1e6 + err):
        raise ValueError("invalid probe uptime anchor or uncertainty")
    interval, wait = probe.get("interval_ms"), probe.get("reply_wait_ms")
    if interval != 100 or wait != 1000:
        raise ValueError("unexpected loaded probe interval or reply window")
    margin = err + drift
    eligible, rtts = [], []
    for i, sample in enumerate(probe["samples"]):
        sent = sample.get("sent_uptime_ms")
        scheduled = anchor + i * interval
        if not finite(sent) or not scheduled <= sent < scheduled + interval:
            raise ValueError("probe send outside its Linux uptime slot")
        # Select a fixed cohort by send time. Include the full reply timeout
        # even for fast replies, avoiding outcome-dependent boundary selection.
        if sent - margin < start or sent + wait + margin > stop:
            continue
        eligible.append(sent)
        if "reply_uptime_ms" in sample:
            reply, rtt = sample["reply_uptime_ms"], sample["rtt_ms"]
            if not finite(reply) or not finite(rtt) or not 0 <= rtt <= wait or (
                    abs(reply - sent - rtt) > .001):
                raise ValueError("inconsistent loaded probe reply timing")
            rtts.append(rtt)
    if len(eligible) < max(20, math.ceil(.8 * duration / interval)) or (
            eligible[-1] - eligible[0] + interval < .8 * duration):
        raise ValueError("insufficient loaded probe coverage")
    lost = len(eligible) - len(rtts)
    return {"clock": clock, "overlap_start_ms": start, "overlap_end_ms": stop,
            "send_margin_ms": margin, "first_send_ms": eligible[0], "last_send_ms": eligible[-1],
            "probe_sent": len(eligible), "probe_lost": lost, "loss_pct": 100 * lost / len(eligible),
            "rtt_p95_ms": sorted(rtts)[math.ceil(.95 * len(rtts)) - 1] if len(rtts) >= 20 else None}


def service_summary(runs, target, max_p95, max_loss):
    if max_p95 is None and max_loss is None:
        return {}
    for run in runs:
        sample = run["loaded_probe"]
        run["meets_service_budgets"] = (
            run["receiver_gbps"] >= target and
            (max_p95 is None or (sample["rtt_p95_ms"] is not None and sample["rtt_p95_ms"] <= max_p95)) and
            (max_loss is None or sample["loss_pct"] <= max_loss))
    return {"max_loaded_p95_ms": max_p95, "max_loaded_loss_pct": max_loss,
            "all_runs_meet_service_budgets": bool(runs) and all(r["meets_service_budgets"] for r in runs)}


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
    joint = args.max_loaded_p95_ms is not None or args.max_loaded_loss_pct is not None
    clock = {"before_probe": boot_clock()} if joint else {}
    probe = subprocess.Popen(probe_cmd, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE,
                             text=True)
    try:
        time.sleep(.5)
        if joint:
            clock["before_iperf_ns"] = time.clock_gettime_ns(time.CLOCK_BOOTTIME)
        result = subprocess.run(iperf_cmd, capture_output=True, text=True,
                                timeout=args.seconds + 20, check=False)
        if joint:
            clock["after_iperf_ns"] = time.clock_gettime_ns(time.CLOCK_BOOTTIME)
        iperf_path.write_text(result.stdout)
        if result.returncode != 0:
            raise ValueError(f"iperf3 failed: {result.stderr.strip()[:240]}")
        tcp = json.loads(result.stdout)
        iperf = parse_iperf(tcp, server=args.server, port=args.port,
                            minimum_seconds=args.seconds, source=args.source, streams=streams,
                            reverse=(direction == "server-to-client"))
        stderr = probe.communicate(timeout=args.seconds + 10)[1]
        if probe.returncode != 0:
            raise ValueError(f"traffic probe failed: {stderr.strip()[:240]}")
        if joint:
            clock["after_probe"] = boot_clock()
            (output_dir / f"{stem}-clock.json").write_text(json.dumps(clock, indent=2) + "\n")
        trace = json.loads(probe_path.read_text())
        latency = parse_probe(trace, args.source, args.probe_target,
                              expected_interface=args.interface, expected_slots=(args.seconds + 4) * 10)
        if joint:
            latency["loaded_probe"] = loaded_probe(trace, tcp, clock)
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
    p.add_argument("--max-loaded-p95-ms", type=float, help="maximum loaded ICMP p95 RTT per run")
    p.add_argument("--max-loaded-loss-pct", type=float, help="maximum loaded ICMP loss percent per run")
    p.add_argument("--output-dir", required=True)
    args = p.parse_args()
    if args.seconds < 10 or args.repeats < 1 or args.port < 1 or args.port > 65535 or \
            not math.isfinite(args.target_gbps) or args.target_gbps < 0:
        p.error("invalid duration, repeats, port or target")
    if args.max_loaded_p95_ms is not None and (not finite(args.max_loaded_p95_ms) or args.max_loaded_p95_ms < 0):
        p.error("loaded p95 must be a finite nonnegative value")
    if args.max_loaded_loss_pct is not None and not 0 <= args.max_loaded_loss_pct <= 100:
        p.error("loaded loss percent must be between 0 and 100")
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
    joint = service_summary(runs, args.target_gbps, args.max_loaded_p95_ms, args.max_loaded_loss_pct)
    summary.update(joint)
    (output / "summary.json").write_text(json.dumps(summary, indent=2) + "\n")
    print(json.dumps({"output": str(output), "run_count": len(runs),
                      "receiver_min_gbps": summary["receiver_min_gbps"],
                      "all_runs_meet_target": summary["all_runs_meet_target"], **joint}))


if __name__ == "__main__":
    main()
