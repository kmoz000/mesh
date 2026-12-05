#!/usr/bin/env python3
"""Source-only relay .51 log recovery scaffold. No mutating live admission."""
from __future__ import annotations

import argparse
import base64
import hashlib
import os
from pathlib import Path
import re
import selectors
import shlex
import signal
import stat
from collections.abc import Iterable
import subprocess
import sys
import time

LIVE_ADMISSION = False
ROOT = "root@10.255.255.38"
RELAY = "root@192.168.24.245"
ROOT_ALIAS = "[10.255.255.38]:22001"
RELAY_ALIAS = "[10.255.255.51]:22001"
MAX_READBACK = 32768
ROOT_FINGERPRINT = "SHA256:1VLm+J6L3xcpGnKTfmEAIaA3ZdfgBxrhRNGThyiLewY"
RELAY_FINGERPRINT = "SHA256:iUk8JfQ7CdDjKrRxN4oqiWTQnhl7lumgMlqyiVTlguM"


def sha256(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def pinned_regular(path: Path, *, max_bytes: int, mode: int | None = None) -> bytes:
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or info.st_size > max_bytes:
        raise RuntimeError(f"unsafe_local_file:{path.name}")
    if mode is not None and stat.S_IMODE(info.st_mode) != mode:
        raise RuntimeError(f"unsafe_local_mode:{path.name}")
    return path.read_bytes()


def validate_inputs(key: Path, known_hosts: Path, expected_known_sha: str) -> None:
    if not re.fullmatch(r"[0-9a-f]{64}", expected_known_sha):
        raise RuntimeError("bad_known_hosts_digest")
    pinned_regular(key, max_bytes=16384, mode=0o600)
    raw = pinned_regular(known_hosts, max_bytes=8192, mode=0o600)
    if sha256(raw) != expected_known_sha:
        raise RuntimeError("known_hosts_digest_mismatch")
    entries = [line.split() for line in raw.decode("ascii").splitlines()]
    if len(entries) != 2 or {x[0] for x in entries} != {ROOT_ALIAS, RELAY_ALIAS}:
        raise RuntimeError("known_hosts_shape")
    if any(len(x) != 3 for x in entries):
        raise RuntimeError("known_hosts_entry")
    for host, kind, encoded in entries:
        if kind not in {"ssh-rsa", "ssh-ed25519", "ecdsa-sha2-nistp256"}:
            raise RuntimeError("known_hosts_key_type")
        blob = base64.b64decode(encoded, validate=True)
        if len(blob) < 5:
            raise RuntimeError("known_hosts_key_short")
        length = int.from_bytes(blob[:4], "big")
        if length < 1 or 4 + length > len(blob) or blob[4:4 + length].decode("ascii") != kind:
            raise RuntimeError("known_hosts_key_mismatch")
        fingerprint = "SHA256:" + base64.b64encode(hashlib.sha256(blob).digest()).decode("ascii").rstrip("=")
        if fingerprint != (ROOT_FINGERPRINT if host == ROOT_ALIAS else RELAY_FINGERPRINT):
            raise RuntimeError("known_hosts_fingerprint_mismatch")


def ssh_argv(key: Path, known_hosts: Path, command: str) -> list[str]:
    common = ["ssh", "-F", "/dev/null", "-i", str(key), "-o", "IdentitiesOnly=yes",
              "-o", "BatchMode=yes", "-o", "PasswordAuthentication=no",
              "-o", "StrictHostKeyChecking=yes", "-o", f"UserKnownHostsFile={known_hosts}",
              "-o", "ControlMaster=no", "-o", "ControlPath=none",
              "-o", "HostKeyAlgorithms=+ssh-rsa",
              "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa",
              "-o", "ConnectTimeout=5", "-p", "22001"]
    root = [*common, "-o", f"HostKeyAlias={ROOT_ALIAS}", ROOT]
    proxy = shlex.join([*root, "nc 192.168.24.245 22001"])
    return [*common, "-o", f"HostKeyAlias={RELAY_ALIAS}",
            "-o", f"ProxyCommand={proxy}", RELAY, command]


def leader_owns_group(proc: subprocess.Popen[bytes]) -> bool:
    # Popen has not reaped this child while poll() is None; its PID cannot be reused.
    if proc.poll() is not None:
        return False
    try:
        return os.getpgid(proc.pid) == proc.pid
    except ProcessLookupError:
        return False


def group_absent(pgid: int) -> bool:
    try:
        os.killpg(pgid, 0)
    except ProcessLookupError:
        return True
    return False


def drain_group(proc: subprocess.Popen[bytes]) -> None:
    owned = leader_owns_group(proc)
    if owned:
        for sig in (signal.SIGTERM, signal.SIGKILL):
            try:
                os.killpg(proc.pid, sig)
            except ProcessLookupError:
                pass
            try:
                proc.wait(timeout=2)
            except subprocess.TimeoutExpired:
                continue
            break
    for stream in (proc.stdout, proc.stderr):
        if stream is not None:
            stream.close()
    if proc.poll() is None or not group_absent(proc.pid):
        raise RuntimeError("ssh_group_unverified_quarantine")


def small_remote(key: Path, known_hosts: Path, command: str, timeout: float = 20) -> bytes:
    proc = subprocess.Popen(ssh_argv(key, known_hosts, command), stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, start_new_session=True)
    selector = selectors.DefaultSelector()
    chunks = {"stdout": bytearray(), "stderr": bytearray()}
    try:
        assert proc.stdout is not None and proc.stderr is not None
        selector.register(proc.stdout, selectors.EVENT_READ, "stdout")
        selector.register(proc.stderr, selectors.EVENT_READ, "stderr")
        deadline = time.monotonic() + timeout
        while selector.get_map():
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise RuntimeError("remote_readback_timeout")
            for key_event, _ in selector.select(remaining):
                name = key_event.data
                data = os.read(key_event.fileobj.fileno(), 4096)
                if not data:
                    selector.unregister(key_event.fileobj)
                    continue
                chunks[name].extend(data)
                if len(chunks[name]) > MAX_READBACK:
                    raise RuntimeError("remote_readback_oversize")
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise RuntimeError("remote_exit_timeout")
        rc = proc.wait(timeout=remaining)
        if not group_absent(proc.pid):
            raise RuntimeError("proxy_group_unverified_quarantine")
        if rc != 0:
            raise RuntimeError(f"remote_readback_rc:{rc}:{bytes(chunks['stderr'][:200])!r}")
        return bytes(chunks["stdout"])
    except BaseException:
        drain_group(proc)
        raise
    finally:
        selector.close()
        for stream in (proc.stdout, proc.stderr):
            if stream is not None and not stream.closed:
                stream.close()


def parse_proc_stat(raw: str, pid: int) -> tuple[str, int]:
    if len(raw.splitlines()) != 1 or not raw.startswith(f"{pid} ("):
        raise RuntimeError("proc_stat_shape")
    close = raw.rfind(") ")
    if close < 0:
        raise RuntimeError("proc_stat_comm")
    fields = raw[close + 2:].split()
    if len(fields) < 20 or len(fields[0]) != 1 or not fields[19].isdigit():
        raise RuntimeError("proc_stat_fields")
    return fields[0], int(fields[19])


def exclusive_archive(path: Path, chunks: Iterable[bytes], exact_size: int) -> str:
    """Pure local exact-range sink; production caller must supply pinned remote stream."""
    if exact_size < 0 or exact_size > 2_000_000_000:
        raise RuntimeError("archive_range_invalid")
    fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY | os.O_NOFOLLOW, 0o600)
    digest = hashlib.sha256()
    written = 0
    try:
        for chunk in chunks:
            if not chunk or written + len(chunk) > exact_size:
                raise RuntimeError("archive_range_overflow")
            offset = 0
            while offset < len(chunk):
                count = os.write(fd, chunk[offset:])
                if count <= 0:
                    raise RuntimeError("archive_write_short")
                offset += count
            digest.update(chunk)
            written += len(chunk)
        if written != exact_size:
            raise RuntimeError("archive_range_short")
        os.fsync(fd)
    except BaseException:
        os.close(fd)
        raise  # Retain partial file for review; O_EXCL forbids accidental replay.
    os.close(fd)
    return digest.hexdigest()


PREFLIGHT = r'''set -eu
set -- $SSH_CONNECTION
[ "$#" -eq 4 ] && [ "$1" = 192.168.24.250 ] &&
[ "$3" = 192.168.24.245 ] && [ "$4" = 22001 ] || exit 31
path=$(readlink -f /var/log/all.log) || exit 32
[ "$path" = /tmp/log/all.log ] || exit 33
writer=$(pidof rsyslogd) || exit 34
case "$writer" in *" "*|"") exit 35;; esac
[ -d "/proc/$writer" ] || exit 36
rawstat=$(cat "/proc/$writer/stat") || exit 37
cmd=$(tr '\000' ' ' < "/proc/$writer/cmdline") || exit 38
[ "$cmd" = '/usr/sbin/rsyslogd -n ' ] || exit 39
logstat=$(stat -Lc '%d:%i:%s:%h:%a:%u' "$path") || exit 40
logid=$(stat -Lc '%d:%i' "$path") || exit 41
matches=0
for fd in /proc/$writer/fd/*; do
    fdid=$(stat -Lc '%d:%i' "$fd") || exit 42
    if [ "$fdid" = "$logid" ]; then
        matches=$((matches+1))
        matched_fd=${fd##*/}
    fi
done
[ "$matches" -eq 1 ] || exit 43
[ -e /etc/crontabs/root ] && [ -e /var/lib/logrotate.status ] || exit 44
if pidof logrotate >/dev/null 2>&1; then exit 45; fi
printf 'boot='; cat /proc/sys/kernel/random/boot_id
printf 'ssh=%s\n' "$SSH_CONNECTION"
printf 'log=%s\nlog_stat=%s\n' "$path" "$logstat"
printf 'writer_pid=%s\nwriter_stat=%s\nwriter_cmd=%s\nwriter_fd=%s\n' "$writer" "$rawstat" "$cmd" "$matched_fd"
printf 'tmpfs='; awk '$2=="/tmp" {print $3}' /proc/mounts
printf 'cron='; sed -n '1p' /etc/crontabs/root
cron_pid=$(pidof crond) || exit 46
case "$cron_pid" in *" "*|"") exit 47;; esac
printf 'cron_pid=%s\n' "$cron_pid"
printf 'cron_stat='; cat "/proc/$cron_pid/stat"
printf 'cron_sha='; sha256sum /etc/crontabs/root
printf 'logrotate_sha='; sha256sum /etc/logrotate.conf
printf 'logrotate_state_sha='; sha256sum /var/lib/logrotate.status
printf 'logrotate_process=absent\n'
'''



def parse_preflight(raw: bytes) -> dict[str, str]:
    lines = raw.decode("ascii").splitlines()
    receipt: dict[str, str] = {}
    for line in lines:
        if "=" not in line:
            raise RuntimeError("readback_line_shape")
        key, value = line.split("=", 1)
        if key in receipt or not value:
            raise RuntimeError("readback_duplicate_or_empty")
        receipt[key] = value
    required = {"boot", "ssh", "log", "log_stat", "writer_pid", "writer_stat",
                "writer_cmd", "writer_fd", "tmpfs", "cron", "cron_sha",
                "logrotate_sha", "logrotate_state_sha", "cron_pid", "cron_stat",
                "logrotate_process"}
    if set(receipt) != required:
        raise RuntimeError("readback_key_set")
    if not re.fullmatch(r"[0-9a-f-]{36}", receipt["boot"]):
        raise RuntimeError("boot_shape")
    words = receipt["ssh"].split()
    if len(words) != 4 or words[0] != "192.168.24.250" or words[2:] != ["192.168.24.245", "22001"] or not words[1].isdigit():
        raise RuntimeError("wired_ssh_shape")
    if receipt["log"] != "/tmp/log/all.log" or receipt["tmpfs"] != "tmpfs":
        raise RuntimeError("log_path_or_fs")
    parts = receipt["log_stat"].split(":")
    if len(parts) != 6 or not all(x.isdigit() for x in parts) or parts[3] != "1" or parts[5] != "0":
        raise RuntimeError("log_stat_shape")
    if not receipt["writer_pid"].isdigit() or not receipt["writer_fd"].isdigit():
        raise RuntimeError("writer_identity_shape")
    state, start = parse_proc_stat(receipt["writer_stat"], int(receipt["writer_pid"]))
    if state in {"D", "T", "t", "X", "Z"} or start <= 0:
        raise RuntimeError("writer_not_running")
    if receipt["writer_cmd"] != "/usr/sbin/rsyslogd -n ":
        raise RuntimeError("writer_command_changed")
    if receipt["cron"] != "0 * * * * /usr/sbin/logrotate /etc/logrotate.conf":
        raise RuntimeError("cron_schedule_changed")
    if not receipt["cron_pid"].isdigit():
        raise RuntimeError("cron_pid_shape")
    state, start = parse_proc_stat(receipt["cron_stat"], int(receipt["cron_pid"]))
    if state in {"D", "T", "t", "X", "Z"} or start <= 0:
        raise RuntimeError("cron_not_running")
    for key, path in (("cron_sha", "/etc/crontabs/root"),
                      ("logrotate_sha", "/etc/logrotate.conf"),
                      ("logrotate_state_sha", "/var/lib/logrotate.status")):
        if not re.fullmatch(r"[0-9a-f]{64}  " + re.escape(path), receipt[key]):
            raise RuntimeError("rotation_hash_shape")
    if receipt["logrotate_process"] != "absent":
        raise RuntimeError("logrotate_running")
    return receipt


def require_stable_pair(before: dict[str, str], after: dict[str, str]) -> None:
    for key in ("boot", "log", "writer_pid", "writer_fd", "writer_cmd",
                "cron", "cron_pid", "cron_sha", "logrotate_sha",
                "logrotate_state_sha", "tmpfs"):
        if before[key] != after[key]:
            raise RuntimeError(f"unstable_{key}")
    for key, pid_key in (("writer_stat", "writer_pid"), ("cron_stat", "cron_pid")):
        if parse_proc_stat(before[key], int(before[pid_key]))[1] != parse_proc_stat(after[key], int(after[pid_key]))[1]:
            raise RuntimeError(f"unstable_{key}_start")
    a, b = before["log_stat"].split(":"), after["log_stat"].split(":")
    if a[:2] != b[:2] or a[3:] != b[3:] or int(b[2]) < int(a[2]):
        raise RuntimeError("unstable_log_inode")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mode", choices=("plan", "preflight-only", "archive-prefix", "recover"),
                        default="plan")
    parser.add_argument("--key", type=Path)
    parser.add_argument("--known-hosts", type=Path)
    parser.add_argument("--known-hosts-sha256")
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    if args.mode == "plan":
        print("source_only=true live_admission=false see=t2-relay51-rsyslog-recovery-plan.md")
        return 0
    if args.mode in ("archive-prefix", "recover"):
        raise RuntimeError("live_transaction_not_admitted")
    if not all((args.key, args.known_hosts, args.known_hosts_sha256, args.out)):
        raise RuntimeError("missing_pinned_input")
    validate_inputs(args.key, args.known_hosts, args.known_hosts_sha256)
    if args.out.exists() or args.out.is_symlink():
        raise RuntimeError("output_collision")
    args.out.mkdir(mode=0o700)
    snapshots = []
    for phase in ("before", "after"):
        result = small_remote(args.key, args.known_hosts, PREFLIGHT)
        receipt = args.out / f"relay-{phase}.stdout"
        fd = os.open(receipt, os.O_CREAT | os.O_EXCL | os.O_WRONLY | os.O_NOFOLLOW, 0o600)
        with os.fdopen(fd, "wb") as out:
            out.write(result)
            out.flush()
            os.fsync(out.fileno())
        snapshots.append(parse_preflight(result))
    require_stable_pair(*snapshots)
    print("read_only_relay_identity_pair_saved")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print(f"rsyslog_recovery_error={exc}", file=sys.stderr)
        sys.exit(1)
