#!/usr/bin/env python3
"""Bounded source-policy wired/radio path trial on the two T2 routers.

Only token-scoped /32 loopback addresses, rule pref 12026 and table 2026 are
changed. The routers' main/default routes, radio settings and carrier remain
untouched. A router-local timer reverts changes after host loss.
"""
import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import time

HERE = Path(__file__).resolve().parent
GUARD = HERE / "t2-policy-path-guard.sh"
HOST = {"root": "10.255.255.38", "relay": "10.255.255.39"}
SRC = {"root": "198.18.254.1", "relay": "198.18.254.2"}
DEST = {"root": SRC["relay"], "relay": SRC["root"]}
DEV = {"wired": {"root": "eth0", "relay": "eth0"},
       "radio": {"root": "br-lan", "relay": "wmbhsta0"}}
SSH_OPTS = ["-o", "NumberOfPasswordPrompts=1", "-o", "ConnectTimeout=5",
            "-o", "StrictHostKeyChecking=accept-new", "-o", "HostKeyAlgorithms=+ssh-rsa",
            "-o", "PubkeyAcceptedAlgorithms=+ssh-rsa",
            "-o", "KexAlgorithms=+diffie-hellman-group14-sha1"]


def run(argv, timeout=25):
    prefix = ["sshpass", "-e"] if os.environ.get("SSHPASS") else []
    result = subprocess.run(prefix + argv, text=True, capture_output=True, timeout=timeout)
    if result.returncode:
        raise RuntimeError(f"{argv[0]} rc={result.returncode}: {result.stderr.strip()}")
    return result.stdout.strip()


def ssh(role, command, timeout=25):
    return run(["ssh", *SSH_OPTS, f"root@{HOST[role]}", command], timeout)


def scp(role, source, target):
    return run(["scp", "-O", *SSH_OPTS, str(source), f"root@{HOST[role]}:{target}"], 45)


def guard(role, token, action, extra=""):
    if not re.fullmatch("[0-9a-f]{16}", token) or action not in {"preflight", "arm", "switch", "status", "cleanup"}:
        raise ValueError("unsafe guard request")
    if extra and extra not in {"120", "wired", "radio"}:
        raise ValueError("unsafe guard argument")
    args = f" {extra}" if extra else ""
    return ssh(role, f"sh /tmp/wmesh-policy-{token}/guard.sh {action} {role} {token}{args}", 35)


def snapshot(role):
    return ssh(role, "set -e; cat /proc/sys/kernel/random/boot_id; "
                     "ip -4 rule show; ip -4 route show table main; "
                     "ip -4 -o addr show dev lo; cat /sys/class/net/eth0/carrier; "
                     "ip -4 -o addr show dev eth0; "
                     "ip -4 -o addr show dev wmbhsta0 2>/dev/null || true; "
                     "ip -4 -o addr show dev br-lan 2>/dev/null || true")


def preflight(role, token):
    if "12026:" in snapshot(role):
        raise RuntimeError(f"{role} policy priority occupied")
    out = ssh(role, "set -e; ip -4 rule show; ip -4 route show table 2026 2>/dev/null || true; "
                    "ip -4 -o addr show dev lo; "
                    f"test ! -e /tmp/wmesh-policy-{token}; "
                    "test ! -L /tmp/wmesh-policy-" + token)
    if "198.18.254." in out or "12026:" in out:
        raise RuntimeError(f"{role} test endpoint or rule already present")
    radio_peer = "10.98.98.2" if role == "root" else "10.98.98.1"
    eth_peer = "192.168.24.252" if role == "root" else "192.168.24.250"
    ssh(role, f"ping -I {'10.98.98.1' if role == 'root' else '10.98.98.2'} -c 2 -W 1 -w 4 {radio_peer}")
    connected = ssh(role, "curl --noproxy '*' -sS -o /dev/null "
                          "-w '%{time_connect}' --max-time 3 --connect-timeout 2 "
                          f"http://{eth_peer}:22/ 2>/dev/null || true")
    if float(connected) <= 0:
        raise RuntimeError(f"{role} Ethernet peer TCP port 22 unreachable")


def tcp_probe(role):
    command = ("for n in 1 2 3 4 5; do "
               "curl --noproxy '*' -sS -o /dev/null -w 'connect=%{time_connect}\\n' "
               f"--interface {SRC[role]} --max-time 1 --connect-timeout 1 "
               f"http://{DEST[role]}:5201/ 2>&1 || true; done")
    output = ssh(role, command, 25)
    samples = [float(value.split("=", 1)[1]) for value in output.splitlines()
               if value.startswith("connect=")]
    if len(samples) != 5:
        raise RuntimeError(f"{role} incomplete TCP connect sample: {output}")
    return {"connect_seconds": samples, "successes": sum(x > 0 for x in samples),
            "attempts": 5, "raw": output}


def event(evidence, phase, value):
    evidence["events"].append({"utc": datetime.now(timezone.utc).isoformat(),
                               "phase": phase, "value": value})


def trial(output):
    token = secrets.token_hex(8)
    evidence = {"token": token, "start_utc": datetime.now(timezone.utc).isoformat(),
                "test_addresses": SRC, "policy_table": 2026, "policy_priority": 12026,
                "events": [], "result": "incomplete"}
    staged = []
    try:
        for role in HOST:
            preflight(role, token)
            evidence.setdefault("before", {})[role] = snapshot(role)
        for role in HOST:
            remote = f"/tmp/wmesh-policy-{token}"
            ssh(role, f"mkdir -m 700 {remote}")
            staged.append(role)
            scp(role, GUARD, remote + "/guard.sh")
            guard(role, token, "preflight")
            guard(role, token, "arm", "120")
            event(evidence, f"{role}_armed", guard(role, token, "status"))
        for phase in ("wired", "radio", "wired"):
            for role in HOST:
                event(evidence, f"{phase}_{role}_switch", guard(role, token, "switch", phase))
            for role in HOST:
                status = guard(role, token, "status")
                if f" dev {DEV[phase][role]} " not in status:
                    raise RuntimeError(f"{role} route did not select {phase}")
                event(evidence, f"{phase}_{role}_status", status)
            for role in HOST:
                sample = tcp_probe(role)
                event(evidence, f"{phase}_{role}_tcp", sample)
                if sample["successes"] != sample["attempts"]:
                    raise RuntimeError(f"{phase} {role} TCP path failed: {sample['successes']}/5")
        evidence["result"] = "wired_radio_wired_source_policy_pass"
    except BaseException as exc:
        evidence["result"] = "failed"
        evidence["error"] = str(exc)
        raise
    finally:
        for role in reversed(staged):
            try:
                event(evidence, f"{role}_cleanup", guard(role, token, "cleanup"))
            except Exception as exc:
                evidence.setdefault("cleanup_errors", {})[role] = str(exc)
        for role in HOST:
            try:
                after = snapshot(role)
                evidence.setdefault("after", {})[role] = after
                if role in evidence.get("before", {}) and after != evidence["before"][role]:
                    evidence.setdefault("baseline_drift", []).append(role)
                # The exact token directory contains only this trial's files.
                ssh(role, f"if test -d /tmp/wmesh-policy-{token} && "
                          f"test ! -e /tmp/wmesh-policy-{token}/state/active; "
                          f"then rm -rf /tmp/wmesh-policy-{token}; fi")
            except Exception as exc:
                evidence.setdefault("postcheck_errors", {})[role] = str(exc)
        if evidence.get("cleanup_errors") or evidence.get("postcheck_errors") or evidence.get("baseline_drift"):
            evidence["result"] = "failed_postcheck"
        evidence["end_utc"] = datetime.now(timezone.utc).isoformat()
        output.parent.mkdir(parents=True, exist_ok=True)
        output.write_text(json.dumps(evidence, indent=2, sort_keys=True) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--execute", action="store_true")
    parser.add_argument("--output", type=Path, default=Path("build/t2-policy-path-trial.json"))
    args = parser.parse_args()
    if not args.execute:
        print(json.dumps({"mode": "dry_run", "guard": str(GUARD), "roles": HOST,
                          "source_endpoints": SRC, "policy_table": 2026, "policy_priority": 12026}, indent=2))
        return
    trial(args.output)


if __name__ == "__main__":
    main()
