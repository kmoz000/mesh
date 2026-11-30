"""Join local receive gaps and packet fingerprints to monotonic carrier samples."""
from collections import Counter
from datetime import datetime
import json
import gzip
from pathlib import Path
import re
import sys

root = Path(sys.argv[1])
hw = root / "hardware"
port = int(sys.argv[2])

def lines(name):
    path = hw / name
    if path.exists():
        return path.read_text().splitlines()[1:]
    with gzip.open(str(path) + ".gz", "rt") as input_file:
        return input_file.read().splitlines()[1:]

def flows(name):
    records = []
    for line in lines(name):
        match = re.match(r"^([0-9.]+) IP (198.18.2[0-9.]+) > (198.18.2[0-9.]+): Flags \[([^]]+)\].* length (\d+)$", line)
        if match:
            relay = f"198.18.210.2.{port}"
            root = "198.18.213.1.54210"
            if (match[2], match[3]) == (relay, root):
                direction = "relay_to_root"
            elif (match[2], match[3]) == (root, relay):
                direction = "root_to_relay"
            else:
                continue
            records.append((float(match[1]), direction, int(match[5]), line.split(" IP ", 1)[1]))
    return records

result = {}
for name in ("38-server.csv", "39-client.csv"):
    rows = [line.split(",") for line in lines(name)]
    received = [row for row in rows if row[0] == "rx"]
    sockets = [row for row in rows if row[0] == "socket"]
    seq = [int(row[1]) for row in received]
    gaps = [((int(b[3]) - int(a[3])) / 1e6, int(a[1]), int(b[1])) for a, b in zip(received, received[1:])]
    result[name] = dict(received=len(seq), complete=(seq == list(range(1,421))), max_local_receive_gap_ms=max(gaps,default=None), socket_events=sockets)
carrier = [(float(line.split(",")[0]),int(line.split(",")[1])) for line in lines("39-carrier-series") if re.match(r"^[\d.]+,[01]$",line)]
zeros = [t for t,c in carrier if c == 0]
anchors = [list(map(float,lines(name)[0].split())) for name in ("39-clock-before-fault", "39-clock-after-recover")]
# /proc/uptime reports centiseconds, truncated. Add 20 ms beyond the
# wall-clock brackets for each edge and use the more conservative anchor.
low = min(zeros) + max(end - uptime for start,uptime,end in anchors) + .020
high = max(zeros) + min(start - uptime - .010 for start,uptime,end in anchors) - .020
result["carrier"] = dict(last_prior_one=max(t for t,c in carrier if c and t < min(zeros)), first_zero=min(zeros), last_zero=max(zeros), first_next_one=min(t for t,c in carrier if c and t > max(zeros)), strict_wall_start=low,strict_wall_end=high)
# Reject split/out-of-order carrier windows. A brief unparseable sample
# outside the conservative low interval is permitted and expands the bound.
if any(c==1 and min(zeros)<t<max(zeros) for t,c in carrier) or any(b[0]<=a[0] for a,b in zip(carrier,carrier[1:])):
    raise ValueError("ambiguous carrier window")
result["carrier"]["max_zero_sample_spacing"] = max((b-a for a,b in zip(zeros,zeros[1:])),default=0)
agent = lines("39-agent-log")
result["agent"] = [l for l in agent if "verified" in l or "wired_carrier_down" in l or "marked_wired" in l or "observation_error" in l]
def event_time(label):
    for l in agent:
        if l.endswith(" "+label):
            return datetime.fromisoformat(l.split()[0]).timestamp()
    return float('inf')
after = event_time("primary_service_verified_after_return")
for path, local,remote in [("wifi","39-wmbhsta0.frames","38-wr3air.frames"),("wire","39-wr3v.frames","38-wr3gw.frames")]:
    records=flows(local); matching=Counter(x[3] for x in flows(remote))
    result[path]={}
    for direction in ["relay_to_root","root_to_relay"]:
        data=[row for row in records if row[1]==direction and row[2]>0]
        cf=[row for row in data if low<row[0]<high]
        ack=[row for row in records if row[1]==direction and row[2]==0 and low<row[0]<high]
        result[path][direction]=dict(total_payload_segments=len(data),first_payload_wall=data[0][0] if data else None,last_payload_wall=data[-1][0] if data else None,positive_length_during_zero=len(cf),mirrored_payload_during_zero=sum(bool(matching[r[3]]) for r in cf),mirrored_zero_length_during_zero=sum(bool(matching[r[3]]) for r in ack),mirrored_payload_after_return=sum(bool(matching[r[3]]) for r in data if r[0]>after+.02),mirrored_payload_before_fault=sum(bool(matching[r[3]]) for r in data if r[0]<low-.2))
# The relay VLAN packet capture exits at carrier loss. Use the root wired
# gateway capture for data-plane failback. Matched wired fingerprints before
# the fault give a bracket for the root minus relay wall-clock offset.
gateway = flows("38-wr3gw.frames")
relay = flows("39-wr3v.frames")
gateway_times = {row[3]: row[0] for row in gateway if row[2] > 0}
offsets = {
    direction: [gateway_times[row[3]] - row[0] for row in relay
                if row[1] == direction and row[2] > 0 and row[3] in gateway_times]
    for direction in ("relay_to_root", "root_to_relay")
}
lower = max(offsets["root_to_relay"])
upper = min(offsets["relay_to_root"])
assert lower <= upper
first_up = result["carrier"]["first_next_one"]
last_zero = result["carrier"]["last_zero"]
anchor_min = min(start - uptime - .010 for start, uptime, end in anchors)
anchor_max = max(end - uptime for start, uptime, end in anchors)
result["wire_gateway"] = {}
for direction in offsets:
    returned = [row for row in gateway if row[1] == direction and row[2] > 0
                and row[0] > first_up + anchor_max + upper]
    first = returned[0][0]
    result["wire_gateway"][direction] = dict(
        first_return_payload_root_wall=first,
        resumed_payload_segments=len(returned),
        from_first_up_sample_seconds=[first - upper - first_up - anchor_max,
                                      first - lower - first_up - anchor_min],
        from_actual_up_edge_seconds=[first - upper - first_up - anchor_max,
                                     first - lower - last_zero - anchor_min],
        segments_after_daemon_verified=sum(row[0] > after + upper for row in returned))
result["wire_gateway"]["root_minus_relay_seconds_pre_fault"] = [lower, upper]
probe = root/"mgmt/wifi-ssh.jsonl"
source = probe.open() if probe.exists() else gzip.open(str(probe)+".gz","rt")
with source:
    replies = [json.loads(line) for line in source]
result["wifi_management"] = dict(sent=len(replies),received=sum(row["rc"]==0 for row in replies))
probe_times=[datetime.fromisoformat(row["utc_send"]).timestamp() for row in replies]
result["wifi_management"]["consecutive"] = [row["seq"] for row in replies] == list(range(len(replies)))
result["wifi_management"]["max_interval_s"] = max((b-a for a,b in zip(probe_times,probe_times[1:])),default=None)
result["wifi_management"]["covers_fault_and_return"] = bool(probe_times and probe_times[0] < low - 1 and probe_times[-1] > after + 1)
print(json.dumps(result,indent=2,sort_keys=True))
