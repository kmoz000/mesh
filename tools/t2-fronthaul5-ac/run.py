"""Bracket each timed wireless transfer with both endpoints' peer AC counters."""
import argparse
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import re
import subprocess


def main():
    p = argparse.ArgumentParser(description=__doc__)
    for arg in ("root-socket", "relay-socket", "root-stage", "relay-ap", "output"):
        p.add_argument("--" + arg, required=True)
    args = p.parse_args()
    if not re.fullmatch(r"/tmp/camesh-roam-root\.[a-zA-Z0-9]{6}", args.root_stage):
        p.error("invalid owned root stage")
    if not re.fullmatch(r"cap[a-z]{8}1", args.relay_ap):
        p.error("invalid isolated relay AP")
    directory = Path(args.output)
    directory.mkdir(mode=0o700, exist_ok=False)

    def run(node, remote, *, timeout=15):
        mux, host = ((args.root_socket, "10.255.255.38") if node == "sta"
                     else (args.relay_socket, "192.168.24.252"))
        return subprocess.check_output(["ssh", "-o", "BatchMode=yes", "-S", mux, "root@" + host,
                                        remote], text=True, timeout=timeout)

    def snapshot(node, key, edge):
        iface, peer = (("csta5", "06:03:7f:12:46:46") if node == "sta"
                       else (args.relay_ap, "0e:03:7f:12:41:41"))
        data = run(node, f"set -e; test ! -e /tmp/ca-fr5-ac1-cap/trial/restored; "
                   "grep -Eq '^limit speed.*:[[:space:]]*5000 Mbps$' /sys/kernel/debug/tdma_radio/wifi1/cfg; "
                   f"for q in /sys/class/net/{iface}/queues/rx-*; do test \"$(cat \"$q/rps_cpus\")\" = d; done; "
                   f"cat /proc/uptime; cat /proc/stat | head -5; cat /sys/class/net/{iface}/ifindex; "
                   f"apstats -s -m {peer}; cat /proc/uptime")
        (directory / f"{key}.{node}.{edge}").write_text(data)
        if f"Node Level Stats: {peer} (under VAP {iface})" not in data:
            raise ValueError("apstats peer/VAP mismatch: " + node)

    with ThreadPoolExecutor(max_workers=2) as pool:
        for phase in ("A1", "B", "A2"):
            for direction in ("up", "down"):
                key = f"{phase}-{direction}"
                for edge in ("before", "after"):
                    for result in [pool.submit(snapshot, node, key, edge) for node in ("sta", "ap")]:
                        result.result()
                    if edge == "before":
                        run("sta", f"cd {args.root_stage} && sh ./window.sh {phase} {direction}", timeout=19)
                print(f"{key} complete", flush=True)


if __name__ == "__main__":
    main()
