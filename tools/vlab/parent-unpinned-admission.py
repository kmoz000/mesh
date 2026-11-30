#!/usr/bin/env python3
"""Run the unpinned parent fixture in an already booted disposable vlab guest.

Usage: parent-unpinned-admission.py BINARY stock|patched|fault|strong-fault OUT.json
The guest is always torn down, including on a failed assertion. This copies
only guest fixture scripts and the supplied binary; it never touches routers.
"""
import hashlib
import json
import os
from pathlib import Path
import sys

import vlab


def main():
    binary, arm, output = sys.argv[1:]
    if arm not in ("stock", "patched", "fault", "strong-fault"):
        raise SystemExit("invalid arm")
    if not vlab.running():
        raise SystemExit("disposable vlab guest is not running")
    here = Path(__file__).resolve().parent
    data = {
        "arm": arm,
        "binary_sha256": hashlib.sha256(Path(binary).read_bytes()).hexdigest(),
        "fixture_sha256": {},
        "guest_port": vlab.PORT,
    }
    for name in ("parent-unpinned-lab.sh", "parent-unpinned-switch.sh"):
        data["fixture_sha256"][name] = hashlib.sha256((here / name).read_bytes()).hexdigest()
    try:
        vlab.push(binary)
        for guest, source in (("lab.sh", "parent-unpinned-lab.sh"),
                              ("parent-switch.sh", "parent-unpinned-switch.sh")):
            vlab.vm("cat > /root/" + guest, stdin=(here / source).read_bytes())
        command = "parent-unpinned" + ("-strong-fault" if arm == "strong-fault"
                                       else "-fault" if arm == "fault" else "")
        try:
            data["result"] = vlab.lab(command, timeout=150)
        except Exception as exc:
            data["error"] = str(exc)
        for name, command in {
            "root_log": "in C cat /tmp/wmeshd.log",
            "leaf_log": "in B cat /tmp/wmeshd.log",
            "leaf_link": "in B iw dev wmbhsta0 link",
            "leaf_status": "in B wpa_cli -i wmbhsta0 status",
            "leaf_root_ping": "in B /usr/bin/ping -n -I 10.77.0.3 -c 5 -i 0.1 -W 1 10.77.0.1",
            "candidate_fault": "in C nft list chain inet parent_fault input",
            "profiles": "in B wpa_cli -i wmbhsta0 list_networks",
            "bssid_pin": "in B wpa_cli -i wmbhsta0 get_network 0 bssid",
            "root_ap": "in C hostapd_cli -i wmbh0 status",
            "relay_ap": "in A hostapd_cli -i wmbh1 status",
        }.items():
            data[name] = vlab.lab(command, check=False)
    finally:
        try:
            data["lab_down"] = vlab.lab("down", check=False)
        finally:
            Path(output).write_text(json.dumps(data, indent=2) + "\n")


if __name__ == "__main__":
    main()
