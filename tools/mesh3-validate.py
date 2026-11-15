#!/usr/bin/env python3
"""Validate the WantasticMesh control plane on a simulated three-node mesh.

Runs real wmeshd processes (one controller, two agents) in containers and
drives them through pass/fail cases: formation, steady state, node failure and
rejoin, controller restart, loss, delay, partition, impostors, replayed
traffic, and a two-hop line where one node relays for the other.

Two topologies are used:
  shared  all three nodes on one L2 segment; agents find the controller by
          link-local multicast, as on a bridged backhaul.
  line    controller -- A -- B on two separate segments; A forwards, B is two
          hops out and uses the unicast controller address, as on a routed
          backhaul.

Links are container networks shaped with tc netem. No radios are involved, so
this validates the control protocol and its healing, not how fast a Wi-Fi
backhaul re-forms.

Usage: tools/mesh3-validate.py [--bin linux-wmeshd] [--json out.json] [--only S3,L2]
       tools/mesh3-validate.py --soak 40,300      (false-alarm rate under loss)
       tools/mesh3-validate.py --merge run1.json run2.json --json summary.json
Needs Docker. Builds the image 'wmlab' on first run.
"""
import argparse, json, os, re, struct, subprocess, sys, tempfile, time

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PORT = 48213
NET = "574d534801020304"
CID = "c0" + "0" * 29 + "1"
AID = "a0" + "0" * 29 + "2"
BID = "b0" + "0" * 29 + "3"
UNKNOWN = "e0" + "0" * 29 + "9"
KEY_A, KEY_B, KEY_BAD = "6a" * 32, "6b" * 32, "ee" * 32
STALE_TTL = 6          # seconds of silence before the controller flags a node
TICK = 2               # wmeshd tick: the view is written once per tick
STALE_BOUND = STALE_TTL + 2 * TICK + 1   # flag latency allowed: TTL + tick + view write
JOIN_BOUND = 10        # a node must be verified in the view within this
IMAGE = "wmlab"
NAMES = ("wml-ctrl", "wml-a", "wml-b", "wml-x")
NETS = ("wmlab-s", "wmlab-ca", "wmlab-ab")
S, CA, AB, V6 = "172.31.80", "172.31.81", "172.31.82", "fd00:80::/64"
LAB = ""               # --lab suffix, so two runs can share one Docker host

BIN = None
results = []


def lab(args):
    return [a.replace("wml-", f"wml{LAB}-").replace("wmlab-", f"wmlab{LAB}-") if isinstance(a, str) else a for a in args]


def sh(*args, check=True, **kw):
    return subprocess.run(lab(args), capture_output=True, text=True, check=check, **kw).stdout


def build(binary):
    global BIN
    if binary:
        BIN = os.path.abspath(binary)
    else:
        BIN = os.path.join(ROOT, "build", "wmeshd-lab")
        arch = "arm64" if os.uname().machine in ("arm64", "aarch64") else "amd64"
        env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH=arch)
        subprocess.run(["go", "build", "-o", BIN, "./cmd/wmeshd"], cwd=ROOT, env=env, check=True)
    if not sh("docker", "images", "-q", IMAGE).strip():
        subprocess.run(["docker", "build", "-q", "-t", IMAGE, "-"], check=True, text=True, capture_output=True,
                       input="FROM alpine\nRUN apk add --no-cache iproute2-tc tcpdump python3\n")


def cleanup():
    sh("docker", "rm", "-f", *NAMES, check=False)
    for n in NETS:
        sh("docker", "network", "rm", n, check=False)


def network(name, subnet, v6=None):
    args = ["docker", "network", "create", "--subnet", subnet + ".0/24"]
    if v6:
        args += ["--ipv6", "--subnet", v6]
    sh(*args, name)


def start(name, nets, cmd, forward=False):
    """Create a container on nets [(network, ip), ...] and start cmd in it."""
    sh("docker", "rm", "-f", name, check=False)
    args = ["docker", "create", "--name", name, "--network", nets[0][0], "--ip", nets[0][1],
            "--cap-add", "NET_RAW", "--cap-add", "NET_ADMIN", "-v", BIN + ":/w:ro"]
    if forward:
        args += ["--sysctl", "net.ipv4.ip_forward=1"]
    sh(*args, IMAGE, "sh", "-c", cmd)
    for net, ip in nets[1:]:
        sh("docker", "network", "connect", "--ip", ip, net, name)
    sh("docker", "start", name)


def ctrl_cmd(pre=""):
    return (f"{pre}umask 077; printf '%s\\n' '{AID} 1 {KEY_A}' '{BID} 1 {KEY_B}' > /agents; "
            f"exec /w controller -net {NET} -id {CID} -agents /agents -state /state -stale-ttl {STALE_TTL}")


def agent_cmd(node_id, key, seed=None, pre=""):
    addr = f" -controller-addr {seed}" if seed else ""
    return (f"{pre}umask 077; echo {key} > /k; exec /w agent -net {NET} -id {node_id} "
            f"-controller-id {CID} -key-file /k -key-id 1{addr}")


def view():
    """The controller's state file: {node id: {...}} plus the heal directives."""
    for _ in range(3):   # a failed exec must not read as an empty mesh
        r = subprocess.run(lab(["docker", "exec", "wml-ctrl", "cat", "/state"]), capture_output=True, text=True)
        if r.returncode == 0 and r.stdout:
            break
        time.sleep(0.1)
    out = r.stdout
    nodes = {}
    for m in re.finditer(r"^node (\w+) boot=(\w+) seq=(\d+) .*stale=(\w+) age=(\d+)s(?: reports=(\d+))?", out, re.M):
        nodes[m[1]] = {"boot": m[2], "seq": int(m[3]), "stale": m[4] == "true", "age": int(m[5]), "reports": int(m[6] or 0)}
    heals = re.findall(r"^\s+heal node=(\w+) kind=(\S+)", out, re.M)
    return nodes, heals


def fresh(nodes, *ids):
    return all(i in nodes and not nodes[i]["stale"] for i in ids)


def wait(pred, timeout=60):
    """Seconds until pred(nodes, heals) holds, or None on timeout."""
    t0 = time.monotonic()
    while time.monotonic() - t0 < timeout:
        if pred(*view()):
            return time.monotonic() - t0
        time.sleep(0.1)
    return None


def watch(seconds, ids=(AID, BID)):
    """Sample the view for a while: worst age, sequence advance, and whether any id went stale or missing."""
    first, _ = view()
    worst = {i: 0 for i in ids}
    bad = {i: False for i in ids}
    t0 = time.monotonic()
    while time.monotonic() - t0 < seconds:
        nodes, _ = view()
        for i in ids:
            if i not in nodes or nodes[i]["stale"]:
                bad[i] = True
            else:
                worst[i] = max(worst[i], nodes[i]["age"])
        time.sleep(0.25)
    last, _ = view()
    adv = {i: last.get(i, {}).get("seq", 0) - first.get(i, {}).get("seq", 0) for i in ids}
    return worst, adv, bad


def netem(container, spec, devs=("eth0",)):
    for d in devs:
        sh("docker", "exec", container, "tc", "qdisc", "replace", "dev", d, "root", "netem", *spec.split())


def clear_netem(container, devs=("eth0",)):
    for d in devs:
        sh("docker", "exec", container, "tc", "qdisc", "del", "dev", d, "root", check=False)


def record(case, title, ok, measured, bound, note="", seconds=None):
    results.append({"case": case, "title": title, "pass": bool(ok), "measured": measured, "bound": bound, "note": note,
                    "seconds": None if seconds is None else round(seconds, 2)})
    print(f"{'PASS' if ok else 'FAIL'}  {case:4s} {title:52s} {measured:>18s}   (need {bound}) {note}", flush=True)


def secs(v):
    return "timeout" if v is None else f"{v:.1f} s"


# ---- replay tooling ---------------------------------------------------------

def capture_from(sender_hex, seconds):
    """Datagrams the controller received from sender during a capture window."""
    sh("docker", "exec", "-d", "wml-ctrl", "sh", "-c",
       f"tcpdump -i eth0 -U -w /cap.pcap udp port {PORT} 2>/dev/null & sleep {seconds}; kill $!")
    time.sleep(seconds + 1.5)
    tmp = tempfile.mkdtemp()
    sh("docker", "cp", "wml-ctrl:/cap.pcap", os.path.join(tmp, "cap.pcap"))
    raw = open(os.path.join(tmp, "cap.pcap"), "rb").read()
    sender, out, off = bytes.fromhex(sender_hex.rjust(32, "0")), [], 24
    while off + 16 <= len(raw):
        incl = struct.unpack_from("<I", raw, off + 8)[0]
        frame = raw[off + 16: off + 16 + incl]
        off += 16 + incl
        etype = frame[12:14]
        if etype == b"\x08\x00":
            payload = frame[14 + (frame[14] & 15) * 4 + 8:]
        elif etype == b"\x86\xdd":
            payload = frame[14 + 40 + 8:]
        else:
            continue
        if payload[16:32] == sender:
            out.append(payload)
    return out


def replay(payloads, dst, rounds, gap):
    """Send recorded datagrams to the controller from the attacker container."""
    tmp = tempfile.mkdtemp()
    with open(os.path.join(tmp, "p.txt"), "w") as f:
        f.write("\n".join(p.hex() for p in payloads))
    sh("docker", "cp", os.path.join(tmp, "p.txt"), "wml-x:/p.txt")
    code = ("import socket,time\n"
            "ps=[bytes.fromhex(l) for l in open('/p.txt').read().split()]\n"
            "s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM)\n"
            f"for _ in range({rounds}):\n"
            f"    for p in ps: s.sendto(p,('{dst}',{PORT}))\n"
            f"    time.sleep({gap})\n")
    sh("docker", "exec", "-d", "wml-x", "python3", "-c", code)


def attacker(net, ip):
    start("wml-x", [(net, ip)], "sleep 100000")


# ---- shared-segment cases ---------------------------------------------------

def shared(only):
    want = lambda c: not only or c in only
    network("wmlab-s", S, V6)
    c_ip, a_ip, b_ip, x_ip = S + ".10", S + ".11", S + ".12", S + ".13"
    run_ctrl = lambda: start("wml-ctrl", [("wmlab-s", c_ip)], ctrl_cmd())
    run_a = lambda key=KEY_A: start("wml-a", [("wmlab-s", a_ip)], agent_cmd(AID, key))
    run_b = lambda: start("wml-b", [("wmlab-s", b_ip)], agent_cmd(BID, KEY_B))

    run_ctrl()
    time.sleep(1)
    run_a(); run_b()
    t = wait(lambda n, h: fresh(n, AID, BID))
    record("S1", "formation by multicast discovery, 2 agents", t is not None and t <= JOIN_BOUND, secs(t), f"<= {JOIN_BOUND} s", seconds=t)
    if t is None:
        return

    if want("S2"):
        worst, adv, bad = watch(30)
        ok = not any(bad.values()) and min(adv.values()) >= 5 and max(worst.values()) <= STALE_TTL
        record("S2", "steady state 30 s: reports keep arriving", ok,
               f"age<={max(worst.values())}s seq+{min(adv.values())}", f"age <= {STALE_TTL} s, seq +5")

    if want("S3"):
        sh("docker", "rm", "-f", "wml-a")
        t0 = time.monotonic()
        t = wait(lambda n, h: n.get(AID, {}).get("stale"), STALE_BOUND + 15)
        nodes, heals = view()
        healed = any(h[0] == AID for h in heals)
        record("S3a", "node A dies -> flagged stale", t is not None and t <= STALE_BOUND, secs(t), f"<= {STALE_BOUND} s", seconds=t)
        record("S3b", "heal directive emitted for the dead node", healed, str([h[1] for h in heals if h[0] == AID] or "none"), "a heal for A")
        worst, adv, bad = watch(10, ids=(BID,))
        record("S3c", "survivor B unaffected by A's death", not bad[BID] and adv[BID] >= 2,
               f"age<={worst[BID]}s seq+{adv[BID]}", "fresh, seq advancing")

        old = view()[0].get(AID, {}).get("boot")
        run_a()
        t = wait(lambda n, h: fresh(n, AID) and n[AID]["boot"] != old)
        heals = view()[1]
        record("S4", "node A returns -> new boot verified", t is not None and t <= JOIN_BOUND and not any(h[0] == AID for h in heals),
               secs(t), f"<= {JOIN_BOUND} s, heal cleared", seconds=t)

    if want("S5"):
        run_ctrl()
        t = wait(lambda n, h: fresh(n, AID, BID))
        record("S5", "controller restarts -> both agents back in view", t is not None and t <= JOIN_BOUND, secs(t), f"<= {JOIN_BOUND} s", seconds=t)

    if want("S6"):
        for c in ("wml-ctrl", "wml-a", "wml-b"):
            netem(c, "loss 30%")
        worst, adv, bad = watch(60)
        for c in ("wml-ctrl", "wml-a", "wml-b"):
            clear_netem(c)
        record("S6", "30% loss each way for 60 s: no node lost", not any(bad.values()) and min(adv.values()) >= 5,
               f"age<={max(worst.values())}s seq+{min(adv.values())}", "never stale, seq +5")

    if want("S7"):
        for c in ("wml-ctrl", "wml-a", "wml-b"):
            netem(c, "delay 150ms 50ms")
        worst, adv, bad = watch(30)
        for c in ("wml-ctrl", "wml-a", "wml-b"):
            clear_netem(c)
        record("S7", "150+-50 ms delay each way for 30 s", not any(bad.values()) and min(adv.values()) >= 4,
               f"age<={max(worst.values())}s seq+{min(adv.values())}", "never stale, seq +4")

    if want("S8"):
        time.sleep(3)
        boot = view()[0][AID]["boot"]
        netem("wml-a", "loss 100%")
        t = wait(lambda n, h: n.get(AID, {}).get("stale"), STALE_BOUND + 15)
        b_ok = fresh(view()[0], BID)
        record("S8a", "A partitioned -> stale, B still fresh", t is not None and t <= STALE_BOUND and b_ok, secs(t), f"<= {STALE_BOUND} s", seconds=t)
        time.sleep(15)   # stay cut well past the stale TTL and the query retry
        clear_netem("wml-a")
        t = wait(lambda n, h: fresh(n, AID))
        same = view()[0].get(AID, {}).get("boot") == boot
        record("S8b", "partition heals -> A fresh again, same boot", t is not None and t <= JOIN_BOUND and same, secs(t), f"<= {JOIN_BOUND} s", seconds=t)

    if want("S9"):
        time.sleep(3)
        before = view()[0]
        start("wml-x", [("wmlab-s", x_ip)], agent_cmd(AID, KEY_BAD, seed=c_ip))
        worst, adv, bad = watch(20, ids=(AID,))
        after = view()[0]
        ok = not bad[AID] and after[AID]["boot"] == before[AID]["boot"] and adv[AID] >= 3
        record("S9", "impostor with A's id and a wrong key", ok, f"boot kept, seq+{adv[AID]}", "A's boot and address unchanged")
        start("wml-x", [("wmlab-s", x_ip)], agent_cmd(UNKNOWN, KEY_BAD, seed=c_ip))
        time.sleep(10)
        nodes = view()[0]
        record("S10", "unknown node id is never admitted", UNKNOWN not in nodes and len(nodes) == 2, f"{len(nodes)} nodes in view", "2 nodes")
        sh("docker", "rm", "-f", "wml-x", check=False)

    if want("S11"):
        time.sleep(3)
        rec = capture_from(AID, 12)
        old = view()[0][AID]["boot"]
        attacker("wmlab-s", x_ip)
        run_a()
        t = wait(lambda n, h: fresh(n, AID) and n[AID]["boot"] != old)
        new = view()[0][AID]
        replay(rec, c_ip, rounds=60, gap=0.25)          # 15 s of the old boot's traffic
        worst, adv, bad = watch(16, ids=(AID,))
        now = view()[0][AID]
        ok = t is not None and len(rec) >= 4 and not bad[AID] and now["boot"] == new["boot"] and now["seq"] >= new["seq"] and adv[AID] >= 3
        record("S11", f"replay of {len(rec)} recorded datagrams after restart", ok,
               f"boot kept, seq+{adv[AID]}", "new boot kept, real agent still reporting")

        rec = capture_from(AID, 12)                      # the live boot's own traffic
        sh("docker", "rm", "-f", "wml-a")
        replay(rec, c_ip, rounds=120, gap=0.25)         # 30 s of forged liveness
        t = wait(lambda n, h: n.get(AID, {}).get("stale"), STALE_BOUND + 15)
        record("S12", f"replay of {len(rec)} live datagrams cannot fake liveness", t is not None and t <= STALE_BOUND and len(rec) >= 4,
               secs(t), f"dead A stale <= {STALE_BOUND} s", seconds=t)

    if want("S13"):
        # Late delivery: the controller stalls with A's last announces queued
        # at its socket, A dies, and the queue is delivered once A has been
        # dead for longer than the stale TTL. Arrival time must not count.
        run_a()
        if wait(lambda n, h: fresh(n, AID)) is not None:
            time.sleep(3)
            sh("docker", "pause", "wml-ctrl")
            time.sleep(4)
            sh("docker", "rm", "-f", "wml-a")
            time.sleep(STALE_TTL + 2)
            sh("docker", "unpause", "wml-ctrl")
            t = wait(lambda n, h: n.get(AID, {}).get("stale"), 6)
            revived = False
            t0 = time.monotonic()
            while time.monotonic() - t0 < 8:
                revived = revived or not view()[0].get(AID, {}).get("stale")
                time.sleep(0.2)
            record("S13", "announces delivered after the node died do not revive it", t is not None and t <= 2 and not revived,
                   f"stale {secs(t)} after delivery" + (", then revived" if revived else ""), "stale <= 2 s, never revived", seconds=t)
        else:
            record("S13", "announces delivered after the node died do not revive it", False, "A did not rejoin", "stale, never revived")
    if want("S14"):
        # Flood of recorded announces from two boots this controller never
        # verified, alternated at ten per second. They may each draw a probe,
        # but must not disturb the exchange with the live boot.
        run_a()
        if wait(lambda n, h: fresh(n, AID)) is not None:
            time.sleep(3)
            first = min(capture_from(AID, 5), key=len)
            old = view()[0][AID]["boot"]
            run_a()
            wait(lambda n, h: fresh(n, AID) and n[AID]["boot"] != old)
            time.sleep(3)
            second = min(capture_from(AID, 5), key=len)
            run_ctrl()                       # the controller forgets both boots
            run_a()
            attacker("wmlab-s", x_ip)
            if wait(lambda n, h: fresh(n, AID, BID)) is not None:
                time.sleep(3)
                before = view()[0][AID]
                replay([first, second], c_ip, rounds=100, gap=0.2)
                worst, adv, bad = watch(20, ids=(AID,))
                after = view()[0][AID]
                got = after["reports"] - before["reports"]
                record("S14", "flood of recorded announces from two unverified boots", not bad[AID] and after["boot"] == before["boot"] and got >= 6,
                       f"age<={worst[AID]}s, {got} reports in 20 s", "never stale, reports keep arriving")
                # The same recordings at forty per second while the agent
                # restarts: they compete with the new boot for the controller's
                # attention, and must not keep it from being verified.
                time.sleep(6)
                replay([first, second], c_ip, rounds=400, gap=0.05)
                time.sleep(1)
                old = view()[0][AID]["boot"]
                run_a()
                t = wait(lambda n, h: fresh(n, AID) and n[AID]["boot"] != old, 40)
                record("S15", "agent restarts during a flood of recorded announces", t is not None and t <= JOIN_BOUND,
                       secs(t), f"<= {JOIN_BOUND} s", seconds=t)
            else:
                record("S14", "flood of recorded announces from two unverified boots", False, "mesh did not re-form", "never stale")
        else:
            record("S14", "flood of recorded announces from two unverified boots", False, "A did not rejoin", "never stale")
    cleanup()


# ---- two-hop line cases -----------------------------------------------------

def line(only):
    want = lambda c: not only or c in only
    network("wmlab-ca", CA)
    network("wmlab-ab", AB)
    c_ip, a_ca, a_ab, b_ip = CA + ".10", CA + ".11", AB + ".11", AB + ".12"
    start("wml-ctrl", [("wmlab-ca", c_ip)], ctrl_cmd(pre=f"ip route add {AB}.0/24 via {a_ca}; "))
    time.sleep(1)
    run_a = lambda: start("wml-a", [("wmlab-ca", a_ca), ("wmlab-ab", a_ab)], agent_cmd(AID, KEY_A, seed=c_ip), forward=True)
    run_a()
    start("wml-b", [("wmlab-ab", b_ip)], agent_cmd(BID, KEY_B, seed=c_ip, pre=f"ip route add {CA}.0/24 via {a_ab}; "))
    t = wait(lambda n, h: fresh(n, AID, BID))
    record("L1", "two-hop line forms: B reports through relay A", t is not None and t <= JOIN_BOUND, secs(t), f"<= {JOIN_BOUND} s", seconds=t)
    if t is None:
        return

    if want("L2"):
        sh("docker", "pause", "wml-a")                  # daemon frozen; the kernel in A's netns still forwards
        t = wait(lambda n, h: n.get(AID, {}).get("stale"), STALE_BOUND + 15)
        worst, adv, bad = watch(8, ids=(BID,))
        record("L2", "relay daemon hangs: A stale, B still reports via A", t is not None and t <= STALE_BOUND and not bad[BID] and adv[BID] >= 2,
               f"A stale {secs(t)}, B seq+{adv[BID]}", "B never stale", seconds=t)
        sh("docker", "unpause", "wml-a")
        t = wait(lambda n, h: fresh(n, AID))
        record("L3", "relay daemon resumes -> A fresh again", t is not None and t <= JOIN_BOUND, secs(t), f"<= {JOIN_BOUND} s", seconds=t)

    if want("L4"):
        time.sleep(3)
        netem("wml-a", "loss 100%", devs=("eth0", "eth1"))                     # relay node off the air
        t = wait(lambda n, h: n.get(AID, {}).get("stale") and n.get(BID, {}).get("stale"), STALE_BOUND + 15)
        record("L4", "relay node cut off -> A and downstream B both stale", t is not None and t <= STALE_BOUND, secs(t), f"<= {STALE_BOUND} s", seconds=t)
        time.sleep(15)
        clear_netem("wml-a", devs=("eth0", "eth1"))
        t = wait(lambda n, h: fresh(n, AID, BID))
        record("L5", "relay node back -> A and B both fresh", t is not None and t <= JOIN_BOUND, secs(t), f"<= {JOIN_BOUND} s", seconds=t)

    if want("L6"):
        time.sleep(3)
        netem("wml-b", "loss 25% delay 40ms 10ms")
        worst, adv, bad = watch(45)
        clear_netem("wml-b")
        record("L6", "lossy second hop (25% loss, 40 ms) for 45 s", not any(bad.values()) and adv[BID] >= 4,
               f"B age<={worst[BID]}s seq+{adv[BID]}", "never stale, seq +4", "" if not any(bad.values()) else "stale: " + ",".join(k[:2] for k in bad if bad[k]))
    cleanup()


def soak(loss, seconds):
    """False alarms under loss: how often a live node is flagged stale."""
    network("wmlab-s", S, V6)
    start("wml-ctrl", [("wmlab-s", S + ".10")], ctrl_cmd())
    time.sleep(1)
    start("wml-a", [("wmlab-s", S + ".11")], agent_cmd(AID, KEY_A))
    start("wml-b", [("wmlab-s", S + ".12")], agent_cmd(BID, KEY_B))
    if wait(lambda n, h: fresh(n, AID, BID)) is None:
        sys.exit("soak: mesh did not form")
    for c in ("wml-ctrl", "wml-a", "wml-b"):
        netem(c, f"loss {loss}%")
    before = {i: view()[0][i]["reports"] for i in (AID, BID)}
    time.sleep(seconds)
    nodes, _ = view()
    accepted = sum(nodes[i]["reports"] - before[i] for i in (AID, BID))
    # The controller logs every stale flag; both agents were alive throughout,
    # so each one is a false alarm.
    log = sh("docker", "logs", "wml-ctrl")
    flags = len(re.findall(r"^controller: node \w+ stale", log, re.M))
    cleanup()
    print(f"soak {loss}% loss each way, {seconds} s, stale-ttl {STALE_TTL} s: "
          f"false stale flags={flags} in {2 * seconds} node-seconds, reports accepted={accepted}", flush=True)


def merge(paths, out):
    """Combine per-run result files into one summary: pass count, median and range per case."""
    runs = [json.load(open(p)) for p in paths]
    cases = {}
    for run in runs:
        for r in run["results"]:
            c = cases.setdefault(r["case"], {"case": r["case"], "title": r["title"], "bound": r["bound"],
                                             "passed": 0, "runs": 0, "seconds": [], "measured": []})
            c["runs"] += 1
            c["passed"] += r["pass"]
            c["measured"].append(r["measured"])
            m = re.fullmatch(r"([\d.]+) s", r["measured"])
            if r.get("seconds") is not None:
                c["seconds"].append(r["seconds"])
            elif m:
                c["seconds"].append(float(m[1]))
    for c in cases.values():
        t = sorted(c["seconds"])
        if t:
            mid = len(t) // 2
            c["median_s"] = t[mid] if len(t) % 2 else round((t[mid - 1] + t[mid]) / 2, 2)
            c["min_s"], c["max_s"] = t[0], t[-1]
    summary = {"runs": len(runs), "stale_ttl_s": STALE_TTL, "tick_s": TICK, "dates": sorted({r["date"] for r in runs}),
               "all_passed": all(c["passed"] == c["runs"] for c in cases.values()), "cases": list(cases.values())}
    with open(out, "w") as f:
        json.dump(summary, f, indent=2)
        f.write("\n")
    for c in summary["cases"]:
        timing = f"median {c['median_s']:.1f} s  range {c['min_s']:.1f}-{c['max_s']:.1f} s" if "median_s" in c else ""
        print(f"{c['case']:4s} {c['passed']}/{c['runs']} passed  {c['title']:52s} {timing}")


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--bin", help="linux wmeshd binary (built from the tree if omitted)")
    ap.add_argument("--json", help="write results as JSON to this file")
    ap.add_argument("--soak", help="LOSS,SECONDS: instead of the cases, count false stale flags under LOSS%% loss each way")
    ap.add_argument("--merge", nargs="+", metavar="RUN.json", help="summarize several --json result files into --json")
    ap.add_argument("--lab", default="", help="digit 1-9: run in a separate set of containers and subnets")
    ap.add_argument("--only", default="", help="comma list of optional cases to run, e.g. S3,L2")
    args = ap.parse_args()
    if args.merge:
        if not args.json:
            sys.exit("--merge needs --json OUT")
        return merge(args.merge, args.json)
    only = set(filter(None, args.only.split(",")))
    if args.lab:
        global LAB, S, CA, AB, V6
        LAB, k = args.lab, 80 + 3 * int(args.lab)
        S, CA, AB, V6 = f"172.31.{k}", f"172.31.{k + 1}", f"172.31.{k + 2}", f"fd00:{k}::/64"
    build(args.bin)
    cleanup()
    if args.soak:
        loss, seconds = args.soak.split(",")
        try:
            soak(int(loss), int(seconds))
        finally:
            cleanup()
        return
    try:
        if not only or any(c.startswith("S") for c in only):
            shared(only)
        if not only or any(c.startswith("L") for c in only):
            line(only)
    finally:
        cleanup()
    failed = [r["case"] for r in results if not r["pass"]]
    print(f"\n{len(results) - len(failed)}/{len(results)} cases passed" + (f"; failed: {', '.join(failed)}" if failed else ""))
    if args.json:
        with open(args.json, "w") as f:
            json.dump({"stale_ttl_s": STALE_TTL, "tick_s": TICK, "version": sh(BIN, "version", check=False).strip() if os.uname().sysname == "Linux" else "",
                       "date": time.strftime("%Y-%m-%d"), "results": results}, f, indent=2)
            f.write("\n")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
