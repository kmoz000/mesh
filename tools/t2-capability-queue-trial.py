#!/usr/bin/env python3
"""Bounded traffic-only T2 A/B/A trial. Requires WMESH_SSH_PASSWORD.

All remote files are temporary; no radio, TDMA, qdisc, UCI or service writes.
The program intentionally stops on any preflight drift and retains partial
evidence. Traffic generators have router-local kill deadlines as well as
host-side subprocess deadlines.
"""
from __future__ import annotations

import datetime as dt
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import time

ROOT = "10.255.255.38"
RELAY = "10.255.255.39"
HASH = "921f57e9296ec7c7c3b5be18102afeef8b991e73661952a5df3714be0e648647"
BOOTS = {ROOT: "f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35", RELAY: "ca6c9a17-1b59-4e82-9844-dee69d2c5a70"}
BSSID = "02:03:7f:12:dd:df"
BASE = Path(__file__).resolve().parents[1]
STAMP = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
OUT = BASE / "raw" / f"t2-capability-queue-{STAMP}"
REMOTE = f"/tmp/wmesh-capqueue-{STAMP}"
PROBE_SHA256 = "fa250be3d249529ca312ce7e37ed449504d04da50de55469854114d3c82189d0"
PROBE_SECONDS = 330
# Optional pre-staged read-only collector. No daemon restart or model enable.
FIELD_CAPTURE_SHA256 = os.environ.get("WMESH_FIELD_CAPTURE_SHA256", "")
FIELD_CAPTURE_SECONDS = PROBE_SECONDS - 40  # finish before probe collection

def shell(host: str, command: str, *, input_text: str | None = None, timeout: int = 15) -> subprocess.CompletedProcess[str]:
    env = os.environ.copy()
    env["SSHPASS"] = env["WMESH_SSH_PASSWORD"]
    argv = ["sshpass", "-e", "ssh", "-o", "HostKeyAlgorithms=+ssh-rsa", "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa", "-o", "ConnectTimeout=5", "-o", "StrictHostKeyChecking=accept-new", f"root@{host}", command]
    for attempt in range(3):
        result = subprocess.run(argv, input=input_text, capture_output=True, text=True, timeout=timeout, env=env)
        # An authentication rejection proves the remote command never ran.
        # Only that case is safe to retry, including for traffic commands.
        if result.returncode != 255 or "Permission denied" not in result.stderr or attempt == 2:
            return result
        time.sleep(1 + attempt)
    raise AssertionError("unreachable")

def checked(host: str, command: str, **kwargs) -> str:
    result = shell(host, command, **kwargs)
    if result.returncode:
        raise RuntimeError(f"{host}: command failed ({result.returncode}): {command}\n{result.stderr[-700:]}")
    return result.stdout

def save(name: str, content: str) -> None:
    (OUT / name).write_text(content)

def state(host: str, label: str) -> str:
    radio = "wmbh0" if host == ROOT else "wmbhsta0"
    peer = "10.98.98.2" if host == ROOT else "10.98.98.1"
    source = "10.98.98.1" if host == ROOT else "10.98.98.2"
    assoc = "iw dev wmbh0 station get 00:03:7f:12:1b:1b" if host == ROOT else "wpa_cli -i wmbhsta0 status"
    cfg = "cat /sys/kernel/debug/tdma_radio/wifi2/cfg" if host == ROOT else ":"
    command = f"cat /proc/sys/kernel/random/boot_id; sha256sum /usr/sbin/wmeshd; iw dev {radio} info; {assoc}; ip -4 route get {peer} from {source}; ip -4 route get {RELAY if host == ROOT else ROOT} from {host}; tc -d qdisc show dev {radio}; {cfg}"
    body = checked(host, command)
    save(f"state-{label}-{'root' if host == ROOT else 'relay'}.txt", body)
    required = [BOOTS[host], HASH, "6595 MHz", "width: 160 MHz", "qdisc noqueue", f"from {source}", "dev wantastic0"]
    required += (["authorized:\tyes", "Station 00:03:7f:12:1b:1b", "tdma switch[0/1]: 1", "limit speed[1~10240]: 5000 Mbps"] if host == ROOT else [f"bssid={BSSID}", "wpa_state=COMPLETED", "dev wmbhsta0"])
    for value in required:
        if value not in body:
            raise RuntimeError(f"{host}: {label} invariant missing: {value}")
    return body

def start_probe(host: str, name: str, source: str, target: str, device: str) -> None:
    path = f"{REMOTE}/{name}"
    command = f"start-stop-daemon -S -b -m -p {path}.pid -x /tmp/t2-capqueue-probe -- -source {source} -target {target} -interface {device} -interval 100ms -duration {PROBE_SECONDS}s -wait 1s -output {path}.json"
    checked(host, command)
    checked(host, f"test -s {path}.pid && kill -0 $(cat {path}.pid)")

def start_samplers(host: str) -> None:
    role = "root" if host == ROOT else "relay"
    path = f"{REMOTE}/host-sample"
    checked(host, f"start-stop-daemon -S -b -m -p {path}.pid -x /bin/sh -- {REMOTE}/sample.sh {role} {path}.txt")
    checked(host, f"test -s {path}.pid && kill -0 $(cat {path}.pid)")
    time.sleep(2.2)
    # Fail before any traffic if the router does not support the intended
    # half-second cadence (BusyBox `sleep 0.5` silently failed in run one).
    sample_text = checked(host, f"grep '^SAMPLE ' {path}.txt")
    starts = re.findall(r"^SAMPLE \d+ uptime=([\d.]+)$", sample_text, flags=re.M)
    span = float(starts[-1]) - float(starts[0]) if starts else 0
    coverage = len(starts) / (1 + 2 * span) if span > 0 else 0
    if span < 2 or not 0.95 <= coverage <= 1.05:
        raise RuntimeError(f"{role}: invalid 500 ms sampler cadence: {len(starts)} samples over {span:.2f}s, coverage {coverage:.3f}")
    save(f"sampler-startup-{role}.json", json.dumps({"samples": len(starts), "span_s": span, "coverage": coverage}, indent=2) + "\n")
    if host == ROOT:
        script = f"#!/bin/sh\nfor n in 1 2 3 4 5 6; do /tmp/qsdk-tdma-sample -interval 500ms -duration 60s || exit $?; done > {REMOTE}/qsdk.jsonl 2> {REMOTE}/qsdk.err\n"
        checked(host, f"cat > {REMOTE}/qsdk.sh && chmod 700 {REMOTE}/qsdk.sh", input_text=script)
        checked(host, f"start-stop-daemon -S -b -m -p {REMOTE}/qsdk.pid -x /bin/sh -- {REMOTE}/qsdk.sh")
        checked(host, f"test -s {REMOTE}/qsdk.pid && kill -0 $(cat {REMOTE}/qsdk.pid)")

def start_field_capture() -> None:
    if not FIELD_CAPTURE_SHA256:
        return
    if not re.fullmatch(r"[0-9a-f]{64}", FIELD_CAPTURE_SHA256):
        raise RuntimeError("invalid WMESH_FIELD_CAPTURE_SHA256")
    actual = checked(RELAY, "sha256sum /tmp/field-ai-capture").split()[0]
    if actual != FIELD_CAPTURE_SHA256:
        raise RuntimeError("field capture binary SHA-256 mismatch")
    path = f"{REMOTE}/relay-field-ai"
    checked(RELAY, f"start-stop-daemon -S -b -m -p {path}.pid -x /tmp/field-ai-capture -- -role agent -status /tmp/wmesh-status.json -interval 2s -duration {FIELD_CAPTURE_SECONDS}s -max-bytes 67108864 -output {path}.jsonl")
    checked(RELAY, f"test -s {path}.pid && kill -0 $(cat {path}.pid)")

def marker(label: str) -> None:
    now = dt.datetime.now(dt.timezone.utc).isoformat()
    with (OUT / "phases.jsonl").open("a") as file:
        file.write(json.dumps({"label": label, "at": now, "host_monotonic": time.monotonic()}) + "\n")

def traffic(label: str, seconds: int, mode: str, rate: int = 0) -> None:
    # The BusyBox shell watcher kills only this client after a bounded delay.
    # Remote JSON is saved first and copied to the host even if SSH fails.
    args = ["iperf3", "-c", "10.98.98.1", "-B", "10.98.98.2", "-p", "5201", "-P", "4", "-t", str(seconds), "-J"]
    if mode == "reverse":
        args.append("-R")
    elif mode == "bidir":
        args.append("--bidir")
        if rate:
            args.extend(["-b", f"{rate}M"])
    command = " ".join(shlex.quote(x) for x in args)
    target = f"{REMOTE}/{label}"
    deadline = seconds + 8
    remote = f"{command} > {target}.json 2> {target}.err & p=$!; (sleep {deadline}; kill $p 2>/dev/null) & w=$!; wait $p; rc=$?; kill $w 2>/dev/null; printf '%s' $rc > {target}.exit; cat {target}.json; exit $rc"
    marker(label + "-start")
    result = shell(RELAY, remote, timeout=deadline + 8)
    marker(label + "-end")
    save(label + ".json", result.stdout)
    save(label + ".ssh-stderr", result.stderr)
    if result.returncode:
        raise RuntimeError(f"{label}: iperf3 or SSH failed with {result.returncode}")
    data = json.loads(result.stdout)
    if "error" in data:
        raise RuntimeError(f"{label}: iperf3 error: {data['error']}")

def receiver(label: str) -> float:
    data = json.loads((OUT / (label + ".json")).read_text())
    streams = data["end"]["streams"]
    return sum(s["receiver"]["bits_per_second"] for s in streams) / 1e6

def collect(host: str) -> None:
    role = "root" if host == ROOT else "relay"
    files = ["host-sample.txt", "host-sample.pid", "radio.json", "radio.pid", "overlay.json", "overlay.pid"]
    if host == RELAY and FIELD_CAPTURE_SHA256:
        files += ["field-ai.jsonl", "field-ai.pid"]
    if host == ROOT:
        files += ["qsdk.jsonl", "qsdk.err", "qsdk.pid"]
    for name in files:
        remote_name = f"relay-{name}" if name.startswith("field-ai") else name
        result = shell(host, f"cat {REMOTE}/{remote_name}", timeout=30)
        if result.returncode == 0:
            save(f"{role}-{name}", result.stdout)

def main() -> int:
    if not os.environ.get("WMESH_SSH_PASSWORD"):
        raise RuntimeError("set WMESH_SSH_PASSWORD in the process environment")
    OUT.mkdir(parents=True)
    save("method.json", json.dumps({"stamp": STAMP, "remote_tmpfs": REMOTE, "plan": "docs/validation/t2-capability-queue-next-trial-2026-11-29.md", "probe_duration_s": PROBE_SECONDS, "probe_sha256": PROBE_SHA256, "field_capture_sha256": FIELD_CAPTURE_SHA256 or None, "field_capture_duration_s": FIELD_CAPTURE_SECONDS if FIELD_CAPTURE_SHA256 else None, "source": "traffic only"}, indent=2) + "\n")
    try:
        for host in (ROOT, RELAY):
            state(host, "pre")
            probe_hash = checked(host, "sha256sum /tmp/t2-capqueue-probe").split()[0]
            if probe_hash != PROBE_SHA256:
                raise RuntimeError(f"{host}: probe binary hash mismatch")
            checked(host, f"mkdir -m 700 -p {REMOTE}")
            script = (BASE / "tools/t2-capability-queue-sample.sh").read_text()
            checked(host, f"cat > {REMOTE}/sample.sh && chmod 700 {REMOTE}/sample.sh", input_text=script)
        probe_started = time.monotonic()
        start_probe(ROOT, "radio", "10.98.98.1", "10.98.98.2", "br-lan")
        start_probe(ROOT, "overlay", ROOT, RELAY, "wantastic0")
        start_probe(RELAY, "radio", "10.98.98.2", "10.98.98.1", "wmbhsta0")
        start_probe(RELAY, "overlay", RELAY, ROOT, "wantastic0")
        for host in (ROOT, RELAY):
            start_samplers(host)
        start_field_capture()
        time.sleep(2)
        traffic("separate-relay-root", 10, "forward")
        traffic("separate-root-relay", 10, "reverse")
        cap = min(receiver("separate-relay-root"), receiver("separate-root-relay"))
        pace = int((0.65 * cap / 4) // 25 * 25)
        if pace < 25:
            raise RuntimeError(f"invalid derived pacing target {pace} Mb/s")
        save("derived-rate.json", json.dumps({"separate_min_mbps": cap, "formula": "floor_to_25M(0.65 * min / 4)", "per_stream_mbps": pace}, indent=2) + "\n")
        for triplet in range(1, 4):
            for phase, rate in (("a1", 0), ("b", pace), ("a2", 0)):
                label = f"t{triplet}-{phase}"
                for host in (ROOT, RELAY):
                    state(host, label)
                traffic(label, 15, "bidir", rate)
                time.sleep(1)
        for host in (ROOT, RELAY):
            state(host, "post")
        # A probe writes its JSON only when its bounded run ends.
        while time.monotonic() < probe_started + PROBE_SECONDS + 3:
            time.sleep(min(20, probe_started + PROBE_SECONDS + 3 - time.monotonic()))
        if FIELD_CAPTURE_SHA256:
            lines = int(checked(RELAY, f"wc -l < {REMOTE}/relay-field-ai.jsonl").strip())
            if lines != 1 + FIELD_CAPTURE_SECONDS // 2:
                raise RuntimeError(f"field capture incomplete: {lines} JSONL lines")
        return 0
    except Exception as exc:
        save("abort.txt", f"{type(exc).__name__}: {exc}\n")
        print(f"ABORT: {exc}", file=sys.stderr)
        return 1
    finally:
        # Probe duration and sampler iteration bounds are local to each router;
        # they finish even if SSH is lost. Collect every available raw file.
        for host in (ROOT, RELAY):
            try:
                collect(host)
            except Exception as exc:
                save(f"collect-{'root' if host == ROOT else 'relay'}.error", str(exc) + "\n")
        print(OUT)

if __name__ == "__main__":
    sys.exit(main())
