#!/usr/bin/env python3
"""Read-only host-route gate before a disruptive two-router MLO trial.

An apparent router Ethernet SSH forward is not independent management when
the host itself reaches that forward through a tunnel. A physical-looking
route is only a candidate: this tool never attests end-to-end independence.
"""

import argparse
import ipaddress
import json
import platform
import re
import subprocess


TUNNEL_PREFIXES = ("utun", "tun", "tap", "wg", "tailscale", "zt", "ppp", "wantastic")


def parse_interface(output, system):
    if system == "Darwin":
        matches = re.findall(r"^\s*interface:\s*(\S+)\s*$", output, re.MULTILINE)
    elif system == "Linux":
        matches = re.findall(r"(?:^|\s)dev\s+(\S+)(?:\s|$)", output)
    else:
        raise ValueError("unsupported host operating system")
    if len(matches) != 1 or not re.fullmatch(r"[A-Za-z0-9_.:-]{1,32}", matches[0]):
        raise ValueError("host route has no unique interface")
    return matches[0]


def classify_route(interface):
    if interface.lower().startswith(TUNNEL_PREFIXES):
        return "tunnel"
    if interface.lower() in ("lo", "lo0"):
        return "loopback"
    return "route_candidate_only"


def audit(addresses, system, run):
    if system not in ("Darwin", "Linux"):
        raise ValueError("unsupported host operating system")
    routes = []
    for role, target in addresses:
        ipaddress.ip_address(target)
        cmd = ["route", "-n", "get", target] if system == "Darwin" else ["ip", "-o", "route", "get", target]
        output = run(cmd)
        interface = parse_interface(output, system)
        routes.append({"role": role, "target": target, "interface": interface,
                       "classification": classify_route(interface)})
    blocked = any(r["classification"] != "route_candidate_only" for r in routes)
    return {"kind": "t2_mlo_host_management_route_audit", "routes": routes,
            "result": "blocked_tunnel_or_loopback" if blocked else "route_candidate_only",
            "independent_management_proven": False,
            "reason": "host route is necessary but cannot prove forwarding survives a radio or overlay outage"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", required=True, help="root management IP")
    parser.add_argument("--relay", required=True, help="relay management IP")
    parser.add_argument("--ethernet-forward", required=True,
                        help="host target advertised as an independent Ethernet SSH forward")
    args = parser.parse_args()
    def run(cmd):
        return subprocess.run(cmd, check=True, text=True, capture_output=True, timeout=5).stdout
    try:
        report = audit((("root", args.root), ("relay", args.relay),
                        ("ethernet_forward", args.ethernet_forward)), platform.system(), run)
    except (ValueError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
        parser.error(str(exc))
    print(json.dumps(report, indent=2))
    # Even a route_candidate_only result needs external outage-survival proof.
    return 2 if report["result"].startswith("blocked") else 0


if __name__ == "__main__":
    raise SystemExit(main())
