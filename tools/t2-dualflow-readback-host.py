#!/usr/bin/env python3
"""Read-only .38/.51 baseline and hash-pinned preflight; no device staging.

`capture` writes a candidate local baseline. `verify` requires its reviewed
SHA-256 and pipes the readback shell source to each device over stdin.
Every SSH call has a host-side 15 s deadline and bounded captured output.
"""

import argparse
import base64
import hashlib
import json
import os
import re
import selectors
import shlex
import signal
import subprocess
import sys
import time
from pathlib import Path

ROOT = "root@10.255.255.38"
RELAY = "root@192.168.24.245"
PORT = "22001"
ROOT_FINGERPRINT = "SHA256:1VLm+J6L3xcpGnKTfmEAIaA3ZdfgBxrhRNGThyiLewY"
RELAY_FINGERPRINT = "SHA256:iUk8JfQ7CdDjKrRxN4oqiWTQnhl7lumgMlqyiVTlguM"
CALL_SECONDS = 15.0
MAX_STDOUT = 65536
MAX_STDERR = 16384
MAC = re.compile(r"[0-9a-f]{2}(?::[0-9a-f]{2}){5}", re.I)
SHA = re.compile(r"[0-9a-f]{64}")


def digest(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def hostkey_fingerprint(encoded: str, key_type: str) -> str:
    blob = base64.b64decode(encoded, validate=True)
    if len(blob) < 4:
        raise RuntimeError("known_host_key_blob_short")
    name_length = int.from_bytes(blob[:4], "big")
    if name_length < 1 or 4 + name_length > len(blob) or \
       blob[4:4 + name_length].decode("ascii") != key_type:
        raise RuntimeError("known_host_key_type_mismatch")
    hashed = hashlib.sha256(blob).digest()
    return "SHA256:" + base64.b64encode(hashed).decode("ascii").rstrip("=")


def pin_known_hosts(source: Path, expected_sha: str, out: Path) -> Path:
    if source.is_symlink() or not source.is_file():
        raise RuntimeError("dedicated_known_hosts_missing")
    raw = source.read_bytes()
    if digest(raw) != expected_sha or len(raw) > 8192:
        raise RuntimeError("dedicated_known_hosts_pin_failed")
    entries = [line.split() for line in raw.decode("ascii").splitlines()]
    if len(entries) != 2 or any(len(parts) != 3 for parts in entries):
        raise RuntimeError("dedicated_known_hosts_shape")
    names = {parts[0] for parts in entries}
    root_name = "[10.255.255.38]:22001"
    relay_name = "[10.255.255.51]:22001"
    if names != {root_name, relay_name}:
        raise RuntimeError("dedicated_known_hosts_names")
    for host, key_type, encoded in entries:
        if key_type not in {"ssh-rsa", "ssh-ed25519", "ecdsa-sha2-nistp256"} or \
           not re.fullmatch(r"[A-Za-z0-9+/]+={0,2}", encoded):
            raise RuntimeError("dedicated_known_hosts_key_shape")
        expected_fingerprint = (ROOT_FINGERPRINT if host == root_name
                                else RELAY_FINGERPRINT)
        if hostkey_fingerprint(encoded, key_type) != expected_fingerprint:
            raise RuntimeError("independent_host_fingerprint_mismatch")
    pinned = out / "known_hosts.pinned"
    with pinned.open("xb", buffering=0) as handle:
        os.chmod(pinned, 0o600)
        handle.write(raw)
    (out / "known_hosts_fingerprints.txt").write_text(
        f"root={ROOT_FINGERPRINT}\nrelay={RELAY_FINGERPRINT}\n")
    return pinned


def base_ssh(key: Path, known_hosts: Path) -> list[str]:
    return [
        "ssh", "-F", "/dev/null", "-i", str(key), "-o", "IdentitiesOnly=yes",
        "-o", "PreferredAuthentications=publickey", "-o", "PasswordAuthentication=no",
        "-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
        "-o", "StrictHostKeyChecking=yes",
        "-o", f"UserKnownHostsFile={known_hosts}",
        "-o", "GlobalKnownHostsFile=/dev/null", "-o", "UpdateHostKeys=no",
        "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes",
        "-o", "PermitLocalCommand=no", "-o", "RequestTTY=no",
        "-o", "ControlMaster=no",
        "-o", "ControlPath=none", "-o", "HostKeyAlgorithms=+ssh-rsa",
        "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa", "-p", PORT,
    ]


def ssh_command(key: Path, known_hosts: Path, target: str, command: str) -> list[str]:
    common = base_ssh(key, known_hosts)
    if target == "root":
        return [*common, ROOT, command]
    proxy = shlex.join([*common, ROOT, "nc 192.168.24.245 22001"])
    return [
        *common, "-o", "HostKeyAlias=[10.255.255.51]:22001",
        "-o", f"ProxyCommand={proxy}", RELAY, command,
    ]


def group_exists(pgid: int) -> bool:
    try:
        os.killpg(pgid, 0)
    except ProcessLookupError:
        return False
    return True


def terminate_group(process: subprocess.Popen) -> None:
    # start_new_session gives this call its own PGID. Keep the leader unreaped
    # until after SIGKILL, so its PID cannot be recycled into another group.
    pgid = process.pid
    try:
        os.killpg(pgid, signal.SIGTERM)
    except ProcessLookupError:
        pass
    time.sleep(0.5)
    try:
        os.killpg(pgid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    try:
        process.wait(timeout=2)
    except subprocess.TimeoutExpired:
        raise RuntimeError("ssh_leader_cleanup_unproven")
    deadline = time.monotonic() + 2
    while group_exists(pgid) and time.monotonic() < deadline:
        time.sleep(0.05)
    if group_exists(pgid):
        raise RuntimeError("ssh_process_group_cleanup_unproven")


def bounded_call(argv: list[str], payload: bytes | None,
                 max_payload: int = 32768) -> tuple[bytes, bytes, int]:
    if payload is not None and len(payload) > max_payload:
        raise RuntimeError("stdin_source_oversize")
    process = subprocess.Popen(
        argv, stdin=subprocess.PIPE if payload is not None else subprocess.DEVNULL,
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True,
    )
    assert process.stdout is not None and process.stderr is not None
    outputs = {process.stdout: bytearray(), process.stderr: bytearray()}
    limits = {process.stdout: MAX_STDOUT, process.stderr: MAX_STDERR}
    selector = selectors.DefaultSelector()
    selector.register(process.stdout, selectors.EVENT_READ)
    selector.register(process.stderr, selectors.EVENT_READ)
    sent = 0
    if payload is not None:
        assert process.stdin is not None
        os.set_blocking(process.stdin.fileno(), False)
        selector.register(process.stdin, selectors.EVENT_WRITE)
    deadline = time.monotonic() + CALL_SECONDS
    try:
        while selector.get_map():
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("ssh_call_deadline")
            for key, _ in selector.select(min(remaining, 0.25)):
                if key.fileobj is process.stdin:
                    assert payload is not None
                    try:
                        sent += os.write(process.stdin.fileno(), payload[sent:sent + 4096])
                    except BlockingIOError:
                        continue
                    except BrokenPipeError:
                        selector.unregister(process.stdin)
                        process.stdin.close()
                        continue
                    if sent == len(payload):
                        selector.unregister(process.stdin)
                        process.stdin.close()
                    continue
                chunk = os.read(key.fileobj.fileno(), 4096)
                if not chunk:
                    selector.unregister(key.fileobj)
                    continue
                outputs[key.fileobj] += chunk
                if len(outputs[key.fileobj]) > limits[key.fileobj]:
                    raise RuntimeError("ssh_output_limit")
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError("ssh_call_deadline")
        status = process.wait(timeout=remaining)
        return bytes(outputs[process.stdout]), bytes(outputs[process.stderr]), status
    except BaseException as original:
        try:
            terminate_group(process)
        except Exception as cleanup:
            raise RuntimeError(f"ssh_cleanup_unproven:{cleanup}") from original
        raise
    finally:
        selector.close()
        if process.stdin is not None and not process.stdin.closed:
            process.stdin.close()
        process.stdout.close()
        process.stderr.close()


def remote(key: Path, known_hosts: Path, out: Path, target: str, name: str,
           command: str, payload: bytes | None = None) -> str:
    stdout, stderr, status = bounded_call(
        ssh_command(key, known_hosts, target, command), payload)
    (out / f"{target}-{name}.stdout").write_bytes(stdout)
    (out / f"{target}-{name}.stderr").write_bytes(stderr)
    if status:
        raise RuntimeError(f"{target}_{name}_ssh_exit_{status}: {stderr[:300]!r}")
    return stdout.decode("utf-8").rstrip("\n")


def fields(text: str, names: set[str]) -> dict[str, str]:
    result: dict[str, str] = {}
    for line in text.splitlines():
        key, separator, value = line.partition("=")
        if not separator or key not in names or key in result or not value:
            raise RuntimeError("identity_receipt_malformed")
        result[key] = value
    if set(result) != names:
        raise RuntimeError("identity_receipt_incomplete")
    return result


def one_mac(text: str) -> str:
    found = re.findall(r"\blladdr\s+([0-9a-f:]+)\b", text, re.I)
    if len(found) != 1 or not MAC.fullmatch(found[0]):
        raise RuntimeError("neighbor_mac_unavailable")
    return found[0].lower()


def baseline(key: Path, known_hosts: Path, out: Path) -> dict[str, dict[str, str]]:
    root_identity = remote(key, known_hosts, out, "root", "identity", r"""
set -eu
printf 'boot=%s\n' "$(cat /proc/sys/kernel/random/boot_id)"
for pair in br:br-lan six:wmbh0 five:wmbh1 wan:eth0; do
    label=${pair%%:*}; device=${pair#*:}
    printf '%s=%s\n' "$label" "$(cat /sys/class/net/$device/ifindex)"
done
""")
    relay_identity = remote(key, known_hosts, out, "relay", "identity", r"""
set -eu
printf 'boot=%s\n' "$(cat /proc/sys/kernel/random/boot_id)"
for pair in six:wmbhsta0 five:wmbhsta1 wired:eth5; do
    label=${pair%%:*}; device=${pair#*:}
    printf '%s=%s\n' "$label" "$(cat /sys/class/net/$device/ifindex)"
done
printf 'ssh_connection=%s\n' "$SSH_CONNECTION"
""")
    root = fields(root_identity, {"boot", "br", "six", "five", "wan"})
    relay = fields(relay_identity,
                   {"boot", "six", "five", "wired", "ssh_connection"})
    ssh = relay.pop("ssh_connection").split()
    if len(ssh) != 4 or ssh[0] != "192.168.24.250" or \
       ssh[2:] != ["192.168.24.245", "22001"] or not ssh[1].isdigit():
        raise RuntimeError("relay_not_reached_over_eth5")
    for item in ("br", "six", "five", "wan"):
        if not root[item].isdigit():
            raise RuntimeError("root_ifindex_malformed")
    for item in ("six", "five", "wired"):
        if not relay[item].isdigit():
            raise RuntimeError("relay_ifindex_malformed")
    root["peer6"] = one_mac(remote(key, known_hosts, out, "root", "neighbor6",
                                   "ip neigh show 10.98.99.2 dev br-lan"))
    root["peer5"] = one_mac(remote(key, known_hosts, out, "root", "neighbor5",
                                   "ip neigh show 10.99.99.2 dev br-lan"))
    for flow, iface in (("6", "wmbhsta0"), ("5", "wmbhsta1")):
        status = remote(key, known_hosts, out, "relay", f"wpa{flow}",
                        "set -eu; status=$(wpa_cli -i " + iface +
                        " status); printf '%s\\n' \"$status\" | "
                        "sed -n '/^bssid=/p; /^freq=/p; /^wpa_state=/p'")
        values = fields(status, {"bssid", "freq", "wpa_state"})
        if not MAC.fullmatch(values["bssid"]):
            raise RuntimeError("relay_bssid_malformed")
        relay[f"bssid{flow}"] = values["bssid"].lower()
        relay[f"freq{flow}"] = values["freq"]
        relay[f"wpa{flow}"] = values["wpa_state"]
    for target, identity in (("root", root), ("relay", relay)):
        for label, command in (
            ("input", "iptables -w 2 -S INPUT"),
            ("custom", "iptables -w 2 -S input_rule"),
            ("rules", "ip -4 rule show"),
            ("tables", "ip -4 route show table all"),
        ):
            captured = remote(key, known_hosts, out, target, label, command)
            maxima = {"input": 16384, "custom": 4096,
                      "rules": 8192, "tables": 32768}
            if len(captured.encode()) > maxima[label]:
                raise RuntimeError(f"{target}_{label}_oversize")
            identity[label + "_sha"] = digest((captured + "\n").encode())
    return {"root": root, "relay": relay}


def verify(key: Path, known_hosts: Path, out: Path, source: Path, source_sha: str,
           approved: dict, fresh: dict) -> None:
    if fresh != approved:
        raise RuntimeError("approved_baseline_changed")
    script = source.read_bytes()
    if digest(script) != source_sha:
        raise RuntimeError("approved_readback_source_changed")
    (out / "readback-source.sha256").write_text(digest(script) + "\n")
    root = fresh["root"]
    relay = fresh["relay"]
    for target, args in (
        ("root", ["root", "before", root["boot"], root["br"], root["six"],
                  root["five"], root["wan"], root["peer6"], root["peer5"],
                  root["input_sha"], root["custom_sha"], root["rules_sha"],
                  root["tables_sha"]]),
        ("relay", ["relay", "before", relay["boot"], relay["six"],
                   relay["five"], relay["wired"], relay["bssid6"],
                   relay["bssid5"], relay["input_sha"], relay["custom_sha"],
                   relay["rules_sha"], relay["tables_sha"]]),
    ):
        command = "DUALFLOW_HOST_CALL_TIMEOUT_SEC=15 sh -s " + shlex.join(args)
        text = remote(key, known_hosts, out, target, "readback", command, script)
        if not text.endswith("dualflow_readback=passed"):
            raise RuntimeError(f"{target}_readback_incomplete")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("capture", "verify"))
    parser.add_argument("--key", type=Path,
                        default=Path("~/.ssh/wantastic_t2_lab_rsa").expanduser())
    parser.add_argument("--known-hosts", required=True, type=Path)
    parser.add_argument("--approved-known-hosts-sha256", required=True)
    parser.add_argument("--readback", type=Path,
                        default=Path(__file__).with_name("t2-dualflow-live-readback.sh"))
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--approved-baseline", type=Path)
    parser.add_argument("--approved-sha256")
    parser.add_argument("--approved-readback-sha256")
    args = parser.parse_args()
    if not args.key.is_file() or not args.readback.is_file():
        parser.error("key or readback source missing")
    if not SHA.fullmatch(args.approved_known_hosts_sha256):
        parser.error("dedicated known-hosts SHA-256 pin required")
    if args.mode == "verify" and (not args.approved_baseline or
                                  not args.approved_sha256 or
                                  not SHA.fullmatch(args.approved_sha256) or
                                  not args.approved_readback_sha256 or
                                  not SHA.fullmatch(args.approved_readback_sha256)):
        parser.error("verify requires approved baseline and readback SHA-256 pins")
    args.out.mkdir(mode=0o700, parents=True, exist_ok=False)
    try:
        known_hosts = pin_known_hosts(
            args.known_hosts, args.approved_known_hosts_sha256, args.out.resolve())
        approved = None
        if args.mode == "verify":
            raw = args.approved_baseline.read_bytes()
            if digest(raw) != args.approved_sha256:
                raise RuntimeError("approved_baseline_sha_mismatch")
            approved = json.loads(raw)
        key = args.key.resolve()
        fresh = baseline(key, known_hosts, args.out)
        if args.mode == "verify":
            verify(key, known_hosts, args.out, args.readback,
                   args.approved_readback_sha256, approved, fresh)
        data = json.dumps(fresh, sort_keys=True, indent=2).encode() + b"\n"
        (args.out / "candidate-baseline.json").write_bytes(data)
        (args.out / "candidate-baseline.sha256").write_text(digest(data) + "\n")
        (args.out / "RESULT.txt").write_text(args.mode + "=complete\n")
        return 0
    except Exception as error:
        (args.out / "RESULT.txt").write_text(f"incomplete={type(error).__name__}:{error}\n")
        return 2
    finally:
        manifest = []
        for path in sorted(args.out.iterdir()):
            if path.is_file() and path.name != "SHA256SUMS":
                manifest.append(f"{digest(path.read_bytes())}  {path.name}\n")
        (args.out / "SHA256SUMS").write_text("".join(manifest))


if __name__ == "__main__":
    sys.exit(main())
