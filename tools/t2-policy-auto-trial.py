#!/usr/bin/env python3
"""Automatic isolated wired-to-radio policy trial with source-bound probes."""
import argparse
import csv
from datetime import datetime, timezone
import importlib.util
import io
import json
from pathlib import Path
import secrets
import statistics
import time

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("policy_base", HERE / "t2-policy-path-trial.py")
base = importlib.util.module_from_spec(spec)
spec.loader.exec_module(base)
PROBE = HERE.parent / "build" / "t2-policy-connect-arm64"


def event(evidence, name, value):
    evidence["events"].append({"utc": datetime.now(timezone.utc).isoformat(),
                               "name": name, "value": value})


def fault(token, action):
    if action not in ("fault-on", "fault-off"):
        raise ValueError("unsafe fault action")
    return base.ssh("relay", f"sh /tmp/wmesh-policy-{token}/guard.sh {action} relay {token}")


def probe(token, source, count=1):
    if source not in ("198.18.254.2", "198.18.254.3") or count not in (1, 3):
        raise ValueError("unsafe probe")
    path = f"/tmp/wmesh-policy-{token}/connect"
    output = base.ssh("relay", f"{path} -source {source} -dest 198.18.254.1:5201 "
                               f"-count {count} -interval 100ms -timeout 100ms", 10)
    rows = list(csv.DictReader(io.StringIO(output)))
    if len(rows) != count:
        raise RuntimeError("incomplete probe: " + output)
    return [row["ok"] == "1" for row in rows]


def summarize(rows):
    if len(rows) != 350:
        raise RuntimeError(f"stream has {len(rows)} samples; expected 350")
    good = [row["ok"] == "1" for row in rows]
    if not all(good[:15]) or not all(good[-15:]):
        raise RuntimeError("stream baseline or final segment unhealthy")
    gaps = []
    i = 0
    while i < len(rows):
        if good[i]:
            i += 1
            continue
        first = i
        while i < len(rows) and not good[i]:
            i += 1
        if i == len(rows):
            raise RuntimeError("stream never recovered")
        gaps.append({"failed_attempts": i - first,
                     "first_failed_ms": float(rows[first]["elapsed_ms"]),
                     "next_success_ms": float(rows[i]["elapsed_ms"]),
                     "interruption_ms": round(float(rows[i]["elapsed_ms"]) -
                                              float(rows[first]["elapsed_ms"]), 3)})
    if not gaps:
        raise RuntimeError("induced fault did not interrupt stream")
    latency = [float(row["connect_ms"]) for row in rows if row["ok"] == "1"]
    return {"attempts": len(rows), "successes": sum(good), "failures": len(rows)-sum(good),
            "gaps": gaps, "longest_interruption_ms": max(g["interruption_ms"] for g in gaps),
            "median_success_connect_ms": statistics.median(latency)}


def trial(output, sockets=None):
    token = secrets.token_hex(8)
    evidence = {"token": token, "start_utc": datetime.now(timezone.utc).isoformat(),
                "result": "incomplete", "events": [],
                "fault_scope": "relay eth0 OUTPUT TCP/5201, source .2/.3 to root .1 only"}
    staged = []
    original_ssh = base.ssh
    try:
        if not PROBE.is_file():
            raise RuntimeError("ARM64 probe binary missing")
        for role in base.HOST:
            base.preflight(role, token)
            evidence.setdefault("before", {})[role] = base.snapshot(role)
        for role in base.HOST:
            path = f"/tmp/wmesh-policy-{token}"
            base.ssh(role, f"mkdir -m 700 {path}")
            staged.append(role)
            base.scp(role, base.GUARD, path + "/guard.sh")
            base.guard(role, token, "preflight")
        path = f"/tmp/wmesh-policy-{token}"
        base.scp("relay", PROBE, path + "/connect")
        base.ssh("relay", f"chmod 700 {path}/connect")
        if sockets:
            for role in base.HOST:
                base.run(["ssh", "-S", str(sockets[role]), "-o", "BatchMode=yes",
                          f"root@{base.HOST[role]}", "cat /proc/sys/kernel/random/boot_id"], 10)
            def fast_ssh(role, command, timeout=25):
                return base.run(["ssh", "-S", str(sockets[role]), "-o", "BatchMode=yes",
                                 f"root@{base.HOST[role]}", command], timeout)
            base.ssh = fast_ssh
        for role in base.HOST:
            base.ssh(role, f"sh {path}/guard.sh arm {role} {token} 180 auto", 35)
            event(evidence, role + "_armed", base.guard(role, token, "status"))
        if not all(probe(token, "198.18.254.3", 3)):
            raise RuntimeError("pinned wired health probe failed at baseline")
        if not all(probe(token, "198.18.254.2", 3)):
            raise RuntimeError("primary wired path failed at baseline")
        base.ssh("relay", f"nohup {path}/connect -source 198.18.254.2 "
                          "-dest 198.18.254.1:5201 -count 350 -interval 100ms "
                          f"-timeout 80ms > {path}/stream.csv 2> {path}/stream.err "
                          f"</dev/null & echo $! > {path}/stream.pid")
        time.sleep(2)
        event(evidence, "fault_on", fault(token, "fault-on"))
        misses = 0
        for _ in range(10):
            healthy = probe(token, "198.18.254.3")[0]
            event(evidence, "wired_health_down", healthy)
            misses = 0 if healthy else misses + 1
            if misses >= 2:
                break
            time.sleep(.5)
        else:
            raise RuntimeError("two failed wired-health samples not observed")
        for role in base.HOST:
            event(evidence, role + "_radio_switch", base.guard(role, token, "switch", "radio"))
        if not all(probe(token, "198.18.254.2", 3)):
            raise RuntimeError("radio did not restore primary path")
        time.sleep(3)
        event(evidence, "fault_off", fault(token, "fault-off"))
        stable = 0
        for _ in range(10):
            healthy = probe(token, "198.18.254.3")[0]
            event(evidence, "wired_health_return", healthy)
            stable = stable + 1 if healthy else 0
            if stable >= 4:
                break
            time.sleep(.5)
        else:
            raise RuntimeError("four successful wired-health samples not observed")
        for role in base.HOST:
            event(evidence, role + "_wired_restore", base.guard(role, token, "switch", "wired"))
        if not all(probe(token, "198.18.254.2", 3)):
            raise RuntimeError("wired did not restore primary path")
        for _ in range(40):
            if int(base.ssh("relay", f"wc -l < {path}/stream.csv")) >= 351:
                break
            time.sleep(1)
        else:
            raise RuntimeError("continuous stream did not finish")
        raw = base.ssh("relay", f"cat {path}/stream.csv", 35)
        evidence["stream"] = list(csv.DictReader(io.StringIO(raw)))
        evidence["summary"] = summarize(evidence["stream"])
        evidence["qualification"] = {
            "functional_path_selection": True,
            "interruption_target_ms": 5000,
            "interruption_target_met": evidence["summary"]["longest_interruption_ms"] <= 5000,
        }
        evidence["result"] = ("functional_and_interruption_target_pass"
                              if evidence["qualification"]["interruption_target_met"]
                              else "functional_pass_interruption_target_fail")
    except BaseException as exc:
        evidence["result"] = "failed"
        evidence["error"] = str(exc)
        raise
    finally:
        if "relay" in staged:
            try:
                fault(token, "fault-off")
            except Exception:
                pass
        for role in reversed(staged):
            try:
                event(evidence, role + "_cleanup", base.guard(role, token, "cleanup"))
            except Exception as exc:
                evidence.setdefault("cleanup_errors", {})[role] = str(exc)
        for role in base.HOST:
            try:
                after = base.snapshot(role)
                evidence.setdefault("after", {})[role] = after
                if role in evidence.get("before", {}) and after != evidence["before"][role]:
                    evidence.setdefault("baseline_drift", []).append(role)
                base.ssh(role, f"if test -d /tmp/wmesh-policy-{token} && "
                               f"test ! -e /tmp/wmesh-policy-{token}/state/active; "
                               f"then rm -rf /tmp/wmesh-policy-{token}; fi")
            except Exception as exc:
                evidence.setdefault("postcheck_errors", {})[role] = str(exc)
        base.ssh = original_ssh
        if evidence.get("cleanup_errors") or evidence.get("postcheck_errors") or evidence.get("baseline_drift"):
            evidence["result"] = "failed_postcheck"
        evidence["end_utc"] = datetime.now(timezone.utc).isoformat()
        output.parent.mkdir(parents=True, exist_ok=True)
        output.write_text(json.dumps(evidence, indent=2, sort_keys=True) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--execute", action="store_true")
    parser.add_argument("--output", type=Path, default=Path("build/t2-policy-auto-trial.json"))
    parser.add_argument("--root-socket", type=Path)
    parser.add_argument("--relay-socket", type=Path)
    args = parser.parse_args()
    if not args.execute:
        print(json.dumps({"mode": "dry_run", "guard_seconds": 180,
                          "fault": "relay eth0 test-flow TCP/5201 OUTPUT only"}, indent=2))
        return
    if bool(args.root_socket) != bool(args.relay_socket):
        parser.error("provide both SSH control sockets or neither")
    sockets = {"root": args.root_socket, "relay": args.relay_socket} if args.root_socket else None
    trial(args.output, sockets)


if __name__ == "__main__":
    main()
