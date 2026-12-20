"""Run on a disposable OpenWrt guest with a dedicated QMP link, never a router."""
import argparse
import json
import re
import socket
import subprocess
import threading
from pathlib import Path

FILES = ["svc-port.frames", "ap-service.frames", "agent.log", "server.csv", "client.csv",
         "ap-service.stats", "svc-port.stats"]
EDGE_FILES = ["asymmetric-count", "asymmetric-end", "last-zero", "first-up"]


def request(wire, command, **arguments):
    wire.write(json.dumps({"execute": command, "arguments": arguments}).encode() + b"\n")
    while True:
        reply = json.loads(wire.readline())
        if "return" in reply:
            return
        if "error" in reply:
            raise RuntimeError(reply)


def run_slot(directory, asymmetric, slot, arm):
    output = directory / "return-proof"
    if asymmetric:
        output /= "edge"
    folder = output / f"{slot}{arm}"
    folder.mkdir(parents=True)
    guest_script = "guest-edge.sh" if asymmetric else "guest.sh"
    ssh = str(directory / "ssh")
    command = (f"PROOF_RETURN={int(arm == 'b')} WMESH_LAB_CARRIER=1 WMESH_LAB_MARKED_RETURN=1 "
               f"WMESH_LAB_STREAM_PORT={53117+slot} sh /tmp/return-proof/{guest_script} "
               "/tmp/return-proof/agent eth1 eth2 /tmp/return-proof/stream")
    guest = None
    with socket.socket(socket.AF_UNIX) as control:
        control.connect(str(directory / "qmp3"))
        with control.makefile("rwb", buffering=0) as wire:
            assert "QMP" in json.loads(wire.readline())
            request(wire, "qmp_capabilities")
            timer = None
            with (folder/"run.log").open("x") as log, subprocess.Popen(
                    [ssh, command], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True) as child:
                try:
                    for line in child.stdout:
                        log.write(line)
                        log.flush()
                        if line.startswith("evidence_dir="):
                            guest = line.strip().split("=")[1]
                        if line.strip() == "WAIT_FOR_HOST_CARRIER_DOWN":
                            assert timer is None
                            request(wire, "set_link", **{"name": "trialwire", "up": False})
                            timer = threading.Timer(2, request, args=(wire, "set_link"),
                                                    kwargs={"name": "trialwire", "up": True})
                            timer.start()
                finally:
                    if timer:
                        timer.join()
                    request(wire, "set_link", **{"name": "trialwire", "up": True})
    if not guest or not re.fullmatch(r"/tmp/wired-service\.[A-Za-z0-9]+", guest):
        raise ValueError("missing private fixture directory")
    for filename in FILES + (EDGE_FILES if asymmetric else []):
        with (folder/filename).open("xb") as out:
            subprocess.run([ssh, f"test ! -f {guest}/{filename} || cat {guest}/{filename}"],
                           stdout=out, check=True)
    if child.returncode != 0:
        raise RuntimeError(f"fixture exited {child.returncode}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("directory", type=Path)
    parser.add_argument("mode", choices=["natural", "asymmetric"])
    args = parser.parse_args()
    for slot, arm in enumerate("abba", 1):
        run_slot(args.directory, args.mode == "asymmetric", slot, arm)
