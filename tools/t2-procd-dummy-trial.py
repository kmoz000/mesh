#!/usr/bin/env python3
"""QSDK procd late-registration fault trial for a unique disposable service.

The guarded trial uses a tmpfs service and never changes production wmeshd.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tempfile
import time


HERE = Path(__file__).resolve().parent
GUARD = HERE / "t2-procd-dummy-guard.sh"
NODES = {"root": "10.255.255.38", "relay": "10.255.255.39"}
SSH_OPTS = ["-o", "NumberOfPasswordPrompts=1", "-o", "ConnectTimeout=5",
            "-o", "StrictHostKeyChecking=accept-new", "-o", "HostKeyAlgorithms=+ssh-rsa",
            "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa",
            "-o", "KexAlgorithms=+diffie-hellman-group14-sha1"]


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def digest_json(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def run(argv, timeout=20):
    result = subprocess.run(argv, text=True, capture_output=True, timeout=timeout)
    if result.returncode:
        raise RuntimeError(f"{argv[0]} exited {result.returncode}: {result.stderr.strip()}")
    return result.stdout.strip()


def ssh(role, command, timeout=20):
    prefix = ["sshpass", "-e"] if os.environ.get("SSHPASS") else []
    return run(prefix + ["ssh", *SSH_OPTS, f"root@{NODES[role]}", command], timeout)


def scp(role, source, target):
    prefix = ["sshpass", "-e"] if os.environ.get("SSHPASS") else []
    run(prefix + ["scp", "-O", "-C", *SSH_OPTS, str(source), f"root@{NODES[role]}:{target}"], 60)


def list_service(role, name):
    if not re.fullmatch(r"cameshd-procd-trial-[0-9a-f]{16}", name):
        raise ValueError("unsafe service name")
    raw = ssh(role, f'''ubus call service list '{{"name":"{name}","verbose":true}}' ''')
    parsed = json.loads(raw)
    if not isinstance(parsed, dict) or set(parsed) - {name}:
        raise RuntimeError("unexpected procd readback")
    return parsed


def record(evidence, phase, value):
    evidence["events"].append({"utc": datetime.now(timezone.utc).isoformat(),
                               "phase": phase, "value": value})


def preflight(role, name, evidence):
    output = ssh(role, "set -e; command -v ubus; command -v flock; "
                       "awk '$2==\"/tmp\" && $3==\"tmpfs\" {found=1} END{exit !found}' /proc/mounts; "
                       "cat /proc/sys/kernel/random/boot_id; "
                       "sha256sum /usr/sbin/wmeshd /etc/init.d/wmeshd")
    lines = output.splitlines()
    if len(lines) != 5 or not re.fullmatch(r"[0-9a-f-]{36}", lines[2]):
        raise RuntimeError("incomplete dummy trial preflight")
    if list_service(role, name):
        raise RuntimeError("dummy procd service already exists")
    evidence["boot_id"] = lines[2]
    evidence["baseline_hashes"] = lines[3:]
    evidence["production_before"] = production_snapshot(role)
    record(evidence, "preflight_absent", {})


def stage(role, token, helper):
    remote = f"/tmp/cameshd-procd-dummy-{token}"
    ssh(role, stage_init_command(remote, 180))
    scp(role, GUARD, remote + "/guard.sh")
    scp(role, helper, remote + "/guard-exec")
    ssh(role, f"chmod 700 {remote}/guard.sh {remote}/guard-exec")
    if ssh(role, f"sha256sum {remote}/guard-exec").split()[0] != sha(helper):
        raise RuntimeError("staged dummy guard helper digest drift")
    hashes = ssh(role, f"sha256sum {remote}/guard.sh").splitlines()
    if len(hashes) != 1 or hashes[0].split()[0] != sha(GUARD):
        raise RuntimeError("staged dummy rollback tool digest drift")


def stage_init_command(remote, seconds):
    if not re.fullmatch(r"/tmp/cameshd-procd-dummy-[0-9a-f]{16}", remote):
        raise ValueError("unsafe staging directory")
    if seconds < 1 or seconds > 180:
        raise ValueError("unsafe staging timeout")
    token = remote.rsplit("-", 1)[1]
    guard_hash = sha(GUARD)
    # Timer starts before mkdir. Any SSH loss after mkdir leaves its cleanup
    # process alive; no persistent path is written at any stage.
    return (f"set -e; test ! -e {remote}; test ! -L {remote}; "
            f"nohup sh -c 'sleep {seconds}; if test -f {remote}/active; then "
            f"if test -f {remote}/guard.sh; then got=$(sha256sum {remote}/guard.sh); "
            f"if test \"${{got%% *}}\" = {guard_hash}; then "
            f"until sh {remote}/guard.sh stage-watch {token}; do sleep 1; done; fi; fi; "
            f"elif test ! -L {remote}; then rm -rf {remote}; fi' "
            f"</dev/null >/dev/null 2>&1 & "
            f"mkdir -m 700 {remote}; awk '{{print int($1)}}' /proc/uptime > {remote}/stage_start")


def guard(role, action, token, *args):
    if action not in {"preflight", "arm", "status", "cleanup", "late-start", "late-clear", "service-set", "service-delete"} or not re.fullmatch(r"[0-9a-f]{16}", token):
        raise ValueError("unsafe dummy guard command")
    if any(not re.fullmatch(r"[0-9]+", value) for value in args):
        raise ValueError("unsafe dummy guard argument")
    return ssh(role, f"sh /tmp/cameshd-procd-dummy-{token}/guard.sh " + " ".join((action, token, *args)), 30)


def production_snapshot(role):
    raw = ssh(role, "ubus call service list '{\"name\":\"wmeshd\",\"verbose\":true}'")
    service = json.loads(raw)
    if set(service) != {"wmeshd"}:
        raise RuntimeError("production procd service shape changed")
    instances = service["wmeshd"].get("instances", {})
    if set(instances) != {"instance1"}:
        raise RuntimeError("production procd instances changed")
    instance = instances["instance1"]
    pid = instance.get("pid")
    command = instance.get("command")
    if instance.get("running") is not True or type(pid) is not int or pid < 2 or not isinstance(command, list) or command[0] != "/usr/sbin/wmeshd":
        raise RuntimeError("production procd instance unhealthy")
    exe = ssh(role, f"readlink /proc/{pid}/exe")
    if exe != "/usr/sbin/wmeshd":
        raise RuntimeError("production process executable changed")
    probes = ssh(role, "set -e; df -k /overlay; cat /proc/net/wireless; "
                       "ip route get 10.255.255.38; "
                       "sha256sum /usr/sbin/wmeshd /etc/init.d/wmeshd")
    return {"pid": pid, "exe": exe, "command_sha256": digest_json(command),
            "env_sha256": digest_json(instance.get("env")),
            "respawn_sha256": digest_json(instance.get("respawn")),
            "read_only_probes": probes}


def service_set(role, name, seconds):
    if not re.fullmatch(r"cameshd-procd-trial-[0-9a-f]{16}", name) or seconds not in (20, 30):
        raise ValueError("unsafe dummy service specification")
    return guard(role, "service-set", name.rsplit("-", 1)[1], str(seconds))


def service_delete(role, name):
    if not re.fullmatch(r"cameshd-procd-trial-[0-9a-f]{16}", name):
        raise ValueError("unsafe dummy service name")
    return guard(role, "service-delete", name.rsplit("-", 1)[1])


def delayed_set(role, token, name, delay):
    if delay not in (3, 16) or not re.fullmatch(r"[0-9a-f]{16}", token):
        raise ValueError("unsafe dummy delayed-set request")
    remote = f"/tmp/cameshd-procd-dummy-{token}"
    payload = json.dumps({"name": name, "instances": {"instance1": {"command": ["/bin/sleep", "30"]}}},
                         separators=(",", ":"))
    with tempfile.NamedTemporaryFile(mode="w", prefix="cameshd-dummy-late-", delete=True) as file:
        file.write(f"#!/bin/sh\nsleep {delay}\nubus call service set '{payload}'\n")
        file.flush()
        scp(role, file.name, remote + f"/late-{delay}.sh")
    ssh(role, f"chmod 700 {remote}/late-{delay}.sh")
    guard(role, "late-start", token, str(delay))


def absent_fence(role, token, name, seconds, expect_late):
    remote = f"/tmp/cameshd-procd-dummy-{token}/guard-exec"
    started = time.monotonic()
    result = subprocess.run((["sshpass", "-e"] if os.environ.get("SSHPASS") else []) +
                            ["ssh", *SSH_OPTS, f"root@{NODES[role]}",
                             f"{remote} fence-absent {name} {seconds}"],
                            text=True, capture_output=True, timeout=seconds + 10)
    if expect_late and (result.returncode == 0 or "late dummy procd registration observed" not in result.stderr):
        raise RuntimeError("short-delay late registration did not trip procd fence")
    if not expect_late and result.returncode:
        raise RuntimeError("long-delay registration arrived inside ten-second fence: " + result.stderr.strip())
    return {"returncode": result.returncode, "stderr": result.stderr.strip(),
            "elapsed_seconds": round(time.monotonic() - started, 3)}


def wait_registered(role, name, timeout=10):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        current = list_service(role, name)
        if name in current:
            return current
        time.sleep(.25)
    raise RuntimeError("delayed dummy registration not visible before deadline")


def cleanup_tools(role, token, name, evidence):
    try:
        guard(role, "cleanup", token)
    finally:
        if list_service(role, name):
            raise RuntimeError("dummy service remains after cleanup")
    # The local guard removes every owned file after exact-hash checks.
    ssh(role, f"test ! -e /tmp/cameshd-procd-dummy-{token}")
    record(evidence, "postcleanup_absent", list_service(role, name))
    evidence["production_after"] = production_snapshot(role)
    before = evidence["production_before"]
    after = evidence["production_after"]
    for key in ("pid", "exe", "command_sha256", "env_sha256", "respawn_sha256"):
        if before[key] != after[key]:
            raise RuntimeError("production service changed during dummy trial: " + key)


def trial(role, output, helper):
    token = secrets.token_hex(8)
    name = f"cameshd-procd-trial-{token}"
    evidence = {"role": role, "host": NODES[role], "token": token, "service": name,
                "guard_sha256": sha(GUARD), "events": []}
    try:
        preflight(role, name, evidence)
        stage(role, token, helper)
        guard(role, "preflight", token)
        guard(role, "arm", token, "60")
        record(evidence, "guard_armed", guard(role, "status", token))
        service_set(role, name, 20)
        current = list_service(role, name)
        if name not in current:
            raise RuntimeError("dummy service did not register")
        record(evidence, "dummy_registered", current)
        service_delete(role, name)
        if list_service(role, name):
            raise RuntimeError("dummy service delete not visible")
        record(evidence, "dummy_deleted", {})
        record(evidence, "short_late_launch_begin", {})
        delayed_set(role, token, name, 3)
        record(evidence, "short_fence_begin", {})
        record(evidence, "short_fence", absent_fence(role, token, name, 10, expect_late=True))
        if name not in list_service(role, name):
            raise RuntimeError("short-delay late registration not visible")
        guard(role, "late-clear", token)
        service_delete(role, name)
        record(evidence, "long_late_launch_begin", {})
        delayed_set(role, token, name, 16)
        record(evidence, "long_fence_begin", {})
        record(evidence, "long_fence", absent_fence(role, token, name, 10, expect_late=False))
        wait_registered(role, name)
        guard(role, "late-clear", token)
        record(evidence, "post_window_late_registration", list_service(role, name))
        cleanup_tools(role, token, name, evidence)
        evidence["result"] = "dummy_late_registration_detected_and_cleaned"
    except BaseException as exc:
        evidence["result"] = "failed"
        evidence["error"] = str(exc)
        try:
            guard(role, "cleanup", token)
        except Exception as rollback_exc:
            evidence["cleanup_error"] = str(rollback_exc)
        raise
    finally:
        output.parent.mkdir(parents=True, exist_ok=True)
        output.write_text(json.dumps(evidence, indent=2, sort_keys=True) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--role", choices=NODES, default="relay")
    parser.add_argument("--output", type=Path, default=Path("build/t2-procd-dummy-trial.json"))
    parser.add_argument("--helper", type=Path, help="exact ARM64 cameshd-guard-exec from a verified CI archive")
    parser.add_argument("--helper-sha256", help="expected SHA-256 from the exact CI BUILD.txt")
    parser.add_argument("--execute", action="store_true")
    args = parser.parse_args()
    plan = {"role": args.role, "host": NODES[args.role], "guard_sha256": sha(GUARD),
            "timer_seconds": 60, "staging_timer_seconds": 180,
            "service_prefix": "cameshd-procd-trial-", "production_services_mutated": []}
    if not args.execute:
        print(json.dumps({"mode": "dry_run", "plan": plan}, indent=2))
        return
    if args.helper is None or not args.helper.is_file():
        parser.error("--execute requires --helper from an exact verified CI archive")
    if args.helper_sha256 is None or not re.fullmatch(r"[0-9a-f]{64}", args.helper_sha256):
        parser.error("--execute requires --helper-sha256 from the exact CI BUILD.txt")
    if sha(args.helper) != args.helper_sha256:
        parser.error("--execute helper SHA-256 differs from exact CI BUILD.txt")
    trial(args.role, args.output, args.helper)


if __name__ == "__main__":
    main()
