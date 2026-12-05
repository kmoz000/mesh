#!/usr/bin/env python3
"""SOURCE ONLY: one bounded .38/.51 routed dual-flow transaction.

The current guard has an inert UNBUILT_SOURCE_ONLY binary pin. A reviewed
production artifact and a separate safety audit are required before --run-once.
"""

import argparse
import hashlib
import importlib.util
import json
import os
import re
import selectors
import shlex
import signal
import subprocess
import sys
import threading
import time
from pathlib import Path

ROOT_STAGE = "/tmp/wmesh-dualflow-root-stage"
RELAY_STAGE = "/tmp/wmesh-dualflow-relay-stage"
ROOT_STATE = "/tmp/run/wmesh-dualflow-root"
RELAY_STATE = "/tmp/run/wmesh-dualflow-relay"
MAX_FILE = 4_194_304
SHA = re.compile(r"[0-9a-f]{64}")
SUMMARY = re.compile(
    r"^dualflow_summary role=(tx|rx) flow=([56]) ifindex=(\d+) "
    r"target_mono_ns=(-?\d+) scanned=(\d+) packets=(\d+) bytes=(\d+) "
    r"duplicates=(\d+) rejected=(\d+) first_mono_ns=(-?\d+) "
    r"last_mono_ns=(-?\d+) cpu_user_us=(\d+) cpu_sys_us=(\d+) exit=(\d+)$",
    re.MULTILINE,
)


def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def load_readback(path: Path):
    if digest(path.read_bytes()) != "d9956237bfe8a1ca55a091c839f94951a1b948daa789865639bb78acae038086":
        raise RuntimeError("readback_host_source_changed")
    spec = importlib.util.spec_from_file_location("dualflow_readback", path)
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(module)
    return module


class Trial:
    def __init__(self, args):
        self.args = args
        self.out = args.out
        self.out.mkdir(mode=0o700, parents=True, exist_ok=False)
        self.rb = load_readback(args.readback_host)
        self.events = []
        self.events_lock = threading.Lock()
        self.armed = {"root": False, "relay": False}
        self.cleanup_ok = False
        self.monitor_stop = threading.Event()
        self.monitor_bad = threading.Event()
        self.monitor_last = 0.0
        self.monitor_thread = None
        self.pin_results = {}
        self.load_target = None
        self.idle_start = None
        self.known_hosts = self.rb.pin_known_hosts(
            args.known_hosts, args.known_hosts_sha, self.out)
        self.key = args.key.resolve()
        self.readback_source = args.live_readback.read_bytes()
        if digest(self.readback_source) != args.live_readback_sha:
            raise RuntimeError("live_readback_source_changed")
        self.approved = json.loads(args.baseline.read_bytes())
        if digest(args.baseline.read_bytes()) != args.baseline_sha:
            raise RuntimeError("approved_baseline_changed")
        self.fresh = None
        self.nonce = os.urandom(16).hex()

    def event(self, name, detail=""):
        row = {"host_mono": time.monotonic(), "event": name, "detail": detail}
        with self.events_lock:
            self.events.append(row)
            (self.out / "events.jsonl").write_text(
                "".join(json.dumps(x, sort_keys=True) + "\n" for x in self.events))

    def remote(self, target, name, command, payload=None, timeout=15,
               output_limit=65536):
        """Bound SSH and its ProxyCommand process group, including stdin copy."""
        if payload is not None and len(payload) > MAX_FILE:
            raise RuntimeError("transfer_size")
        argv = self.rb.ssh_command(self.key, self.known_hosts, target, command)
        self.event(name + ".start", target)
        p = subprocess.Popen(argv, stdin=subprocess.PIPE if payload is not None
                             else subprocess.DEVNULL, stdout=subprocess.PIPE,
                             stderr=subprocess.PIPE, start_new_session=True)
        streams = {p.stdout: bytearray(), p.stderr: bytearray()}
        limits = {p.stdout: output_limit, p.stderr: 16384}
        selector = None
        try:
            selector = selectors.DefaultSelector()
            assert p.stdout is not None and p.stderr is not None
            selector.register(p.stdout, selectors.EVENT_READ)
            selector.register(p.stderr, selectors.EVENT_READ)
            sent = 0
            if payload is not None:
                assert p.stdin is not None
                os.set_blocking(p.stdin.fileno(), False)
                selector.register(p.stdin, selectors.EVENT_WRITE)
            deadline = time.monotonic() + timeout
            while selector.get_map():
                if time.monotonic() >= deadline:
                    raise TimeoutError("ssh_call_deadline")
                for key, _ in selector.select(min(0.25, deadline - time.monotonic())):
                    if key.fileobj is p.stdin:
                        assert payload is not None
                        if sent == len(payload):
                            selector.unregister(p.stdin)
                            p.stdin.close()
                        else:
                            try:
                                sent += os.write(p.stdin.fileno(), payload[sent:sent + 4096])
                            except BrokenPipeError:
                                selector.unregister(p.stdin)
                                p.stdin.close()
                    else:
                        chunk = os.read(key.fileobj.fileno(), 32768)
                        if not chunk:
                            selector.unregister(key.fileobj)
                        else:
                            streams[key.fileobj].extend(chunk)
                            if len(streams[key.fileobj]) > limits[key.fileobj]:
                                raise RuntimeError("ssh_output_limit")
            if p.wait(timeout=max(0.1, deadline - time.monotonic())) != 0:
                # Keep the checked exit code and bounded stdout/stderr as evidence.
                pass
        except BaseException as exc:
            try:
                self.rb.terminate_group(p)
            except BaseException as cleanup:
                raise RuntimeError(f"{name}_ssh_cleanup_unproven:{cleanup}") from exc
            raise RuntimeError(f"{name}_ssh_bounded_failure:{exc}") from exc
        finally:
            if selector is not None:
                selector.close()
            for pipe in (p.stdin, p.stdout, p.stderr):
                if pipe is not None and not pipe.closed:
                    pipe.close()
        stdout, stderr = bytes(streams[p.stdout]), bytes(streams[p.stderr])
        (self.out / f"{name}.stdout").write_bytes(stdout)
        (self.out / f"{name}.stderr").write_bytes(stderr)
        self.event(name + ".done", f"rc={p.returncode}")
        if p.returncode:
            raise RuntimeError(f"{name}_remote_rc_{p.returncode}")
        return stdout.decode("utf-8", errors="strict")

    def baseline(self):
        self.fresh = self.rb.baseline(self.key, self.known_hosts, self.out)
        if self.fresh != self.approved:
            raise RuntimeError("approved_topology_changed")
        self.event("baseline.approved")

    def readback(self, phase, targets=("root", "relay"), label=None,
                 timeout=18):
        for target in targets:
            x = self.fresh[target]
            if target == "root":
                argv = ["root", phase, x["boot"], x["br"], x["six"],
                        x["five"], x["wan"], x["peer6"], x["peer5"],
                        x["input_sha"], x["custom_sha"], x["rules_sha"],
                        x["tables_sha"]]
            else:
                argv = ["relay", phase, x["boot"], x["six"], x["five"],
                        x["wired"], x["bssid6"], x["bssid5"], x["input_sha"],
                        x["custom_sha"], x["rules_sha"], x["tables_sha"]]
            command = "DUALFLOW_HOST_CALL_TIMEOUT_SEC=15 sh -s " + shlex.join(argv)
            text = self.remote(target, f"{target}-{label or phase}-readback", command,
                               self.readback_source, timeout=timeout)
            if not text.rstrip().endswith("dualflow_readback=passed"):
                raise RuntimeError(f"{target}_{phase}_readback_incomplete")

    def health(self, phase):
        text = self.remote("root", f"root-{phase}-health",
            "set -eu; test ! -e /sys/class/net/eth0/master; "
            "ping -I eth0 -c 2 -W 1 1.1.1.1; "
            "ping -c 2 -W 1 10.255.255.39", timeout=12)
        if text.count("2 packets transmitted, 2 packets received") != 2:
            raise RuntimeError("root_wan_or_relay39_unhealthy")

    def wired(self, phase):
        text = self.remote("relay", f"wired-{phase}",
            'printf "SSH_CONNECTION=%s\\n" "$SSH_CONNECTION"; '
            'cat /proc/sys/kernel/random/boot_id', timeout=12)
        if not re.search(r"SSH_CONNECTION=192\.168\.24\.250 \d+ "
                         r"192\.168\.24\.245 22001", text):
            raise RuntimeError("wired_rescue_not_proven")
        if self.fresh and self.fresh["relay"]["boot"] not in text:
            raise RuntimeError("relay_boot_changed")

    def monitor(self):
        i = 0
        while not self.monitor_stop.is_set():
            try:
                self.wired(f"monitor-{i}")
                self.health(f"monitor-{i}")
                self.monitor_last = time.monotonic()
            except Exception as exc:
                self.monitor_bad.set()
                self.event("monitor.bad", str(exc))
                return
            i += 1
            self.monitor_stop.wait(2)

    def monitor_fresh(self):
        if (self.monitor_bad.is_set() or not self.monitor_thread or
                not self.monitor_thread.is_alive() or
                time.monotonic() - self.monitor_last > 12):
            raise RuntimeError("independent_wired_or_root_monitor_lost")

    def wait_until(self, deadline, label):
        while time.monotonic() < deadline:
            self.monitor_fresh()
            time.sleep(min(0.2, max(0.01, deadline - time.monotonic())))
        self.event(label)

    def window_readback(self, phase, limit=14, label=None):
        """Bound both SSH calls serially so no reader survives into cleanup."""
        deadline = time.monotonic() + limit
        for target in ("root", "relay"):
            remaining = deadline - time.monotonic()
            if remaining < 2:
                raise RuntimeError("window_readback_deadline")
            self.readback(phase, (target,), label=label,
                          timeout=min(7, remaining))
        if time.monotonic() > deadline:
            raise RuntimeError("window_readback_overrun")

    def admit_stage(self, target, stage, service):
        state = ROOT_STATE if target == "root" else RELAY_STATE
        text = self.remote(target, f"{target}-stage-absence",
            f"set -eu; test ! -e {stage} && test ! -L {stage}; "
            f"test ! -e {state} && test ! -L {state}; "
            f"ubus -S call service list '{{\"name\":\"{service}\"}}'; "
            f"test ! -e /etc/rc.d/S*{service}")
        if text.strip() != "{}":
            raise RuntimeError("prior_service_or_stage")

    def transfer(self, target, stage, name, path, sha):
        raw = path.read_bytes()
        if digest(raw) != sha:
            raise RuntimeError(f"local_{name}_hash_changed")
        command = (
            f"set -eu; umask 077; test -d {stage} && test ! -L {stage}; "
            f"test ! -e {stage}/{name} && test ! -L {stage}/{name}; "
            f"test ! -e {stage}/.{name}.next && test ! -L {stage}/.{name}.next; "
            f"cat > {stage}/.{name}.next; chmod 0755 {stage}/.{name}.next; "
            f"printf '%s  %s\\n' {sha} {stage}/.{name}.next | sha256sum -c - >/dev/null; "
            f"mv {stage}/.{name}.next {stage}/{name}; "
            f"test \"$(stat -c '%u:%a' {stage}/{name})\" = 0:755")
        self.remote(target, f"{target}-transfer-{name}", command, raw,
                    timeout=25, output_limit=4096)

    def stage(self, pins):
        for target, stage, init_name, init_key in (
            ("root", ROOT_STAGE, "wmesh-dualflow-root-watch", "root_init"),
            ("relay", RELAY_STAGE, "wmesh-dualflow-relay-watch", "relay_init"),
        ):
            self.admit_stage(target, stage, init_name)
            self.remote(target, f"{target}-stage-create",
                f"set -eu; mkdir -m 0700 {stage}; "
                f"test \"$(stat -c '%u:%a' {stage})\" = 0:700")
            for name, key in (("t2-dualflow-udp", "helper"),
                              ("guard.sh", "guard"), (init_name, init_key)):
                self.transfer(target, stage, name, Path(pins[key]["path"]),
                              pins[key]["sha256"])

    def guard(self, target, action, args="", timeout=18):
        role = target
        stage = ROOT_STAGE if target == "root" else RELAY_STAGE
        return self.remote(target, f"{target}-{action}",
                           f"{stage}/guard.sh {action} {role} {args}".rstrip(),
                           timeout=timeout)

    def owner(self, target, need_children):
        state = ROOT_STATE if target == "root" else RELAY_STATE
        command = (f"set -eu; cat {state}/watch.initial {state}/watch.ready "
                   f"{state}/deadline; "
                   + (f"cat {state}/child.5.owner {state}/child.6.owner; "
                      if need_children else "") +
                   f"ubus -S call service list '{{\"name\":\"wmesh-dualflow-{target}-watch\"}}'")
        text = self.remote(target, f"{target}-owner", command)
        lines = text.splitlines()
        count = 6 if need_children else 4
        if len(lines) != count:
            raise RuntimeError("owner_receipt_shape")
        receipts = [line.split() for line in lines[:2]]
        if need_children:
            receipts += [line.split() for line in lines[3:5]]
        for row in receipts:
            if (len(row) != 4 or row[:2] !=
                [self.fresh[target]["boot"], self.nonce] or
                not all(x.isdecimal() for x in row[2:])):
                raise RuntimeError("owner_receipt_identity")
        if not lines[2].isdecimal():
            raise RuntimeError("owner_deadline")
        instance = json.loads(lines[-1])[f"wmesh-dualflow-{target}-watch"]["instances"]["instance1"]
        current = receipts[1]
        stage = ROOT_STAGE if target == "root" else RELAY_STAGE
        if (instance.get("running") is not True or
            instance.get("pid") != int(current[2]) or
            instance.get("command") != ["/bin/sh", f"{stage}/guard.sh",
                                        "watch", target]):
            raise RuntimeError("procd_watcher_identity")
        # A receipt and ubus PID alone do not prove an exact live process.
        for receipt in receipts[1:]:
            pid, start = receipt[2:]
            stat = self.remote(target, f"{target}-proc-{pid}",
                               f"cat /proc/{pid}/stat", timeout=8,
                               output_limit=4096)
            tail = stat.rstrip().rpartition(") ")[2].split()
            if (len(tail) < 20 or not tail[19].isdecimal() or
                tail[19] != start or tail[0] == "Z"):
                raise RuntimeError("exact_watcher_or_child_not_live")
        return int(lines[2])

    def remaining(self, target, minimum):
        state = ROOT_STATE if target == "root" else RELAY_STATE
        text = self.remote(target, f"{target}-deadline-remaining",
            f"set -eu; d=$(cat {state}/deadline); "
            "n=$(awk '{split($1,a,\".\");print a[1]}' /proc/uptime); "
            'printf "remaining=%s\\n" "$((d-n))"')
        match = re.fullmatch(r"remaining=(\d+)\n?", text)
        if not match or int(match.group(1)) < minimum:
            raise RuntimeError(f"{target}_watchdog_margin")

    def collect(self, target, band, kind):
        state = ROOT_STATE if target == "root" else RELAY_STATE
        name = "flow.%s.%s" % (band, kind)
        return self.remote(target, f"{target}-{name}",
            f"set -eu; test \"$(stat -c '%s' {state}/{name})\" -le 524288; "
            f"cat {state}/{name}", timeout=18, output_limit=524288)

    def validate_payload(self):
        """Require the preregistered 4000/4167 packet gate per flow."""
        summaries = {}
        intervals = {}
        for target, expected_role in (("root", "tx"), ("relay", "rx")):
            for band in ("5", "6"):
                raw = (self.out / f"{target}-flow.{band}.err.stdout").read_text()
                matches = list(SUMMARY.finditer(raw))
                if len(matches) != 1:
                    raise RuntimeError(f"{target}_{band}_summary_missing_or_duplicate")
                role, flow, ifindex, target_ns, scanned, packets, byte_count, dup, rejected, first, last, user, system, exit_code = map(str, matches[0].groups())
                if role != expected_role or flow != band:
                    raise RuntimeError(f"{target}_{band}_summary_identity")
                expected_ifindex = self.fresh[target]["br" if target == "root" else ("five" if band == "5" else "six")]
                n = list(map(int, (ifindex, target_ns, scanned, packets, byte_count, dup,
                                    rejected, first, last, user, system, exit_code)))
                idx, target_time, scanned_n, packets_n, bytes_n, dup_n, rejected_n, first_n, last_n, _, _, exit_n = n
                if (idx != int(expected_ifindex) or not 4000 <= packets_n <= 4167 or
                    bytes_n != packets_n * 1200 or dup_n or rejected_n or exit_n or
                    first_n <= 0 or last_n - first_n < 8_000_000_000):
                    raise RuntimeError(f"{target}_{band}_payload_threshold")
                if role == "tx" and (target_time != self.load_target or
                                     not 0 <= first_n - target_time <= 500_000_000):
                    raise RuntimeError(f"{target}_{band}_start_skew")
                csv = (self.out / f"{target}-flow.{band}.csv.stdout").read_text()
                data = [line for line in csv.splitlines() if not line.startswith("#")]
                if len(data) != packets_n:
                    raise RuntimeError(f"{target}_{band}_csv_count")
                summaries[(target, band)] = packets_n
                intervals[(target, band)] = (first_n, last_n)
        for band in ("5", "6"):
            if summaries[("relay", band)] > summaries[("root", band)]:
                raise RuntimeError(f"flow_{band}_rx_exceeds_tx")
            if summaries[("relay", band)] * 100 < summaries[("root", band)] * 99:
                raise RuntimeError(f"flow_{band}_loss_above_one_percent")
        for target in ("root", "relay"):
            overlap_start = max(intervals[(target, "5")][0],
                                intervals[(target, "6")][0])
            overlap_end = min(intervals[(target, "5")][1],
                              intervals[(target, "6")][1])
            if overlap_end - overlap_start < 8_000_000_000:
                raise RuntimeError(f"{target}_simultaneous_overlap_under_8s")
        self.event("payload.validated", json.dumps(
            {f"{target}_{band}": count for (target, band), count in summaries.items()},
            sort_keys=True))

    def cleanup(self):
        good = True
        cleanup_deadline = time.monotonic() + 100
        # Stop receivers first; the root timer is still an independent backstop.
        for target in ("relay", "root"):
            if not self.armed[target]:
                continue
            done = False
            for attempt in range(1, 4):
                if time.monotonic() >= cleanup_deadline:
                    self.event(f"cleanup.{target}.deadline")
                    break
                try:
                    for action in ("stop", "verify", "disarm"):
                        remaining = cleanup_deadline - time.monotonic()
                        if remaining < 2:
                            raise RuntimeError("cleanup_ssh_budget_exhausted")
                        self.guard(target, action, timeout=min(18, remaining))
                    done = True
                    break
                except Exception as exc:
                    self.event(f"cleanup.{target}.{attempt}.failed", str(exc))
                    if time.monotonic() + 2 < cleanup_deadline:
                        time.sleep(2)
            good &= done
        self.cleanup_ok = good

    def finish_manifest(self, result, problem=""):
        self.event("result", result)
        (self.out / "RESULT.txt").write_text(result + "\n" + problem + "\n")
        rows = []
        for path in sorted(self.out.iterdir()):
            if path.is_file() and path.name != "SHA256SUMS":
                rows.append(f"{digest(path.read_bytes())}  {path.name}\n")
        (self.out / "SHA256SUMS").write_text("".join(rows))
        return 0 if result in ("preflight_ok", "complete") else 1

    def run(self, active, pins):
        problem = ""
        try:
            self.baseline()
            self.health("before")
            self.wired("before")
            self.readback("before")
            if not active:
                return self.finish_manifest("preflight_ok")
            self.stage(pins)
            for target in ("root", "relay"):
                x = self.fresh[target]
                a = f"{x['boot']} {self.nonce} {x['br'] if target == 'root' else x['five']} {x['br'] if target == 'root' else x['six']}"
                self.guard(target, "preflight", a)
            self.monitor_thread = threading.Thread(target=self.monitor, daemon=True)
            self.monitor_thread.start()
            deadline = time.monotonic() + 18
            while self.monitor_last == 0 and not self.monitor_bad.is_set():
                if time.monotonic() > deadline:
                    raise RuntimeError("independent_monitor_not_ready")
                time.sleep(0.2)
            self.monitor_fresh()
            relay_arm_started = None
            relay_ready_host = None
            for target in ("root", "relay"):
                x = self.fresh[target]
                a = f"{x['boot']} {self.nonce} {x['br'] if target == 'root' else x['five']} {x['br'] if target == 'root' else x['six']}"
                if target == "relay":
                    relay_arm_started = time.monotonic()
                self.armed[target] = True  # SSH may time out after remote arm.
                self.guard(target, "arm", a)
                self.owner(target, need_children=(target == "relay"))
                if target == "relay":
                    relay_ready_host = time.monotonic()
            assert relay_arm_started is not None
            assert relay_ready_host is not None
            # Receiver startup is between relay arm request and verified ready.
            # Its fixed 40 s window therefore cannot end before this lower bound.
            rx_guaranteed_until = relay_arm_started + 40
            rx_finished_by = relay_ready_host + 40
            self.event("relay.rx_guaranteed_until", str(rx_guaranteed_until))
            self.event("relay.rx_finished_by", str(rx_finished_by))
            self.remaining("root", 50)
            self.remaining("relay", 50)
            self.monitor_fresh()
            idle_start = time.monotonic()
            self.idle_start = idle_start
            self.event("idle.start")
            clock_request = time.monotonic()
            clock_text = self.remote("root", "root-clock", f"{ROOT_STAGE}/t2-dualflow-udp clock")
            clock_reply = time.monotonic()
            if clock_reply - clock_request > 3:
                raise RuntimeError("root_clock_rtt_too_high")
            clock_ns = int(clock_text.strip())
            target_ns = clock_ns + 10_000_000_000
            self.load_target = target_ns
            # The root clock sample occurred inside the SSH request/reply pair.
            # This brackets target and full load on host monotonic time without
            # pretending the SSH midpoint is an exact clock offset.
            target_earliest = clock_request + 10
            target_latest = clock_reply + 10
            if target_earliest < idle_start + 10:
                raise RuntimeError("idle_window_too_short")
            if target_latest + 10 + 2 > rx_guaranteed_until:
                raise RuntimeError("receiver_window_insufficient_for_load")
            self.remaining("root", 35)
            self.remaining("relay", 35)
            self.guard("root", "launch", str(target_ns))
            if time.monotonic() > target_earliest - 0.2:
                raise RuntimeError("sender_launch_timing")
            self.owner("root", need_children=True)
            # Both in-trial readbacks are serial. A late one is inconclusive;
            # no detached reader can overlap reverse cleanup.
            self.wait_until(target_earliest + 1, "load.sample.start")
            self.event("idle.end.lower_bound")
            self.window_readback("during", limit=8)
            if time.monotonic() > target_latest + 10:
                raise RuntimeError("during_readback_overran_load")
            # A device-local 60 s watchdog bounds traffic if host SSH fails.
            self.wait_until(target_latest + 10, "load.window.end")
            self.event("load.end")
            self.wait_until(target_latest + 20, "post.window.end")
            self.event("post.end")
            # RX has a fixed 40 s window from relay arm. Wait for natural exit
            # so its final summary is available before requesting guard stop.
            self.wait_until(rx_finished_by, "receiver.window.end")
            self.remaining("root", 8)
            self.remaining("relay", 8)
        except Exception as exc:
            problem = str(exc)
            self.event("inconclusive", problem)
        finally:
            try:
                self.cleanup()
                if self.monitor_thread is not None:
                    self.monitor_fresh()
            except Exception as exc:
                problem = problem or str(exc)
                self.event("cleanup_or_monitor.inconclusive", str(exc))
            finally:
                self.monitor_stop.set()
                if self.monitor_thread is not None:
                    self.monitor_thread.join(timeout=30)
                    if self.monitor_thread.is_alive() or self.monitor_bad.is_set():
                        problem = problem or "independent_monitor_terminal_unverified"
        if self.cleanup_ok:
            try:
                for target in ("root", "relay"):
                    if not self.armed[target]:
                        continue
                    for band in ("5", "6"):
                        for kind in ("csv", "err"):
                            self.collect(target, band, kind)
                if not problem:
                    self.validate_payload()
                self.readback("after")
                self.wired("after")
                self.health("after")
            except Exception as exc:
                problem = problem or str(exc)
                self.event("postflight.inconclusive", str(exc))
        else:
            problem = problem or "exact_guard_cleanup_unverified"
        return self.finish_manifest("complete" if not problem else "inconclusive", problem)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=("preflight-only", "run-once"))
    parser.add_argument("--key", required=True, type=Path)
    parser.add_argument("--known-hosts", required=True, type=Path)
    parser.add_argument("--known-hosts-sha", required=True)
    parser.add_argument("--baseline", required=True, type=Path)
    parser.add_argument("--baseline-sha", required=True)
    parser.add_argument("--readback-host", required=True, type=Path)
    parser.add_argument("--live-readback", required=True, type=Path)
    parser.add_argument("--live-readback-sha", required=True)
    parser.add_argument("--pins", type=Path)
    parser.add_argument("--pins-sha")
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    for value in (args.known_hosts_sha, args.baseline_sha, args.live_readback_sha):
        if not SHA.fullmatch(value):
            parser.error("reviewed SHA-256 pins are required")
    pins = None
    if args.mode == "run-once":
        if not args.pins or not args.pins_sha or not SHA.fullmatch(args.pins_sha):
            parser.error("run-once requires reviewed artifact manifest pin")
        raw = args.pins.read_bytes()
        if digest(raw) != args.pins_sha:
            parser.error("artifact manifest hash changed")
        pins = json.loads(raw)
        for key in ("helper", "guard", "root_init", "relay_init", "host",
                    "readback_host", "live_readback"):
            if key not in pins or not SHA.fullmatch(pins[key].get("sha256", "")):
                parser.error(f"{key} artifact pin absent")
            path = Path(pins[key]["path"])
            if path.is_symlink() or not path.is_file() or \
               digest(path.read_bytes()) != pins[key]["sha256"]:
                parser.error(f"{key} artifact pin changed")
        if (Path(pins["host"]["path"]).resolve() != Path(__file__).resolve() or
            Path(pins["readback_host"]["path"]).resolve() != args.readback_host.resolve() or
            Path(pins["live_readback"]["path"]).resolve() != args.live_readback.resolve() or
            args.live_readback_sha != pins["live_readback"]["sha256"]):
            parser.error("reviewed_host_or_readback_path_changed")
        guard = Path(pins["guard"]["path"]).read_text()
        if ("UNBUILT_SOURCE_ONLY" in guard or
                f"expected_sha={pins['helper']['sha256']}" not in guard):
            parser.error("guard still inert or helper pin mismatch")
    trial = Trial(args)
    return trial.run(args.mode == "run-once", pins)


if __name__ == "__main__":
    sys.exit(main())
