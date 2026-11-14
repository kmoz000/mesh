#!/usr/bin/env python3
"""Measure control-plane self-healing with real wmeshd processes.

Runs one controller and one agent in containers on a private Docker network
and times how long the controller's view takes to recover from an agent
restart, a controller restart, packet loss, and an agent failure. It measures
the WantasticMesh control plane only: no radios are involved, so it says
nothing about how fast a Wi-Fi backhaul re-forms.

Usage: tools/heal-bench.py [path-to-linux-wmeshd-binary]
Needs Docker and an image with tc (built on first run as 'wmbench').
"""
import os, re, subprocess, sys, time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
BIN = os.path.abspath(sys.argv[1]) if len(sys.argv) > 1 else os.path.join(ROOT, "build", "wmeshd-bench")
NETNAME, SUBNET = "wmbench-net", "172.31.78"
NET, CID, AID = "574d534801020304", "c0" + "0" * 29 + "1", "a0" + "0" * 29 + "2"
KEY = "6b" * 32
STALE_TTL, LOSS = 6, 30


def sh(*args, check=True):
    return subprocess.run(args, capture_output=True, text=True, check=check).stdout


def build():
    if len(sys.argv) > 1:
        return
    arch = "arm64" if os.uname().machine in ("arm64", "aarch64") else "amd64"
    env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH=arch)
    subprocess.run(["go", "build", "-o", BIN, "./cmd/wmeshd"], cwd=ROOT, env=env, check=True)
    if not sh("docker", "images", "-q", "wmbench").strip():
        subprocess.run(["docker", "build", "-q", "-t", "wmbench", "-"], check=True, text=True,
                       input="FROM alpine\nRUN apk add --no-cache iproute2-tc\n", capture_output=True)


def run(name, ip, cmd):
    sh("docker", "rm", "-f", name, check=False)
    sh("docker", "run", "-d", "--name", name, "--network", NETNAME, "--ip", ip,
       "--cap-add", "NET_RAW", "--cap-add", "NET_ADMIN", "-v", BIN + ":/w:ro", "wmbench", "sh", "-c", cmd)


def controller():
    run("wmb-ctrl", SUBNET + ".10",
        f"umask 077; echo '{AID} 1 {KEY}' > /agents; "
        f"exec /w controller -net {NET} -id {CID} -agents /agents -state /state -stale-ttl {STALE_TTL}")


def agent():
    run("wmb-agent", SUBNET + ".11",
        f"umask 077; echo {KEY} > /k; exec /w agent -net {NET} -id {AID} -controller-id {CID} "
        f"-key-file /k -key-id 1 -controller-addr {SUBNET}.10")


def node():
    """The agent's line in the controller state file as a dict, or None."""
    out = subprocess.run(["docker", "exec", "wmb-ctrl", "cat", "/state"], capture_output=True, text=True).stdout
    m = re.search(r"^node \S+ boot=(\w+) seq=(\d+) .*stale=(\w+) age=(\d+)s", out, re.M)
    return m and {"boot": m[1], "seq": int(m[2]), "stale": m[3] == "true", "age": int(m[4])}


def wait(pred, timeout=90):
    t0 = time.monotonic()
    while time.monotonic() - t0 < timeout:
        n = node()
        if pred(n):
            return time.monotonic() - t0
        time.sleep(0.2)
    return None


def netem(spec):
    for c in ("wmb-ctrl", "wmb-agent"):
        sh("docker", "exec", c, "tc", "qdisc", "replace", "dev", "eth0", "root", "netem", *spec.split())


def main():
    build()
    sh("docker", "network", "rm", NETNAME, check=False)
    sh("docker", "network", "create", "--subnet", SUBNET + ".0/24", NETNAME)
    rows = []
    try:
        controller()
        time.sleep(1)
        agent()
        rows.append(("first contact (agent start -> in controller view)", wait(lambda n: n is not None)))
        boot = node()["boot"]

        agent()
        rows.append(("agent restart -> new boot verified", wait(lambda n: n and n["boot"] != boot and not n["stale"])))

        controller()
        rows.append(("controller restart -> agent back in view", wait(lambda n: n is not None)))

        # Loss in both directions for 60 s: how stale does the view get, and
        # how many reports still land?
        netem(f"loss {LOSS}%")
        start, worst, t0 = node()["seq"], 0, time.monotonic()
        while time.monotonic() - t0 < 60:
            n = node()
            if n:
                worst = max(worst, n["age"])
            time.sleep(0.5)
        accepted = node()["seq"] - start
        netem("loss 0%")

        time.sleep(4)
        sh("docker", "rm", "-f", "wmb-agent")
        rows.append((f"agent failure -> flagged stale (stale-ttl {STALE_TTL}s)", wait(lambda n: n and n["stale"])))
    finally:
        sh("docker", "rm", "-f", "wmb-ctrl", "wmb-agent", check=False)
        sh("docker", "network", "rm", NETNAME, check=False)

    for label, secs in rows:
        print(f"{label:58s} {'timeout' if secs is None else f'{secs:5.1f} s'}")
    print(f"{f'{LOSS}% loss each way, 60 s: oldest the view got':58s} {worst:5d} s")
    print(f"{f'{LOSS}% loss each way, 60 s: agent sequence advance seen':58s} {accepted:5d}")


if __name__ == "__main__":
    main()
