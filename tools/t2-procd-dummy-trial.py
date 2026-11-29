#!/usr/bin/env python3
"""QSDK procd late-registration fault trial for a unique disposable service.

Dry-run only until the router-local timer/boot cleanup receives independent
review. It never references or changes the production wmeshd service.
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
BOOT = HERE / "t2-procd-dummy-boot.sh"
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
    run(prefix + ["scp", "-O", *SSH_OPTS, str(source), f"root@{NODES[role]}:{target}"], 30)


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
    output = ssh(role, "set -e; command -v ubus; command -v flock; cat /proc/sys/kernel/random/boot_id; "
                       "test ! -e /etc/cameshd-procd-dummy.active; "
                       "test ! -L /etc/cameshd-procd-dummy.active; "
                       "test ! -e /root/t2-procd-dummy-guard.sh; "
                       "test ! -L /root/t2-procd-dummy-guard.sh; "
                       "test ! -e /etc/init.d/cameshd-procd-dummy-cleanup; "
                       "test ! -L /etc/init.d/cameshd-procd-dummy-cleanup; "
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
    scp(role, GUARD, "/tmp/t2-procd-dummy-guard.sh")
    scp(role, BOOT, "/tmp/t2-procd-dummy-boot.sh")
    ssh(role, "set -e; test ! -e /etc/cameshd-procd-dummy.active; "
              "test ! -L /etc/cameshd-procd-dummy.active; "
              "test ! -e /root/t2-procd-dummy-guard.sh; "
              "test ! -L /root/t2-procd-dummy-guard.sh; "
              "test ! -e /etc/init.d/cameshd-procd-dummy-cleanup; "
              "test ! -L /etc/init.d/cameshd-procd-dummy-cleanup; "
              "cp /tmp/t2-procd-dummy-guard.sh /root/t2-procd-dummy-guard.sh; "
              "chmod 700 /root/t2-procd-dummy-guard.sh; "
              "cp /tmp/t2-procd-dummy-boot.sh /etc/init.d/cameshd-procd-dummy-cleanup; "
              "chmod 755 /etc/init.d/cameshd-procd-dummy-cleanup; "
              "/etc/init.d/cameshd-procd-dummy-cleanup enable; sync")
    remote = f"/tmp/cameshd-procd-dummy-{token}"
    ssh(role, f"mkdir -m 700 {remote}")
    scp(role, helper, remote + "/guard-exec")
    ssh(role, f"chmod 700 {remote}/guard-exec")
    if ssh(role, f"sha256sum {remote}/guard-exec").split()[0] != sha(helper):
        raise RuntimeError("staged dummy guard helper digest drift")
    hashes = ssh(role, "sha256sum /root/t2-procd-dummy-guard.sh /etc/init.d/cameshd-procd-dummy-cleanup").splitlines()
    if len(hashes) != 2 or [line.split()[0] for line in hashes] != [sha(GUARD), sha(BOOT)]:
        raise RuntimeError("staged dummy rollback tool digest drift")


def guard(role, action, token, *args):
    if action not in {"preflight", "arm", "status", "cleanup", "late-start", "late-clear"} or not re.fullmatch(r"[0-9a-f]{16}", token):
        raise ValueError("unsafe dummy guard command")
    if any(not re.fullmatch(r"[0-9]+", value) for value in args):
        raise ValueError("unsafe dummy guard argument")
    return ssh(role, "sh /root/t2-procd-dummy-guard.sh " + " ".join((action, token, *args)), 30)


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
    payload = json.dumps({"name": name, "instances": {"instance1": {"command": ["/bin/sleep", str(seconds)]}}},
                         separators=(",", ":"))
    return ssh(role, "ubus call service set '" + payload + "'")


def service_delete(role, name):
    if not re.fullmatch(r"cameshd-procd-trial-[0-9a-f]{16}", name):
        raise ValueError("unsafe dummy service name")
    return ssh(role, f'''ubus call service delete '{{"name":"{name}"}}' ''')


def delayed_set(role, token, name, delay):
    if delay not in (3, 12) or not re.fullmatch(r"[0-9a-f]{16}", token):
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
    result = subprocess.run((["sshpass", "-e"] if os.environ.get("SSHPASS") else []) +
                            ["ssh", *SSH_OPTS, f"root@{NODES[role]}",
                             f"{remote} fence-absent {name} {seconds}"],
                            text=True, capture_output=True, timeout=seconds + 10)
    if expect_late and (result.returncode == 0 or "late dummy procd registration observed" not in result.stderr):
        raise RuntimeError("short-delay late registration did not trip procd fence")
    if not expect_late and result.returncode:
        raise RuntimeError("long-delay registration arrived inside ten-second fence: " + result.stderr.strip())
    return {"returncode": result.returncode, "stderr": result.stderr.strip()}


def cleanup_tools(role, token, name, evidence):
    try:
        guard(role, "cleanup", token)
    finally:
        if list_service(role, name):
            raise RuntimeError("dummy service remains after cleanup")
    # The local guard removes every owned file after exact-hash checks.
    ssh(role, "set -e; test ! -e /etc/cameshd-procd-dummy.active; "
              "test ! -e /root/t2-procd-dummy-guard.sh; "
              "test ! -e /etc/init.d/cameshd-procd-dummy-cleanup; "
              f"test ! -e /root/cameshd-procd-dummy-{token}; "
              f"test ! -e /tmp/cameshd-procd-dummy-{token}")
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
                "guard_sha256": sha(GUARD), "boot_hook_sha256": sha(BOOT), "events": []}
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
        delayed_set(role, token, name, 3)
        record(evidence, "short_fence", absent_fence(role, token, name, 10, expect_late=True))
        if name not in list_service(role, name):
            raise RuntimeError("short-delay late registration not visible")
        guard(role, "late-clear", token)
        service_delete(role, name)
        delayed_set(role, token, name, 12)
        record(evidence, "long_fence", absent_fence(role, token, name, 10, expect_late=False))
        time.sleep(3)
        if name not in list_service(role, name):
            raise RuntimeError("post-window registration not visible")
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
    parser.add_argument("--execute", action="store_true")
    args = parser.parse_args()
    plan = {"role": args.role, "host": NODES[args.role], "guard_sha256": sha(GUARD),
            "boot_hook_sha256": sha(BOOT), "timer_seconds": 60,
            "service_prefix": "cameshd-procd-trial-", "production_services_mutated": []}
    if not args.execute:
        print(json.dumps({"mode": "dry_run", "plan": plan}, indent=2))
        return
    raise RuntimeError("unqualified_dummy_trial: independent review of timer, boot cleanup, and exact absent-service gates required")
    if args.helper is None or not args.helper.is_file():
        parser.error("--execute requires --helper from an exact verified CI archive")
    trial(args.role, args.output, args.helper)


if __name__ == "__main__":
    main()
