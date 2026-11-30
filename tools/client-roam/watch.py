#!/usr/bin/env python3
"""Poll a Linux client's current BSSID without scanning or changing Wi-Fi.

Run this and t2-probe on the same client so their boot-uptime clocks align.
An association transition is bounded by poll times, never an exact roam time.
"""

import argparse
import json
import os
import re
import subprocess
import time


MAC = re.compile(r"^Connected to ([0-9a-f:]{17}) ", re.IGNORECASE | re.MULTILINE)
SIGNAL = re.compile(r"^\s*signal:\s*(-?\d+) dBm", re.MULTILINE)
RATE = re.compile(r"^\s*(tx|rx) bitrate:\s*([\d.]+) MBit/s", re.MULTILINE)


def parse_link(output):
    match = MAC.search(output)
    if match is None and "Not connected." not in output:
        raise ValueError("iw returned no association state")
    rates = {f"{direction}_mbps": float(value) for direction, value in RATE.findall(output)}
    signal = SIGNAL.search(output)
    return {
        "bssid": match.group(1).lower() if match else None,
        "signal_dbm": int(signal.group(1)) if signal else None,
        **rates,
    }


def uptime_ms():
    return time.clock_gettime_ns(time.CLOCK_BOOTTIME) / 1_000_000


def run(args):
    if args.interval_ms < 20 or args.duration_s <= 0 or args.duration_s * 1000 / args.interval_ms > 60000:
        raise ValueError("interval must be at least 20 ms and capture at most 60000 polls")
    if not re.fullmatch(r"[A-Za-z0-9_.-]{1,32}", args.interface):
        raise ValueError("invalid interface name")
    boot_id = open("/proc/sys/kernel/random/boot_id", encoding="ascii").read().strip()
    fd = os.open(args.output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8", buffering=1) as stream:
        header = {"kind": "header", "schema": 1, "source": "live_iw_poll",
                  "boot_id": boot_id, "interface": args.interface,
                  "interval_ms": args.interval_ms, "clock": "CLOCK_BOOTTIME"}
        stream.write(json.dumps(header, separators=(",", ":")) + "\n")
        start = uptime_ms()
        count = int(args.duration_s * 1000 / args.interval_ms)
        for sequence in range(1, count + 1):
            due = start + (sequence - 1) * args.interval_ms
            delay = due - uptime_ms()
            if delay > 0:
                time.sleep(delay / 1000)
            before = uptime_ms()
            sample = {"kind": "link", "sequence": sequence,
                      "scheduler_late_ms": round(max(0.0, before - due), 3)}
            try:
                result = subprocess.run(["iw", "dev", args.interface, "link"],
                                        capture_output=True, text=True,
                                        timeout=max(1.0, args.interval_ms / 1000 * 3), check=True)
                sample.update(parse_link(result.stdout))
            except (OSError, subprocess.SubprocessError, ValueError) as exc:
                sample["error"] = type(exc).__name__
                sample["bssid"] = None
            after = uptime_ms()
            sample["uptime_ms"] = round((before + after) / 2, 3)
            sample["poll_duration_ms"] = round(after - before, 3)
            stream.write(json.dumps(sample, separators=(",", ":")) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--interface", required=True, help="client Wi-Fi interface")
    parser.add_argument("--output", required=True, help="new JSONL file (mode 0600)")
    parser.add_argument("--interval-ms", type=int, default=100)
    parser.add_argument("--duration-s", type=float, default=120)
    args = parser.parse_args()
    run(args)


if __name__ == "__main__":
    main()
