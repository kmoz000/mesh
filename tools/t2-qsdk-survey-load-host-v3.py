#!/usr/bin/env python3
"""One-shot, exploratory QSDK survey comparison on routed .51 6/5 GHz links.

Source only until reviewed. The relay helper creates a bounded temporary
iperf3 listener and procd cleanup state; no route, bridge, radio or firewall
configuration is changed.
"""
from __future__ import annotations

import argparse
import concurrent.futures
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import threading
import time

from t2_qsdk_iperf_v3 import IperfEvidenceError, parse_t2_udp_3101


HOSTS = {"38": "10.255.255.38", "39": "10.255.255.39", "51": "10.255.255.51"}
RADIOS = {"38": (("wmbh0", "wifi3", 6595), ("wmbh1", "wifi1", 5745)),
          "39": (("wmbhsta0", "wifi3", 6595),),
          "51": (("wmbhsta0", "wifi2", 6595), ("wmbhsta1", "wifi1", 5745))}
PATHS = {"6g": ("wmbhsta0", "10.98.99.2", "10.98.99.1", 6595),
         "5g": ("wmbhsta1", "10.99.99.2", "10.99.99.1", 5745)}
ROOT_DEFAULT = "default via 192.168.24.1 dev eth0 proto static src 192.168.24.250"
RELAY39_DEFAULT = "default via 10.98.98.1 dev wmbhsta0 metric 100"
RELAY51_DEFAULTS = {
    "default via 10.98.99.1 dev wmbhsta0 metric 100",
    "default via 10.99.99.1 dev wmbhsta1 metric 300",
    "default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500",
}
SSH_OPTS = ("-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
            "-o", "ConnectTimeout=4", "-o", "ConnectionAttempts=1",
            "-o", "HostKeyAlgorithms=+ssh-rsa", "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa")
BOOT = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\Z")
SHA = re.compile(r"[0-9a-f]{64}\Z")
FULL_STAGE = "/tmp/wmesh-qsdk-survey-full-v3"
FREQ = re.compile(r"\((\d{4}) MHz\)")
HOME = re.compile(r"freq:\s*(\d+),\s*rx_bss:\s*(\d+),\s*total:\s*(\d+),\s*tx:\s*(\d+),"
                  r"\s*rx:\s*(\d+),\s*busy:\s*(\d+),\s*busy_ext:\s*(\d+)"
                  r"(?:,\s*timestamp:\s*(\d+))?")


class TrialError(RuntimeError):
    pass


class Monitor(threading.Thread):
    """Owns one continuous, independent read-only SSH health stream."""

    def __init__(self, run: "Run", host: str) -> None:
        super().__init__(name=f"health-{host}", daemon=True)
        self.run_owner = run
        self.host = host
        self.stop_event = threading.Event()
        self.lock = threading.Lock()
        self.consecutive = 0
        self.last_good = 0.0
        self.healthy = False
        self.established = False
        self.alarm = False
        self.log = (run.path / f"health-{host}.jsonl").open("x", encoding="utf-8")

    def run(self) -> None:
        owner = self.run_owner
        while not self.stop_event.is_set():
            if self.host == "38":
                command = "cat /proc/sys/kernel/random/boot_id; ip -4 route show default; ping -n -I br-lan -c 1 -W 1 10.98.98.2"
            elif self.host == "39":
                command = "cat /proc/sys/kernel/random/boot_id; ip -4 route show default; ping -n -I wmbhsta0 -c 1 -W 1 10.98.98.1"
            else:
                command = "cat /proc/sys/kernel/random/boot_id; ip -4 route show default; ip -o link show dev eth5"
            argv = (owner.wired_ssh_argv(command) if self.host == "wired51"
                    else owner.ssh_argv(self.host, command))
            try:
                result = subprocess.run(argv, capture_output=True, text=True, timeout=7, check=False)
                lines = [line.strip() for line in result.stdout.splitlines()]
                routes = {line for line in lines if line.startswith("default ")}
                expected = ({ROOT_DEFAULT} if self.host == "38" else
                            {RELAY39_DEFAULT} if self.host == "39" else RELAY51_DEFAULTS)
                healthy = (result.returncode == 0 and bool(lines) and
                           lines[0] == owner.boots["51" if self.host == "wired51" else self.host] and
                           routes == expected and
                           (("1 packets received" in result.stdout or "1 received" in result.stdout)
                            if self.host != "wired51" else "LOWER_UP" in result.stdout))
                error = "" if healthy else "boot_route_ping_or_eth5_changed"
                raw = result.stdout[-4000:]
                stderr = result.stderr[-1000:]
            except Exception as exc:
                healthy, error, raw, stderr = False, type(exc).__name__, "", str(exc)
            now = time.monotonic()
            with self.lock:
                self.consecutive = self.consecutive + 1 if healthy else 0
                self.healthy = healthy
                if self.established and not healthy:
                    self.alarm = True
                if healthy:
                    self.last_good = now
                self.log.write(json.dumps({"utc_ns": time.time_ns(), "host_mono_ns": time.monotonic_ns(),
                                           "healthy": healthy, "error": error, "stdout": raw,
                                           "stderr": stderr}, sort_keys=True) + "\n")
                self.log.flush()
            self.stop_event.wait(1)
        self.log.close()

    def ready(self) -> bool:
        with self.lock:
            good = (self.is_alive() and self.healthy and self.consecutive >= 2 and
                    0 <= time.monotonic() - self.last_good <= 8)
            if good:
                self.established = True
            return good and not self.alarm


class Run:
    def __init__(self, args: argparse.Namespace) -> None:
        self.args = args
        self.path = Path(args.output_dir)
        self.path.mkdir(mode=0o700)
        self.boots = {"38": args.boot38, "39": args.boot39, "51": args.boot51}
        self.ifindices: dict[str, int] = {}
        self.events = (self.path / "events.jsonl").open("x", encoding="utf-8")
        self.monitors = [Monitor(self, host) for host in ("38", "39", "wired51")]
        self.server_band: str | None = None
        self.stage = FULL_STAGE
        self.server = f"{self.stage}/server.sh"
        self.state_prefix = "wmesh-qsdk-survey-full-v3"
        self.service_prefix = "wmesh-qsdk-survey-full-watch-v3"
        self.started = time.monotonic()
        self.deadline = self.started + 240
        self.cleanup_deadline: float | None = None

    def event(self, kind: str, **fields: object) -> None:
        row = {"kind": kind, "utc_ns": time.time_ns(), "host_mono_ns": time.monotonic_ns(), **fields}
        self.events.write(json.dumps(row, sort_keys=True) + "\n")
        self.events.flush()
        os.fsync(self.events.fileno())

    def ssh_argv(self, host: str, command: str) -> list[str]:
        return ["ssh", "-i", str(self.args.ssh_key), "-p", "22001", *SSH_OPTS,
                f"root@{HOSTS[host]}", command]

    def wired_ssh_argv(self, command: str) -> list[str]:
        return ["ssh", "-F", str(self.args.wired_ssh_config), *SSH_OPTS,
                self.args.wired_ssh_alias, command]

    def monitors_ok(self) -> None:
        if not all(monitor.ready() for monitor in self.monitors):
            raise TrialError("root, .39 or independent wired .51 health monitor stale")
        self.event("monitors_ok")

    def start_monitors(self) -> None:
        for monitor in self.monitors:
            monitor.start()
        until = min(time.monotonic() + 22, self.deadline)
        while time.monotonic() < until:
            if all(monitor.ready() for monitor in self.monitors):
                self.event("monitors_ready")
                return
            time.sleep(0.2)
        raise TrialError("independent health monitors never reached two healthy samples")

    def ssh(self, host: str, command: str, timeout: float = 12,
            *, cleanup: bool = False) -> str:
        limit = self.cleanup_deadline if cleanup else self.deadline
        if cleanup and limit is None:
            raise TrialError("cleanup SSH outside server cleanup")
        if time.monotonic() >= limit:
            raise TrialError("cleanup deadline reached" if cleanup else "host deadline reached")
        try:
            result = subprocess.run(self.ssh_argv(host, command), capture_output=True, text=True,
                                    timeout=min(timeout, max(0.1, limit - time.monotonic())), check=False)
        except subprocess.TimeoutExpired as exc:
            self.event("ssh_timeout", host=host, command=command, cleanup=cleanup)
            raise TrialError(f"SSH {host} command timed out: {command}") from exc
        self.event("ssh", host=host, command=command, rc=result.returncode,
                   stdout=result.stdout[-3000:], stderr=result.stderr[-1500:])
        if result.returncode:
            raise TrialError(f"SSH {host} command failed: {command}")
        return result.stdout

    def save(self, name: str, content: str) -> None:
        with (self.path / name).open("x", encoding="utf-8") as file:
            file.write(content)
            file.flush()
            os.fsync(file.fileno())

    def save_idempotent(self, name: str, content: str) -> None:
        path = self.path / name
        if path.exists():
            if path.read_text(encoding="utf-8") != content:
                raise TrialError(f"{name} changed across cleanup attempts")
            return
        self.save(name, content)

    def remote_snapshot(self, host: str) -> subprocess.CompletedProcess[str]:
        if time.monotonic() >= self.deadline:
            raise TrialError("host deadline reached before snapshot")
        commands = ["set -e", "printf '__BOOT__\\n'; cat /proc/sys/kernel/random/boot_id",
                    "printf '__UPTIME__\\n'; cat /proc/uptime",
                    "printf '__ROUTES__\\n'; ip -4 route show default",
                    "printf '__ADDR__\\n'; ip -o -4 addr show dev br-lan"]
        for iface, radio, _ in RADIOS[host]:
            commands += [f"printf '__IF_{iface}__\\n'; cat /sys/class/net/{iface}/ifindex",
                         f"printf '__IW_{iface}__\\n'; iw dev {iface} info",
                         f"printf '__SURVEY_{iface}__\\n'; wifitool {iface} get_chan_survey 2>&1 || echo SURVEY_UNAVAILABLE",
                         f"printf '__NOISE_{radio}__\\n'; apstats -r -i {radio} 2>&1 || echo NOISE_UNAVAILABLE"]
        if host == "51":
            commands += ["printf '__MASTERS__\\n'; for d in wmbhsta0 wmbhsta1 eth5; do "
                         "if [ -e /sys/class/net/$d/master ]; then echo $d=bridged; else echo $d=isolated; fi; done"]
        return subprocess.run(self.ssh_argv(host, "; ".join(commands)), capture_output=True,
                              text=True, timeout=18, check=False)

    def validate_snapshot(self, host: str, raw: str) -> None:
        match = re.search(r"__BOOT__\n([^\n]+)\n", raw)
        if not match or match.group(1) != self.boots[host]:
            raise TrialError(f"{host} boot changed or missing")
        route = raw.split("__ROUTES__\n", 1)[-1].split("__ADDR__\n", 1)[0]
        defaults = {line.strip() for line in route.splitlines() if line.strip()}
        expected = {"38": {ROOT_DEFAULT}, "39": {RELAY39_DEFAULT}, "51": RELAY51_DEFAULTS}[host]
        if defaults != expected:
            raise TrialError(f"{host} default routes changed")
        if host == "38" and not all(f"inet {ip}/30 " in raw for ip in ("10.98.99.1", "10.99.99.1")):
            raise TrialError("root routed endpoints changed")
        if host == "51" and not all(f"{iface}=isolated" in raw for iface in ("wmbhsta0", "wmbhsta1", "eth5")):
            raise TrialError("relay isolation changed")
        observed = {}
        for iface, _, freq in RADIOS[host]:
            idx = re.search(rf"__IF_{iface}__\n(\d+)\n", raw)
            section = raw.split(f"__IW_{iface}__\n", 1)[-1].split(f"__SURVEY_{iface}__\n", 1)[0]
            reported = FREQ.search(section)
            if not idx or int(idx.group(1)) <= 0 or not reported or int(reported.group(1)) != freq:
                raise TrialError(f"{host}/{iface} ifindex or frequency changed")
            identity = f"{host}/{iface}"
            if identity in self.ifindices and self.ifindices[identity] != int(idx.group(1)):
                raise TrialError(f"{identity} ifindex changed")
            self.ifindices[identity] = int(idx.group(1))
            observed[iface] = {"ifindex": int(idx.group(1)), "frequency_mhz": freq}
        self.event("snapshot_valid", host=host, radios=observed)

    @staticmethod
    def home(raw: str, iface: str, radio: str) -> dict[str, int] | None:
        try:
            section = raw.split(f"__SURVEY_{iface}__\n", 1)[1].split(f"__NOISE_{radio}__\n", 1)[0]
            lines = section.splitlines()
            if not lines or lines[0].strip() != "Home channel survey stats":
                return None
            match = HOME.fullmatch(next((line.strip() for line in lines[1:] if line.strip()), ""))
            if match:
                fields = ("freq", "rx_bss", "total", "tx", "rx", "busy", "busy_ext", "timestamp")
                return {key: int(value) if value is not None else None
                        for key, value in zip(fields, match.groups())}
        except IndexError:
            pass
        return None

    def analyze_window(self, band: str, phase: str) -> None:
        label = f"{band}-{phase}"
        pairs = {}
        for host, radios in RADIOS.items():
            before = (self.path / f"{label}-start-{host}.stdout.raw.txt").read_text()
            after = (self.path / f"{label}-end-{host}.stdout.raw.txt").read_text()
            for iface, radio, freq in radios:
                key = f"{host}/{iface}"
                a, b = self.home(before, iface, radio), self.home(after, iface, radio)
                if not a or not b or a["freq"] != freq or b["freq"] != freq or not a["total"]:
                    pairs[key] = {"valid": False, "reason": "home_counter_unavailable"}
                    continue
                if (a["timestamp"] is None or b["timestamp"] is None or
                        b["timestamp"] <= a["timestamp"]):
                    pairs[key] = {"valid": False, "reason": "vendor_timestamp_unavailable_or_stale"}
                    continue
                delta = {field: b[field] - a[field] for field in ("rx_bss", "total", "tx", "rx", "busy", "busy_ext")}
                if any(value < 0 for value in delta.values()) or delta["total"] <= 0 or any(
                        delta[field] > delta["total"] for field in ("tx", "rx", "busy")):
                    pairs[key] = {"valid": False, "reason": "counter_reset_or_invalid", "delta": delta}
                    continue
                pairs[key] = {"valid": True, "frequency_mhz": freq, "delta": delta,
                              "busy_pct": round(100 * delta["busy"] / delta["total"], 3),
                              "tx_pct": round(100 * delta["tx"] / delta["total"], 3),
                              "rx_pct": round(100 * delta["rx"] / delta["total"], 3)}
        self.save(f"{label}-pairs.json", json.dumps({"band": band, "phase": phase, "pairs": pairs},
                                                   indent=2, sort_keys=True) + "\n")
        target = "51/wmbhsta0" if band == "6g" else "51/wmbhsta1"
        if not pairs[target]["valid"]:
            raise TrialError(f"{label} target QSDK survey unavailable: {pairs[target]['reason']}")
        self.event("window_analyzed", band=band, phase=phase)

    def snapshot(self, label: str) -> None:
        self.monitors_ok()
        if time.monotonic() >= self.deadline:
            raise TrialError("host deadline reached before snapshot")
        with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
            futures = {host: pool.submit(self.remote_snapshot, host) for host in HOSTS}
            results = {}
            errors = {}
            for host, future in futures.items():
                try:
                    results[host] = future.result()
                except Exception as exc:
                    errors[host] = str(exc)
        for host, result in results.items():
            self.save(f"{label}-{host}.stdout.raw.txt", result.stdout)
            self.save(f"{label}-{host}.stderr.raw.txt", result.stderr)
            self.event("snapshot_ssh", host=host, label=label, rc=result.returncode)
        if errors:
            self.event("snapshot_errors", label=label, errors=errors)
            raise TrialError(f"snapshot SSH timed out or failed: {sorted(errors)}")
        for host, result in results.items():
            if result.returncode:
                raise TrialError(f"{host} snapshot SSH failed")
            self.validate_snapshot(host, result.stdout)
        self.event("snapshot_complete", label=label)
        self.monitors_ok()

    def health(self) -> None:
        self.monitors_ok()
        self.ssh("51", "ping -n -I wmbhsta0 -c 1 -W 1 10.98.99.1 && "
                 "ping -n -I wmbhsta1 -c 1 -W 1 10.99.99.1", 8)
        self.event("health_ok")

    def preflight(self) -> None:
        for host in HOSTS:
            self.ssh(host, "command -v wifitool && command -v apstats && command -v iw", 7)
        for host in ("38", "51"):
            output = self.ssh(host, "command -v iperf3 && iperf3 --help", 10)
            if "--bind-dev" not in output:
                raise TrialError(f"{host} iperf3 bind-dev unavailable")
        self.ssh("51", "command -v nohup && command -v flock && command -v ubus && "
                 "command -v jsonfilter && command -v sha256sum && command -v stat", 7)
        input_rules = self.ssh("51", "iptables -w 2 -S INPUT", 7)
        if (not input_rules.startswith("-P INPUT ACCEPT\n") or
                re.search(r"(?:-i|--in-interface) wmbhsta[01](?:\s|$)", input_rules)):
            raise TrialError("relay INPUT policy no longer permits bound server")
        files = (self.server, f"{self.stage}/{self.service_prefix}-6g",
                 f"{self.stage}/{self.service_prefix}-5g")
        hashes = self.ssh("51", "sha256sum " + " ".join(files), 7)
        found = dict((parts[1], parts[0]) for line in hashes.splitlines()
                     if len(parts := line.split()) == 2)
        expected = dict(zip(files, (self.args.server_sha, self.args.init6g_sha, self.args.init5g_sha)))
        if found != expected:
            raise TrialError("relay server/helper source hashes differ")
        meta = self.ssh("51", f"stat -c '%u:%a %n' {self.stage} {self.stage}/sha256 " +
                        " ".join(files) + f"; cat {self.stage}/sha256", 7)
        for required in (f"0:700 {self.stage}", f"0:600 {self.stage}/sha256",
                         *(f"0:755 {name}" for name in files), self.args.server_sha):
            if required not in meta.splitlines():
                raise TrialError("relay helper ownership or self-hash receipt differs")
        for band in ("6g", "5g"):
            output = self.ssh("51", f"sh {self.server} preflight {band}", 9)
            if f"survey_server=preflight_ok band={band}" not in output:
                raise TrialError(f"{band} relay server preflight missing")
        self.snapshot("preflight")
        self.health()

    def server_start(self, band: str, port: int) -> None:
        if port != 5201:
            raise TrialError("relay server port is fixed at 5201")
        self.server_band = band
        ready = self.ssh("51", f"sh {self.server} start {band}", 20)
        if f"survey_server=ready band={band}" not in ready:
            raise TrialError("relay server readiness receipt missing")
        status = self.ssh("51", f"sh {self.server} status {band}", 7)
        if "watch_owned=yes" not in status or "server_owned=yes" not in status or "quarantined=no" not in status:
            raise TrialError("relay server watcher or child ownership unproven")
        self.event("server_ready", band=band, status=status)

    def server_disarmed(self, band: str) -> bool:
        if band not in ("6g", "5g"):
            return False
        state = f"/tmp/run/{self.state_prefix}-{band}"
        service = f"{self.service_prefix}-{band}"
        local_hex = "0263620A:1451" if band == "6g" else "0263630A:1451"
        command = (f"[ -f {state}/disarmed ] && [ ! -L {state}/disarmed ] || exit 1; "
                   f"[ \"$(ubus -S call service list '{{\"name\":\"{service}\"}}')\" = '{{}}' ] || exit 1; "
                   f"awk -v local={local_hex} '$2==local && $4==\"0A\"{{found=1}} END{{exit found}}' /proc/net/tcp || exit 1; "
                   f"sh {self.server} status {band}")
        try:
            status = self.ssh("51", command, 7, cleanup=True)
        except TrialError:
            return False
        return (f"boot={self.boots['51']} band={band} active=yes" in status and
                "watch_owned=no" in status and "server_owned=no" in status and
                "stopped=yes" in status and "quarantined=no" in status)

    def server_finish(self, band: str) -> str:
        if self.server_band != band:
            raise TrialError("relay server receipt missing")
        # Cleanup owns a separate finite budget even if measurement time has expired.
        # Repeated cleanup attempts never reset it.
        if self.cleanup_deadline is None:
            self.cleanup_deadline = time.monotonic() + 55
        saved = self.path / f"{band}-server.json"
        if self.server_disarmed(band):
            if not saved.is_file():
                raise TrialError("relay disarmed but server JSON was not saved")
            self.server_band = None
            return saved.read_text(encoding="utf-8")
        # iperf3 -1 writes its receiver JSON after the client completes.
        # Let a natural exit finish before asking the watchdog to drain it.
        natural_until = min(time.monotonic() + 3, self.cleanup_deadline)
        while time.monotonic() < natural_until:
            try:
                status = self.ssh("51", f"sh {self.server} status {band}", 7, cleanup=True)
            except TrialError:
                break
            if "server_owned=no" in status:
                break
            time.sleep(0.3)
        self.ssh("51", f"sh {self.server} stop {band}", 7, cleanup=True)
        until = min(time.monotonic() + 15, self.cleanup_deadline)
        while time.monotonic() < until:
            try:
                verified = self.ssh("51", f"sh {self.server} verify {band}", 7, cleanup=True)
                if "survey_server=verified_stopped" in verified:
                    break
            except TrialError:
                pass
            time.sleep(0.5)
        else:
            raise TrialError("relay server exact cleanup unresolved")
        raw = self.ssh("51", f"cat /tmp/run/{self.state_prefix}-{band}/server.log", 7, cleanup=True)
        self.save_idempotent(f"{band}-server.json", raw)
        try:
            self.ssh("51", f"sh {self.server} disarm {band}", 22, cleanup=True)
        except TrialError:
            if not self.server_disarmed(band):
                raise
        if not self.server_disarmed(band):
            raise TrialError("relay watcher disarm unproven")
        self.server_band = None
        self.cleanup_deadline = None
        return raw

    def load(self, band: str, port: int, *, offered_mbps: int = 4,
             duration_s: int = 5) -> None:
        self.monitors_ok()
        iface, relay_ip, root_ip, _ = PATHS[band]
        relay_route = self.ssh("51", f"ip -4 route get {root_ip} from {relay_ip} oif {iface}", 7)
        root_route = self.ssh("38", f"ip -4 route get {relay_ip} from {root_ip} oif br-lan", 7)
        if (f"dev {iface}" not in relay_route or f"from {relay_ip}" not in relay_route or
                "dev br-lan" not in root_route or f"from {root_ip}" not in root_route):
            raise TrialError(f"{band} bound endpoint routes changed")
        # Reserve time to run the client and begin exact cleanup while the
        # measurement deadline still permits new work.
        if time.monotonic() + duration_s + 30 >= self.deadline:
            raise TrialError("insufficient measurement time for server and client")
        self.server_start(band, port)
        try:
            client = (f"iperf3 -c {relay_ip} -B {root_ip} --bind-dev br-lan -u "
                      f"-b {offered_mbps}M -l 1200 -t {duration_s} -p {port} "
                      "--connect-timeout 3000 --get-server-output -J")
            raw = self.ssh("38", client, 15)
            self.save(f"{band}-client.json", raw)
        finally:
            server_raw = self.server_finish(band)
        try:
            metrics = parse_t2_udp_3101(json.loads(raw), json.loads(server_raw),
                                        root_ip=root_ip, relay_ip=relay_ip,
                                        port=port, duration_s=duration_s,
                                        offered_mbps=offered_mbps)
        except (ValueError, IperfEvidenceError) as exc:
            raise TrialError(f"{band} iperf3 receiver evidence inconclusive: {exc}") from exc
        if not 0 < metrics["client_send_bits_per_second"] <= 5_000_000:
            raise TrialError(f"{band} iperf3 send rate invalid")
        self.event("load_complete", band=band, **metrics,
                   offered_mbps=offered_mbps, duration_s=duration_s)
        self.monitors_ok()

    def window(self, band: str, phase: str, port: int) -> None:
        label = f"{band}-{phase}"
        self.snapshot(f"{label}-start")
        if phase == "load":
            try:
                self.load(band, port)
            except TrialError as exc:
                # Preserve a post-load diagnostic row only after exact server
                # cleanup. It never turns rejected delivery into a valid pair.
                if self.server_band is None:
                    try:
                        self.monitors_ok()
                        self.snapshot(f"{label}-diagnostic-end")
                        self.health()
                    except Exception as diagnostic_exc:
                        self.event("diagnostic_snapshot_error", band=band,
                                   error=str(diagnostic_exc))
                raise exc
        else:
            time.sleep(5)
        self.snapshot(f"{label}-end")
        self.analyze_window(band, phase)
        self.health()
        self.event("window_complete", band=band, phase=phase)

    def run(self) -> int:
        result_code = 2
        try:
            self.start_monitors()
            self.preflight()
            for band in ("6g", "5g"):
                for phase in ("idle_before", "load", "idle_after"):
                    self.window(band, phase, 5201)
            self.event("complete", scope="exploratory_single_triplet_per_band")
            result_code = 0
        except Exception as exc:
            self.event("incomplete", error=str(exc))
        finally:
            if self.server_band is not None:
                try:
                    self.server_finish(self.server_band)
                except Exception as exc:
                    self.event("server_cleanup_error", error=str(exc))
                    result_code = 2
            if result_code == 0:
                try:
                    self.monitors_ok()
                except Exception as exc:
                    self.event("postflight_monitor_error", error=str(exc))
                    result_code = 2
            for monitor in self.monitors:
                monitor.stop_event.set()
            for monitor in self.monitors:
                if monitor.ident is not None:
                    monitor.join(timeout=9)
                if monitor.is_alive():
                    self.event("monitor_unsettled", host=monitor.host)
                    result_code = 2
                with monitor.lock:
                    if monitor.alarm or not monitor.healthy:
                        self.event("monitor_latched_alarm", host=monitor.host,
                                   alarm=monitor.alarm, healthy=monitor.healthy)
                        result_code = 2
            self.events.close()
        return result_code


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--execute", action="store_true")
    parser.add_argument("--full-v3", action="store_true",
                        help="exploratory one-shot 6/5 GHz v3 idle/load/idle survey")
    parser.add_argument("--ssh-key", type=Path, required=True)
    parser.add_argument("--output-dir", type=Path, required=True)
    parser.add_argument("--wired-ssh-config", type=Path, required=True)
    parser.add_argument("--wired-ssh-alias", required=True)
    parser.add_argument("--server-sha", required=True)
    parser.add_argument("--init6g-sha", required=True)
    parser.add_argument("--init5g-sha", required=True)
    for host in HOSTS:
        parser.add_argument(f"--boot{host}", required=True)
    args = parser.parse_args()
    if not args.execute or not args.full_v3:
        parser.error("--execute --full-v3 are required; no remote command was sent")
    if not all(BOOT.fullmatch(getattr(args, f"boot{host}")) for host in HOSTS):
        parser.error("invalid boot ID")
    if not all(re.fullmatch(r"[0-9a-f]{64}", value) for value in
               (args.server_sha, args.init6g_sha, args.init5g_sha)):
        parser.error("invalid relay helper SHA-256")
    if (not args.ssh_key.is_absolute() or not args.ssh_key.is_file() or
            args.ssh_key.is_symlink() or args.ssh_key.stat().st_uid != os.getuid() or
            args.ssh_key.stat().st_mode & 0o077):
        parser.error("SSH key must be owned, absolute, regular and private")
    if not args.output_dir.is_absolute() or args.output_dir.exists():
        parser.error("output directory must be a new absolute path")
    config = args.wired_ssh_config
    if (not config.is_absolute() or not config.is_file() or config.is_symlink() or
            config.stat().st_uid != os.getuid() or config.stat().st_mode & 0o022):
        parser.error("wired SSH config must be owned, absolute and not group writable")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", args.wired_ssh_alias):
        parser.error("invalid wired SSH alias")
    resolved = subprocess.run(["ssh", "-F", str(config), "-G", args.wired_ssh_alias],
                              capture_output=True, text=True, timeout=3, check=False)
    if (resolved.returncode != 0 or
            not re.search(r"^hostname 192\.168\.24\.245$", resolved.stdout, re.M) or
            not re.search(r"^proxy(?:jump|command) (?!none$).+", resolved.stdout, re.M)):
        parser.error("wired SSH alias must target .51 eth5 through a proxy")
    return Run(args).run()


if __name__ == "__main__":
    sys.exit(main())
