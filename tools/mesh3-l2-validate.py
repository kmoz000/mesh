#!/usr/bin/env python3
"""Exercise the current AF_PACKET EtherType control plane on a private L2 bridge.

This lab runs one controller and two agents as real Linux processes in Docker.
It does not model radios, forwarding, alternate parents, or wired failover.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parent.parent
NETWORK_ID = "574d534801020304"
CTRL_ID = "c0" + "0" * 29 + "1"
AGENT_A = "a0" + "0" * 29 + "2"
AGENT_B = "b0" + "0" * 29 + "3"
KEY_A = "6a" * 32
KEY_B = "6b" * 32
KEY_BAD = "ee" * 32
STALE_TTL = 6


def command(*args, check=True, env=None):
    result = subprocess.run(args, cwd=ROOT, text=True, capture_output=True, env=env)
    if check and result.returncode:
        raise RuntimeError(f"{' '.join(args)} failed: {result.stderr[-500:]} {result.stdout[-500:]}")
    return result


def source_digest():
    digest = hashlib.sha256()
    paths = sorted((ROOT / "cmd").rglob("*.go")) + sorted((ROOT / "internal").rglob("*.go")) + [ROOT / "go.mod", ROOT / "internal/predict/rule_student.bundle"]
    for path in paths:
        relative = path.relative_to(ROOT).as_posix().encode()
        contents = path.read_bytes()
        digest.update(len(relative).to_bytes(4, "big"))
        digest.update(relative)
        digest.update(len(contents).to_bytes(8, "big"))
        digest.update(contents)
    return digest.hexdigest()


def state(container):
    result = command("docker", "exec", container, "cat", "/state", check=False)
    if result.returncode:
        return {}
    nodes = {}
    for match in re.finditer(r"^node ([0-9a-f]+) boot=([0-9a-f]+) seq=(\d+) .* stale=(true|false) age=(\d+)s reports=(\d+)", result.stdout, re.M):
        nodes[match[1]] = {
            "boot": match[2], "sequence": int(match[3]),
            "stale": match[4] == "true", "age_s": int(match[5]),
            "reports": int(match[6]),
        }
    return nodes


def wait_for(container, predicate, seconds=20):
    started = time.monotonic()
    while time.monotonic() - started < seconds:
        view = state(container)
        if predicate(view):
            return round(time.monotonic() - started, 2), view
        time.sleep(0.2)
    return None, state(container)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--json", default="build/mesh3-l2-results.json")
    args = parser.parse_args()
    out = ROOT / args.json
    out.parent.mkdir(parents=True, exist_ok=True)
    binary = ROOT / "build" / "wmeshd-l2lab"
    source_sha = source_digest()
    docker_info = command("docker", "info", "--format", "{{.Architecture}} {{.ServerVersion}}").stdout.split()
    if len(docker_info) != 2:
        raise RuntimeError(f"unexpected Docker server identity: {docker_info}")
    docker_arch, docker_server = docker_info
    goarch = {"aarch64": "arm64", "arm64": "arm64", "x86_64": "amd64", "amd64": "amd64"}.get(docker_arch)
    if goarch is None:
        raise RuntimeError(f"unsupported Docker host architecture: {docker_arch}")
    build_env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH=goarch)
    command("go", "build", "-trimpath", "-buildvcs=false", "-o", str(binary), "./cmd/wmeshd", env=build_env)
    binary_sha = hashlib.sha256(binary.read_bytes()).hexdigest()
    name = f"wmesh-l2-{os.getpid()}"
    net = name + "-net"
    alt_net = name + "-alt"
    ctrl, a, b, impostor = name + "-ctrl", name + "-a", name + "-b", name + "-impostor"
    results = []
    with tempfile.TemporaryDirectory(prefix="wmesh-l2-") as temporary:
        directory = Path(temporary)
        (directory / "agents").write_text(f"{AGENT_A} 1 {KEY_A}\n{AGENT_B} 1 {KEY_B}\n")
        (directory / "key-a").write_text(KEY_A + "\n")
        (directory / "key-b").write_text(KEY_B + "\n")
        (directory / "key-bad").write_text(KEY_BAD + "\n")
        for secret in ("agents", "key-a", "key-b", "key-bad"):
            (directory / secret).chmod(0o600)
        command("docker", "network", "create", net)
        command("docker", "network", "create", alt_net)

        def start(container, role, key_file=None):
            command("docker", "rm", "-f", container, check=False)
            args = ["docker", "run", "-d", "--name", container, "--network", net,
                    "--cap-add", "NET_RAW",
                    "-v", f"{binary}:/w:ro", "-v", f"{directory}:/config:ro", "alpine:3.20", "/w"]
            if role == "controller":
                args += ["controller", "-net", NETWORK_ID, "-id", CTRL_ID,
                         "-agents", "/config/agents", "-state", "/state",
                         "-stale-ttl", str(STALE_TTL)]
            else:
                args += ["agent", "-net", NETWORK_ID, "-id", AGENT_A if role == "a" else AGENT_B,
                         "-controller-id", CTRL_ID, "-key-file", f"/config/{key_file}", "-key-id", "1"]
            command(*args)

        def record(case, ok, seconds, detail):
            results.append({"case": case, "pass": bool(ok), "seconds": seconds, "detail": detail})
            print(f"{'PASS' if ok else 'FAIL'} {case}: {detail} ({seconds}s)", flush=True)

        try:
            start(ctrl, "controller")
            start(a, "a", "key-a")
            start(b, "b", "key-b")
            seconds, view = wait_for(ctrl, lambda v: all(x in v and not v[x]["stale"] and v[x]["reports"] > 0 for x in (AGENT_A, AGENT_B)))
            record("join", seconds is not None and seconds <= 15, seconds, "both agents authenticated and reported")
            if seconds is None:
                raise RuntimeError("agents did not join; logs: " + command("docker", "logs", ctrl, check=False).stderr[-500:])
            baseline = {x: view[x]["sequence"] for x in (AGENT_A, AGENT_B)}
            time.sleep(8)
            view = state(ctrl)
            ok = all(x in view and not view[x]["stale"] and view[x]["sequence"] >= baseline[x] + 2 for x in baseline)
            record("steady", ok, 8, "both agent sequences advance by at least two")

            old_boot = view[AGENT_A]["boot"]
            command("docker", "rm", "-f", a)
            seconds, view = wait_for(ctrl, lambda v: AGENT_A in v and v[AGENT_A]["stale"], 15)
            record("stale", seconds is not None and seconds <= STALE_TTL + 5, seconds, "missing agent marked stale")

            stale_reports = view.get(AGENT_A, {}).get("reports", -1)
            start(impostor, "a", "key-bad")
            time.sleep(5)
            view = state(ctrl)
            rejected = (AGENT_A in view and view[AGENT_A]["stale"]
                        and view[AGENT_A]["reports"] == stale_reports)
            record("wrong_key", rejected, 5, "wrong-key claimant did not revive stale agent")
            command("docker", "rm", "-f", impostor)

            start(a, "a", "key-a")
            seconds, view = wait_for(ctrl, lambda v: AGENT_A in v and not v[AGENT_A]["stale"] and v[AGENT_A]["boot"] != old_boot)
            record("agent_restart", seconds is not None and seconds <= 15, seconds, "fresh boot and report accepted")

            start(ctrl, "controller")
            seconds, view = wait_for(ctrl, lambda v: all(x in v and not v[x]["stale"] and v[x]["reports"] > 0 for x in (AGENT_A, AGENT_B)))
            record("controller_restart", seconds is not None and seconds <= 15, seconds, "both agents rediscovered")

            old_ifindex = command("docker", "exec", b, "cat", "/sys/class/net/eth0/ifindex").stdout.strip()
            command("docker", "network", "disconnect", "-f", net, b)
            seconds, view = wait_for(ctrl, lambda v: AGENT_B in v and v[AGENT_B]["stale"], 15)
            record("link_loss", seconds is not None and seconds <= STALE_TTL + 5, seconds, "detached agent marked stale")
            command("docker", "network", "connect", alt_net, b)
            command("docker", "network", "connect", net, b)
            new_ifindex = command("docker", "exec", b, "cat", "/sys/class/net/eth1/ifindex").stdout.strip()
            record("ifindex_change", old_ifindex != new_ifindex, 0,
                   f"controller path moved from ifindex {old_ifindex} to {new_ifindex}")
            start(ctrl, "controller")  # clear the controller's remembered unicast address
            seconds, view = wait_for(ctrl, lambda v: AGENT_B in v and not v[AGENT_B]["stale"] and v[AGENT_B]["reports"] > 0, 20)
            record("link_return", seconds is not None and seconds <= 15, seconds, "agent rediscovered on recreated interface")
        except Exception as exc:
            results.append({"case": "harness_error", "pass": False, "seconds": None, "detail": str(exc)[:600]})
            print(f"FAIL harness_error: {exc}", flush=True)
        finally:
            for container in (ctrl, a, b, impostor):
                command("docker", "rm", "-f", container, check=False)
            command("docker", "network", "rm", net, check=False)
            command("docker", "network", "rm", alt_net, check=False)

    payload = {
        "kind": "current AF_PACKET control-plane container lab; no radio or uplink failover",
        "binary_sha256": binary_sha,
        "source_sha256": source_sha,
        "goarch": goarch,
        "docker_server": docker_server,
        "results": results,
        "pass": all(row["pass"] for row in results),
    }
    out.write_text(json.dumps(payload, indent=2) + "\n")
    print(f"wrote {out}")
    if not payload["pass"]:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
