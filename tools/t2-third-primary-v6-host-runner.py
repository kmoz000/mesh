#!/usr/bin/env python3
"""One-shot host coordinator for the reviewed .51 v6 probe trial.

Source only until reviewed. Requires pinned SSH aliases; owns continuous
root and wired health monitors and performs fresh readbacks.
"""
from __future__ import annotations

import argparse
import csv
import io
import json
import os
from pathlib import Path
import re
import select
import shlex
import subprocess
import sys
import threading
import time


ACTOR = "/tmp/wmesh-third-primary-probe-loss-v6/trial.sh"
INIT = "/tmp/wmesh-third-primary-probe-loss-v6/wmesh-third-primary-probe-watch-v6"
LOGGER = "/tmp/wmesh-icmp-route-stream-v2.sh"
STATE = "/tmp/run/wmesh-third-primary-probe-loss-v6"
ROOT_DEFAULT = "default via 192.168.24.1 dev eth0 proto static src 192.168.24.250"
RELAY_DEFAULTS = (
    "default via 10.98.99.1 dev wmbhsta0 metric 100",
    "default via 10.99.99.1 dev wmbhsta1 metric 300",
    "default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500",
)
SSH_OPTS = ("-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=3")
SAFE_NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]*\Z")
SHA = re.compile(r"[0-9a-f]{64}\Z")
BOOT = re.compile(r"[0-9a-f-]{36}\Z")


class TrialError(RuntimeError):
    pass


class Monitor(threading.Thread):
    """Runner-owned, continuously sampled read-only SSH monitor."""

    def __init__(self, runner: "Runner", kind: str) -> None:
        super().__init__(name=f"{kind}-monitor", daemon=True)
        self.runner = runner
        self.kind = kind
        self.stop_event = threading.Event()
        self.sample_lock = threading.Lock()
        self.count = 0
        self.consecutive = 0
        self.last_good_ns = 0
        self.latest_healthy = False
        self.log = (runner.run_dir / f"{kind}-monitor.jsonl").open("x", encoding="utf-8")

    def run(self) -> None:
        while not self.stop_event.is_set():
            try:
                healthy = (self.runner.probe_root() if self.kind == "root" else
                           self.runner.probe_wired(strict=False))
                error = ""
            except Exception as exc:
                healthy, error = False, str(exc)
            now = time.monotonic_ns()
            with self.sample_lock:
                self.latest_healthy = healthy
                if healthy:
                    self.count += 1
                    self.consecutive += 1
                    self.last_good_ns = now
                else:
                    self.consecutive = 0
                row = {"host_mono_ns": now, "healthy": healthy, "error": error, "count": self.count}
                self.log.write(json.dumps(row, sort_keys=True) + "\n")
                self.log.flush()
            self.stop_event.wait(1)
        self.log.close()

    def ready(self) -> bool:
        with self.sample_lock:
            # A wired sample can take roughly 3 seconds through the root proxy.
            return (self.is_alive() and self.latest_healthy and self.consecutive >= 2 and
                    0 <= time.monotonic_ns() - self.last_good_ns <= 6_000_000_000)


class Runner:
    def __init__(self, args: argparse.Namespace) -> None:
        self.args = args
        self.run_dir = Path(args.run_dir)
        self.run_dir.mkdir(mode=0o700)  # exclusive; never replay an old run
        parent_fd = os.open(self.run_dir.parent, os.O_RDONLY)
        try:
            os.fsync(parent_fd)
        finally:
            os.close(parent_fd)
        self.events = (self.run_dir / "events.jsonl").open("x", encoding="utf-8")
        self.events_lock = threading.Lock()
        self.root_monitor = Monitor(self, "root")
        self.wired_monitor = Monitor(self, "wired")
        self.armed = False
        self.watch_owned = False
        self.inject_attempted = False
        self.disarmed = False
        self.stop_sent = False
        self.logger: subprocess.Popen[str] | None = None
        self.logger_deadline_ms = 0
        self.logger_csv = f"/tmp/wmesh-icmp-route-{args.run_id}/samples.csv"
        self.proven_row: tuple[str, ...] | None = None

    def record(self, kind: str, **fields: object) -> None:
        row = {"kind": kind, "host_utc_ns": time.time_ns(), "host_mono_ns": time.monotonic_ns(), **fields}
        with self.events_lock:
            self.events.write(json.dumps(row, sort_keys=True) + "\n")
            self.events.flush()
            os.fsync(self.events.fileno())

    def ssh(self, alias: str, command: str, timeout: float = 6) -> subprocess.CompletedProcess[str]:
        result = subprocess.run(
            [self.args.ssh_bin, "-F", self.args.ssh_config, *SSH_OPTS, alias, command],
            text=True, capture_output=True, timeout=timeout, check=False,
        )
        self.record("ssh", alias=alias, command=command, rc=result.returncode,
                    stdout=result.stdout[-4000:], stderr=result.stderr[-2000:])
        return result

    def require_ssh(self, alias: str, command: str, timeout: float = 6) -> str:
        result = self.ssh(alias, command, timeout)
        if result.returncode != 0:
            raise TrialError(f"remote command failed on {alias}: {command}")
        return result.stdout

    def probe_root(self) -> bool:
        root = self.require_ssh(self.args.root_ssh,
            "cat /proc/sys/kernel/random/boot_id; ip -4 route show default; ping -n -c 1 -W 1 10.98.98.2", 6)
        root_lines = root.splitlines()
        if (not root_lines or root_lines[0] != self.args.root_boot or
                ROOT_DEFAULT not in [line.strip() for line in root_lines]):
            raise TrialError("root boot or eth0 WAN default changed")
        if "1 packets received" not in root and "1 received" not in root:
            raise TrialError("root cannot reach .39")
        return True

    def probe_wired(self, strict: bool = True) -> bool:
        wired = self.require_ssh(self.args.wired_ssh,
            "cat /proc/sys/kernel/random/boot_id; ip -o link show dev eth5; ip -4 route show default", 5)
        lines = [line.strip() for line in wired.splitlines()]
        if len(lines) < 3 or lines[0] != self.args.relay_boot or "LOWER_UP" not in lines[1]:
            raise TrialError("wired relay boot or eth5 link changed")
        if RELAY_DEFAULTS[2] not in lines[2:]:
            raise TrialError("wired relay eth5 backup route changed")
        if strict and sorted(lines[2:]) != sorted(RELAY_DEFAULTS):
            raise TrialError("wired relay 100/300/500 routes changed")
        return True

    def monitors_ok(self) -> None:
        if not self.root_monitor.ready() or not self.wired_monitor.ready():
            raise TrialError("root or wired monitor stale/unhealthy/exited")
        self.record("monitors_ok")

    def fresh_health(self) -> None:
        self.monitors_ok()
        self.probe_root()
        self.probe_wired()
        self.record("health_ok")

    def check_staged_hashes(self) -> None:
        paths = (ACTOR, INIT, LOGGER)
        command = "sha256sum " + " ".join(shlex.quote(path) for path in paths)
        lines = self.require_ssh(self.args.wired_ssh, command, 5).splitlines()
        found = {}
        for line in lines:
            parts = line.split()
            if len(parts) == 2:
                found[parts[1]] = parts[0]
        expected = dict(zip(paths, (self.args.actor_sha, self.args.init_sha, self.args.logger_sha)))
        if found != expected:
            raise TrialError("staged source hash mismatch")
        mode_lines = self.require_ssh(self.args.wired_ssh,
            "stat -c '%u:%a %n' /tmp/wmesh-third-primary-probe-loss-v6 "
            f"{ACTOR} {INIT} {LOGGER}; "
            f"test ! -L /tmp/wmesh-third-primary-probe-loss-v6 && "
            f"test ! -L {ACTOR} && test ! -L {INIT} && test ! -L {LOGGER}", 5).splitlines()
        modes = {}
        for line in mode_lines:
            parts = line.split(maxsplit=1)
            if len(parts) == 2:
                modes[parts[1]] = parts[0]
        if (modes.get("/tmp/wmesh-third-primary-probe-loss-v6") != "0:700" or
                modes.get(ACTOR) != "0:755" or modes.get(INIT) != "0:755" or
                modes.get(LOGGER) not in ("0:700", "0:500")):
            raise TrialError("staged file owner or mode mismatch")
        self.record("hashes_ok", hashes=found)

    def check_overlap_absent(self) -> None:
        services = ("wmesh-third-primary-probe-watch",) + tuple(
            f"wmesh-third-primary-probe-watch-v{version}" for version in (3, 4, 5, 6))
        for name in services:
            output = self.require_ssh(self.args.wired_ssh,
                "ubus -S call service list " + shlex.quote(json.dumps({"name": name}, separators=(",", ":"))), 5)
            if json.loads(output) != {}:
                raise TrialError(f"overlapping watcher service: {name}")
        rules = self.require_ssh(self.args.wired_ssh, "iptables -w 2 -S OUTPUT", 5)
        if any(f"wmesh-third-primary-probe-loss-v{version}" in rules for version in (2, 3, 4, 5, 6)):
            raise TrialError("overlapping tagged OUTPUT rule")
        self.record("overlap_absent")

    def actor(self, action: str, timeout: float = 8) -> subprocess.CompletedProcess[str]:
        return self.ssh(self.args.wired_ssh, f"sh {ACTOR} {action}", timeout)

    def require_actor(self, action: str, marker: str, timeout: float = 8) -> str:
        result = self.actor(action, timeout)
        if result.returncode != 0 or marker not in result.stdout:
            raise TrialError(f"actor {action} failed or marker missing")
        return result.stdout

    def device_time_and_watch(self) -> tuple[float, int]:
        command = (f"cat /proc/sys/kernel/random/boot_id; cat /proc/uptime; "
                   f"cat {STATE}/arm.deadline; sh {ACTOR} status")
        lines = self.require_ssh(self.args.wired_ssh, command, 5).splitlines()
        if len(lines) < 4 or lines[0] != self.args.relay_boot:
            raise TrialError("relay boot or arm receipt missing")
        try:
            uptime = float(lines[1].split()[0])
            deadline = int(lines[2])
        except (ValueError, IndexError) as exc:
            raise TrialError("invalid relay monotonic/arm deadline") from exc
        if "watch_owned=yes" not in lines[3:] or "quarantined=yes" in lines[3:]:
            raise TrialError("watcher ownership or quarantine gate failed")
        self.watch_owned = True
        return uptime, deadline

    def start_logger(self) -> None:
        command = " ".join(shlex.quote(part) for part in (
            "sh", LOGGER, self.args.relay_boot, self.args.logger_sha, "60",
            f"/tmp/wmesh-icmp-route-{self.args.run_id}"))
        self.logger = subprocess.Popen(
            [self.args.ssh_bin, "-F", self.args.ssh_config, *SSH_OPTS, self.args.wired_ssh, command],
            text=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE,
        )
        assert self.logger.stderr is not None
        until = time.monotonic() + 8
        while time.monotonic() < until:
            if self.logger.poll() is not None:
                raise TrialError("logger exited before ready")
            ready, _, _ = select.select([self.logger.stderr], [], [], min(0.5, until - time.monotonic()))
            if ready:
                line = self.logger.stderr.readline().strip()
                self.record("logger_line", line=line)
                match = re.search(r"\bdeadline_mono_ms=(\d+)\b", line)
                if line.startswith("ready=1 ") and match and f"csv={self.logger_csv}" in line:
                    self.logger_deadline_ms = int(match.group(1))
                    return
        raise TrialError("logger ready timeout")

    def baseline(self) -> None:
        until = time.monotonic() + 6
        while time.monotonic() < until:
            if self.logger is None or self.logger.poll() is not None:
                raise TrialError("logger exited before baseline")
            result = self.ssh(self.args.wired_ssh, f"cat {self.logger_csv}", 4)
            if result.returncode == 0:
                rows = list(csv.DictReader(io.StringIO(result.stdout)))
                good = [row for row in rows if row.get("route_result") == "ok" and
                        row.get("probe_mode") == "bound" and row.get("dev") == "wmbhsta0" and
                        row.get("src") == "10.98.99.2" and row.get("via") == "10.98.99.1" and
                        row.get("ping_result") == "reply"]
                if len(good) >= 2:
                    self.record("baseline_ok", count=len(good), last_mono_ms=good[-1].get("end_mono_ms"))
                    return
            time.sleep(0.3)
        raise TrialError("two 6 GHz baseline replies not observed promptly")

    def grace(self) -> None:
        uptime, arm_deadline = self.device_time_and_watch()
        arm_remaining = arm_deadline - uptime
        logger_remaining = self.logger_deadline_ms / 1000 - uptime
        self.record("grace", arm_remaining_s=arm_remaining, logger_remaining_s=logger_remaining)
        if arm_remaining < 25 or logger_remaining < 20 or self.logger is None or self.logger.poll() is not None:
            raise TrialError("arm/logger device-local grace insufficient")

    def create_inject_attempt(self) -> None:
        path = self.run_dir / "inject.attempt"
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as out:
            out.write(json.dumps({"relay_boot": self.args.relay_boot,
                                  "host_utc_ns": time.time_ns(), "host_mono_ns": time.monotonic_ns()}) + "\n")
            out.flush()
            os.fsync(out.fileno())
        directory_fd = os.open(self.run_dir, os.O_RDONLY)
        try:
            os.fsync(directory_fd)
        finally:
            os.close(directory_fd)
        self.inject_attempted = True
        self.record("inject_attempt_created")

    def poll_actor(self, action: str, marker: str, seconds: float) -> bool:
        until = time.monotonic() + seconds
        while time.monotonic() < until:
            self.monitors_ok()
            result = self.actor(action, 5)
            if result.returncode == 0 and marker in result.stdout:
                self.record(f"{action}_ok")
                return True
            time.sleep(0.5)
        return False

    def loss_readback(self) -> tuple[int, int] | None:
        command = ("printf 'before_mono_ms='; awk '{printf \"%.0f\\n\", $1*1000}' /proc/uptime; "
                   f"sh {ACTOR} loss; rc=$?; "
                   "printf 'after_mono_ms='; awk '{printf \"%.0f\\n\", $1*1000}' /proc/uptime; exit $rc")
        result = self.ssh(self.args.wired_ssh, command, 5)
        before = re.search(r"^before_mono_ms=(\d+)$", result.stdout, re.M)
        after = re.search(r"^after_mono_ms=(\d+)$", result.stdout, re.M)
        if (result.returncode != 0 or
                "primary_probe_loss=metric100_withdrawn_metric300_selected" not in result.stdout or
                not before or not after):
            return None
        return int(before.group(1)), int(after.group(1))

    def loss_bracketed_5g_reply(self) -> bool:
        until = time.monotonic() + 10
        first = None
        while time.monotonic() < until:
            self.monitors_ok()
            first = self.loss_readback()
            if first:
                break
            time.sleep(0.3)
        if first is None:
            return False
        self.record("loss_first", before_mono_ms=first[0], after_mono_ms=first[1])
        until = min(until, time.monotonic() + 6)
        while time.monotonic() < until:
            self.monitors_ok()
            result = self.ssh(self.args.wired_ssh, f"cat {self.logger_csv}", 4)
            if result.returncode == 0:
                for row in csv.DictReader(io.StringIO(result.stdout)):
                    if (row.get("route_result") != "ok" or row.get("probe_mode") != "bound" or
                            row.get("dev") != "wmbhsta1" or row.get("src") != "10.99.99.2" or
                            row.get("via") != "10.99.99.1" or row.get("ping_result") != "reply"):
                        continue
                    try:
                        row_start = int(row["start_mono_ms"])
                        row_end = int(row["end_mono_ms"])
                    except (KeyError, ValueError):
                        continue
                    if row_start < first[1] or row_end < row_start:
                        continue
                    second = self.loss_readback()
                    if second and second[0] >= row_end:
                        self.proven_row = tuple(row.get(key, "") for key in
                            ("seq", "start_mono_ms", "end_mono_ms", "dev", "src", "via",
                             "probe_mode", "ping_result"))
                        self.record("loss_bracketed_5g_reply", first_after_mono_ms=first[1],
                                    reply_start_mono_ms=row_start, reply_end_mono_ms=row_end,
                                    second_before_mono_ms=second[0], row=row)
                        return True
            time.sleep(0.2)
        return False

    def stop_once(self) -> None:
        if not self.armed or not self.watch_owned or self.stop_sent or self.disarmed:
            return
        self.stop_sent = True
        try:
            self.actor("stop", 7)
        except Exception as exc:  # preserve first failure; cleanup remains manual
            self.record("stop_error", error=str(exc))

    def run(self) -> int:
        result_code = 2
        final_ok = True
        try:
            self.root_monitor.start()
            self.wired_monitor.start()
            ready_until = time.monotonic() + 8
            while time.monotonic() < ready_until and not (self.root_monitor.ready() and self.wired_monitor.ready()):
                time.sleep(0.2)
            self.monitors_ok()
            self.fresh_health()
            self.check_staged_hashes()
            self.check_overlap_absent()
            self.require_actor("preflight", "primary_probe_loss=preflight_ok")
            self.require_actor("arm", "primary_probe_loss=armed", 12)
            self.armed = True
            self.device_time_and_watch()
            self.start_logger()
            self.baseline()
            self.fresh_health()
            self.grace()
            self.create_inject_attempt()
            self.require_actor("inject", "primary_probe_loss=injected", 9)
            loss_ok = self.loss_bracketed_5g_reply()
            self.record("loss_window", proven=loss_ok)
            verified = self.poll_actor("verify", "primary_probe_loss=rule_absent_primary_restored", 30)
            if not verified:
                raise TrialError("rule/route recovery not verified")
            self.require_actor("disarm", "primary_probe_loss=disarmed", 25)
            self.disarmed = True
            self.record("finished", loss_proven=loss_ok)
            result_code = 0 if loss_ok else 3
        except Exception as exc:
            self.record("error", error=str(exc))
            if self.armed:
                if not self.watch_owned:
                    try:
                        self.device_time_and_watch()
                    except Exception as ownership_exc:
                        self.record("manual_alarm_watcher_unproven", error=str(ownership_exc))
                        self.ssh(self.args.wired_ssh,
                                 f"sh {ACTOR} status; iptables -w 2 -S OUTPUT; ip -4 route show default", 6)
                self.stop_once()
                action = "verify" if self.inject_attempted else "verify_idle"
                marker = ("primary_probe_loss=rule_absent_primary_restored" if self.inject_attempted
                          else "primary_probe_loss=arm_expired_without_insert_clean")
                try:
                    if self.watch_owned and self.poll_actor(action, marker, 25):
                        self.require_actor("disarm", "primary_probe_loss=disarmed", 25)
                        self.disarmed = True
                except Exception as cleanup_exc:
                    self.record("cleanup_unresolved", error=str(cleanup_exc))
            else:
                # A partial arm may have state without a watcher. Read only.
                try:
                    self.ssh(self.args.wired_ssh,
                             f"sh {ACTOR} status; iptables -w 2 -S OUTPUT; ip -4 route show default", 6)
                except Exception as inspect_exc:
                    self.record("partial_arm_inspection_error", error=str(inspect_exc))
        finally:
            if self.logger is not None:
                try:
                    self.logger.wait(timeout=65)
                except subprocess.TimeoutExpired:
                    self.logger.terminate()
                    try:
                        self.logger.wait(timeout=2)
                    except subprocess.TimeoutExpired:
                        self.logger.kill()
                        self.logger.wait(timeout=2)
                summary = self.logger.stderr.read()[-3000:] if self.logger.stderr else ""
                self.record("logger_process", rc=self.logger.returncode, summary=summary)
                summary_ok = any(line.startswith("icmp_route_summary ") and
                    f"boot={self.args.relay_boot}" in line.split() and
                    f"csv={self.logger_csv}" in line.split()
                    for line in summary.splitlines())
                if self.logger.returncode != 0 or not summary_ok:
                    final_ok = False
                try:
                    csv_result = self.ssh(self.args.wired_ssh, f"cat {self.logger_csv}", 6)
                    if csv_result.returncode == 0:
                        rows = list(csv.DictReader(io.StringIO(csv_result.stdout)))
                        if not rows or not all("seq" in row and "ping_result" in row for row in rows):
                            final_ok = False
                        if result_code == 0 and (self.proven_row is None or
                                self.proven_row not in [tuple(row.get(key, "") for key in
                                    ("seq", "start_mono_ms", "end_mono_ms", "dev", "src", "via",
                                     "probe_mode", "ping_result")) for row in rows]):
                            final_ok = False
                            self.record("proven_row_missing_from_final_csv")
                        with (self.run_dir / "samples.csv").open("x", encoding="utf-8") as out:
                            out.write(csv_result.stdout)
                            out.flush()
                            os.fsync(out.fileno())
                        self.record("logger_csv_saved", bytes=len(csv_result.stdout))
                    else:
                        final_ok = False
                        self.record("logger_csv_unavailable", rc=csv_result.returncode)
                except Exception as fetch_exc:
                    final_ok = False
                    self.record("logger_csv_unavailable", error=str(fetch_exc))
            elif result_code == 0:
                final_ok = False
            try:
                self.monitors_ok()
                self.probe_root()
                self.probe_wired()
                self.check_overlap_absent()
                self.record("postflight_monitors_ok")
            except Exception as monitor_exc:
                final_ok = False
                self.record("postflight_monitor_alarm", error=str(monitor_exc))
            self.root_monitor.stop_event.set()
            self.wired_monitor.stop_event.set()
            for monitor in (self.root_monitor, self.wired_monitor):
                if monitor.ident is not None:
                    monitor.join(timeout=8)
                if monitor.is_alive():
                    final_ok = False
                    self.record("monitor_unsettled", monitor=monitor.kind)
            if result_code == 0 and not final_ok:
                result_code = 3
                self.record("inconclusive_postflight")
            self.events.close()
        return result_code


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--execute", action="store_true", help="required for the one-shot live sequence")
    parser.add_argument("--root-ssh", required=True)
    parser.add_argument("--wired-ssh", required=True)
    parser.add_argument("--root-boot", required=True)
    parser.add_argument("--relay-boot", required=True)
    parser.add_argument("--actor-sha", required=True)
    parser.add_argument("--init-sha", required=True)
    parser.add_argument("--logger-sha", required=True)
    parser.add_argument("--run-id", required=True)
    parser.add_argument("--run-dir", required=True)
    parser.add_argument("--ssh-config", required=True)
    parser.add_argument("--ssh-bin", default="/usr/bin/ssh")
    args = parser.parse_args()
    if not args.execute:
        parser.error("--execute is required; no remote command was sent")
    if not all(SAFE_NAME.fullmatch(value) for value in (args.root_ssh, args.wired_ssh, args.run_id)):
        parser.error("SSH aliases and run ID must be simple names")
    if not all(BOOT.fullmatch(value) for value in (args.root_boot, args.relay_boot)):
        parser.error("invalid boot ID")
    if not all(SHA.fullmatch(value) for value in (args.actor_sha, args.init_sha, args.logger_sha)):
        parser.error("invalid SHA-256")
    if not Path(args.ssh_bin).is_file() or not os.access(args.ssh_bin, os.X_OK):
        parser.error("SSH executable unavailable")
    config = Path(args.ssh_config)
    if (not config.is_absolute() or not config.is_file() or config.is_symlink() or
            config.stat().st_uid != os.getuid() or config.stat().st_mode & 0o022):
        parser.error("SSH config must be an owned absolute regular file without group/other write")
    if args.root_ssh == args.wired_ssh:
        parser.error("root and wired SSH aliases must differ")
    resolved = {}
    for alias in (args.root_ssh, args.wired_ssh):
        probe = subprocess.run([args.ssh_bin, "-F", args.ssh_config, "-G", alias],
                               text=True, capture_output=True, timeout=3, check=False)
        if probe.returncode != 0 or "hostname " not in probe.stdout or "user " not in probe.stdout:
            parser.error(f"SSH config alias is unusable: {alias}")
        resolved[alias] = dict(line.split(" ", 1) for line in probe.stdout.splitlines() if " " in line)
    wired = resolved[args.wired_ssh]
    if wired.get("proxyjump", "none") == "none" and wired.get("proxycommand", "none") == "none":
        parser.error("wired alias must declare a ProxyJump or ProxyCommand through root")
    if not Path(args.run_dir).is_absolute() or Path(args.run_dir).exists():
        parser.error("run directory must be a new absolute path")
    return Runner(args).run()


if __name__ == "__main__":
    sys.exit(main())
