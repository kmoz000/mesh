#!/usr/bin/env python3
"""Three bounded router-local automatic policy-path failover cycles on T2s."""
import argparse
import csv
from datetime import datetime, timezone
import importlib.util
import io
import json
from pathlib import Path
import secrets
import subprocess
import time

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("policy_base", HERE / "t2-policy-path-trial.py")
base = importlib.util.module_from_spec(spec)
spec.loader.exec_module(base)
CONNECT = HERE.parent / "build" / "t2-policy-connect-arm64"
CONTROLLER = HERE.parent / "build" / "t2-policy-local-controller-arm64"
HEALTH = {"root": ("198.18.254.4", "198.18.254.2:5201"),
          "relay": ("198.18.254.3", "198.18.254.1:5201")}
PRIMARY = {"root": ("198.18.254.1", "198.18.254.2:5201"),
           "relay": ("198.18.254.2", "198.18.254.1:5201")}


def event(data, name, value):
    data["events"].append({"utc": datetime.now(timezone.utc).isoformat(),
                           "name": name, "value": value})


def parse_rows(text):
    return list(csv.DictReader(io.StringIO(text)))


def summary(rows):
    if len(rows) != 600 or not all(row["ok"] == "1" for row in rows[:15]+rows[-15:]):
        raise RuntimeError("stream count or baseline/final health failed")
    good = [row["ok"] == "1" for row in rows]
    gaps = []
    i = 0
    while i < len(rows):
        if good[i]:
            i += 1
            continue
        first = i
        while i < len(rows) and not good[i]:
            i += 1
        if i >= len(rows):
            raise RuntimeError("stream never recovered")
        gaps.append({"failed_attempts": i-first,
                     "start_ms": float(rows[first]["elapsed_ms"]),
                     "end_ms": float(rows[i]["elapsed_ms"]),
                     "interruption_ms": round(float(rows[i]["elapsed_ms"]) -
                                              float(rows[first]["elapsed_ms"]), 3)})
    return {"attempts": len(rows), "successes": sum(good), "failures": len(rows)-sum(good),
            "gaps": gaps, "max_interruption_ms": max((g["interruption_ms"] for g in gaps), default=0)}


def run(output, provided_sockets=None):
    token = secrets.token_hex(8)
    data = {"token": token, "start_utc": datetime.now(timezone.utc).isoformat(),
            "result": "incomplete", "events": [], "cycles": 3,
            "controller_location": "router-local root and relay",
            "fault_scope": "each eth0 OUTPUT exact synthetic sources/destination TCP/5201 only"}
    staged = []
    attempted_arm = []
    sockets = provided_sockets or {role: f"/tmp/wmesh-policy-local-{token}-{role}"
                                   for role in base.HOST}
    original_ssh = base.ssh
    original_scp = base.scp
    try:
        if not CONNECT.is_file() or not CONTROLLER.is_file():
            raise RuntimeError("ARM64 probe/controller binary missing")
        if provided_sockets:
            def fast_ssh(role, command, timeout=25):
                return base.run(["ssh", "-S", str(sockets[role]), "-o", "BatchMode=yes",
                                 f"root@{base.HOST[role]}", command], timeout)
            def fast_scp(role, source, target):
                return base.run(["scp", "-O", "-C", "-o", f"ControlPath={sockets[role]}",
                                 "-o", "BatchMode=yes", str(source),
                                 f"root@{base.HOST[role]}:{target}"], 45)
            base.ssh, base.scp = fast_ssh, fast_scp
        for role in base.HOST:
            base.preflight(role, token)
            data.setdefault("before", {})[role] = base.snapshot(role)
        for role in base.HOST:
            path = f"/tmp/wmesh-policy-{token}"
            base.ssh(role, f"mkdir -m 700 {path}")
            staged.append(role)
            base.scp(role, base.GUARD, path+"/guard.sh")
            base.scp(role, CONNECT, path+"/connect")
            base.scp(role, CONTROLLER, path+"/controller")
            base.ssh(role, f"chmod 700 {path}/connect {path}/controller")
            base.guard(role, token, "preflight")
        if not provided_sockets:
            for role in base.HOST:
                base.run(["ssh", "-fNM", "-o", "ControlPersist=180",
                          "-o", "StrictHostKeyChecking=yes", "-o", "HostKeyAlgorithms=+ssh-rsa",
                          "-o", "ConnectTimeout=6", "-S", sockets[role],
                          f"root@{base.HOST[role]}"], 15)
            def fast_ssh(role, command, timeout=25):
                return base.run(["ssh", "-S", sockets[role], "-o", "BatchMode=yes",
                                 f"root@{base.HOST[role]}", command], timeout)
            base.ssh = fast_ssh
        for role in base.HOST:
            path = f"/tmp/wmesh-policy-{token}"
            attempted_arm.append(role)
            base.ssh(role, f"sh {path}/guard.sh arm {role} {token} 180 local", 35)
            event(data, role+"_armed", base.guard(role, token, "status"))
        for role in base.HOST:
            src, dst = HEALTH[role]
            probe_output = base.ssh(role, f"/tmp/wmesh-policy-{token}/connect -source {src} -dest {dst} "
                                          "-count 3 -interval 100ms -timeout 100ms")
            if len(parse_rows(probe_output)) != 3 or not all(row["ok"] == "1" for row in parse_rows(probe_output)):
                raise RuntimeError(role+" pinned wired health path failed baseline")
        for role in base.HOST:
            path = f"/tmp/wmesh-policy-{token}"
            src, dst = PRIMARY[role]
            base.ssh(role, f"nohup {path}/connect -source {src} -dest {dst} "
                           "-count 600 -interval 100ms -timeout 80ms "
                           f"> {path}/stream.csv 2> {path}/stream.err </dev/null & "
                           f"echo $! > {path}/stream.pid")
            base.ssh(role, f"nohup {path}/controller -role {role} -token {token} -seconds 65 "
                           f"> {path}/controller.jsonl 2> {path}/controller.err </dev/null & "
                           f"echo $! > {path}/controller.pid")
        time.sleep(2)
        for cycle in range(1, 4):
            for role in base.HOST:
                path = f"/tmp/wmesh-policy-{token}"
                event(data, f"cycle{cycle}_{role}_fault_on",
                      base.ssh(role, f"sh {path}/guard.sh fault-on {role} {token}"))
            time.sleep(4)
            for role in base.HOST:
                path = f"/tmp/wmesh-policy-{token}"
                event(data, f"cycle{cycle}_{role}_fault_off",
                      base.ssh(role, f"sh {path}/guard.sh fault-off {role} {token}"))
            time.sleep(5)
        deadline = time.monotonic()+45
        while time.monotonic() < deadline:
            counts = [int(base.ssh(role, f"wc -l < /tmp/wmesh-policy-{token}/stream.csv"))
                      for role in base.HOST]
            controllers = [int(base.ssh(role, f"wc -l < /tmp/wmesh-policy-{token}/controller.jsonl"))
                           for role in base.HOST]
            if counts == [601, 601] and controllers == [130, 130]:
                break
            time.sleep(1)
        else:
            raise RuntimeError("router-local streams/controllers did not finish")
        for role in base.HOST:
            path = f"/tmp/wmesh-policy-{token}"
            stream = parse_rows(base.ssh(role, f"cat {path}/stream.csv", 35))
            controller = [json.loads(line) for line in
                          base.ssh(role, f"cat {path}/controller.jsonl", 35).splitlines()]
            data.setdefault("stream", {})[role] = stream
            data.setdefault("controller", {})[role] = controller
            data.setdefault("summary", {})[role] = summary(stream)
            actions = [row["action"] for row in controller if row.get("action")]
            if actions.count("radio") != 3 or actions.count("wired") != 3:
                raise RuntimeError(role+" controller did not complete three local cycles: "+str(actions))
            if len(data["summary"][role]["gaps"]) < 3:
                raise RuntimeError(role+" stream did not show three fault gaps")
        max_gap = max(data["summary"][role]["max_interruption_ms"] for role in base.HOST)
        data["qualification"] = {"functional_path_selection": True,
                                 "interruption_target_ms": 5000,
                                 "interruption_target_met": max_gap <= 5000}
        data["result"] = ("local_control_functional_and_target_pass" if max_gap <= 5000
                          else "local_control_functional_pass_target_fail")
    except BaseException as exc:
        data["result"] = "failed"
        data["error"] = str(exc)
        raise
    finally:
        for role in attempted_arm:
            try:
                path = f"/tmp/wmesh-policy-{token}"
                base.ssh(role, f"sh {path}/guard.sh fault-off {role} {token}")
            except Exception:
                pass
        for role in reversed(attempted_arm):
            try:
                event(data, role+"_cleanup", base.guard(role, token, "cleanup"))
            except Exception as exc:
                data.setdefault("cleanup_errors", {})[role] = str(exc)
        for role in base.HOST:
            try:
                after = base.snapshot(role)
                data.setdefault("after", {})[role] = after
                if role in data.get("before", {}) and after != data["before"][role]:
                    data.setdefault("baseline_drift", []).append(role)
                base.ssh(role, f"if test -d /tmp/wmesh-policy-{token} && "
                               f"test ! -e /tmp/wmesh-policy-{token}/state/active; "
                               f"then rm -rf /tmp/wmesh-policy-{token}; fi")
            except Exception as exc:
                data.setdefault("postcheck_errors", {})[role] = str(exc)
        base.ssh, base.scp = original_ssh, original_scp
        if not provided_sockets:
            for role in base.HOST:
                try:
                    subprocess.run(["ssh", "-S", sockets[role], "-O", "exit",
                                    f"root@{base.HOST[role]}"], capture_output=True, timeout=5)
                except Exception:
                    pass
        if data.get("cleanup_errors") or data.get("baseline_drift") or data.get("postcheck_errors"):
            data["result"] = "failed_postcheck"
        data["end_utc"] = datetime.now(timezone.utc).isoformat()
        output.parent.mkdir(parents=True, exist_ok=True)
        output.write_text(json.dumps(data, indent=2, sort_keys=True)+"\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--execute", action="store_true")
    parser.add_argument("--output", type=Path, default=Path("build/t2-policy-local-trial.json"))
    parser.add_argument("--root-socket", type=Path)
    parser.add_argument("--relay-socket", type=Path)
    args = parser.parse_args()
    if not args.execute:
        print(json.dumps({"mode": "dry_run", "cycles": 3, "guard_seconds": 180,
                          "router_local_controller": True}, indent=2))
        return
    if bool(args.root_socket) != bool(args.relay_socket):
        parser.error("provide both SSH control sockets or neither")
    sockets = {"root": args.root_socket, "relay": args.relay_socket} if args.root_socket else None
    run(args.output, sockets)


if __name__ == "__main__":
    main()
