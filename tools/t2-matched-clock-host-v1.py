#!/usr/bin/env python3
"""One-shot no-traffic T2 clock ABI transaction. Source-only: live admission off."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import signal
import stat
import subprocess
import time
import secrets
import threading
import math

LIVE_ADMISSION = False
# A reviewed activation must replace both values for exactly one attempt.
RUN_TOKEN = "a7a5f99f61fa6729b084f9fc9c192208"
CLAIM_ROOT = Path("/Users/kimo/.local/state/wmesh-clock-attempts")
WORKSPACE = Path("/Users/kimo/wantasticmesh")
EXPECTED_PATHS = {
    "key": Path("/Users/kimo/.ssh/wantastic_t2_lab_rsa"),
    "known_hosts": WORKSPACE / "docs/validation/evidence/t2-matched-inert-preflight-verify5-2026-12-05/known_hosts.pinned",
    "known_hosts39": WORKSPACE / "docs/validation/evidence/t2-relay39-readonly-auth-2026-12-05/known_hosts.pinned",
    "leaf": WORKSPACE / "docs/validation/evidence/t2-matched-clock-leaf-vm-run47577444744/clock-leaf",
    "udp": WORKSPACE / "docs/validation/evidence/t2-matched-udp-clock-arm-run47574439106/t2-matched-udp-clock-arm/t2-matched-service-udp-clock",
    "rtt": WORKSPACE / "docs/validation/evidence/t2-matched-service-static-arm64-2026-12-05/binaries/t2-matched-service-icmp-rtt",
    "guardian": Path("/tmp/wmesh-clock-transact-host-20261206/tools/t2-matched-clock-guardian-target.sh"),
    "init_template": Path("/tmp/wmesh-clock-transact-host-20261206/tools/t2-matched-clock-guardian-target.init"),
}
LEAF_SHA = "156d1f5b86b344b7295babf0e0bcb386434911b70acf414d2df367df7e89d946"
UDP_SHA = "adfa144d027adeac886eeac2d877bf39a0133db883cb13c3983676dd30505e84"
RTT_SHA = "f10863d0e3d9abd24e4124c3fc59328aec795627d0c582f6294a562b624c8f3b"
GUARD_SHA = "6d1d48b4ced1fc19696360241bb8c98bccd686f797df2937741a103949053c71"
INIT_SHA = "ac855c93fbc77635eab6daef57aee3e1236bcbe236343efd8c7a70882cd5b740"
KNOWN_SHA = "86f49f1e26e9984368ed0963a710b9745e17768c508dbf78b5e48954a287bdf6"
KNOWN39_SHA = "8b63e5b219ab35332a9fd168fb54de2e78ff42e8bf2863d77faf467d15184f7c"
BOOT = re.compile(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}\Z")
HEX32 = re.compile(r"[0-9a-f]{32}\Z")
UINT = re.compile(r"[0-9]+\Z")
SHA = re.compile(r"[0-9a-f]{64}\Z")
ROOT_DEFAULT = "default via 192.168.24.1 dev eth0 proto static src 192.168.24.250"
RELAY_DEFAULTS = (
    "default via 10.98.99.1 dev wmbhsta0 metric 100",
    "default via 10.99.99.1 dev wmbhsta1 metric 300",
    "default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500",
)
STAGE_SECONDS = 45
SSH_SECONDS = 15
OUTPUT_CAP = 65536
MAX_EVIDENCE_FILE = 4096
RELAY_CLOCK_TMP_ADMIT_KIB = 65_536
RELAY_CLOCK_TMP_ABORT_KIB = 49_152
LOG_CONFIG_SHA = "8ec753d4007cc475b82c50a75ddfa26458129482ff80d84971ae8bc14b0bd01b"
CRON_CONFIG_SHA = "b2fcb34b9916a07528cd8e0d7c6ac201b346fb712b3b958562c749f019eb6a38"
CRON_LINE = "0 * * * * /usr/sbin/logrotate /etc/logrotate.conf"
CROND_CMD = "/usr/sbin/crond -f -c /etc/crontabs -l 5"
LOG_MAX_GROWTH_BPS = 32_768

class ClockError(RuntimeError):
    pass

class SignalAbort(BaseException):
    pass

def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()

def pinned(path: Path, expected: str, limit: int = 1_048_576) -> bytes:
    if not SHA.fullmatch(expected) or path.is_symlink() or not path.is_file():
        raise ClockError(f"unfrozen_or_missing:{path.name}")
    if path.stat().st_size > limit:
        raise ClockError(f"oversize:{path.name}")
    raw = path.read_bytes()
    if digest(raw) != expected:
        raise ClockError(f"pin_mismatch:{path.name}")
    return raw

def exact_input_paths(args: argparse.Namespace, preflight_only: bool = False) -> None:
    for name, expected in EXPECTED_PATHS.items():
        actual = getattr(args, name)
        if not actual.is_absolute() or actual.is_symlink() or actual.resolve(strict=True) != expected.resolve(strict=True):
            raise ClockError("unexpected_input_path:" + name)
    evidence = WORKSPACE / "docs/validation/evidence"
    if preflight_only:
        if args.run_token != "preflight-only" or args.out.parent != evidence or not re.fullmatch(
            r"t2-clock-preflight-[0-9a-f]{32}", args.out.name):
            raise ClockError("unexpected_preflight_evidence_path")
    else:
        if not HEX32.fullmatch(RUN_TOKEN) or args.run_token != RUN_TOKEN:
            raise ClockError("single_run_token_unfrozen_or_mismatch")
        if args.out != evidence / ("t2-clock-target-" + RUN_TOKEN):
            raise ClockError("unexpected_evidence_path")

def claim_attempt(token: str, nonce: str, out: Path) -> None:
    if not HEX32.fullmatch(token) or not HEX32.fullmatch(nonce):
        raise ClockError("attempt_claim_token")
    st = CLAIM_ROOT.lstat()
    if not stat.S_ISDIR(st.st_mode) or st.st_uid != os.getuid() or stat.S_IMODE(st.st_mode) != 0o700:
        raise ClockError("attempt_claim_directory")
    dirfd = os.open(CLAIM_ROOT, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        fd = os.open(token + ".json", os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW,
                     0o600, dir_fd=dirfd)
        try:
            row = {"token": token, "nonce": nonce, "out": str(out),
                   "host_pid": os.getpid(), "host_time_ns": time.time_ns(),
                   "guardian_sha256": GUARD_SHA, "init_sha256": INIT_SHA}
            raw = (json.dumps(row, sort_keys=True) + "\n").encode()
            if os.write(fd, raw) != len(raw):
                raise ClockError("attempt_claim_short_write")
            os.fsync(fd)
        finally:
            os.close(fd)
        os.fsync(dirfd)
    finally:
        os.close(dirfd)

def parse_owner(raw: bytes, boot: str, nonce: str, service: str | None = None) -> tuple[int, int]:
    fields = raw.decode("ascii").strip().split()
    if len(fields) != (5 if service else 4) or fields[:2] != [boot, nonce]:
        raise ClockError("owner_shape")
    if service and fields[4] != service:
        raise ClockError("owner_service")
    if not UINT.fullmatch(fields[2]) or not UINT.fullmatch(fields[3]):
        raise ClockError("owner_numbers")
    pid, start = int(fields[2]), int(fields[3])
    if pid <= 1 or start <= 0:
        raise ClockError("owner_identity")
    return pid, start

def proc_terminal(raw: bytes, pid: int, start: int) -> bool:
    text = raw.decode("ascii").strip()
    if text == "absent":
        return True
    close = text.rfind(")")
    if close < 0 or not text.startswith(str(pid) + " ("):
        raise ClockError("proc_shape")
    rest = text[close + 1:].split()
    if len(rest) < 20 or not UINT.fullmatch(rest[19]):
        raise ClockError("proc_start")
    return int(rest[19]) != start or rest[0] in {"Z", "X"}

def exact_defaults(raw: bytes, role: str) -> tuple[str, ...]:
    lines = tuple(x.strip() for x in raw.decode("ascii").splitlines() if x.strip())
    expected = (ROOT_DEFAULT,) if role == "root" else RELAY_DEFAULTS
    if lines != expected:
        raise ClockError(f"route_defaults:{role}")
    return lines

def validate_39(raw: bytes, expected_boot: str) -> None:
    rows = raw.decode("ascii").splitlines()
    if rows.count("boot=" + expected_boot) != 1 or rows.count("carrier=0") != 1:
        raise ClockError("relay39_boot_or_carrier")
    routes = [x.rstrip(" ") for x in rows if x.startswith("default=") or x.startswith("default via ")]
    if routes != ["default=default via 10.98.98.1 dev wmbhsta0 metric 100"]:
        raise ClockError("relay39_route")
    if "1 packets received" not in raw.decode("ascii"):
        raise ClockError("relay39_ping")

def transact_result(raw: bytes, boot: str, nonce: str, role: str) -> tuple[int, int]:
    if not raw.endswith(b"\n") or raw.count(b"\n") != 1:
        raise ClockError("transact_result_shape")
    fields = raw.decode("ascii").removesuffix("\n").split(" ")
    if len(fields) != 6 or fields[:4] != ["transact_disarmed", boot, nonce, role] or not all(
        UINT.fullmatch(value) and int(value) > 1 for value in fields[4:]):
        raise ClockError("transact_result_identity")
    if raw != (" ".join(fields) + "\n").encode("ascii"):
        raise ClockError("transact_result_canonical")
    return int(fields[4]), int(fields[5])

def tmp_available_kib(raw: bytes) -> int:
    lines = raw.decode("ascii").strip().splitlines()
    if len(lines) != 2 or "Available" not in lines[0]:
        raise ClockError("tmp_df_shape")
    fields = lines[1].split()
    if len(fields) < 6 or fields[-1] != "/tmp" or not UINT.fullmatch(fields[-3]):
        raise ClockError("tmp_df_fields")
    return int(fields[-3])

def wired_route(raw: bytes) -> None:
    lines = [x.strip() for x in raw.decode("ascii").splitlines() if x.strip()]
    if not lines or not re.fullmatch(
        r"192\.168\.24\.245 from 192\.168\.24\.250 dev eth0(?: src 192\.168\.24\.250)?(?: uid 0)? ?", lines[0]
    ) or lines[1:] not in ([], ["cache"]):
        raise ClockError("wired_route_identity")

def wired_ssh_connection(raw: bytes) -> None:
    fields = raw.decode("ascii").strip().split()
    if (len(fields) != 4 or fields[0] != "192.168.24.250" or
        not UINT.fullmatch(fields[1]) or not 1 <= int(fields[1]) <= 65535 or
        fields[2:] != ["192.168.24.245", "22001"]):
        raise ClockError("wired_ssh_connection")

def relay_wired_monitor(raw: bytes, boot: str, ifindex: int) -> None:
    """Qualify the wired SSH return path without requiring WAN INPUT ICMP."""
    rows = [row.strip() for row in raw.decode("ascii").splitlines()]
    if len(rows) < 11 or rows[0] != "boot=" + boot or not rows[1].startswith("connection="):
        raise ClockError("monitor_relay_header")
    wired_ssh_connection(rows[1][11:].encode("ascii"))
    try:
        positions = [rows.index(x) for x in ("defaults:", "route:", "carrier=1", "link:", "address:")]
    except ValueError as exc:
        raise ClockError("monitor_relay_sections") from exc
    d, r, c, l, a = positions
    if positions != sorted(set(positions)) or d != 2 or not (d < r < c < l < a) or a != len(rows) - 2:
        raise ClockError("monitor_relay_sections")
    exact_defaults(("\n".join(rows[d + 1:r]) + "\n").encode("ascii"), "relay")
    route = rows[r + 1:c]
    if len(route) not in (1, 2) or not re.fullmatch(
        r"192\.168\.24\.250 from 192\.168\.24\.245 dev eth5(?: src 192\.168\.24\.245)?(?: uid 0)?",
        route[0]
    ) or route[1:] not in ([], ["cache"]):
        raise ClockError("monitor_relay_route")
    if c != r + len(route) + 1 or l != c + 1 or a != l + 2:
        raise ClockError("monitor_relay_sections")
    match = re.fullmatch(r"([0-9]+): eth5: <([^<>]+)> (.+)", rows[l + 1])
    if not match or int(match[1]) != ifindex or not {"UP", "LOWER_UP"}.issubset(
        match[2].split(",")
    ) or not re.search(r"(?:^| )state UP(?: |$)", match[3]) or " master " in " " + match[3] + " ":
        raise ClockError("monitor_relay_link")
    address = rows[a + 1].replace("\\", " ").split()
    if address != [str(ifindex) + ":", "eth5", "inet", "192.168.24.245/24", "brd",
                   "192.168.24.255", "scope", "global", "eth5", "valid_lft", "forever",
                   "preferred_lft", "forever"]:
        raise ClockError("monitor_relay_address")

def stage_allowlist(role: str, service: str) -> set[str]:
    names = {".host-owner", "leaf", "udp-clock", "icmp-rtt", "guardian.sh", service,
             "deadline", "decision.lock", "watch.initial", "watch.ready", "service.owned",
             "stop.request", "complete", "stopped", "disarmed", "transact.owner", "transact.receipt", "quarantine",
             "service.stop.intent", "service.stop.owner", "service.stop.done",
             "terminal.service.json", "terminal.watch.proc", "terminal.stop-client.proc"}
    for label in (role + "-udp", role + "-rtt"):
        names.update({f"launch.{label}.intent", f"gate.{label}", f"terminal.child.{label}.proc"})
        names.update({f"child.{label}.{suffix}" for suffix in
                      ("owner", "spawn", "exit", "stdout", "stderr")})
    return names

def colon_stat(raw: str, label: str) -> tuple[int, int, int, int, int, int]:
    fields = raw.split(":")
    if len(fields) != 6 or not all(UINT.fullmatch(x) for x in fields):
        raise ClockError("log_stat_shape:" + label)
    return tuple(int(x) for x in fields)

def process_start(raw: str, pid: int, comm: str) -> int:
    close = raw.rfind(")")
    if not raw.startswith(f"{pid} ({comm})") or close < 0:
        raise ClockError("process_stat_identity:" + comm)
    fields = raw[close + 1:].split()
    if len(fields) < 20 or fields[0] not in {"R", "S", "I"} or not UINT.fullmatch(fields[19]):
        raise ClockError("process_state_or_start:" + comm)
    start = int(fields[19])
    if start <= 0:
        raise ClockError("process_zero_start:" + comm)
    return start

def parse_log_probe(raw: bytes, boot: str) -> dict[str, object]:
    rows = raw.decode("ascii", "strict").splitlines()
    pairs = {}
    for row in rows:
        if row.count("=") != 1:
            raise ClockError("log_probe_row")
        key, value = row.split("=", 1)
        if key in pairs:
            raise ClockError("log_probe_duplicate")
        pairs[key] = value
    expected = {"boot", "ssh", "writer_pid", "writer_stat", "writer_exe", "writer_fd",
                "log_stat", "fd_stat", "config_stat", "config_sha", "tmp_available_kib",
                "uptime", "cron_minute", "logrotate_running", "crond_pid", "crond_stat",
                "crond_cmd", "cron_stat", "cron_sha", "cron_line"}
    if set(pairs) != expected or pairs["boot"] != boot:
        raise ClockError("log_probe_keys_or_boot")
    wired_ssh_connection(pairs["ssh"].encode())
    if pairs["writer_exe"] != "/usr/sbin/rsyslogd" or pairs["writer_fd"] != "/tmp/log/all.log":
        raise ClockError("log_writer_path")
    if not UINT.fullmatch(pairs["writer_pid"]) or int(pairs["writer_pid"]) <= 1:
        raise ClockError("log_writer_pid")
    pid = int(pairs["writer_pid"])
    writer_start = process_start(pairs["writer_stat"], pid, "rsyslogd")
    log_stat = colon_stat(pairs["log_stat"], "log")
    fd_stat = colon_stat(pairs["fd_stat"], "fd")
    config_stat = colon_stat(pairs["config_stat"], "config")
    if log_stat[:2] != fd_stat[:2] or log_stat[3:] != (1, 644, 0):
        raise ClockError("log_inode_or_mode")
    if config_stat[3:] != (1, 664, 0) or pairs["config_sha"] != LOG_CONFIG_SHA:
        raise ClockError("logrotate_config_changed")
    if not UINT.fullmatch(pairs["crond_pid"]) or int(pairs["crond_pid"]) <= 1:
        raise ClockError("crond_pid")
    crond_pid = int(pairs["crond_pid"])
    crond_start = process_start(pairs["crond_stat"], crond_pid, "crond")
    if pairs["crond_cmd"].strip() != CROND_CMD:
        raise ClockError("crond_cmd")
    cron_stat = colon_stat(pairs["cron_stat"], "cron")
    if cron_stat[3] != 1 or cron_stat[5] != 0 or pairs["cron_sha"] != CRON_CONFIG_SHA or pairs["cron_line"] != CRON_LINE:
        raise ClockError("cron_config_changed")
    if pairs["logrotate_running"] != "0":
        raise ClockError("logrotate_active")
    for key in ("tmp_available_kib", "cron_minute"):
        if not UINT.fullmatch(pairs[key]):
            raise ClockError("log_probe_numeric:" + key)
    free_kib = int(pairs["tmp_available_kib"])
    minute = int(pairs["cron_minute"])
    if free_kib < RELAY_CLOCK_TMP_ABORT_KIB or not 2 <= minute <= 56:
        raise ClockError("log_headroom_or_cron_window")
    try:
        uptime = float(pairs["uptime"])
    except ValueError as exc:
        raise ClockError("log_uptime") from exc
    if not math.isfinite(uptime) or uptime <= 0:
        raise ClockError("log_uptime")
    return {"writer_pid": pid, "writer_start": writer_start, "log_dev": log_stat[0],
            "log_inode": log_stat[1], "log_size": log_stat[2],
            "config_dev": config_stat[0], "config_inode": config_stat[1],
            "crond_pid": crond_pid, "crond_start": crond_start, "crond_cmd": pairs["crond_cmd"].strip(),
            "cron_dev": cron_stat[0], "cron_inode": cron_stat[1],
            "tmp_available_kib": free_kib, "uptime": uptime, "cron_minute": minute}

def ssh_base(key: Path, hosts: Path) -> list[str]:
    return ["ssh", "-F", "/dev/null", "-i", str(key), "-o", "IdentitiesOnly=yes",
            "-o", "PreferredAuthentications=publickey", "-o", "PasswordAuthentication=no",
            "-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
            "-o", "StrictHostKeyChecking=yes", "-o", f"UserKnownHostsFile={hosts}",
            "-o", "GlobalKnownHostsFile=/dev/null", "-o", "UpdateHostKeys=no",
            "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes",
            "-o", "PermitLocalCommand=no", "-o", "RequestTTY=no",
            "-o", "ControlMaster=no", "-o", "ControlPath=none",
            "-o", "HostKeyAlgorithms=+ssh-rsa", "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa",
            "-p", "22001"]

def ssh_argv(role: str, key: Path, hosts: Path, hosts39: Path, command: str) -> list[str]:
    if role == "root":
        return [*ssh_base(key, hosts), "root@10.255.255.38", command]
    if role == "39":
        return [*ssh_base(key, hosts39), "root@10.255.255.39", command]
    if role != "relay":
        raise ClockError("role")
    common = ssh_base(key, hosts)
    proxy = shlex.join([*common, "root@10.255.255.38", "nc 192.168.24.245 22001"])
    return [*common, "-o", "HostKeyAlias=[10.255.255.51]:22001",
            "-o", f"ProxyCommand={proxy}", "root@192.168.24.245", command]

def private_file(path: Path) -> int:
    return os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)

def group_gone(pid: int) -> bool:
    try:
        os.killpg(pid, 0)
    except ProcessLookupError:
        return True
    return False

def local_start_receipt(pid: int) -> str:
    """Advisory macOS process start; never used to authorize a reused PGID kill."""
    result = subprocess.run(["ps", "-p", str(pid), "-o", "lstart="],
                            capture_output=True, timeout=2, check=False)
    if result.returncode or len(result.stdout) > 128 or result.stderr:
        return "unknown"
    value = result.stdout.decode("ascii", "strict").strip()
    return value if re.fullmatch(r"[A-Za-z]{3} [A-Za-z]{3} +[0-9]{1,2} [0-9:]{8} [0-9]{4}", value) else "unknown"

def local_group_members(pgid: int) -> tuple[int, ...]:
    result = subprocess.run(["ps", "-A", "-o", "pid=,pgid="],
                            capture_output=True, timeout=2, check=False)
    if result.returncode or result.stderr or len(result.stdout) > OUTPUT_CAP:
        raise ClockError("local_ps_unreadable")
    members = []
    for line in result.stdout.decode("ascii", "strict").splitlines():
        fields = line.split()
        if len(fields) != 2 or not all(UINT.fullmatch(x) for x in fields):
            raise ClockError("local_ps_shape")
        if int(fields[1]) == pgid:
            members.append(int(fields[0]))
    return tuple(sorted(members))

def wait_local_group_quiescent(pgid: int, seconds: float = 2.0) -> bool:
    """Observe natural ProxyCommand exit; never signal a reaped leader's group."""
    deadline = time.monotonic() + seconds
    clear = 0
    while time.monotonic() < deadline:
        if not local_group_members(pgid) and group_gone(pgid):
            clear += 1
            if clear >= 2:
                return True
        else:
            clear = 0
        remaining = deadline - time.monotonic()
        if remaining > 0:
            time.sleep(min(0.1, remaining))
    return False

def drain_local_group(process: subprocess.Popen, seconds: float = 5.0) -> None:
    """Terminate an exact new-session SSH process group and prove it is gone."""
    if process.poll() is None:
        try:
            if os.getpgid(process.pid) != process.pid:
                raise ClockError("local_ssh_group_identity")
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            if not group_gone(process.pid):
                raise ClockError("local_ssh_group_unknown")
    elif not group_gone(process.pid):
        # After leader exit the PGID cannot be tied to this Popen on macOS.
        raise ClockError("local_ssh_group_unowned_after_leader_exit")
    if process.stdin is not None:
        try:
            process.stdin.close()
        except OSError:
            pass
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            process.wait(timeout=min(0.25, max(0.01, deadline - time.monotonic())))
        except subprocess.TimeoutExpired:
            continue
        if group_gone(process.pid):
            return
        time.sleep(0.05)
    raise ClockError("local_ssh_group_unresolved:" + str(process.pid))

class HealthMonitor:
    """Independent SSH samplers; any missing or failed sample is a latched alarm."""
    def __init__(self, run: "Run"):
        self.run = run
        self.stop = threading.Event()
        self.lock = threading.Lock()
        self.samples: dict[str, list[float]] = {x: [] for x in ("root", "relay", "39", "relay-log")}
        self.alarms: list[str] = []
        self.threads = [threading.Thread(target=self.loop, args=(x,), daemon=True,
                                         name="clock-health-" + x) for x in self.samples]

    def probe(self, role: str) -> None:
        if role == "root":
            raw = self.run.call("root", "monitor-root",
                                "set -eu; printf 'boot='; cat /proc/sys/kernel/random/boot_id; "
                                "ping -I eth0 -c 1 -W 1 192.168.24.1; "
                                "ping -I eth0 -c 1 -W 1 192.168.24.245; "
                                "printf 'route=\\n'; ip -4 route get 192.168.24.245 from 192.168.24.250", timeout=9)
            text = raw.decode("ascii")
            if (not text.startswith("boot=" + self.run.boot["root"] + "\n") or
                text.count("1 packets received") != 2 or text.count("route=\n") != 1):
                raise ClockError("monitor_root_ping")
            wired_route(text.split("route=\n", 1)[1].encode())
        elif role == "relay":
            raw = self.run.call("relay", "monitor-wired",
                                "set -eu; printf 'boot='; cat /proc/sys/kernel/random/boot_id; "
                                "printf 'connection=%s\\n' \"$SSH_CONNECTION\"; "
                                "printf 'defaults:\\n'; ip -4 route show default; "
                                "printf 'route:\\n'; ip -4 route get 192.168.24.250 from 192.168.24.245; "
                                "printf 'carrier='; cat /sys/class/net/eth5/carrier; "
                                "printf 'link:\\n'; ip -o link show dev eth5; "
                                "printf 'address:\\n'; ip -o -4 addr show dev eth5", timeout=9)
            index = int(self.run.baseline["relay"]["ifindex-eth5"].decode("ascii").strip())
            relay_wired_monitor(raw, self.run.boot["relay"], index)
        elif role == "relay-log":
            self.run.log_probe("monitor")
        else:
            raw = self.run.call("39", "monitor-39",
                                "set -eu; printf 'boot='; cat /proc/sys/kernel/random/boot_id; "
                                "printf 'default='; ip -4 route show default; "
                                "printf 'carrier='; cat /sys/class/net/eth5/carrier; "
                                "ping -I wmbhsta0 -c 1 -W 1 10.98.98.1", timeout=9)
            validate_39(raw, self.run.boot["39"])

    def loop(self, role: str) -> None:
        while not self.stop.is_set():
            try:
                self.probe(role)
                now = time.monotonic()
                with self.lock:
                    older = self.samples[role][-1] if self.samples[role] else None
                    if older is not None and now - older > 12:
                        self.alarms.append(role + ":sample_gap")
                    self.samples[role].append(now)
                self.run.event("monitor_sample", role=role, ok=True)
            except Exception as exc:
                with self.lock:
                    self.alarms.append(role + ":" + type(exc).__name__ + ":" + str(exc))
                self.run.event("monitor_sample", role=role, ok=False, error=type(exc).__name__)
                return
            self.stop.wait(1)

    def start_and_ready(self) -> None:
        for thread in self.threads:
            thread.start()
        until = time.monotonic() + 30
        while time.monotonic() < until:
            with self.lock:
                if self.alarms:
                    raise ClockError("monitor_alarm:" + self.alarms[0])
                if all(len(rows) >= 2 for rows in self.samples.values()):
                    return
            time.sleep(0.2)
        raise ClockError("monitor_not_ready")

    def check(self) -> None:
        with self.lock:
            if self.alarms:
                raise ClockError("monitor_alarm:" + self.alarms[0])
            for role, samples in self.samples.items():
                if len(samples) < 2 or time.monotonic() - samples[-1] > 12:
                    raise ClockError("monitor_stale:" + role)
        if any(not t.is_alive() for t in self.threads) and not self.stop.is_set():
            raise ClockError("monitor_thread_dead")

    def finish(self) -> None:
        self.check()
        self.close()
        self.check()

    def close(self, deadline: float | None = None) -> None:
        self.stop.set()
        for thread in self.threads:
            if thread.ident is not None:
                remaining = 10 if deadline is None else max(0.0, min(10.0, deadline - time.monotonic()))
                thread.join(timeout=remaining)
        if any(t.is_alive() for t in self.threads):
            raise ClockError("monitor_thread_unsettled")

class Run:
    def __init__(self, args: argparse.Namespace, preflight_only: bool = False):
        if not preflight_only and not LIVE_ADMISSION:
            raise ClockError("live_admission_disabled")
        self.preflight_only = preflight_only
        self.args = args
        self.nonce = secrets.token_hex(16)
        if not HEX32.fullmatch(self.nonce):
            raise ClockError("nonce")
        exact_input_paths(args, preflight_only=preflight_only)
        self.raw = {
            "leaf": pinned(args.leaf, LEAF_SHA),
            "udp-clock": pinned(args.udp, UDP_SHA),
            "icmp-rtt": pinned(args.rtt, RTT_SHA),
            "guardian.sh": pinned(args.guardian, GUARD_SHA, 131072),
            "init": pinned(args.init_template, INIT_SHA, 16384),
        }
        pinned(args.known_hosts, KNOWN_SHA, 8192)
        pinned(args.known_hosts39, KNOWN39_SHA, 8192)
        key_stat = args.key.lstat()
        if not stat.S_ISREG(key_stat.st_mode) or key_stat.st_uid != os.getuid() or key_stat.st_mode & 0o077:
            raise ClockError("key_owner_mode")
        if not args.out.is_absolute() or args.out.exists() or args.out.is_symlink():
            raise ClockError("evidence_path")
        if not preflight_only:
            claim_attempt(RUN_TOKEN, self.nonce, args.out)
        old_umask = os.umask(0o077)
        try:
            args.out.mkdir(mode=0o700, parents=False)
        finally:
            os.umask(old_umask)
        self.out = args.out
        self.key, self.hosts, self.hosts39 = args.key, args.known_hosts, args.known_hosts39
        self.boot: dict[str, str] = {}
        self.baseline: dict[str, dict[str, bytes]] = {}
        self.staged: set[str] = set()
        self.armed: set[str] = set()
        self.retired: set[str] = set()
        self.deadline: dict[str, int] = {}
        self.seq = 0
        self.io_lock = threading.Lock()
        self.event_lock = threading.Lock()
        self.active_lock = threading.Lock()
        self.spawn_lock = threading.Lock()
        self.log_lock = threading.Lock()
        self.log_baseline: dict[str, object] | None = None
        self.log_last: dict[str, object] | None = None
        self.active_processes: dict[int, subprocess.Popen] = {}
        self.local_owners: dict[int, dict[str, object]] = {}
        self.unresolved_local: dict[int, dict[str, object]] = {}
        self.event("created", nonce=self.nonce, live_admission=not preflight_only,
                   mode="preflight_only" if preflight_only else "one_shot_clock")

    def require_live(self) -> None:
        if getattr(self, "preflight_only", False):
            raise ClockError("preflight_only_mutation_forbidden")

    def event(self, name: str, **fields: object) -> None:
        row = {"event": name, "host_mono_ns": time.monotonic_ns(), **fields}
        with self.event_lock:
            with (self.out / "events.jsonl").open("ab") as f:
                f.write((json.dumps(row, sort_keys=True) + "\n").encode())
                f.flush(); os.fsync(f.fileno())

    def call(self, role: str, label: str, command: str, payload: bytes = b"",
             timeout: float = SSH_SECONDS, accept: tuple[int, ...] = (0,),
             deadline: float | None = None) -> bytes:
        if deadline is not None and deadline - time.monotonic() <= 5.5:
            raise ClockError("post_fault_call_budget")
        with self.io_lock:
            self.seq += 1
            tag = f"{self.seq:03d}-{role}-{label}"
        out_path, err_path = self.out / (tag + ".stdout"), self.out / (tag + ".stderr")
        out_fd = private_file(out_path)
        try:
            err_fd = private_file(err_path)
        except BaseException:
            os.close(out_fd)
            raise
        argv = ssh_argv(role, self.key, self.hosts, self.hosts39, command)
        rc: int | None = None
        p: subprocess.Popen | None = None
        drained = "not_needed"
        try:
            with os.fdopen(out_fd, "wb") as stdout, os.fdopen(err_fd, "wb") as stderr:
                with self.spawn_lock:
                    oldmask = signal.pthread_sigmask(signal.SIG_BLOCK,
                                                     (signal.SIGINT, signal.SIGTERM, signal.SIGHUP))
                    try:
                        # POSIX sh ulimit -f is in 512-byte units: 128 = 64 KiB.
                        bounded_ssh = ["/bin/sh", "-c", 'set -eu; ulimit -f 128; exec "$@"',
                                       "clock-ssh", *argv]
                        p = subprocess.Popen(bounded_ssh, stdin=subprocess.PIPE,
                                             stdout=stdout, stderr=stderr, start_new_session=True)
                        with self.active_lock:
                            self.active_processes[p.pid] = p
                            owner = {"pid": p.pid, "pgid": p.pid,
                                     "start_lstart": "omitted_post_fault" if deadline is not None else local_start_receipt(p.pid),
                                     "spawn_host_mono_ns": time.monotonic_ns(), "tag": tag}
                            self.local_owners[p.pid] = owner
                        self.event("local_ssh_spawn", **owner)
                    finally:
                        signal.pthread_sigmask(signal.SIG_SETMASK, oldmask)
                call_timeout = timeout
                if deadline is not None:
                    call_timeout = min(timeout, deadline - time.monotonic() - 5.0)
                    if call_timeout <= 0:
                        raise ClockError("post_fault_communicate_budget")
                p.communicate(input=payload, timeout=call_timeout)
                rc = p.returncode
                # A nonzero remote command can leave ProxyCommand descendants
                # briefly alive too. Settle the local group before reading its
                # final output or classifying the remote rc; no signal is sent
                # once the SSH leader has exited.
                grace = 2.0 if deadline is None else max(0.0, min(2.0, deadline - time.monotonic() - 5.0))
                if grace <= 0 or not wait_local_group_quiescent(p.pid, seconds=grace):
                    raise ClockError(f"ssh_descendant_alive:{tag}")
                stdout.flush(); os.fsync(stdout.fileno())
                stderr.flush(); os.fsync(stderr.fileno())
            raw = out_path.read_bytes()
            if len(raw) > OUTPUT_CAP or err_path.stat().st_size > OUTPUT_CAP or rc not in accept:
                raise ClockError(f"ssh_failed:{tag}:{rc}")
            if deadline is not None and time.monotonic() >= deadline:
                raise ClockError("post_fault_deadline_elapsed")
            return raw
        except BaseException as exc:
            if p is not None:
                try:
                    drain_seconds = 5.0 if deadline is None else max(0.0, min(5.0, deadline - time.monotonic()))
                    if drain_seconds <= 0:
                        raise ClockError("post_fault_drain_budget_exhausted")
                    drain_local_group(p, seconds=drain_seconds)
                    drained = "verified"
                except BaseException as drain_exc:
                    drained = "unresolved:" + type(drain_exc).__name__
                    raise ClockError(f"ssh_local_unresolved:{tag}") from exc
            raise
        finally:
            if p is not None:
                with self.active_lock:
                    self.active_processes.pop(p.pid, None)
                    try:
                        terminal = group_gone(p.pid)
                    except BaseException:
                        terminal = False
                    if terminal:
                        self.unresolved_local.pop(p.pid, None)
                    else:
                        self.unresolved_local[p.pid] = self.local_owners.get(
                            p.pid, {"pid": p.pid, "pgid": p.pid, "start_lstart": "unknown", "tag": tag})
            self.event("ssh", role=role, label=label, rc=rc, drained=drained,
                       stdout=out_path.name, stderr=err_path.name)

    def abort_local_processes(self, deadline: float | None = None) -> None:
        if hasattr(self, "monitors"):
            self.monitors.stop.set()
        with self.spawn_lock:
            with self.active_lock:
                processes = list(self.active_processes.values())
        for process in processes:
            try:
                remaining = 5.0 if deadline is None else max(0.0, min(5.0, deadline - time.monotonic()))
                if remaining <= 0:
                    raise ClockError("post_fault_deadline_local")
                drain_local_group(process, seconds=remaining)
            except BaseException as exc:
                self.event("local_process_unresolved", pid=process.pid, error=type(exc).__name__)
            with self.active_lock:
                try:
                    terminal = group_gone(process.pid)
                except BaseException:
                    terminal = False
                if terminal:
                    self.unresolved_local.pop(process.pid, None)
                else:
                    self.unresolved_local[process.pid] = self.local_owners.get(
                        process.pid, {"pid": process.pid, "pgid": process.pid, "start_lstart": "unknown"})
        if hasattr(self, "monitors"):
            try:
                self.monitors.close(deadline=deadline)
            except BaseException as exc:
                self.event("monitor_cleanup_unresolved", error=type(exc).__name__)

    def audit_local_terminal(self, phase: str, deadline: float | None = None) -> None:
        """Separate bounded ps/killpg readback; uncertain groups never qualify."""
        deadline = min(time.monotonic() + 3, deadline) if deadline is not None else time.monotonic() + 3
        consecutive_gone: dict[int, int] = {}
        while time.monotonic() < deadline:
            with self.active_lock:
                pending = dict(self.unresolved_local)
            if not pending:
                self.event("local_terminal_audit", phase=phase, unresolved=[])
                return
            cleared = []
            for pid, owner in pending.items():
                members = local_group_members(int(owner["pgid"]))
                self.event("local_group_readback", phase=phase, owner=owner, members=members,
                           group_gone=group_gone(int(owner["pgid"])))
                if not members and group_gone(int(owner["pgid"])):
                    consecutive_gone[pid] = consecutive_gone.get(pid, 0) + 1
                    if consecutive_gone[pid] >= 2:
                        cleared.append(pid)
                else:
                    consecutive_gone[pid] = 0
            with self.active_lock:
                for pid in cleared:
                    self.unresolved_local.pop(pid, None)
            time.sleep(0.2)
        with self.active_lock:
            unresolved = list(self.unresolved_local.values())
        self.event("local_terminal_audit", phase=phase, unresolved=unresolved)
        if unresolved:
            raise ClockError("local_ssh_group_quarantine")

    def stage_path(self) -> str:
        # Archived leaf ABI requires this exact path; aliases and symlinks fail.
        return "/tmp/wmesh-matched-clock-abi-" + self.nonce

    def service(self, role: str) -> str:
        return f"wmesh-clock-abi-{role}-{self.nonce}-watch"

    def guard(self, role: str, action: str, label: str, timeout: float = SSH_SECONDS) -> bytes:
        self.require_live()
        cmd = shlex.join([self.stage_path() + "/guardian.sh", action, role, self.nonce])
        return self.call(role, label, cmd, timeout=timeout)
    def read_text(self, role: str, label: str, command: str) -> str:
        return self.call(role, label, command).decode("ascii")

    def receipt(self, role: str, name: str, limit: int = MAX_EVIDENCE_FILE,
                timeout: float = SSH_SECONDS, deadline: float | None = None) -> bytes:
        if not re.fullmatch(r"[a-z0-9.-]+", name):
            raise ClockError("receipt_name")
        stage = shlex.quote(self.stage_path())
        file = shlex.quote(self.stage_path() + "/" + name)
        cmd = (f"set -eu; test -d {stage} && test ! -L {stage}; "
               f"test -f {file} && test ! -L {file}; "
               f"test \"$(stat -c '%u:%a:%h' {file})\" = 0:600:1; "
               f"test \"$(wc -c < {file})\" -le {limit}; cat {file}")
        raw = self.call(role, "receipt-" + name, cmd, timeout=timeout, deadline=deadline)
        if len(raw) > limit:
            raise ClockError("receipt_oversize")
        return raw

    def snapshot(self, role: str, phase: str) -> dict[str, bytes]:
        iface = ("eth0", "br-lan", "wmbh0", "wmbh1") if role == "root" else ("eth5", "wmbhsta0", "wmbhsta1")
        cmds = {
            "boot": "cat /proc/sys/kernel/random/boot_id",
            "defaults": "ip -4 route show default",
            "rules": "ip rule show",
            "links": "ip -o link show",
            "mounts": "cat /proc/mounts",
            "mem": "cat /proc/meminfo",
            "tmp": "df -Pk /tmp",
            "services": "ubus -S call service list",
            "stages": ("for x in /tmp/wmesh-matched-clock-abi-* /tmp/wmesh-matched-clock-target-*; "
                       "do if test -e \"$x\" || test -L \"$x\"; then printf '%s\\n' \"$x\"; fi; done"),
        }
        for dev in iface:
            cmds["ifindex-" + dev] = f"cat /sys/class/net/{dev}/ifindex"
            cmds["master-" + dev] = f"if test -e /sys/class/net/{dev}/master; then readlink /sys/class/net/{dev}/master; else echo absent; fi"
        result = {key: self.call(role, f"{phase}-{key}", cmd) for key, cmd in cmds.items()}
        boot = result["boot"].decode("ascii").strip()
        if not BOOT.fullmatch(boot):
            raise ClockError(f"boot_shape:{role}")
        if role in self.boot and boot != self.boot[role]:
            raise ClockError(f"boot_changed:{role}")
        self.boot.setdefault(role, boot)
        exact_defaults(result["defaults"], role)
        minimum_tmp = 128_000 if role == "root" else (
            RELAY_CLOCK_TMP_ADMIT_KIB if phase == "before" else RELAY_CLOCK_TMP_ABORT_KIB)
        if tmp_available_kib(result["tmp"]) < minimum_tmp:
            raise ClockError(f"tmp_space:{role}")
        for dev in iface:
            if not UINT.fullmatch(result["ifindex-" + dev].decode("ascii").strip()):
                raise ClockError(f"ifindex:{role}:{dev}")
        if role == "relay" and any(result["master-" + x].strip() != b"absent" for x in ("eth5", "wmbhsta0", "wmbhsta1")):
            raise ClockError("relay_bridge_loop")
        services = json.loads(result["services"].decode("ascii"))
        if not isinstance(services, dict) or any(k.startswith("wmesh-clock-abi-") for k in services):
            raise ClockError("prior_clock_service")
        if phase == "before" and result["stages"].strip():
            raise ClockError("prior_clock_stage")
        if phase == "after" and result["stages"].strip():
            raise ClockError("stage_not_retired")
        if role in self.baseline:
            for key in ("defaults", "rules", *("ifindex-" + d for d in iface), *("master-" + d for d in iface)):
                if result[key] != self.baseline[role][key]:
                    raise ClockError(f"baseline_changed:{role}:{key}")
        else:
            self.baseline[role] = result
        return result

    def health(self, phase: str) -> None:
        root_checks = {
            "wan": "ping -I eth0 -c 1 -W 1 192.168.24.1",
            "wired": "ping -I eth0 -c 1 -W 1 192.168.24.245",
        }
        for name, cmd in root_checks.items():
            text = self.read_text("root", f"health-{phase}-{name}", cmd)
            if "1 packets received" not in text:
                raise ClockError(f"root_health:{name}")
        for name, cmd in {"six": "ping -I wmbhsta0 -c 1 -W 1 10.98.99.1",
                          "five": "ping -I wmbhsta1 -c 1 -W 1 10.99.99.1"}.items():
            text = self.read_text("relay", f"health-{phase}-{name}", cmd)
            if "1 packets received" not in text:
                raise ClockError(f"relay_health:{name}")
        check39 = ("set -eu; printf 'boot='; cat /proc/sys/kernel/random/boot_id; "
                   "printf 'default='; ip -4 route show default; "
                   "printf 'carrier='; cat /sys/class/net/eth5/carrier; "
                   "ping -I wmbhsta0 -c 1 -W 1 10.98.98.1")
        raw = self.call("39", f"health-{phase}-direct", check39)
        boot39 = next((x[5:] for x in raw.decode("ascii").splitlines() if x.startswith("boot=")), "")
        if not BOOT.fullmatch(boot39):
            raise ClockError("relay39_boot_shape")
        if "39" in self.boot and boot39 != self.boot["39"]:
            raise ClockError("relay39_boot_changed")
        self.boot.setdefault("39", boot39)
        validate_39(raw, boot39)

    def log_probe(self, phase: str) -> dict[str, object]:
        command = ("set -eu; test ! -L /tmp/log/all.log; test ! -L /etc/logrotate.conf; "
                   "test ! -L /etc/crontabs/root; "
                   "boot=$(cat /proc/sys/kernel/random/boot_id); "
                   "writer_pids=$(pidof rsyslogd); set -- $writer_pids; test $# -eq 1; writer=$1; "
                   "writer_stat=$(cat /proc/$writer/stat); "
                   "writer_exe=$(readlink /proc/$writer/exe); "
                   "writer_fd=$(readlink /proc/$writer/fd/11); "
                   "log_stat=$(stat -Lc '%d:%i:%s:%h:%a:%u' /tmp/log/all.log); "
                   "fd_stat=$(stat -Lc '%d:%i:%s:%h:%a:%u' /proc/$writer/fd/11); "
                   "config_stat=$(stat -Lc '%d:%i:%s:%h:%a:%u' /etc/logrotate.conf); "
                   "config_sha=$(sha256sum /etc/logrotate.conf); config_sha=${config_sha%% *}; "
                   "crond_pids=$(pidof crond); set -- $crond_pids; test $# -eq 1; crond=$1; "
                   "crond_stat=$(cat /proc/$crond/stat); "
                   "crond_cmd=$(tr '\\000' ' ' < /proc/$crond/cmdline); "
                   "cron_stat=$(stat -Lc '%d:%i:%s:%h:%a:%u' /etc/crontabs/root); "
                   "cron_sha=$(sha256sum /etc/crontabs/root); cron_sha=${cron_sha%% *}; "
                   "cron_line=$(grep -Fx '0 * * * * /usr/sbin/logrotate /etc/logrotate.conf' /etc/crontabs/root); "
                   "tmp_available_kib=$(df -Pk /tmp | awk 'NR==2 {print $4}'); "
                   "uptime=$(cut -d' ' -f1 /proc/uptime); cron_minute=$(date +%M); "
                   "if pidof logrotate >/dev/null 2>&1; then logrotate_running=1; "
                   "else rc=$?; test $rc -eq 1; logrotate_running=0; fi; "
                   "printf 'boot=%s\\nssh=%s\\nwriter_pid=%s\\nwriter_stat=%s\\nwriter_exe=%s\\n' "
                   "\"$boot\" \"$SSH_CONNECTION\" \"$writer\" \"$writer_stat\" \"$writer_exe\"; "
                   "printf 'writer_fd=%s\\nlog_stat=%s\\nfd_stat=%s\\nconfig_stat=%s\\n' "
                   "\"$writer_fd\" \"$log_stat\" \"$fd_stat\" \"$config_stat\"; "
                   "printf 'config_sha=%s\\ntmp_available_kib=%s\\nuptime=%s\\ncron_minute=%s\\nlogrotate_running=%s\\n' "
                   "\"$config_sha\" \"$tmp_available_kib\" \"$uptime\" \"$cron_minute\" \"$logrotate_running\"; "
                   "printf 'crond_pid=%s\\ncrond_stat=%s\\ncrond_cmd=%s\\ncron_stat=%s\\ncron_sha=%s\\ncron_line=%s\\n' "
                   "\"$crond\" \"$crond_stat\" \"$crond_cmd\" \"$cron_stat\" \"$cron_sha\" \"$cron_line\"")
        with self.log_lock:
            sample = parse_log_probe(self.call("relay", "log-" + phase, command, timeout=9), self.boot["relay"])
            if self.log_baseline is not None:
                for key in ("writer_pid", "writer_start", "log_dev", "log_inode", "config_dev", "config_inode",
                            "crond_pid", "crond_start", "crond_cmd", "cron_dev", "cron_inode"):
                    if sample[key] != self.log_baseline[key]:
                        raise ClockError("log_identity_changed:" + key)
            else:
                self.log_baseline = sample
            if self.log_last is not None:
                elapsed = float(sample["uptime"]) - float(self.log_last["uptime"])
                delta = int(sample["log_size"]) - int(self.log_last["log_size"])
                if elapsed <= 0 or delta < 0 or delta / elapsed > LOG_MAX_GROWTH_BPS:
                    raise ClockError("log_growth_or_reset")
            self.log_last = sample
            self.event("log_probe", phase=phase, **sample)
            return sample

    def preflight(self) -> None:
        self.snapshot("root", "before")
        self.snapshot("relay", "before")
        self.health("before")
        wired_route(self.call("root", "wired-route-identity",
                              "ip -4 route get 192.168.24.245 from 192.168.24.250"))
        wired_ssh_connection(self.call("relay", "wired-ssh-identity", "printf '%s\\n' \"$SSH_CONNECTION\""))
        first = self.log_probe("admission-first")
        time.sleep(1)
        second = self.log_probe("admission-second")
        if min(int(first["tmp_available_kib"]), int(second["tmp_available_kib"])) < RELAY_CLOCK_TMP_ADMIT_KIB:
            raise ClockError("relay_clock_tmp_admission")
        debug = self.call("relay", "logrotate-debug", "logrotate -d /etc/logrotate.conf 2>&1", timeout=9)
        if b"Potentially dangerous mode on /etc/logrotate.conf: 0664" not in debug or b"Handling 0 logs" not in debug:
            raise ClockError("logrotate_debug_contract")
        for role in ("root", "relay"):
            raw = self.call(role, "capabilities",
                            "set -eu; for c in ubus jsonfilter flock sha256sum ip awk ls cat stat nc pidof; do command -v \"$c\"; done; "
                            "test -x /etc/rc.common; test -d /proc; test -d /tmp")
            if len(raw.splitlines()) != 11:
                raise ClockError(f"capabilities:{role}")
        self.event("preflight_ok", boots=self.boot)

    def upload(self, role: str, name: str, raw: bytes, expected: str) -> None:
        self.require_live()
        if not re.fullmatch(r"[a-z0-9.-]+", name) or digest(raw) != expected:
            raise ClockError("upload_pin")
        file = shlex.quote(self.stage_path() + "/" + name)
        stage = shlex.quote(self.stage_path())
        cmd = (f"set -eu; test -d {stage} && test ! -L {stage}; "
               f"test ! -e {file} && test ! -L {file}; umask 077; "
               f"set -C; cat > {file}; chmod 700 {file}; "
               f"test \"$(stat -c '%u:%a:%h' {file})\" = 0:700:1; "
               f"test \"$(sha256sum {file} | cut -d' ' -f1)\" = {expected}; echo upload=verified")
        if self.call(role, "upload-" + name, cmd, payload=raw).strip() != b"upload=verified":
            raise ClockError("upload_receipt")

    def stage(self, role: str) -> None:
        self.require_live()
        stage = shlex.quote(self.stage_path())
        service = self.service(role)
        boot, nonce = shlex.quote(self.boot[role]), shlex.quote(self.nonce)
        create = (f"set -eu; test ! -e {stage} && test ! -L {stage}; umask 077; mkdir -m 700 {stage}; "
                  f"set -C; printf '%s %s %s\\n' {boot} {nonce} {role} > {stage}/.host-owner; "
                  f"test \"$(stat -c '%u:%a' {stage})\" = 0:700; "
                  f"test \"$(stat -c '%u:%a:%h' {stage}/.host-owner)\" = 0:600:1; "
                  f"test \"$(cat /proc/sys/kernel/random/boot_id)\" = {boot}; "
                  "echo stage=created")
        self.event("stage_create_intent", role=role, stage=self.stage_path(), boot=self.boot[role])
        self.staged.add(role)
        if self.call(role, "stage-create", create).strip() != b"stage=created":
            raise ClockError("stage_create")
        for name in ("leaf", "udp-clock", "icmp-rtt", "guardian.sh"):
            expected = {"leaf": LEAF_SHA, "udp-clock": UDP_SHA, "icmp-rtt": RTT_SHA, "guardian.sh": GUARD_SHA}[name]
            self.upload(role, name, self.raw[name], expected)
        template = self.raw["init"].decode("ascii")
        if template.count("@ROLE@") != 1 or template.count("@NONCE@") != 2:
            raise ClockError("init_tokens")
        rendered = template.replace("@ROLE@", role).replace("@NONCE@", self.nonce).encode("ascii")
        self.upload(role, service, rendered, digest(rendered))
        cmd = (f"set -eu; test ! -e {stage}/deadline; umask 077; "
               f"awk '{{split($1,a,\".\");print a[1]+{STAGE_SECONDS}}}' /proc/uptime > {stage}/deadline; "
               f"test \"$(stat -c '%u:%a:%h' {stage}/deadline)\" = 0:600:1; "
               f"cat {stage}/deadline")
        deadline = self.call(role, "deadline", cmd).decode("ascii").strip()
        if not UINT.fullmatch(deadline) or int(deadline) <= 0:
            raise ClockError("deadline_shape")
        self.deadline[role] = int(deadline)
        self.event("staged", role=role, stage=self.stage_path(), deadline=deadline)

    def wait_receipt(self, role: str, name: str, seconds: int) -> bytes:
        if not re.fullmatch(r"[a-z0-9.-]+", name):
            raise ClockError("receipt_name")
        path = shlex.quote(self.stage_path() + "/" + name)
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            result = self.call(role, "poll-" + name,
                               f"set -eu; if test -f {path} && test ! -L {path}; then echo present; else echo pending; fi")
            if result == b"present\n":
                return self.receipt(role, name)
            if result != b"pending\n":
                raise ClockError("receipt_poll_shape")
            time.sleep(0.25)
        raise ClockError("receipt_timeout:" + name)

    def owner(self, role: str, name: str, service: bool = False) -> tuple[int, int]:
        return parse_owner(self.receipt(role, name), self.boot[role], self.nonce,
                           self.service(role) if service else None)

    def proc_read(self, role: str, name: str, pid: int, timeout: float = SSH_SECONDS,
                  deadline: float | None = None) -> bytes:
        if pid <= 1:
            raise ClockError("proc_pid")
        command = (f"set -eu; if test ! -e /proc/{pid}; then echo absent; "
                   f"else test -r /proc/{pid}/stat; cat /proc/{pid}/stat; fi")
        return self.call(role, name, command, timeout=timeout, deadline=deadline)

    def require_terminal(self, role: str, label: str, owner: tuple[int, int]) -> None:
        pid, start = owner
        if not proc_terminal(self.proc_read(role, "terminal-" + label, pid), pid, start):
            raise ClockError("live_owned_process:" + role + ":" + label)

    def require_pair(self, role: str, name: str) -> None:
        if self.receipt(role, name).decode("ascii").strip() != self.boot[role] + " " + self.nonce:
            raise ClockError("receipt_pair:" + name)

    def service_absent(self, role: str) -> None:
        service = self.service(role)
        argument = shlex.quote(json.dumps({"name": service}, separators=(",", ":")))
        raw = self.call(role, "terminal-service", f"ubus -S call service list {argument}")
        if json.loads(raw.decode("ascii")) != {}:
            raise ClockError("service_not_absent:" + role)

    def active_guard(self, role: str) -> tuple[int, int]:
        watch = self.owner(role, "watch.ready")
        if self.owner(role, "service.owned", service=True) != watch:
            raise ClockError("service_watch_mismatch")
        if proc_terminal(self.proc_read(role, "active-watch", watch[0]), *watch):
            raise ClockError("watch_not_live")
        return watch

    def start(self, role: str) -> None:
        self.require_live()
        stage = shlex.quote(self.stage_path())
        service = shlex.quote(self.stage_path() + "/" + self.service(role))
        remaining = self.call(role, "launch-margin",
                              f"set -eu; awk '{{split($1,a,\".\");print {self.deadline[role]}-a[1]}}' /proc/uptime")
        margin = remaining.decode("ascii").strip()
        if not re.fullmatch(r"-?[0-9]+", margin) or int(margin) < 6:
            raise ClockError("launch_margin")
        self.event("init_start_intent", role=role, service=self.service(role), boot=self.boot[role])
        self.armed.add(role)
        self.call(role, "init-start", f"set -eu; test -f {stage}/.host-owner; {service} start")
        self.event("init_started", role=role)

    def complete_and_stop(self, role: str) -> None:
        self.require_live()
        # Target actor owns the timing-critical complete/stop/verify/disarm
        # sequence. All raw receipts are audited after this one SSH returns.
        raw = self.guard(role, "transact", "guard-transact", timeout=65)
        watch = transact_result(raw, self.boot[role], self.nonce, role)
        transact_owner = self.owner(role, "transact.owner")
        expected_transact = (f"{self.boot[role]} {self.nonce} {role} {watch[0]} {watch[1]}\n").encode("ascii")
        if self.receipt(role, "transact.receipt") != expected_transact:
            raise ClockError("transact_receipt_mismatch")
        for name in ("complete", "stop.request", "stopped"):
            self.require_pair(role, name)
        if self.owner(role, "watch.ready") != watch or self.owner(
            role, "service.owned", service=True) != watch:
            raise ClockError("transact_owner_mismatch")
        disarmed = self.receipt(role, "disarmed").decode("ascii").strip().split()
        if disarmed != [self.boot[role], self.nonce, str(watch[0]), str(watch[1])]:
            raise ClockError("disarmed_receipt")
        self.require_terminal(role, "watch", watch)
        self.require_terminal(role, "transact", transact_owner)
        self.service_absent(role)
        labels = ("root-udp", "root-rtt") if role == "root" else ("relay-udp", "relay-rtt")
        for label in labels:
            owner = self.owner(role, "child." + label + ".owner")
            if self.receipt(role, "child." + label + ".exit") != b"0\n":
                raise ClockError("child_exit:" + label)
            self.require_terminal(role, label, owner)
            output = self.receipt(role, "child." + label + ".stdout")
            error = self.receipt(role, "child." + label + ".stderr")
            if error or len(output) > 21 or not UINT.fullmatch(output.decode("ascii").strip()) or int(output) <= 0:
                raise ClockError("clock_output:" + label)
            self.event("clock", role=role, label=label, monotonic_ns=int(output))
        for name in ("terminal.service.json", "terminal.watch.proc", "terminal.stop-client.proc",
                     "terminal.child." + labels[0] + ".proc", "terminal.child." + labels[1] + ".proc"):
            self.receipt(role, name)
        self.armed.discard(role)
        self.event("disarmed", role=role)

    def retire(self, role: str) -> None:
        self.require_live()
        if role in self.armed or role not in self.staged:
            raise ClockError("unsafe_retire")
        self.service_absent(role)
        stage = shlex.quote(self.stage_path())
        owner_line = shlex.quote(self.boot[role] + " " + self.nonce + " " + role)
        allowed = "|".join(sorted(stage_allowlist(role, self.service(role))))
        cmd = (f"set -eu; test -d {stage} && test ! -L {stage}; "
               f"test \"$(stat -c '%u:%a' {stage})\" = 0:700; "
               f"test \"$(stat -c '%u:%a:%h' {stage}/.host-owner)\" = 0:600:1; "
               f"test \"$(cat {stage}/.host-owner)\" = {owner_line}; "
               f"test -f {stage}/disarmed && test ! -L {stage}/disarmed; "
               f"set -f; entries=$(find {stage} -mindepth 1 -maxdepth 1 -print) || exit 2; "
               f"test -n \"$entries\"; test \"$(printf '%s\\n' \"$entries\" | wc -l)\" -le 64; "
               f"for entry in $entries; do test ! -L \"$entry\"; "
               f"name=${{entry##*/}}; case \"$name\" in {allowed}) :;; *) exit 2;; esac; "
               f"if test \"$name\" = gate.{role}-udp || test \"$name\" = gate.{role}-rtt; "
               f"then test -p \"$entry\"; else test -f \"$entry\"; fi; done; "
               f"for entry in $entries; do rm -f -- \"$entry\"; done; "
               f"rmdir -- {stage}; test ! -e {stage} && test ! -L {stage}; echo retired=1")
        if self.call(role, "retire", cmd).strip() != b"retired=1":
            raise ClockError("retire_failed")
        self.retired.add(role)
        self.event("retired", role=role)

    def finish(self) -> None:
        self.log_probe("postflight")
        for role in ("root", "relay"):
            self.snapshot(role, "after")
        self.health("after")
        if self.retired != {"root", "relay"}:
            raise ClockError("incomplete_retirement")
        self.event("verified_no_traffic_clock_smoke")

    def execute(self) -> None:
        if self.preflight_only:
            self.preflight()
            self.audit_local_terminal("preflight_only")
            self.event("verified_read_only_preflight")
            return
        self.preflight()
        monitors = HealthMonitor(self)
        self.monitors = monitors
        try:
            monitors.start_and_ready()
            for role in ("root", "relay"):
                monitors.check()
                self.audit_local_terminal("pre-stage-" + role)
                self.stage(role)
                self.start(role)
                monitors.check()
                self.complete_and_stop(role)
                monitors.check()
                self.retire(role)
                self.health("between" if role == "root" else "post_roles")
            self.finish()
            monitors.finish()
            self.audit_local_terminal("final")
        except BaseException:
            self.fault_deadline = time.monotonic() + 20.0
            raise
        finally:
            monitors.close(deadline=getattr(self, "fault_deadline", None))

    def quarantine_evidence(self, reason: str, deadline: float | None = None) -> None:
        deadline = time.monotonic() + 12 if deadline is None else deadline
        self.event("quarantine", reason=reason, staged=sorted(self.staged), armed=sorted(self.armed),
                   device_deadlines=self.deadline, cleanup_grace_seconds=20,
                   post_fault_host_deadline_mono=deadline,
                   classification="remote_owner_unresolved_until_guardian_deadline_plus_grace")
        def read_budget() -> float:
            # A timed-out SSH can need up to five seconds to drain its local group.
            remaining = deadline - time.monotonic() - 5.0
            if remaining <= 0:
                raise ClockError("post_fault_readback_budget_exhausted")
            return min(3.0, remaining)
        for role in sorted(self.staged):
            stage = shlex.quote(self.stage_path())
            for label, cmd in (
                ("quarantine-boot", "cat /proc/sys/kernel/random/boot_id"),
                ("quarantine-service", "ubus -S call service list " +
                 shlex.quote(json.dumps({"name": self.service(role)}, separators=(",", ":")))),
                ("quarantine-stage", f"set -eu; if test -d {stage} && test ! -L {stage}; then ls -lan {stage}; else echo absent; fi"),
            ):
                try:
                    self.call(role, label, cmd, timeout=read_budget(), deadline=deadline)
                except BaseException as exc:
                    self.event("quarantine_read_failed", role=role, label=label, error=type(exc).__name__)
                    if time.monotonic() >= deadline - 5.0:
                        self.event("post_fault_readback_budget_exhausted")
                        return
            if role in self.boot:
                for name in (".host-owner", "watch.ready", "service.owned", "transact.owner",
                             "child." + role + "-udp.owner", "child." + role + "-rtt.owner"):
                    try:
                        raw = self.receipt(role, name, timeout=read_budget(), deadline=deadline)
                        if name.endswith(".owner") and name != ".host-owner" or name == "watch.ready":
                            pid, start = parse_owner(raw, self.boot[role], self.nonce,
                                                     self.service(role) if name == "service.owned" else None)
                            self.proc_read(role, "quarantine-proc-" + name, pid,
                                           timeout=read_budget(), deadline=deadline)
                            self.event("quarantine_owner", role=role, name=name, pid=pid, start=start)
                    except BaseException as exc:
                        self.event("quarantine_owner_unresolved", role=role, name=name,
                                   error=type(exc).__name__)
                        if time.monotonic() >= deadline - 5.0:
                            self.event("post_fault_readback_budget_exhausted")
                            return
        # Unknown watcher/child state is retained for exact manual recovery.

    def manifest(self, status: str) -> None:
        result = {"status": status, "nonce": self.nonce, "staged": sorted(self.staged),
                  "retired": sorted(self.retired), "boots": self.boot,
                  "clock_udp_sha256": UDP_SHA, "clock_rtt_sha256": RTT_SHA,
                  "pilot_flow_binary_qualified": False,
                  "unresolved_local_process_groups": list(self.unresolved_local.values())}
        result_path = self.out / "result.json"
        with os.fdopen(private_file(result_path), "wb") as f:
            f.write((json.dumps(result, sort_keys=True) + "\n").encode()); f.flush(); os.fsync(f.fileno())
        paths = sorted(p for p in self.out.iterdir() if p.is_file() and p.name != "SHA256SUMS")
        with os.fdopen(private_file(self.out / "SHA256SUMS"), "wb") as f:
            for p in paths:
                f.write(f"{digest(p.read_bytes())}  {p.name}\n".encode())
            f.flush(); os.fsync(f.fileno())
        dirfd = os.open(self.out, os.O_RDONLY)
        try:
            os.fsync(dirfd)
        finally:
            os.close(dirfd)

def parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--key", type=Path, required=True)
    p.add_argument("--known-hosts", type=Path, required=True)
    p.add_argument("--known-hosts39", type=Path, required=True)
    p.add_argument("--leaf", type=Path, required=True)
    p.add_argument("--udp", type=Path, required=True)
    p.add_argument("--rtt", type=Path, required=True)
    p.add_argument("--guardian", type=Path, required=True)
    p.add_argument("--init-template", type=Path, required=True)
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--run-token", required=True)
    p.add_argument("--preflight-only", action="store_true")
    return p

def main() -> int:
    args = parser().parse_args()
    run = None
    watched_signals = (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)
    previous = {sig: signal.getsignal(sig) for sig in watched_signals}
    def interrupted(signum: int, _frame: object) -> None:
        for sig in watched_signals:
            signal.signal(sig, signal.SIG_IGN)
        raise SignalAbort(signal.Signals(signum).name)
    for sig in watched_signals:
        signal.signal(sig, interrupted)
    try:
        run = Run(args, preflight_only=args.preflight_only)
        run.execute()
        run.manifest("verified_read_only_preflight" if args.preflight_only else "verified_no_traffic_clock_smoke")
        return 0
    except BaseException as exc:
        if run is not None:
            fault_deadline = getattr(run, "fault_deadline", time.monotonic() + 20.0)
            run.abort_local_processes(deadline=fault_deadline)
            try:
                run.audit_local_terminal("failure", deadline=fault_deadline)
            except BaseException as audit_exc:
                run.event("local_terminal_audit_failed", error=type(audit_exc).__name__)
            run.quarantine_evidence(type(exc).__name__ + ":" + str(exc), deadline=fault_deadline)
            run.manifest("quarantined_inconclusive")
        print("clock_host_error=" + type(exc).__name__ + ":" + str(exc), file=__import__("sys").stderr)
        return 2
    finally:
        for sig, old in previous.items():
            signal.signal(sig, old)

if __name__ == "__main__":
    raise SystemExit(main())
