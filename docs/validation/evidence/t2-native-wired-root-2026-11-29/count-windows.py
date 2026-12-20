"""Recompute per-port handshake counts from one archived T2 campaign."""

import gzip
from pathlib import Path
import re
import sys

base = Path(__file__).parent
campaign = sys.argv[1]
if campaign not in ("short", "full"):
    raise SystemExit("choose short or full")

seconds, before, after = map(
    float, (base / f"{campaign}-clock.txt").read_text().splitlines()[0].split()
)
utc_offset = seconds - (before + after) / 2
uptime = {}
for line in (base / f"{campaign}-cycles.txt").read_text().splitlines():
    cycle, phase, timestamp, physical, vlan, *_ = line.split()
    assert physical == vlan == "1"
    uptime[int(cycle), phase] = float(timestamp)

requests = re.compile(r"198\.18\.88\.3\.(\d+) > 198\.18\.88\.1\.5201: Flags \[S\]")
replies = re.compile(r"198\.18\.88\.1\.5201 > 198\.18\.88\.3\.(\d+): Flags \[S\.\]")
records = {}
for name in ("vlan", "wds"):
    records[name] = []
    with gzip.open(base / f"{campaign}-{name}.txt.gz", "rt") as capture:
        for line in capture:
            if line[:1].isdigit():
                records[name].append((float(line.split()[0]), line))

print("cycle phase duration_s vlan_syn vlan_syn_ack vlan_matched_ports"
      " native_syn native_syn_ack native_matched_ports")
for cycle in range(1, 11):
    for phase in ("down", "up"):
        begin = uptime[cycle, phase]
        end = uptime[cycle, phase + "_end"]
        counts = []
        for name in ("vlan", "wds"):
            selected = [line for time, line in records[name]
                        if begin + utc_offset + .020 < time < end + utc_offset - .020]
            syn = [p for line in selected for p in requests.findall(line)]
            ack = [p for line in selected for p in replies.findall(line)]
            counts.extend([len(syn), len(ack), len(set(syn) & set(ack))])
        print(cycle, phase, f"{end - begin:.2f}", *counts)
