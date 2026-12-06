#!/usr/bin/env python3
"""One matched-service feasibility arm. SOURCE ONLY: live admission is disabled.

Stages a unique one-shot procd guard on root/relay, observes direct .39 and
wired .51 management, runs one A/B/C arm, and retains raw receipts. The rate
ramp and 12-block inference require separate reviewed orchestration.
"""
from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import secrets
import selectors
import shlex
import signal
import subprocess
import threading
import time

UDP_BINARY_SHA = "ebbd495c67080febbd9e56ff071dc2068165dd6060b02f29a72f19326206069b"
RTT_BINARY_SHA = "f10863d0e3d9abd24e4124c3fc59328aec795627d0c582f6294a562b624c8f3b"
SSH_HARNESS_SHA = "29c9adfa6ac0f122eaaa99351c71e9d31909a8244da671852ad3c584bb409075"
RTT_ANALYZER_SHA = "1aa84447764cdfc16cdfd56e84c3ca7e54444c0fe49f604fd4a59815a46f437f"
GUARD_SHA = "a9b032677ab3cb234122de9500c00d9d8dab9a3e0a65dcd66530317e650a8d15"
ROOT_INIT_SHA = "60a31b6083e64ec85f5e65c0b0ced855089385196dd37e330029f331ceca3927"
LOCKFD_BINARY_SHA = ""  # No reviewed ARM artifact: source-only refusal.
PUBLISHER_BINARY_SHA = ""
PREOPEN_BINARY_SHA = ""
RELAY_INIT_SHA = "f2d6c01c7d55b01bdbfa49ae70cd02c93582dfef6e261b81d39daca0e008c02e"
RELAY39_HOSTS_SHA = "8b63e5b219ab35332a9fd168fb54de2e78ff42e8bf2863d77faf467d15184f7c"
LIVE_ADMISSION = False  # Pin alignment is inert until a separate integrated review.
GROUPED_LIVE_ADMISSION = False  # No integrated source/binary/target admission.
GROUPED_APPROVAL_LEASE_SECONDS = 6  # Checked on root before approval publication.
GROUPED_COMMIT_RESPONSE_SECONDS = 25  # Includes post-approval child readiness and SSH.
GROUPED_AUTO_TARGET_LEAD_NS = 15_000_000_000  # RTT helper's exact maximum lead.
GROUPED_RX_WINDOW_NS = 45_000_000_000
GROUPED_OVERLAP_SAFETY_NS = 2_000_000_000
BOOT = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\Z")
SHA = re.compile(r"[0-9a-f]{64}\Z")
RATES = (5, 25, 50, 100, 150, 192)
ICMP_LOAD_PAYLOAD_BPS = 20 * 64 * 8
MAX_CAPTURE = 32 * 1024 * 1024


class TrialError(RuntimeError):
    pass


def grouped_relay_overlap_margin_ns(relay_arm_request_ns: int,
                                    prepare_seen_ns: int) -> int:
    latest_end = (prepare_seen_ns + GROUPED_APPROVAL_LEASE_SECONDS * 1_000_000_000
                  + GROUPED_AUTO_TARGET_LEAD_NS + 10_000_000_000
                  + GROUPED_OVERLAP_SAFETY_NS)
    return relay_arm_request_ns + GROUPED_RX_WINDOW_NS - latest_end


def bounded_ssh_group(argv: list[str], payload: bytes | None, seconds: int,
                      stdout_cap: int, stderr_cap: int = 16384) -> tuple[bytes, bytes, int]:
    """Drain a new SSH session before reaping its leader on every failure."""
    proc = subprocess.Popen(argv,
                            stdin=subprocess.PIPE if payload is not None else subprocess.DEVNULL,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            start_new_session=True)
    assert proc.stdout is not None and proc.stderr is not None
    streams = {proc.stdout: bytearray(), proc.stderr: bytearray()}
    caps = {proc.stdout: stdout_cap, proc.stderr: stderr_cap}
    selector = selectors.DefaultSelector()
    selector.register(proc.stdout, selectors.EVENT_READ)
    selector.register(proc.stderr, selectors.EVENT_READ)
    sent = 0
    if payload is not None:
        assert proc.stdin is not None
        os.set_blocking(proc.stdin.fileno(), False)
        selector.register(proc.stdin, selectors.EVENT_WRITE)
    deadline = time.monotonic() + seconds
    try:
        while selector.get_map():
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TrialError("ssh_group_deadline")
            for key, _ in selector.select(min(remaining, 0.25)):
                if key.fileobj is proc.stdin:
                    assert payload is not None and proc.stdin is not None
                    try:
                        sent += os.write(proc.stdin.fileno(), payload[sent:sent + 4096])
                    except BlockingIOError:
                        continue
                    except BrokenPipeError:
                        selector.unregister(proc.stdin)
                        proc.stdin.close()
                        continue
                    if sent == len(payload):
                        selector.unregister(proc.stdin)
                        proc.stdin.close()
                    continue
                chunk = os.read(key.fileobj.fileno(), 4096)
                if not chunk:
                    selector.unregister(key.fileobj)
                    continue
                streams[key.fileobj] += chunk
                if len(streams[key.fileobj]) > caps[key.fileobj]:
                    raise TrialError("ssh_stream_cap")
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TrialError("ssh_group_deadline")
        rc = proc.wait(timeout=remaining)
        return bytes(streams[proc.stdout]), bytes(streams[proc.stderr]), rc
    except BaseException as original:
        # The leader has not been reaped before this path. Its PID still owns
        # the new process-group identity, including ProxyCommand descendants.
        try:
            os.killpg(proc.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        time.sleep(0.2)
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        try:
            proc.wait(timeout=2)
        except subprocess.TimeoutExpired as cleanup:
            raise TrialError("ssh_group_drain_unproven") from cleanup
        try:
            os.killpg(proc.pid, 0)
        except ProcessLookupError:
            pass
        else:
            raise TrialError("ssh_group_descendant_unproven") from original
        raise
    finally:
        selector.close()
        if proc.stdin is not None and not proc.stdin.closed:
            proc.stdin.close()
        proc.stdout.close()
        proc.stderr.close()


def digest(raw: bytes) -> str:
    return hashlib.sha256(raw).hexdigest()


def require_file(path: Path, expected: str, limit: int = 1_048_576) -> bytes:
    if not SHA.fullmatch(expected) or path.is_symlink() or not path.is_file():
        raise TrialError(f"unreviewed_or_missing:{path.name}")
    raw = path.read_bytes()
    if len(raw) > limit or digest(raw) != expected:
        raise TrialError(f"source_pin_mismatch:{path.name}")
    return raw


def load_module(path: Path, expected: str, name: str):
    require_file(path, expected)
    spec = importlib.util.spec_from_file_location(name, path)
    if spec is None or spec.loader is None:
        raise TrialError("pinned_module_load")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def receipt_fields(raw: str) -> dict[str, str]:
    fields: dict[str, str] = {}
    for line in raw.splitlines():
        key, sep, value = line.partition("=")
        if not sep or not key or key in fields:
            raise TrialError("receipt_shape")
        fields[key] = value
    return fields


def owner_line(raw: bytes, boot: str, trial: str) -> tuple[int, int]:
    text = raw.decode("ascii")
    match = re.fullmatch(
        re.escape(boot) + r" " + re.escape(trial) + r" ([1-9][0-9]*) ([1-9][0-9]*)\n",
        text,
    )
    if not match:
        raise TrialError("owner_receipt_shape")
    return int(match[1]), int(match[2])


def proc_state(raw: str, pid: int) -> tuple[str, int]:
    if not raw.endswith("\n") or raw.count("\n") != 1 or not raw.startswith(f"{pid} ("):
        raise TrialError("proc_stat_shape")
    end = raw.rfind(") ")
    if end < 0:
        raise TrialError("proc_stat_shape")
    fields = raw[end + 2:].split()
    if len(fields) < 20 or fields[0] not in ("R", "S", "D", "I", "T", "t", "Z", "X", "x"):
        raise TrialError("proc_stat_fields")
    if (not fields[19].isdigit() or
            any(not re.fullmatch(r"-?[0-9]+", value) for value in fields[1:])):
        raise TrialError("proc_stat_start")
    return fields[0], int(fields[19])


def proc_exact_exit(raw: str, pid: int, start: int) -> bool:
    if raw == "absent\n":
        return True
    state, actual_start = proc_state(raw, pid)
    return actual_start != start or state in ("Z", "X", "x")


def ledger_lines(entries: dict[str, bytes], boot: str, trial: str) -> tuple[bytes, ...]:
    result = []
    for index, name in enumerate(sorted(entries), 1):
        if name != f"watch.gen.{index:06d}":
            raise TrialError("watcher_ledger_gap")
        raw = entries[name]
        parts = raw.decode("ascii").split(" ")
        if (len(parts) != 5 or parts[:3] != [boot, trial, f"{index:06d}"] or
                not parts[3].isdigit() or not parts[4].endswith("\n") or
                not parts[4][:-1].isdigit() or raw.count(b"\n") != 1):
            raise TrialError("watcher_ledger_shape")
        result.append(f"{boot} {trial} {parts[3]} {parts[4]}".encode())
    if not result:
        raise TrialError("watcher_ledger_empty")
    return tuple(result)


class Monitor(threading.Thread):
    def __init__(self, owner: "Run", host: str) -> None:
        super().__init__(name=f"matched-health-{host}", daemon=True)
        self.owner, self.host = owner, host
        self.stop_event = threading.Event()
        self.lock = threading.Lock()
        self.good = 0
        self.last_good = 0.0
        self.established = False
        self.alarm = False
        self.log = (owner.out / f"health-{host}.jsonl").open("x", encoding="utf-8")

    def run(self) -> None:
        while not self.stop_event.is_set():
            if self.host == "root":
                command = ("set -eu; cat /proc/sys/kernel/random/boot_id; "
                           "ip -4 route show default; "
                           "ping -n -I eth0 -c 1 -W 1 192.168.24.1; "
                           "ping -n -I br-lan -c 1 -W 1 10.98.98.2; "
                           f"test \"$(cat /sys/class/net/br-lan/ifindex)\" = {self.owner.indices['root']['six']}; "
                           "n6=$(ip neigh show 10.98.99.2 dev br-lan); "
                           "n5=$(ip neigh show 10.99.99.2 dev br-lan); "
                           "fdb=$(bridge fdb show br br-lan); "
                           f"printf '%s\\n' \"$n6\" | grep -Fq 'lladdr {self.owner.peer6} '; "
                           f"printf '%s\\n' \"$n5\" | grep -Fq 'lladdr {self.owner.peer5} '; "
                           f"printf '%s\\n' \"$fdb\" | grep -Fq '{self.owner.peer6} dev wmbh0 master br-lan'; "
                           f"printf '%s\\n' \"$fdb\" | grep -Fq '{self.owner.peer5} dev wmbh1 master br-lan'; "
                           "printf 'identity=ok\\n'")
            elif self.host == "39":
                command = ("set -eu; cat /proc/sys/kernel/random/boot_id; "
                           "ip -4 route show default; ip -o link show dev eth5; "
                           "ping -n -I wmbhsta0 -c 1 -W 1 10.98.98.1")
            else:
                command = ("set -eu; cat /proc/sys/kernel/random/boot_id; "
                           "ip -4 route show default; ip -o link show dev eth5; "
                           "test ! -e /sys/class/net/eth5/master; "
                           f"test \"$(cat /sys/class/net/wmbhsta0/ifindex)\" = {self.owner.indices['relay']['six']}; "
                           f"test \"$(cat /sys/class/net/wmbhsta1/ifindex)\" = {self.owner.indices['relay']['five']}; "
                           "test ! -e /sys/class/net/wmbhsta0/master; "
                           "test ! -e /sys/class/net/wmbhsta1/master; "
                           "s6=$(wpa_cli -i wmbhsta0 status); s5=$(wpa_cli -i wmbhsta1 status); "
                           f"printf '%s\\n' \"$s6\" | grep -Fxq 'bssid={self.owner.bssid6}'; "
                           f"printf '%s\\n' \"$s5\" | grep -Fxq 'bssid={self.owner.bssid5}'; "
                           "printf '%s\\n' \"$s6\" | grep -Fxq 'freq=6595'; "
                           "printf '%s\\n' \"$s5\" | grep -Fxq 'freq=5745'; "
                           "printf '%s\\n' \"$s6\" | grep -Fxq 'wpa_state=COMPLETED'; "
                           "printf '%s\\n' \"$s5\" | grep -Fxq 'wpa_state=COMPLETED'; "
                           "printf 'identity=ok\\n'")
            try:
                raw = self.owner.call(self.host, "monitor", command, timeout=8,
                                      save=False)
                lines = raw.splitlines()
                routes = {line.strip() for line in lines if line.startswith("default ")}
                expected = self.owner.routes[self.host]
                boot = self.owner.boots[self.host]
                ping_count = raw.count("1 packets received") + raw.count("1 received")
                healthy = (bool(lines) and lines[0] == boot and routes == expected and
                           (ping_count >= 2 if self.host == "root" else
                            ping_count >= 1 and self.owner.eth5_39 in lines
                            if self.host == "39" else
                            "LOWER_UP" in raw and "identity=ok" in raw))
                if self.host == "root":
                    healthy = healthy and "identity=ok" in raw
                reason = "" if healthy else "boot_route_ping_or_eth5_changed"
            except Exception as exc:
                healthy, raw, reason = False, "", f"{type(exc).__name__}:{exc}"
            with self.lock:
                self.good = self.good + 1 if healthy else 0
                if self.established and not healthy:
                    self.alarm = True
                if healthy:
                    self.last_good = time.monotonic()
                self.log.write(json.dumps({"utc_ns": time.time_ns(),
                                           "host_mono_ns": time.monotonic_ns(),
                                           "healthy": healthy, "reason": reason,
                                           "raw": raw[-4000:]}, sort_keys=True) + "\n")
                self.log.flush()
            self.stop_event.wait(1)
        self.log.close()

    def ready(self) -> bool:
        with self.lock:
            good = (self.is_alive() and self.good >= 2 and
                    time.monotonic() - self.last_good <= 7)
            if good:
                self.established = True
            return good and not self.alarm


class Run:
    def __init__(self, args: argparse.Namespace) -> None:
        self.args = args
        self.out = args.out.resolve()
        self.out.mkdir(mode=0o700, parents=True, exist_ok=False)
        self.events = (self.out / "events.jsonl").open("x", encoding="utf-8")
        self.event_lock = threading.Lock()
        self.harness = load_module(args.ssh_harness, SSH_HARNESS_SHA,
                                   "matched_ssh_harness")
        self.rtt_analyzer = load_module(args.rtt_analyzer, RTT_ANALYZER_SHA,
                                        "matched_rtt_analyzer")
        self.key = args.key.resolve()
        self.known_hosts = self.harness.pin_known_hosts(
            args.known_hosts, args.known_hosts_sha, self.out)
        raw39 = require_file(args.known_hosts39, RELAY39_HOSTS_SHA, 8192)
        if len(raw39.splitlines()) != 1 or not raw39.startswith(b"[10.255.255.39]:22001 ssh-rsa "):
            raise TrialError("relay39_hostkey_shape")
        self.known_hosts39 = self.out / "known_hosts39.pinned"
        with self.known_hosts39.open("xb") as handle:
            os.chmod(self.known_hosts39, 0o600)
            handle.write(raw39)
        self.udp = require_file(args.udp_binary, UDP_BINARY_SHA)
        self.rtt = require_file(args.rtt_binary, RTT_BINARY_SHA)
        self.lockfd = require_file(args.lockfd_binary, LOCKFD_BINARY_SHA)
        self.publisher = require_file(args.publisher_binary, PUBLISHER_BINARY_SHA)
        self.preopen = require_file(args.preopen_binary, PREOPEN_BINARY_SHA)
        self.guard = require_file(args.guard, GUARD_SHA)
        self.init = {
            "root": require_file(args.root_init, ROOT_INIT_SHA),
            "relay": require_file(args.relay_init, RELAY_INIT_SHA),
        }
        self.trial = secrets.token_hex(16)
        self.arm = args.arm
        self.rate = args.rate_mbps
        # The preregistered ceiling is total UDP + fixed ICMP *payload* over
        # ten seconds. Exactly 200 of the logger's 600 echoes fall in load.
        load_bits = self.rate * 1_000_000 * 10
        udp_bits = load_bits - ICMP_LOAD_PAYLOAD_BPS * 10
        if udp_bits <= 0:
            raise TrialError("rate_below_fixed_echo_load")
        self.epochs = udp_bits // (1200 * 8)
        # Fix N first, then spread N scheduled epochs across the full window.
        # Floor is intentional: 10e9 / 5197 = 1,924,187.030... ns. The last
        # of N starts is within the ten-second window, and N+1 is never sent.
        self.interval = 10_000_000_000 // self.epochs
        if self.interval < 50_000 or self.epochs > 250_000:
            raise TrialError("rate_schedule_out_of_bounds")
        self.boots: dict[str, str] = {}
        self.routes: dict[str, set[str]] = {}
        self.eth5_39 = ""
        self.indices: dict[str, dict[str, str]] = {}
        self.peer6 = self.peer5 = self.bssid6 = self.bssid5 = ""
        self.staged: set[str] = set()
        self.armed: set[str] = set()
        self.grouped_started = False
        self.arm_request_host_ns: dict[str, int] = {}
        self.grouped_abort_lock = threading.Lock()
        self.grouped_abort_sent = False
        self.grouped_abort_error = ""
        self.monitors = [Monitor(self, host) for host in ("root", "39", "wired51")]
        self.started = time.monotonic()
        self.target_root_mono_ns = 0
        self.deadline = self.started + 300
        self.cleanup_deadline: float | None = None
        self.ledger_previous: dict[str, tuple[bytes, ...]] = {}
        self.event("manifest", trial=self.trial, arm=self.arm, rate=self.rate,
                   interval_ns=self.interval, epochs=self.epochs)

    def event(self, kind: str, **fields: object) -> None:
        with self.event_lock:
            self.events.write(json.dumps({"kind": kind, "utc_ns": time.time_ns(),
                                          "host_mono_ns": time.monotonic_ns(),
                                          **fields}, sort_keys=True) + "\n")
            self.events.flush()
            os.fsync(self.events.fileno())

    def stage(self, role: str) -> str:
        return f"/tmp/wmesh-matched-service-v1-{role}-{self.trial}"

    def state(self, role: str) -> str:
        return f"/tmp/run/wmesh-matched-service-v1-{role}-{self.trial}"

    def service(self, role: str) -> str:
        return f"wmesh-matched-service-v1-{role}-{self.trial}-watch"

    def argv(self, host: str, command: str) -> list[str]:
        if host == "39":
            return [*self.harness.base_ssh(self.key, self.known_hosts39),
                    "root@10.255.255.39", command]
        return self.harness.ssh_command(self.key, self.known_hosts,
                                        "root" if host == "root" else "relay", command)

    def call(self, host: str, name: str, command: str, *, timeout: int = 15,
             payload: bytes | None = None, save: bool = True,
             cleanup: bool = False) -> str:
        limit = self.cleanup_deadline if cleanup else self.deadline
        if limit is None or time.monotonic() + 1 >= limit:
            raise TrialError("cleanup_deadline" if cleanup else "trial_deadline")
        bounded = min(timeout, max(1, int(limit - time.monotonic())))
        stdout, stderr, rc = bounded_ssh_group(
            self.argv(host, command), payload, bounded, 65536)
        if save:
            (self.out / f"{host}-{name}.stdout").write_bytes(stdout)
            (self.out / f"{host}-{name}.stderr").write_bytes(stderr)
        if rc:
            raise TrialError(f"{host}_{name}_exit_{rc}")
        return stdout.decode("utf-8").rstrip("\n")

    def monitor_ready(self) -> None:
        if not all(monitor.ready() for monitor in self.monitors):
            raise TrialError("management_monitor_unhealthy_or_stale")

    def start_monitors(self) -> None:
        for monitor in self.monitors:
            monitor.start()
        until = min(time.monotonic() + 25, self.deadline)
        while time.monotonic() < until:
            if all(monitor.ready() for monitor in self.monitors):
                self.event("monitors_ready")
                return
            time.sleep(0.2)
        raise TrialError("monitor_two_good_timeout")

    def guard_call(self, role: str, action: str, *extra: str,
                   cleanup: bool = False) -> str:
        if role == "root" and action not in ("preflight", "arm"):
            argv = [self.stage(role) + "/t2-matched-rtt-lockfd", "exec",
                    self.trial, action, *extra]
        else:
            argv = [self.stage(role) + "/guard.sh", action, role,
                    self.trial, *extra]
        command = shlex.join(argv)
        return self.call(role, f"{action}-{role}", command,
                         timeout=25 if cleanup else 15, cleanup=cleanup)

    def preopen_receipt(self, name: str) -> bytes:
        if name not in ("socket.ready", "child.rtt.owner"):
            raise TrialError("preopen_receipt_name")
        path = self.state("root") + "/" + name
        quoted = shlex.quote(path)
        command = ("set -eu; file=" + quoted + "; "
                   "i=0; while test ! -e \"$file\" && test ! -L \"$file\"; do "
                   "i=$((i+1)); test \"$i\" -le 8; sleep 1; done; "
                   "test -f \"$file\" && test ! -L \"$file\"; "
                   "test \"$(stat -c '%u:%a:%h' \"$file\")\" = 0:600:1; "
                   "cat \"$file\"")
        result = self.call("root", "preopen-" + name, command)
        return result.encode("ascii") + b"\n"

    def stage_file(self, role: str, filename: str, raw: bytes, sha: str,
                   *, first: bool = False) -> None:
        stage = self.stage(role)
        boot = self.boots[role]
        prefix = (f"set -eu; test \"$(cat /proc/sys/kernel/random/boot_id)\" = {boot}; "
                  f"stage={shlex.quote(stage)}; ")
        if first:
            prefix += ("test ! -e \"$stage\" && test ! -L \"$stage\"; "
                       "umask 077; mkdir -m 0700 \"$stage\"; "
                       f"printf '%s\\n' {self.trial} > \"$stage/.owner\"; ")
            self.staged.add(role)
        command = (prefix + f"test -f \"$stage/.owner\" && "
                   f"test \"$(cat \"$stage/.owner\")\" = {self.trial}; "
                   f"file=\"$stage/{filename}\"; test ! -e \"$file\" && "
                   f"test ! -L \"$file\"; cat > \"$file\"; chmod 0755 \"$file\"; "
                   f"test \"$(stat -c '%u:%a' \"$stage\")\" = 0:700; "
                   f"test \"$(stat -c '%u:%a' \"$file\")\" = 0:755; "
                   f"sum=$(sha256sum \"$file\") || exit 2; "
                   f"test \"${{sum%% *}}\" = {sha}; "
                   "printf 'stage=verified\\n'")
        receipt = self.call(role, f"stage-{filename}", command, payload=raw)
        if receipt != "stage=verified":
            raise TrialError("stage_receipt")

    def stage_role(self, role: str) -> None:
        rendered = self.init[role].replace(b"@TRIAL@", self.trial.encode())
        if b"@TRIAL@" in rendered or self.trial.encode() not in rendered:
            raise TrialError("init_template_render")
        self.stage_file(role, ".bootstrap", b"source-only\n", digest(b"source-only\n"), first=True)
        self.stage_file(role, "guard.sh", self.guard, GUARD_SHA)
        self.stage_file(role, "t2-matched-service-udp", self.udp, UDP_BINARY_SHA)
        if role == "root":
            self.stage_file(role, "t2-matched-service-icmp-rtt", self.rtt, RTT_BINARY_SHA)
            self.stage_file(role, "t2-matched-rtt-lockfd", self.lockfd, LOCKFD_BINARY_SHA)
            self.stage_file(role, "t2-matched-rtt-target-publish", self.publisher,
                            PUBLISHER_BINARY_SHA)
            self.stage_file(role, "t2-matched-rtt-preopen-vm", self.preopen,
                            PREOPEN_BINARY_SHA)
        self.stage_file(role, self.service(role), rendered, digest(rendered))
        self.event("staged", role=role, init_sha=digest(rendered))

    def capture_baseline(self, label: str) -> dict:
        self.monitor_ready() if label != "before" else None
        output = self.out / f"readback-{label}"
        output.mkdir(mode=0o700)
        result = self.harness.baseline(self.key, self.known_hosts, output)
        (self.out / f"{label}.json").write_text(json.dumps(result, sort_keys=True))
        if label == "before":
            self.indices = {"root": {"five": result["root"]["br"],
                                     "six": result["root"]["br"]},
                            "relay": {"five": result["relay"]["five"],
                                      "six": result["relay"]["six"]}}
            self.peer6, self.peer5 = result["root"]["peer6"], result["root"]["peer5"]
            self.bssid6, self.bssid5 = result["relay"]["bssid6"], result["relay"]["bssid5"]
        return result

    def arm_role(self, role: str) -> None:
        index = self.indices[role]
        args = (self.boots[role], self.trial, index["five"], index["six"],
                self.arm, str(self.interval), str(self.epochs))
        self.guard_call(role, "preflight", *args)
        self.armed.add(role)  # Partial arm failures retain exact cleanup intent.
        self.arm_request_host_ns[role] = time.monotonic_ns()
        receipt = self.guard_call(role, "arm", *args)
        fields = receipt_fields(receipt.replace(" ", "\n"))
        deadline = fields.get("deadline", "")
        if fields.get("matched_service") != "armed" or not deadline.isdigit():
            raise TrialError("arm_receipt")
        self.event("armed", role=role, deadline_s=int(deadline))
        self.capture_guard(role, "armed", terminal=False)

    def grouped_arm_pair(self) -> None:
        """Source-only: join both arm outcomes before allowing any root launch."""
        failures: list[str] = []
        with ThreadPoolExecutor(max_workers=2, thread_name_prefix="matched-arm") as pool:
            futures = {role: pool.submit(self.arm_role, role) for role in ("root", "relay")}
            for role, future in futures.items():
                try:
                    future.result()
                except BaseException as exc:
                    failures.append(f"{role}:{type(exc).__name__}:{exc}")
        if failures:
            self.event("grouped_arm_failed_consumed", failures=failures)
            raise TrialError("grouped_arm_failed_no_root_launch")

    def grouped_known_stop(self, reason: str) -> None:
        """Abort a known missed coverage/health gate under each guard lock."""
        with self.grouped_abort_lock:
            if self.grouped_abort_sent:
                return
            self.grouped_abort_sent = True
        self.event("grouped_known_abort", reason=reason)
        self.cleanup_deadline = time.monotonic() + 20
        with ThreadPoolExecutor(max_workers=2, thread_name_prefix="matched-stop") as pool:
            futures = {
                role: pool.submit(self.guard_call, role, "stop", cleanup=True)
                for role in ("root", "relay")
            }
            failures = []
            for role, future in futures.items():
                try:
                    future.result()
                except BaseException as exc:
                    failures.append(f"{role}:{type(exc).__name__}:{exc}")
        if failures:
            raise TrialError("grouped_known_stop_unverified:" + ",".join(failures))

    def grouped_abort_monitor(self, done: threading.Event) -> None:
        """Latch a health failure during blocking SSH, including commit."""
        while not done.wait(0.2):
            if all(monitor.ready() for monitor in self.monitors):
                continue
            try:
                self.grouped_known_stop("management_monitor_bad_during_grouped_ssh")
            except BaseException as exc:
                self.grouped_abort_error = f"{type(exc).__name__}:{exc}"
            return

    def grouped_transact_pair(self) -> dict[str, str]:
        """Source-only grouped active window; terminal archive is a later gate."""
        if set(self.arm_request_host_ns) != {"root"} or set(self.armed) != {"root"}:
            raise TrialError("preopen_root_arm_missing_or_relay_early")
        self.monitor_ready()
        self.grouped_started = True  # No second host mutator on lost reply.
        abort_done = threading.Event()
        abort_worker = threading.Thread(target=self.grouped_abort_monitor,
                                        args=(abort_done,), name="matched-grouped-abort",
                                        daemon=True)
        abort_worker.start()
        commands = {
            "root": shlex.join([self.stage("root") + "/t2-matched-rtt-lockfd",
                                   "exec", self.trial, "transact"]),
            "relay": shlex.join([self.stage("relay") + "/guard.sh",
                                    "transact", "relay", self.trial]),
        }
        outputs: dict[str, str] = {}
        try:
            with ThreadPoolExecutor(max_workers=2, thread_name_prefix="matched-transact") as pool:
                futures = {"root": pool.submit(
                    self.call, "root", "transact", commands["root"], timeout=85)}
                try:
                    # The root child must own and verify its raw sockets before
                    # relay RX starts. A lost readback consumes this trial.
                    socket_raw = self.preopen_receipt("socket.ready")
                    owner_raw = self.preopen_receipt("child.rtt.owner")
                    expected_socket = (owner_raw.rstrip(b"\n") + b" " +
                                       self.indices["root"]["six"].encode() + b"\n")
                    if (not owner_raw.endswith(b"\n") or
                            socket_raw != expected_socket):
                        raise TrialError("preopen_socket_owner_mismatch")
                    child_pid, child_start = owner_line(owner_raw,
                                                        self.boots["root"], self.trial)
                    state, observed_start = proc_state(
                        self.proc_receipt("root", "preopen", child_pid, child_start),
                        child_pid)
                    if state not in ("R", "S") or observed_start != child_start:
                        raise TrialError("preopen_child_not_live")
                    self.event("preopen_socket_owned", pid=child_pid,
                               start=child_start)
                    self.arm_role("relay")
                    futures["relay"] = pool.submit(
                        self.call, "relay", "transact", commands["relay"],
                        timeout=85)
                    prepared = self.guard_call("root", "prepare")
                    prepare_seen_host_ns = time.monotonic_ns()
                    parts = prepared.split()
                    if len(parts) != 4 or parts[:3] != ["prepared", self.boots["root"], self.trial] or \
                       not parts[3].isdigit():
                        raise TrialError("grouped_prepare_receipt")
                    # Root has not committed launch.target. The checked prepare
                    # expires on root after six seconds; even a late commit cannot
                    # launch. Relay RX starts strictly after this host's arm request.
                    overlap_margin = grouped_relay_overlap_margin_ns(
                        self.arm_request_host_ns["relay"], prepare_seen_host_ns)
                    if overlap_margin < 0:
                        self.grouped_known_stop("receiver_load_overlap_unproven_before_commit")
                        raise TrialError("grouped_receiver_load_overlap_unproven")
                    self.event("grouped_overlap_bound", relay_arm_request_ns=self.arm_request_host_ns["relay"],
                               prepare_seen_ns=prepare_seen_host_ns,
                               minimum_margin_ns=overlap_margin)
                    try:
                        self.monitor_ready()
                    except TrialError:
                        self.grouped_known_stop("management_monitor_bad_before_commit")
                        raise
                    commit_command = shlex.join(
                        [self.stage("root") + "/t2-matched-rtt-lockfd",
                         "exec", self.trial, "commit"])
                    # The six-second prepare lease ends at the root's locked
                    # approval gate. The response also waits for launch target,
                    # RTT/TX ready receipts, and SSH transport. Give that later
                    # phase a separate bound; never replay an unknown result.
                    try:
                        committed = self.call(
                            "root", "grouped-commit", commit_command,
                            timeout=GROUPED_COMMIT_RESPONSE_SECONDS)
                    except BaseException:
                        try:
                            self.grouped_known_stop("commit_reply_unknown")
                        except BaseException as stop_exc:
                            self.event("grouped_commit_unknown_stop_unverified",
                                       error=f"{type(stop_exc).__name__}:{stop_exc}")
                        raise
                    parts = committed.split()
                    if len(parts) != 4 or parts[:3] != ["committed", self.boots["root"], self.trial] or \
                       not parts[3].isdigit():
                        raise TrialError("grouped_commit_receipt")
                    self.target_root_mono_ns = int(parts[3])
                    root_clock_command = shlex.join(
                        [self.stage("root") + "/t2-matched-service-icmp-rtt", "clock"])
                    clock_request_host_ns = time.monotonic_ns()
                    root_clock = self.call("root", "postcommit-root-clock",
                                           root_clock_command)
                    clock_reply_host_ns = time.monotonic_ns()
                    if not root_clock.isdigit():
                        raise TrialError("postcommit_clock_shape")
                    remaining_ns = self.target_root_mono_ns - int(root_clock)
                    actual_margin = (self.arm_request_host_ns["relay"] +
                                     GROUPED_RX_WINDOW_NS - clock_reply_host_ns -
                                     remaining_ns - 10_000_000_000 -
                                     GROUPED_OVERLAP_SAFETY_NS)
                    self.event("postcommit_receiver_bound",
                               clock_request_ns=clock_request_host_ns,
                               clock_reply_ns=clock_reply_host_ns,
                               target_remaining_ns=remaining_ns,
                               lower_bound_margin_ns=actual_margin)
                    if remaining_ns < 0 or actual_margin < 0:
                        self.grouped_known_stop("postcommit_receiver_overlap_unproven")
                        raise TrialError("postcommit_receiver_overlap_unproven")
                    while not all(f.done() for f in futures.values()):
                        try:
                            self.monitor_ready()
                        except TrialError:
                            self.grouped_known_stop("management_monitor_bad_during_load")
                            raise
                        time.sleep(0.2)
                    for role, future in futures.items():
                        outputs[role] = future.result()
                except BaseException:
                    # Both device transactions may still run after a lost caller;
                    # the device watcher remains the sole autonomous traffic stop.
                    # Joining does not replay either transaction or mutate state.
                    for future in futures.values():
                        try:
                            future.result()
                        except BaseException:
                            pass
                    raise
        finally:
            abort_done.set()
            abort_worker.join(timeout=25)
            if abort_worker.is_alive():
                raise TrialError("grouped_abort_worker_unsettled")
        if self.grouped_abort_error or self.grouped_abort_sent:
            raise TrialError("grouped_health_abort_or_stop_unverified:" + self.grouped_abort_error)
        for role, raw in outputs.items():
            parts = raw.split()
            expected_target = str(self.target_root_mono_ns) if role == "root" else "-"
            if len(parts) != 7 or parts[:4] != ["transact_disarmed", self.boots[role], self.trial, role] or \
               not parts[4].isdigit() or not parts[5].isdigit() or parts[6] != expected_target:
                raise TrialError("grouped_terminal_stdout_unverified")
        return outputs

    def checked_state_file(self, role: str, name: str, tag: str,
                           *, cleanup: bool = False) -> bytes:
        if not re.fullmatch(r"[a-z0-9.\-]+", name):
            raise TrialError("state_file_name")
        path = self.state(role) + "/" + name
        command = ("set -eu; file=" + shlex.quote(path) + "; "
                   "test -f \"$file\" && test ! -L \"$file\"; "
                   "test \"$(stat -c '%u:%a:%h' \"$file\")\" = 0:600:1; "
                   "cat \"$file\"")
        label = f"{tag}-{name}"
        self.call(role, label, command, cleanup=cleanup)
        return (self.out / f"{role}-{label}.stdout").read_bytes()

    def proc_receipt(self, role: str, tag: str, pid: int, start: int,
                     *, cleanup: bool = False) -> str:
        if pid <= 0:
            raise TrialError("proc_pid")
        command = (f"set -eu; if test -e /proc/{pid}; then "
                   f"cat /proc/{pid}/stat; else printf 'absent\\n'; fi")
        label = f"{tag}-proc-{pid}-{start}"
        self.call(role, label, command, cleanup=cleanup)
        return (self.out / f"{role}-{label}.stdout").read_text()

    def capture_guard(self, role: str, tag: str, *, terminal: bool) -> None:
        cleanup = terminal
        state = self.state(role)
        names = self.call(role, f"{tag}-ledger-names",
                          "set -eu; state=" + shlex.quote(state) + "; "
                          "for file in \"$state\"/watch.gen.*; do "
                          "test -e \"$file\" || test -L \"$file\" || continue; "
                          "basename \"$file\"; done", cleanup=cleanup).splitlines()
        if len(names) > 1024 or len(set(names)) != len(names):
            raise TrialError("watcher_ledger_count")
        entries = {name: self.checked_state_file(role, name, tag, cleanup=cleanup)
                   for name in names}
        history = ledger_lines(entries, self.boots[role], self.trial)
        previous = self.ledger_previous.get(role, ())
        if history[:len(previous)] != previous:
            raise TrialError("watcher_ledger_rewrite")
        self.ledger_previous[role] = history
        initial = self.checked_state_file(role, "watch.initial", tag, cleanup=cleanup)
        ready = self.checked_state_file(role, "watch.ready", tag, cleanup=cleanup)
        if initial != history[0] or ready != history[-1]:
            raise TrialError("watcher_ready_not_highest")
        owners = [owner_line(raw, self.boots[role], self.trial) for raw in history]
        service_json = self.call(role, f"{tag}-ubus",
                                 "ubus -S call service list " +
                                 shlex.quote(json.dumps({"name": self.service(role)},
                                                       separators=(",", ":"))),
                                 cleanup=cleanup)
        try:
            listing = json.loads(service_json)
        except json.JSONDecodeError as exc:
            raise TrialError("service_json") from exc
        if terminal:
            if listing != {}:
                raise TrialError("service_still_registered")
            expected = ("0", "rtt") if role == "root" else (("6",) if self.arm == "A" else
                        ("5",) if self.arm == "B" else ("6", "5"))
            namespace = self.call(role, f"{tag}-child-namespace",
                                  "set -eu; state=" + shlex.quote(state) + "; "
                                  "for file in \"$state\"/launch.*.intent \"$state\"/child.*.owner; do "
                                  "test -e \"$file\" || test -L \"$file\" || continue; "
                                  "basename \"$file\"; done", cleanup=True).splitlines()
            if set(namespace) != ({f"launch.{band}.intent" for band in expected} |
                                  {f"child.{band}.owner" for band in expected}):
                raise TrialError("terminal_child_namespace")
            for band in expected:
                raw = self.checked_state_file(role, f"child.{band}.owner", tag,
                                              cleanup=True)
                owners.append(owner_line(raw, self.boots[role], self.trial))
                exit_status = self.checked_state_file(role, f"exit.{band}.status", tag,
                                                      cleanup=True)
                if not re.fullmatch(rb"[0-9]+\n", exit_status):
                    raise TrialError("child_exit_status_shape")
            for name in ("watch.pre-stop", "watch.post-stop"):
                raw = self.checked_state_file(role, name, tag, cleanup=True)
                owner_line(raw, self.boots[role], self.trial)
                if raw != ready:
                    raise TrialError("stop_watcher_mismatch")
            remove_intent = self.checked_state_file(role, "active.remove.intent", tag,
                                                    cleanup=True)
            remove_owner = self.checked_state_file(role, "active.remove.owner", tag,
                                                   cleanup=True)
            remove_done = self.checked_state_file(role, "active.remove.done", tag,
                                                  cleanup=True)
            remove_pair = owner_line(remove_owner, self.boots[role], self.trial)
            if (remove_intent != f"{self.boots[role]} {self.trial}\n".encode() or
                    remove_done != remove_owner):
                raise TrialError("active_remove_receipt")
            owners.append(remove_pair)
            markers = self.call(role, f"{tag}-markers", "set -eu; state=" +
                                shlex.quote(state) + "; for name in active quarantine "
                                "stopped disarmed watch.freeze; do if test -L \"$state/$name\"; "
                                "then printf '%s=symlink\\n' \"$name\"; elif test -e \"$state/$name\"; "
                                "then printf '%s=present\\n' \"$name\"; else "
                                "printf '%s=absent\\n' \"$name\"; fi; done",
                                cleanup=True)
            if receipt_fields(markers) != {"active": "absent", "quarantine": "absent",
                                           "stopped": "present", "disarmed": "present",
                                           "watch.freeze": "present"}:
                raise TrialError("terminal_markers")
            for pid, start in owners:
                if not proc_exact_exit(self.proc_receipt(role, tag, pid, start, cleanup=True),
                                       pid, start):
                    raise TrialError("terminal_process_live")
        else:
            instance = listing.get(self.service(role), {}).get("instances", {}).get("instance1", {})
            pid, start = owners[-1]
            expected_cmd = ([self.stage(role) + "/t2-matched-rtt-lockfd", "exec",
                             self.trial, "watch"] if role == "root" else
                            ["/bin/sh", self.stage(role) + "/guard.sh", "watch",
                             role, self.trial])
            if (set(listing) != {self.service(role)} or instance.get("running") is not True or
                    instance.get("pid") != pid or instance.get("command") != expected_cmd):
                raise TrialError("watcher_procd_identity")
            state, observed_start = proc_state(
                self.proc_receipt(role, tag, pid, start), pid)
            if observed_start != start or state not in ("R", "S", "D", "I"):
                raise TrialError("watcher_not_alive")
            for prior_pid, prior_start in owners[:-1]:
                if not proc_exact_exit(self.proc_receipt(role, tag, prior_pid, prior_start),
                                       prior_pid, prior_start):
                    raise TrialError("prior_watcher_live")
        self.event("guard_snapshot", role=role, tag=tag, generations=len(history),
                   terminal=terminal)

    def fetch_state_file(self, role: str, name: str) -> bytes:
        if not re.fullmatch(r"[a-z0-9.\-]+", name):
            raise TrialError("fetch_name")
        if self.cleanup_deadline is None or time.monotonic() + 1 >= self.cleanup_deadline:
            raise TrialError("cleanup_deadline")
        bounded = min(25, max(1, int(self.cleanup_deadline - time.monotonic())))
        remote = self.state(role) + "/" + name
        stdout, stderr, rc = bounded_ssh_group(
            self.argv(role, "cat " + shlex.quote(remote)), None,
            bounded, MAX_CAPTURE)
        if rc:
            raise TrialError(f"fetch_failed:{role}:{name}")
        (self.out / f"{role}-{name}").write_bytes(stdout)
        return stdout

    def wait_window(self) -> None:
        until = time.monotonic() + 48
        while time.monotonic() < until:
            self.monitor_ready()
            time.sleep(1)
        self.monitor_ready()

    def retire_stage(self, role: str, *, require_disarmed: bool) -> None:
        stage = self.stage(role)
        state = self.state(role)
        service = self.service(role)
        filenames = [".bootstrap", ".owner", "guard.sh", "t2-matched-service-udp",
                     service]
        if role == "root":
            filenames.extend(("t2-matched-service-icmp-rtt", "t2-matched-rtt-lockfd",
                              "t2-matched-rtt-target-publish", "t2-matched-rtt-preopen-vm"))
        deletion = " ".join('"$stage/' + name + '"' for name in filenames)
        check = (f"set -eu; stage={shlex.quote(stage)}; state={shlex.quote(state)}; "
                 f"test \"$(cat /proc/sys/kernel/random/boot_id)\" = {self.boots[role]}; "
                 "test -d \"$stage\" && test ! -L \"$stage\"; "
                 "test \"$(stat -c '%u:%a' \"$stage\")\" = 0:700; "
                 f"test \"$(cat \"$stage/.owner\")\" = {self.trial}; "
                 f"test \"$(ubus -S call service list '{{\"name\":\"{service}\"}}')\" = '{{}}'; ")
        if require_disarmed:
            check += ("test -f \"$state/disarmed\" && test -f \"$state/stopped\" && "
                      "test ! -e \"$state/quarantine\"; ")
        else:
            check += "test ! -e \"$state\" && test ! -L \"$state\"; "
        check += (f"for file in {deletion}; do test -f \"$file\" && test ! -L \"$file\"; done; "
                  f"rm -f {deletion}; rmdir \"$stage\"; "
                  "test ! -e \"$stage\" && test ! -L \"$stage\"; "
                  "printf 'stage=retired\\n'")
        receipt = self.call(role, "stage-retire", check, timeout=20, cleanup=True)
        if receipt != "stage=retired":
            raise TrialError("stage_retire_receipt")
        self.event("stage_retired", role=role)

    def cleanup(self) -> list[str]:
        errors: list[str] = []
        self.cleanup_deadline = time.monotonic() + 120
        for role in ("root", "relay"):
            if role not in self.armed:
                continue
            if self.grouped_started:
                # A grouped transaction can outlive its SSH caller. Unknown
                # reply means read-only quarantine, never a competing stop.
                errors.append(f"{role}:grouped_terminal_requires_independent_audit")
                continue
            try:
                self.guard_call(role, "stop", cleanup=True)
                self.guard_call(role, "verify", cleanup=True)
                self.guard_call(role, "disarm", cleanup=True)
                self.capture_guard(role, "terminal", terminal=True)
                bands = ("rtt", "0") if role == "root" else \
                        (("6",) if self.arm == "A" else
                         ("5",) if self.arm == "B" else ("6", "5"))
                for band in bands:
                    for suffix in ("csv", "err"):
                        self.fetch_state_file(role, f"flow.{band}.{suffix}")
                    self.fetch_state_file(role, f"child.{band}.owner")
                    self.fetch_state_file(role, f"exit.{band}.status")
                for name in ("watch.ready", "watch.initial", "watch.pre-stop",
                             "watch.post-stop", "watch.freeze", "stopped", "disarmed",
                             "active.remove.intent", "active.remove.owner",
                             "active.remove.done"):
                    self.fetch_state_file(role, name)
                self.retire_stage(role, require_disarmed=True)
                self.event("disarmed_and_archived", role=role)
            except Exception as exc:
                errors.append(f"{role}:{type(exc).__name__}:{exc}")
                self.event("cleanup_unresolved", role=role, error=str(exc))
        for role in ("root", "relay"):
            if role in self.staged and role not in self.armed:
                try:
                    self.retire_stage(role, require_disarmed=False)
                except Exception as exc:
                    errors.append(f"{role}:partial_stage:{type(exc).__name__}:{exc}")
        return errors

    def parse_udp(self) -> dict[str, object]:
        if (self.out / "root-exit.0.status").read_text().strip() != "0":
            raise TrialError("tx_process_exit_nonzero_or_unknown")
        tx_lines = (self.out / "root-flow.0.csv").read_text().splitlines()
        ready = (f"# ready=1 role=tx arm={self.arm} path=0 epochs={self.epochs} "
                 f"ifindex={self.indices['root']['six']}")
        if not tx_lines or tx_lines[0] != ready:
            raise TrialError("tx_ready_mismatch")
        sent: dict[tuple[int, int], int] = {}
        skipped: set[int] = set()
        prior_stamp = -1
        minimum_gap = self.interval - (self.interval + 19) // 20
        for line in tx_lines:
            if line.startswith("# "):
                continue
            cols = line.split(",")
            if len(cols) == 5 and cols[0] == "skip" and cols[1] == self.arm:
                epoch, band = map(int, cols[2:4])
                if epoch in skipped or not 0 <= epoch < self.epochs or \
                   band != (6 if self.arm == "A" else 5 if self.arm == "B" else
                            6 if epoch % 2 == 0 else 5) or \
                   cols[4] not in {"late", "gap", "send_busy"}:
                    raise TrialError("skip_epoch_invalid")
                skipped.add(epoch)
                continue
            if len(cols) != 6 or cols[0] != "tx" or cols[1] != self.arm:
                raise TrialError("tx_row_invalid_or_skipped")
            epoch, band, stamp, size = map(int, cols[2:])
            if not 0 <= epoch < self.epochs or size != 1200 or stamp <= 0 or \
               band != (6 if self.arm == "A" else 5 if self.arm == "B" else
                        6 if epoch % 2 == 0 else 5):
                raise TrialError("tx_epoch_or_path_invalid")
            planned = self.target_root_mono_ns + epoch * self.interval
            if stamp < planned or stamp - planned > 5_000_000 or \
               (prior_stamp >= 0 and stamp - prior_stamp < minimum_gap):
                raise TrialError("tx_timing_or_gap")
            prior_stamp = stamp
            key = (epoch, band)
            if key in sent:
                raise TrialError("tx_duplicate")
            sent[key] = stamp
        if len(sent) + len(skipped) != self.epochs or \
           any(epoch in skipped for epoch, _ in sent):
            raise TrialError("tx_epoch_coverage")
        tx_summary = self.parse_summary("root-flow.0.err", "matched_udp_summary")
        tx5 = sum(band == 5 for _, band in sent)
        tx6 = len(sent) - tx5
        if any(tx_summary.get(key) != value for key, value in {
            "role": "tx", "arm": self.arm, "path": "0",
            "epochs": str(self.epochs), "interval_ns": str(self.interval),
            "target_ns": str(self.target_root_mono_ns),
            "sent5": str(tx5), "sent6": str(tx6),
            "bytes": str(len(sent) * 1200), "skipped": str(len(skipped)),
            "duplicates": "0", "rejected": "0", "exit": "0",
        }.items()):
            raise TrialError("tx_summary_mismatch")
        if len(sent) * 100 < self.epochs * 95:
            raise TrialError("pilot_stop_sender_fidelity")
        received: set[tuple[int, int]] = set()
        for band in ((6,) if self.arm == "A" else (5,) if self.arm == "B" else (6, 5)):
            if (self.out / f"relay-exit.{band}.status").read_text().strip() != "0":
                raise TrialError("rx_process_exit_nonzero_or_unknown")
            received_band = 0
            rx_lines = (self.out / f"relay-flow.{band}.csv").read_text().splitlines()
            ready = (f"# ready=1 role=rx arm={self.arm} path={band} "
                     f"epochs={self.epochs} ifindex="
                     f"{self.indices['relay']['six' if band == 6 else 'five']}")
            if not rx_lines or rx_lines[0] != ready:
                raise TrialError("rx_ready_mismatch")
            for line in rx_lines:
                if line.startswith("# "):
                    continue
                cols = line.split(",")
                if len(cols) != 7 or cols[0] != "rx" or cols[1] != self.arm:
                    raise TrialError("rx_row_invalid")
                epoch, path, observed, ifindex, sent_ns = map(int, cols[2:])
                key = (epoch, path)
                if path != band or key not in sent or key in received or \
                   observed <= 0 or sent_ns != sent[key] or \
                   ifindex != int(self.indices["relay"]["six" if band == 6 else "five"]):
                    raise TrialError("rx_unmatched_or_duplicate")
                received.add(key)
                received_band += 1
            rx_summary = self.parse_summary(f"relay-flow.{band}.err",
                                            "matched_udp_summary")
            if any(rx_summary.get(key) != value for key, value in {
                "role": "rx", "arm": self.arm, "path": str(band),
                "epochs": str(self.epochs), "accepted": str(received_band),
                "bytes": str(received_band * 1200), "duplicates": "0",
                "rejected": "0", "exit": "0",
            }.items()):
                raise TrialError("rx_summary_mismatch")
        if len(received) * 100 < len(sent) * 95:
            raise TrialError("pilot_stop_receiver_loss_over_5_percent")
        return {"sent": len(sent), "skipped": len(skipped),
                "received": len(received), "delivery_percent": 100 * len(received) / len(sent),
                "comparison_delivery_eligible": len(received) * 1000 >= len(sent) * 995}

    def parse_summary(self, filename: str, label: str) -> dict[str, str]:
        lines = (self.out / filename).read_text().splitlines()
        if len(lines) != 1 or not lines[0].startswith(label + " "):
            raise TrialError("summary_shape:" + filename)
        return receipt_fields(lines[0].removeprefix(label + " ").replace(" ", "\n"))

    def parse_rtt(self) -> dict[str, object]:
        status_raw = (self.out / "root-exit.rtt.status").read_text().strip()
        if not status_raw.isdigit():
            raise TrialError("rtt_process_exit_unknown")
        process_exit = int(status_raw)
        text = (self.out / "root-flow.rtt.csv").read_text()
        try:
            analyzed = self.rtt_analyzer.summarize(text, process_exit=process_exit)
        except ValueError as exc:
            raise TrialError(f"rtt_analyzer:{exc}") from exc
        if not analyzed["complete"] or process_exit != 0 or \
           analyzed["arm"] != self.arm or \
           analyzed["ifindex"] != int(self.indices["root"]["six"]) or \
           analyzed["load_start_mono_ns"] != self.target_root_mono_ns:
            raise TrialError("rtt_arm_target_or_process_mismatch")
        summary = self.parse_summary("root-flow.rtt.err", "icmp_rtt_summary")
        phases = analyzed["phases"]
        replies = sum(phases[phase]["replies"] for phase in ("idle", "load", "post"))
        if any(summary.get(key) != value for key, value in {
            "arm": self.arm, "scheduled": "600", "sent": "600",
            "missed_epoch": "0", "invalid": "0", "exit": "0",
            "load_start_mono_ns": str(self.target_root_mono_ns),
            "replies": str(replies), "lost": str(600 - replies),
        }.items()):
            raise TrialError("rtt_summary_invalid")
        # Analyzer owns row/schedule/pacing identity. The host adds this exact
        # bound from the C sender's admission contract before a pilot arm may
        # count as complete.
        for line in text.splitlines()[2:]:
            cols = line.split(",")
            planned, sent = int(cols[3]), int(cols[4])
            if sent < planned or sent - planned > 25_000_000:
                raise TrialError("rtt_lateness_bound")
        return {"p95_ns": {phase: phases[phase]["p95_ns"] for phase in phases},
                "missing": {phase: phases[phase]["loss"] for phase in phases},
                "comparison_echo_eligible": all(
                    phases[phase]["eligible_199_of_200"]
                    for phase in ("idle", "load", "post"))}

    def run(self) -> int:
        result = 2
        outcome = "inconclusive"
        errors: list[str] = []
        try:
            before = self.capture_baseline("before")
            for role in ("root", "relay"):
                self.boots[role] = before[role]["boot"]
                if not BOOT.fullmatch(self.boots[role]):
                    raise TrialError("boot_shape")
            direct = self.call("39", "before", "set -eu; cat /proc/sys/kernel/random/boot_id; ip -4 route show default; ip -o link show dev eth5")
            self.boots["39"] = direct.splitlines()[0]
            if not BOOT.fullmatch(self.boots["39"]):
                raise TrialError("relay39_boot_shape")
            eth5_lines = [line for line in direct.splitlines() if " eth5:" in line]
            if len(eth5_lines) != 1:
                raise TrialError("relay39_eth5_shape")
            self.eth5_39 = eth5_lines[0]
            self.boots["wired51"] = self.boots["relay"]
            self.routes = {
                "root": {"default via 192.168.24.1 dev eth0 proto static src 192.168.24.250"},
                "39": {line.strip() for line in direct.splitlines() if line.startswith("default ")},
                "wired51": {
                    "default via 10.98.99.1 dev wmbhsta0 metric 100",
                    "default via 10.99.99.1 dev wmbhsta1 metric 300",
                    "default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500",
                },
            }
            if self.routes["39"] != {"default via 10.98.98.1 dev wmbhsta0 metric 100"}:
                raise TrialError("relay39_default_changed")
            self.start_monitors()
            self.monitor_ready()
            for role in ("root", "relay"):
                self.stage_role(role)
            self.monitor_ready()
            self.arm_role("root")
            self.capture_guard("root", "preopen-armed", terminal=False)
            self.grouped_transact_pair()
            self.event("grouped_transactions_done",
                       target_root_mono_ns=self.target_root_mono_ns)
        except Exception as exc:
            errors.append(f"trial:{type(exc).__name__}:{exc}")
            self.event("trial_inconclusive", error=str(exc))
        finally:
            errors.extend(self.cleanup())
            final_monitors_ok = False
            try:
                self.monitor_ready()
                final_monitors_ok = True
                after = self.capture_baseline("after")
                before = json.loads((self.out / "before.json").read_text())
                if after != before:
                    errors.append("identity_changed")
                direct_after = self.call("39", "after", "set -eu; cat /proc/sys/kernel/random/boot_id; ip -4 route show default; ip -o link show dev eth5", cleanup=True)
                if direct_after != direct:
                    errors.append("relay39_identity_changed")
            except Exception as exc:
                errors.append(f"postflight:{type(exc).__name__}:{exc}")
            for monitor in self.monitors:
                monitor.stop_event.set()
            for monitor in self.monitors:
                if monitor.ident is not None:
                    monitor.join(timeout=10)
                if monitor.is_alive() or monitor.alarm or not final_monitors_ok:
                    errors.append(f"monitor_terminal:{monitor.host}")
            self.events.close()
        if not errors:
            try:
                evidence = {"udp": self.parse_udp(), "rtt": self.parse_rtt()}
                evidence["comparison_eligible_observation_only"] = (
                    evidence["udp"]["comparison_delivery_eligible"] and
                    evidence["rtt"]["comparison_echo_eligible"])
                (self.out / "arm-result.json").write_text(json.dumps(evidence, sort_keys=True))
                result = 0
                outcome = "pilot_arm_feasibility_complete_no_comparison_claim"
            except Exception as exc:
                errors.append(f"evidence:{type(exc).__name__}:{exc}")
        (self.out / "result.json").write_text(json.dumps({"exit": result,
                                                          "outcome": outcome,
                                                          "errors": errors}, sort_keys=True))
        return result


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arm", required=True, choices="ABC")
    parser.add_argument("--rate-mbps", type=int, required=True, choices=RATES)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--key", type=Path, required=True)
    parser.add_argument("--known-hosts", type=Path, required=True)
    parser.add_argument("--known-hosts-sha", required=True)
    parser.add_argument("--known-hosts39", type=Path, required=True)
    parser.add_argument("--ssh-harness", type=Path, required=True)
    parser.add_argument("--rtt-analyzer", type=Path, required=True)
    parser.add_argument("--udp-binary", type=Path, required=True)
    parser.add_argument("--rtt-binary", type=Path, required=True)
    parser.add_argument("--lockfd-binary", type=Path, required=True)
    parser.add_argument("--publisher-binary", type=Path, required=True)
    parser.add_argument("--preopen-binary", type=Path, required=True)
    parser.add_argument("--guard", type=Path, required=True)
    parser.add_argument("--root-init", type=Path, required=True)
    parser.add_argument("--relay-init", type=Path, required=True)
    args = parser.parse_args()
    if not LIVE_ADMISSION or not GROUPED_LIVE_ADMISSION:
        parser.error("source-only grouped pilot: live admission is disabled")
    if args.arm != "A" or args.rate_mbps != 5:
        parser.error("first reviewed feasibility arm is A at 5 Mb/s only")
    if not args.key.is_file() or not SHA.fullmatch(args.known_hosts_sha):
        parser.error("key or known-host pin missing")
    return Run(args).run()


if __name__ == "__main__":
    raise SystemExit(main())
