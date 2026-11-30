#!/usr/bin/env python3
"""Validate wmeshd on a simulated three-node Wi-Fi mesh with real 6 GHz links.

Boots a small OpenWrt virtual machine under QEMU, loads mac80211_hwsim to get
six simulated radios, and builds three OpenWrt containers inside it: one
controller and two agents, each holding a low-band and a high-band 6 GHz radio
(see lab.sh for the topology). The agents' backhaul stations are created and
kept by wmeshd; the access points are stock hostapd under WPA3-SAE. No wire
joins the nodes, so the control plane and all test traffic ride the simulated
radios, and what is timed here includes scan, SAE and association.

The simulated medium is ideal: no path loss, fading, interference or airtime
contention. This measures the software's behavior around real nl80211,
hostapd and wpa_supplicant, not radio range or throughput.

Usage:
  tools/vlab/vlab.py setup          download OpenWrt, boot the VM, install packages
  tools/vlab/vlab.py test [--json OUT] [--only W4,W7] [--bin wmeshd]
  tools/vlab/vlab.py client-roam [--dispatch hostapd|cameshd] [--akm SAE|FT-SAE] [--prune-source] [--json result.json]
  tools/vlab/vlab.py parent-switch       test automatic two-hop to one-hop reelection
  tools/vlab/vlab.py parent-proof-recovery  reconcile after the relay AP control socket returns
  tools/vlab/vlab.py parent-rollback     reject an associated parent that drops traffic
  tools/vlab/vlab.py parent-service-gain  verify a measured move toward a root service
  tools/vlab/vlab.py parent-service-rotation  verify weaker owned root beats stronger unowned BSSID
  tools/vlab/vlab.py parent-service-loss  verify rollback for a slower candidate service path
  tools/vlab/vlab.py sh CMD...      run a command in the VM
  tools/vlab/vlab.py stop           shut the VM down
Needs qemu-system-aarch64 with HVF or KVM on an arm64 host, and Go.
"""
import argparse, gzip, hashlib, hmac, json, os, re, subprocess, sys, time, urllib.request

from client_roam_results import summarize as summarize_roam
from mlo_survivor_results import summarize as summarize_mlo

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
DIR = os.path.join(ROOT, "build", "vlab")
REL = "24.10.4"
BASE = f"https://downloads.openwrt.org/releases/{REL}/targets/armsr/armv8"
KERNEL = f"openwrt-{REL}-armsr-armv8-generic-kernel.bin"
ROOTFS = f"openwrt-{REL}-armsr-armv8-generic-ext4-rootfs.img.gz"
PKGS = ("kmod-mac80211-hwsim wpad-openssl hostapd-utils wpa-cli iw-full ip-full ip-bridge "
        "tcpdump resize2fs unshare nsenter coreutils-sleep iputils-ping kmod-netem tc-full kmod-veth nftables-json")
PORT = 2222
SSH = ["ssh", "-p", str(PORT), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
       "-o", "ConnectTimeout=5", "-o", "LogLevel=ERROR", "-o", "ControlMaster=auto",
       "-o", f"ControlPath={DIR}/ssh-%C", "-o", "ControlPersist=120", "root@127.0.0.1"]
AID = "a0000000000000000000000000000002"
BID = "b0000000000000000000000000000003"
NETKEY = "5c" * 32
STALE_TTL = 6
JOIN_BOUND = 10          # control view fresh again after the path is back
FORM_BOUND = 20          # first formation: vdev create + scan + SAE + exchange
HEAL_BOUND = 10          # radio link and data path restored after a fault clears
STALE_BOUND = STALE_TTL + 5

results = []


def vm(cmd, check=True, timeout=180, stdin=None):
    r = subprocess.run(SSH + [cmd], capture_output=True, text=stdin is None, input=stdin, timeout=timeout)
    out = r.stdout if isinstance(r.stdout, str) else r.stdout.decode()
    if check and r.returncode != 0:
        raise RuntimeError(f"vm: {cmd!r} failed: {out[-400:]} {r.stderr if isinstance(r.stderr, str) else r.stderr.decode()}")
    return out.strip()


def lab(args, **kw):
    return vm("sh /root/lab.sh " + args, **kw)


def fetch(name):
    path = os.path.join(DIR, name)
    if not os.path.exists(path):
        print("downloading", name, flush=True)
        urllib.request.urlretrieve(f"{BASE}/{name}", path)
    sums = urllib.request.urlopen(f"{BASE}/sha256sums").read().decode()
    want = re.search(r"^([0-9a-f]{64}) \*?" + re.escape(name) + "$", sums, re.M)[1]
    if hashlib.sha256(open(path, "rb").read()).hexdigest() != want:
        sys.exit(f"vlab: checksum mismatch for {name}")
    return path


def running():
    try:
        return subprocess.run(SSH + ["true"], capture_output=True, timeout=8).returncode == 0
    except subprocess.TimeoutExpired:
        return False


def boot():
    if running():
        return
    accel = "hvf" if sys.platform == "darwin" else "kvm"
    subprocess.run(["qemu-system-aarch64", "-M", f"virt,accel={accel}", "-cpu", "host", "-smp", "4", "-m", "1024",
                    "-display", "none", "-kernel", os.path.join(DIR, KERNEL),
                    "-append", "root=/dev/vda rootwait console=ttyAMA0",
                    "-drive", f"file={DIR}/disk.img,format=raw,if=virtio",
                    "-netdev", f"user,id=n0,net=192.168.1.0/24,host=192.168.1.2,dns=192.168.1.3,hostfwd=tcp:127.0.0.1:{PORT}-192.168.1.1:22",
                    "-device", "virtio-net-pci,netdev=n0", "-serial", f"file:{DIR}/serial.log",
                    "-daemonize", "-pidfile", f"{DIR}/qemu.pid"], check=True)
    for _ in range(60):
        if running():
            return
        time.sleep(2)
    sys.exit("vlab: VM did not come up; see build/vlab/serial.log")


def setup():
    os.makedirs(DIR, exist_ok=True)
    fetch(KERNEL)
    gz = fetch(ROOTFS)
    disk = os.path.join(DIR, "disk.img")
    if not os.path.exists(disk):
        subprocess.run(f"gunzip -c '{gz}' > '{disk}' && qemu-img resize -f raw '{disk}' 768M", shell=True, check=True, capture_output=True)
    boot()
    vm("ip route replace default via 192.168.1.2; uci set network.lan.gateway=192.168.1.2; "
       "uci -q del network.lan.dns; uci add_list network.lan.dns=192.168.1.3; uci commit network; "
       "echo 'nameserver 192.168.1.3' > /tmp/resolv.conf.d/resolv.conf.auto")
    vm(f"command -v hostapd_cli >/dev/null && command -v unshare >/dev/null && lsmod | grep -q . && opkg list-installed | grep -q kmod-mac80211-hwsim && opkg list-installed | grep -q kmod-netem && command -v tc >/dev/null && command -v nft >/dev/null && opkg list-installed | grep -q kmod-veth || "
       f"(opkg update >/dev/null && opkg install {PKGS} >/dev/null && (resize2fs /dev/vda >/dev/null 2>&1 || true))", timeout=600)
    print(vm("cat /etc/openwrt_release | grep DESCRIPTION; uname -r; opkg list-installed | grep -E '^(wpad|kmod-mac80211-hwsim)'"))


def fresh_phys():
    """Reboot the VM when simulated-radio numbers are about to pass 255.

    Every reload of mac80211_hwsim hands out new phy numbers, and wmeshd
    carries a radio's index in one byte, as real routers' handful of radios
    allow. Only a reboot resets the kernel's counter.
    """
    last = vm("ls /sys/class/ieee80211 2>/dev/null | sed 's/phy//' | sort -n | tail -1; cat /lab/phys 2>/dev/null | sed 's/phy//' | sort -n | tail -1", check=False).split()
    if not last or max(int(x) for x in last) < 200:
        return
    print("rebooting the lab VM to reset radio numbering", flush=True)
    vm("sh /root/lab.sh down; reboot", check=False)
    time.sleep(8)
    for _ in range(60):
        if running():
            break
        time.sleep(2)
    else:
        sys.exit("vlab: VM did not come back after reboot")
    vm("ip route replace default via 192.168.1.2", check=False)


def push(binary=None):
    fresh_phys()
    if not binary:
        binary = os.path.join(DIR, "wmeshd")
        env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH="arm64")
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-o", binary, "./cmd/wmeshd"], cwd=ROOT, env=env, check=True)
    psk = hmac.new(bytes.fromhex(NETKEY), b"WMSH-v0-backhaul", hashlib.sha256).hexdigest()
    vm("rm -f /root/wmeshd; cat > /root/wmeshd; chmod +x /root/wmeshd", stdin=open(binary, "rb").read())
    vm("ln -sf /root/wmeshd /root/cameshd")
    vm("cat > /root/bhpsk", stdin=(psk + "\n").encode())
    for script in ("lab.sh", "parent-switch.sh", "client-roam.sh", "agent-wired.sh"):
        with open(os.path.join(os.path.dirname(__file__), script), "rb") as source:
            vm(f"cat > /root/{script}", stdin=source.read())


def wait(seconds, cond):
    """Seconds until a lab.sh condition holds inside the VM, or None."""
    out = lab(f"wait {seconds} {cond}", check=False, timeout=seconds + 30)
    return None if out == "timeout" or not out else float(out.split()[-1])


def view():
    out = lab("view", check=False)
    nodes, cur = {}, None
    for line in out.splitlines():
        m = re.match(r"node (\w+) boot=(\w+) seq=(\d+) radios=(\d+) links=(\d+) stale=(\w+) age=(\d+)s", line)
        if m:
            cur = nodes[m[1]] = {"boot": m[2], "seq": int(m[3]), "stale": m[6] == "true", "radios": [], "links": []}
        elif cur is not None and line.startswith("  radio"):
            cur["radios"].append(dict(kv.split("=") for kv in line.split()[1:]))
        elif cur is not None and line.startswith("  link"):
            cur["links"].append(dict(kv.split("=") for kv in line.split()[1:]))
    return nodes, re.findall(r"^\s+heal node=(\w+) kind=(\S+)", out, re.M)


def record(case, title, ok, measured, bound, seconds=None, **extra):
    results.append({"case": case, "title": title, "pass": bool(ok), "measured": measured, "bound": bound,
                    "seconds": None if seconds is None else round(seconds, 2), **extra})
    print(f"{'PASS' if ok else 'FAIL'}  {case:4s} {title:58s} {measured:>22s}   (need {bound})", flush=True)


def secs(v):
    return "timeout" if v is None else f"{v:.1f} s"


def within(t, bound):
    return t is not None and t <= bound


def outage(node, ip, seconds):
    sent, lost, gap = (int(x) for x in lab(f"outage {node} {ip} {seconds}", timeout=seconds + 30).split())
    return sent, lost, gap


def run_cases(only):
    want = lambda c: not only or c in only
    lab("up", timeout=120)
    lab("agent A"); lab("agent B")

    # ---- formation ----------------------------------------------------------
    t = wait(60, f"fresh {AID} {BID}")
    record("W1", "mesh forms over 6 GHz: both agents verified by radio", within(t, FORM_BOUND), secs(t), f"<= {FORM_BOUND} s", seconds=t)
    if t is None:
        print(lab("in A tail -5 /tmp/wmeshd.log", check=False)); return
    t = wait(30, f"bhlink {AID}") is not None and wait(30, f"bhlink {BID}") is not None
    nodes, heals = view()
    rssi = [int(l["rssi"]) for n in (AID, BID) for l in nodes[n]["links"]]
    record("W2", "controller sees each backhaul as a measured link", t and not heals and all(-95 < r < -5 for r in rssi),
           f"rssi {rssi} dBm, {len(heals)} heals", "a backhaul link per agent, 0 heals")
    ifs = lab("in B ls /sys/class/net").split()
    wired = [i for i in ifs if not re.match(r"(lo|br-mesh|wl-|wmbh)", i)]
    ok = lab("in B /usr/bin/ping -c 20 -i 0.05 -q 10.77.0.1", check=False)
    loss = re.search(r"(\d+)% packet loss", ok)
    record("W3", "two radio hops carry traffic; no wired path exists", not wired and loss and loss[1] == "0",
           f"{loss[1] if loss else '?'}% loss B->C, wired={wired or 'none'}", "0% loss, no wired interface")
    if want("W4"):
        # Telemetry follows the link: the first Report can precede association,
        # and the channel arrives with the next one. Allow it one refresh.
        ok, t0 = False, time.monotonic()
        while not ok and time.monotonic() - t0 < 10:
            nodes, _ = view()
            a_bh = [r for r in nodes.get(AID, {}).get("radios", []) if r["backhaul"] == "true"]
            b_bh = [r for r in nodes.get(BID, {}).get("radios", []) if r["backhaul"] == "true"]
            ok = (all(len(nodes.get(n, {}).get("radios", [])) == 2 and all(r["band"] == "3" for r in nodes[n]["radios"]) for n in (AID, BID))
                  and len(a_bh) == 1 and len(b_bh) == 1 and a_bh[0]["ch"] == "37" and b_bh[0]["ch"] == "149")
            if not ok:
                time.sleep(0.3)
        got = {n: sorted((r["band"], r["ch"], r["width"], r["backhaul"]) for r in nodes.get(n, {}).get("radios", [])) for n in (AID, BID)}
        record("W4", "telemetry: 2 radios per node, 6 GHz, backhaul channel", ok,
               f"A bh ch={a_bh[0]['ch'] if a_bh else '?'} B bh ch={b_bh[0]['ch'] if b_bh else '?'}", "ch 37 and ch 149 within 10 s", detail=got)

    # ---- radio faults -------------------------------------------------------
    if want("W5"):
        mac = lab("in B cat /sys/class/net/wmbhsta0/address")
        lab(f"in A hostapd_cli -p /var/run/hostapd -i wmbh1 deauthenticate {mac}")
        t_down = wait(3, "unlinked B") or 0.0     # None: it was back before we could look
        t_link = wait(40, "linked B")
        t_data = wait(40, "reach B 10.77.0.1")
        t_view = wait(40, f"fresh {BID}")
        total = None if None in (t_link, t_data, t_view) else t_down + t_link + t_data
        record("W5", "leaf kicked off its AP: link and data path restored", within(total, HEAL_BOUND), secs(total), f"<= {HEAL_BOUND} s",
               seconds=total, link_s=t_link)
    if want("W6"):
        time.sleep(3)
        lab("stop_proc C hostapd-wmbh0")
        t_stale = wait(STALE_BOUND + 15, f"stale {AID} {BID}")
        time.sleep(4)
        assign = vm("cat /lab/assign").split()
        t0 = time.monotonic()                  # from the moment the AP is started, not once it is up
        lab(f"ap C {assign[0]} wmbh0 37 39")
        t = wait(90, f"fresh {AID} {BID}")
        t = None if t is None else time.monotonic() - t0
        record("W6a", "root AP dies: both agents flagged", within(t_stale, STALE_BOUND), secs(t_stale), f"<= {STALE_BOUND} s", seconds=t_stale)
        record("W6b", "root AP returns: relay re-associates, both agents fresh", within(t, HEAL_BOUND), secs(t), f"<= {HEAL_BOUND} s", seconds=t)
    if want("W7"):
        time.sleep(3)
        lab("in B iw dev wmbhsta0 del")
        t_link = wait(60, "linked B")
        t_data = wait(40, "reach B 10.77.0.1")
        total = None if None in (t_link, t_data) else t_link + t_data
        record("W7", "leaf station interface destroyed: daemon rebuilds the link", within(total, HEAL_BOUND), secs(total), f"<= {HEAL_BOUND} s", seconds=total)
        wait(40, f"fresh {BID}")
    if want("W8"):
        time.sleep(3)
        lab("stop_proc B wpa; sleep 1; sh /root/lab.sh supplicant B")
        t_link = wait(60, "linked B")
        t_data = wait(40, "reach B 10.77.0.1")
        total = None if None in (t_link, t_data) else 1 + t_link + t_data
        record("W8", "leaf supplicant crashes and is respawned: link rebuilt", within(total, HEAL_BOUND), secs(total), f"<= {HEAL_BOUND} s", seconds=total)
        wait(40, f"fresh {BID}")
    if want("W9"):
        time.sleep(3)
        old = view()[0][BID]["boot"]
        lab("stop_proc B wmeshd")
        sent, lost, gap = outage("B", "10.77.0.1", 4)
        lab("agent B")
        t1, t2 = wait(40, f"newboot {BID} {old}"), wait(40, f"fresh {BID}")
        t = None if None in (t1, t2) else t1 + t2
        record("W9", "leaf daemon restarts: radio link kept, control back", within(t, JOIN_BOUND) and lost == 0,
               f"{secs(t)}, {lost}/{sent} pings lost", f"<= {JOIN_BOUND} s, 0 lost", seconds=t)
    if want("W10"):
        time.sleep(3)
        lab("stop_proc A wmeshd; sh /root/lab.sh stop_proc A wpa; sh /root/lab.sh stop_proc A hostapd-wmbh1; "
            "sh /root/lab.sh in A sh -c 'iw dev wmbhsta0 del; ip link set wmbh1 down' 2>/dev/null")
        t_stale = wait(STALE_BOUND + 15, f"stale {AID} {BID}")
        record("W10a", "relay node dies: it and the leaf behind it flagged", within(t_stale, STALE_BOUND), secs(t_stale), f"<= {STALE_BOUND} s", seconds=t_stale)
        heals = [h[0] for h in view()[1]]
        time.sleep(4)
        assign = vm("cat /lab/assign").split()
        t0 = time.monotonic()
        lab(f"ap A {assign[3]} wmbh1 149 151; sh /root/lab.sh supplicant A; sh /root/lab.sh agent A")
        t_a = wait(90, f"fresh {AID}")
        t_b = wait(90, f"fresh {BID}")
        t_data = wait(40, "reach B 10.77.0.1")
        total = None if None in (t_a, t_b, t_data) else time.monotonic() - t0
        record("W10b", "relay node returns: both hops re-form, leaf reachable", within(total, FORM_BOUND), secs(total), f"<= {FORM_BOUND} s",
               seconds=total, relay_s=t_a, heals=heals)
    if want("W11"):
        time.sleep(3)
        mac = lab("in B cat /sys/class/net/wmbhsta0/address")
        vm(f"(sleep 1; sh /root/lab.sh in A hostapd_cli -p /var/run/hostapd -i wmbh1 deauthenticate {mac}) >/dev/null 2>&1 &")
        sent, lost, gap = outage("B", "10.77.0.1", 15)
        record("W11", "data-path outage when the leaf link is reset", gap <= 3000 and sent > 100,
               f"longest gap {gap} ms, {lost}/{sent} lost", "longest gap <= 3000 ms", seconds=gap / 1000)


def parent_journal_result(case, traffic, control, journal):
    """Verify the agent's actual mutation calls against the controller and station."""
    opening = re.search(r"initial_parent=([0-9a-f:]+) target=([0-9a-f:]+)", traffic)
    final = re.search(r"reconciled_parent=([0-9a-f:]+) authorized_on=(\w+)", traffic)
    packets = re.search(r"sent=(\d+) received=(\d+) max_reply_gap_ms=([0-9.]+)", traffic)
    terminal = re.search(rf"reconciled id=(\d+) node={BID} outcome=(\d+) bssid=([0-9a-f]+)", control)
    if not all((opening, final, packets, terminal)):
        raise ValueError("missing reconciled parent, station proof or continuous probe result")
    before, target = opening.groups()
    applied = case in ("parent-switch", "parent-partial-revocation", "parent-service-gain", "parent-service-rotation", "parent-degraded-relay", "parent-proof-recovery")
    expected = target if applied else before
    outcome = 2 if applied else 3
    if final.group(1) != expected or terminal.group(2) != str(outcome) or terminal.group(3) != expected.replace(":", ""):
        raise ValueError("controller terminal outcome does not match final station association")
    receipts = [json.loads(line) for line in journal.splitlines() if line.startswith("{")]
    receipts = [r for r in receipts if r.get("origin") == "cameshd_agent_action_journal"]
    if not receipts:
        raise ValueError("missing daemon parent action journal")
    last = receipts[-1]
    if not last["boot_id"] or not last["process_epoch"] or last["scope"] != "in_process_parent_trial_calls" or (
        last["complete"] or last["external_owners"] != "unobserved" or not last["coverage_clock_valid"]
        or last["clock_gaps"] or last["discarded_through_sequence"] or last["calls_in_progress"]
        or any((r["boot_id"], r["process_epoch"]) != (last["boot_id"], last["process_epoch"]) for r in receipts)
    ):
        raise ValueError("partial, restarted or inconsistent parent journal")
    events = last["events"]
    operations = ["join", "join", "commit", "commit"] if applied else ["join", "join", "restore", "restore"]
    if [e["action"] for e in events] != operations or last["first_sequence"] != 1 or last["last_sequence"] != len(events):
        raise ValueError("missing parent mutation or terminal receipt")
    previous = last["coverage_start_uptime_ms"]
    for index, event in enumerate(events):
        if event["trial_id"] != int(terminal.group(1)) or event["interface"] != "wmbhsta0" or (
            event["phase"] != ("begin" if index % 2 == 0 else "returned")
            or event["bssid"] != (target if index < 2 else expected)
            or event["sequence"] != index + 1 or event["call_sequence"] != 1 + (index // 2) * 2
            or not previous <= event["at_uptime_ms"] <= last["coverage_end_uptime_ms"]
        ):
            raise ValueError("trial, BSSID, operation interval or recorded sequence differs")
        previous = event["at_uptime_ms"]
    return {"case": case, "controller_trial_id": int(terminal.group(1)), "controller_outcome": outcome,
            "final_authorized_parent": expected, "authorized_on": final.group(2),
            "sent": int(packets.group(1)), "received": int(packets.group(2)),
            "maximum_reply_gap_ms": float(packets.group(3)), "journal": last}


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("cmd", choices=["setup", "test", "agent-wired", "agent-wired-bounded", "agent-control-ingress", "client-roam", "mlo-survivor", "mlo-service-fallback", "parent-switch", "parent-partial-revocation", "parent-rollback", "parent-service-gain", "parent-service-rotation", "parent-service-loss", "parent-degraded-relay", "parent-proof-recovery", "sh", "stop"])
    ap.add_argument("rest", nargs="*")
    ap.add_argument("--json")
    ap.add_argument("--bin", help="linux/arm64 wmeshd binary to test (built from the tree if omitted)")
    ap.add_argument("--loss", choices=("disable","remove"), default="disable", help="MLO abrupt disable or announced removal")
    ap.add_argument("--hostapd", help="optional Linux arm64 lab hostapd with LINK_REMOVE for announced removal")
    ap.add_argument("--dispatch", choices=("hostapd", "cameshd"), default="hostapd")
    ap.add_argument("--akm", choices=("SAE", "FT-SAE"), default="SAE", help="client roaming security profile")
    ap.add_argument("--prune-source", action="store_true", help="FT lab contrast: clear a stale source AP record after target service verification")
    ap.add_argument("--only", default="")
    ap.add_argument("--keep", action="store_true", help="leave the mesh running after the tests")
    a = ap.parse_args()
    if a.prune_source and (a.cmd != "client-roam" or a.akm != "FT-SAE"):
        ap.error("--prune-source requires client-roam --akm FT-SAE")
    os.makedirs(DIR, exist_ok=True)
    if a.cmd == "setup":
        return setup()
    if a.cmd == "stop":
        vm("sh /root/lab.sh down; poweroff", check=False)
        return
    boot()
    if a.cmd == "sh":
        print(vm(" ".join(a.rest), check=False))
        return
    push(a.bin)
    if a.cmd in ("client-roam", "mlo-survivor", "mlo-service-fallback"):
        probe = os.path.join(DIR, "t2-probe")
        env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH="arm64")
        subprocess.run(["go", "build", "-trimpath", "-o", probe, "./tools/t2-probe"], cwd=ROOT, env=env, check=True)
        with open(probe, "rb") as source:
            vm("cat > /root/t2-probe && chmod 755 /root/t2-probe", stdin=source.read())
        if a.cmd == "mlo-service-fallback":
            for name in ("mlo-survivor.sh", "mlo-service-fallback.sh"):
                with open(os.path.join(ROOT, "tools/vlab", name), "rb") as source:
                    vm("cat > /root/" + name, stdin=source.read())
            try:
                print(vm("sh /root/mlo-service-fallback.sh up"))
                outcome = vm("sh /root/mlo-service-fallback.sh run")
                print(outcome)
                raw = vm("cat /tmp/vlab-mlo/recovery.json")
                probe = json.loads(raw)
                replies = sorted(p["reply_uptime_ms"] for p in probe["samples"] if "reply_uptime_ms" in p)
                fault = 1000 * float(re.search(r"^fault_uptime ([\d.]+)",outcome,re.M)[1])
                verified = 1000 * float(re.search(r"^verified_uptime ([\d.]+)",outcome,re.M)[1])
                post = [p for p in probe["samples"] if p["sent_uptime_ms"] > verified + probe["uptime_anchor_error_ms"]]
                guarded = ("service_verified_on_disjoint_fallback" in outcome and "state=DISABLED" in outcome
                           and "from 198.18.78.2 dev single0" in outcome and any(t < fault-10 for t in replies)
                           and bool(post) and all("reply_uptime_ms" in p for p in post))
                result = {"verified_recovery": guarded, "fault_uptime_ms": fault, "verified_uptime_ms": verified,
                          "received": probe["received"], "sent": probe["sent"], "post_verification_requests": len(post),
                          "max_reply_gap_ms": round(max((b-a for a,b in zip(replies,replies[1:])),default=0),3),
                          "events": outcome.splitlines()}
                if a.json:
                    with open(a.json, "w") as output:
                        json.dump(result,output,indent=2)
                        output.write("\n")
                    with open(a.json + ".traffic.json.gz", "wb") as output:
                        output.write(gzip.compress(raw.encode(),mtime=0))
                if not guarded:
                    raise SystemExit(1)
            finally:
                if not a.keep:
                    vm("sh /root/mlo-survivor.sh down",check=False)
            return
        if a.cmd == "mlo-survivor":
            guest = "sh /root/mlo-survivor.sh"
            with open(os.path.join(ROOT, "tools/vlab/mlo-survivor.sh"), "rb") as source:
                vm("cat > /root/mlo-survivor.sh", stdin=source.read())
            if a.hostapd:
                with open(a.hostapd, "rb") as source:
                    vm("cat > /root/hostapd-mlo-test && chmod 755 /root/hostapd-mlo-test", stdin=source.read())
                guest = "MLO_HOSTAPD=/root/hostapd-mlo-test " + guest
            try:
                print(vm(guest + " up"))
                states = vm(guest + " run " + a.loss)
                raw = vm("cat /tmp/vlab-mlo/" + a.loss + ".json")
                result = summarize_mlo(states, json.loads(raw))
                print(json.dumps(result, indent=2))
                if a.json:
                    with open(a.json, "w") as output:
                        json.dump(result, output, indent=2)
                        output.write("\n")
                    with open(a.json + ".traffic.json.gz", "wb") as output:
                        output.write(gzip.compress(raw.encode(), mtime=0))
                if not result["single_link_data_survived"]:
                    raise SystemExit(1)
            finally:
                if not a.keep:
                    vm(guest + " down", check=False)
            return
        try:
            print(lab("client-roam up " + a.akm))
            print(lab("client-roam run " + a.dispatch + (" prune" if a.prune_source else "")))
            directory = "/tmp/vlab-client-roam"
            raw = vm("cat " + directory + "/traffic.json")
            result = summarize_roam(a.dispatch, vm("cat " + directory + "/events"),
                                    vm("cat " + directory + "/ap-events"), json.loads(raw))
            result["old_ap_cleanup"] = a.prune_source
            result["akm"] = a.akm
            result["ft_authorizations"] = sum(row["ft_authentication"] for row in result["attempts"])
            result["dispatcher_output"] = vm("cat " + directory + "/dispatch.log").splitlines()
            if a.json:
                with open(a.json, "w") as out:
                    json.dump(result, out, indent=2)
                    out.write("\n")
                with open(a.json + ".traffic.json.gz", "wb") as out:
                    out.write(gzip.compress(raw.encode(), mtime=0))
            print(f"{result['authorized']}/10 authorized, {result['accepted_responses']}/10 BTM accepted, "
                  f"{result['verified_service']}/10 service verified")
            if (not all(result[k] == 10 for k in ("authorized", "accepted_responses", "verified_service"))
                    or (a.akm == "FT-SAE" and result["ft_authorizations"] != 10)
                    or any(row["max_bracketing_reply_gap_ms"] is None or row["control_reply"] != "OK"
                           for row in result["attempts"])):
                raise SystemExit(1)
        finally:
            if not a.keep:
                lab("client-roam down", check=False)
        return
    try:
        if a.cmd == "agent-control-ingress":
            helper = os.path.join(DIR, "control-peer")
            env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH="arm64")
            subprocess.run(["go", "build", "-trimpath", "-o", helper, "./tools/vlab/control-peer"], cwd=ROOT, env=env, check=True)
            with open(helper, "rb") as source:
                vm("cat >/root/control-peer && chmod 755 /root/control-peer", stdin=source.read())
        if a.cmd in ("agent-wired", "agent-wired-bounded", "agent-control-ingress"):
            print(lab(a.cmd))
            return
        if a.cmd in ("parent-service-gain", "parent-service-rotation", "parent-service-loss", "parent-degraded-relay", "parent-proof-recovery"):
            endpoint = os.path.join(DIR, "wmesh-measure-endpoint")
            env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH="arm64")
            subprocess.run(["go", "build", "-trimpath", "-o", endpoint, "./cmd/wmesh-measure-endpoint"], cwd=ROOT, env=env, check=True)
            with open(endpoint, "rb") as source:
                vm("cat > /root/wmesh-measure-endpoint && chmod 755 /root/wmesh-measure-endpoint", stdin=source.read())
        if a.cmd in ("parent-switch", "parent-partial-revocation", "parent-rollback", "parent-service-gain", "parent-service-rotation", "parent-service-loss", "parent-degraded-relay", "parent-proof-recovery"):
            traffic = lab(a.cmd)
            print(traffic)
            if a.json or a.cmd in ("parent-proof-recovery", "parent-service-rotation"):
                receipt = parent_journal_result(a.cmd, traffic, lab("in C cat /tmp/wmeshd.log"),
                                                lab("in B cat /tmp/wmeshd.log"))
            if a.cmd == "parent-service-rotation":
                stronger = re.search(r"unowned_bssid=([0-9a-f:]+) signal=(-?\d+) verified_root=([0-9a-f:]+) signal=(-?\d+)", traffic)
                if not stronger or int(stronger[2]) <= int(stronger[4]) or (
                    f"unowned_bssid_still_observed={stronger[1]}" not in traffic
                    or stronger[3] != receipt["final_authorized_parent"]):
                    raise ValueError("stronger unowned BSSID or final verified root proof missing")
                receipt["unowned_bssid"] = stronger[1]
                receipt["unowned_signal_dbm"] = int(stronger[2])
                receipt["verified_root_signal_dbm"] = int(stronger[4])
                if a.json:
                    raw = {"fixture_stdout": traffic, "scan_before": vm("cat /tmp/rotation-scan"),
                           "scan_after": lab("in B wpa_cli -i wmbhsta0 scan_results"),
                           "controller_log": lab("in C cat /tmp/wmeshd.log"),
                           "relay_log": lab("in A cat /tmp/wmeshd.log"),
                           "leaf_log": lab("in B cat /tmp/wmeshd.log"),
                           "leaf_ping": lab("in B cat /tmp/parent-pings"),
                           "final_association": lab("in B iw dev wmbhsta0 link"),
                           "rogue_ap_status": lab("in C hostapd_cli -p /var/run/hostapd-$(sed -n '2p' /lab/phys) -i wmbh-rogue status")}
                    with open(a.json + ".raw.json.gz", "wb") as stream:
                        stream.write(gzip.compress(json.dumps(raw, sort_keys=True).encode(), mtime=0))
            if a.cmd == "parent-proof-recovery":
                reverse = lab("parent-proof-return")
                print(reverse)
                returned = re.search(r"return_sent=(\d+) return_received=(\d+) return_max_gap_ms=([0-9.]+)", reverse)
                logs = lab("in B cat /tmp/wmeshd.log")
                journals = [json.loads(line) for line in logs.splitlines() if line.startswith("{")]
                final = [r for r in journals if r.get("origin") == "cameshd_agent_action_journal"][-1]
                initial = receipt["journal"]
                events = final["events"]
                if (not returned or final["process_epoch"] != initial["process_epoch"] or final["boot_id"] != initial["boot_id"]
                        or final["clock_gaps"] or final["calls_in_progress"] or final["discarded_through_sequence"]
                        or events[:4] != initial["events"] or len(events) != 8 or
                        [(e["trial_id"], e["action"], e["phase"]) for e in events[4:]] !=
                        [(2, action, phase) for action in ("join", "commit") for phase in ("begin", "returned")]):
                    raise ValueError("return trip missing a continuous two-switch action journal or traffic result")
                receipt["return_trip"] = {"sent": int(returned[1]), "received": int(returned[2]),
                                          "maximum_reply_gap_ms": float(returned[3]), "journal": final}
            if a.json:
                with open(a.json, "w") as stream:
                    json.dump(receipt, stream, indent=2)
                    stream.write("\n")
            return
        run_cases(set(filter(None, a.only.split(","))))
    finally:
        if not a.keep:
            lab("down", check=False)
    failed = [r["case"] for r in results if not r["pass"]]
    print(f"\n{len(results) - len(failed)}/{len(results)} cases passed" + (f"; failed: {', '.join(failed)}" if failed else ""))
    if a.json:
        with open(a.json, "w") as f:
            json.dump({"date": time.strftime("%Y-%m-%d"), "openwrt": REL, "stale_ttl_s": STALE_TTL, "results": results}, f, indent=2)
            f.write("\n")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
