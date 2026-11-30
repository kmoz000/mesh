"""Run ten isolated QEMU carrier cycles on the spare NIC in a private guest."""
import argparse
import json
from pathlib import Path
import socket
import subprocess
import time

p = argparse.ArgumentParser()
p.add_argument("directory", type=Path)
p.add_argument("guest_stage")
args = p.parse_args()
d = args.directory
stage = args.guest_stage
with socket.socket(socket.AF_UNIX) as control:
    control.connect(str(d/"qmp"))
    wire = control.makefile("rwb", buffering=0)
    assert "QMP" in json.loads(wire.readline())
    def request(cmd, **kwargs):
        wire.write(json.dumps({"execute": cmd, "arguments": kwargs}).encode() + b"\n")
        while True:
            reply = json.loads(wire.readline())
            if "error" in reply:
                raise RuntimeError(reply)
            if "return" in reply:
                return
    request("qmp_capabilities")
    for i, arm in enumerate("abba", 1):
        log = d/f"guest-{i:02}.log"
        cmd = (f"set -eu; cd {stage}; sha256sum -c SHA256SUMS; "
               f"WMESH_LAB_CARRIER=1 WMESH_LAB_MARKED_RETURN=1 WMESH_LAB_STREAM_PORT={53117+i} "
               f"sh {stage}/guest-flow.sh {stage}/{arm} eth1 eth2 {stage}/stream")
        with log.open("x") as out, subprocess.Popen([str(d/"ssh"),cmd],stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,text=True) as child:
            try:
                for line in child.stdout:
                    out.write(line); out.flush()
                    if line.strip() == "WAIT_FOR_HOST_CARRIER_DOWN":
                        request("set_link",name="trialwire",up=False)
                    elif line.strip() == "WAIT_FOR_HOST_CARRIER_UP":
                        request("set_link",name="trialwire",up=True)
            finally:
                request("set_link",name="trialwire",up=True)
        result = log.read_text()
        ok = (child.returncode == 0 and
              result.count("PASS 220 ordered bidirectional frames on original sockets") == 1 and
              result.count("PASS carrier recovery with both independent defaults preserved") == 1 and
              "Guest cleanup verified:" in result)
        print(f"guest_trial={i} ordered=220x2 cleanup={ok} exit={child.returncode}",flush=True)
        if not ok:
            raise SystemExit(1)
