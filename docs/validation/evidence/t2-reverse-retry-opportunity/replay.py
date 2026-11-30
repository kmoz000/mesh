"""Join existing physical captures on the server clock. Run from any directory."""
import datetime
import gzip
import json
import re
from pathlib import Path

HERE = Path(__file__).resolve().parent
CAMPAIGNS = {"T": "t2-carrier-ten-physical", "D": "t2-wired-return-reset-diagnostics", "W": "t2-carrier-wake-abba"}
SERVER = "198.18.213.1.54210"
PACKET = re.compile(r"^(\d+\.\d+) IP (\S+) > (\S+): Flags .*?, length (\d+)$")
SEQUENCE = re.compile(r"\bseq (\d+):(\d+)")

def packets(path):
    result = []
    with gzip.open(path, "rt") as stream:
        for line in stream:
            match = PACKET.match(line)
            if match and SERVER in (match[2], match[3]):
                seq = SEQUENCE.search(line)
                result.append((float(match[1]), match[2], int(match[4]), seq.groups() if seq else None))
    return result

def trial(path, label):
    for name in ("observed", "summary", "partial"):
        source = path / f"{name}.json.gz"
        if source.exists():
            break
    with gzip.open(source) as stream:
        observation = json.load(stream)
    lower, upper = observation["wire_gateway"]["root_minus_relay_seconds_pre_fault"]
    carrier = observation["carrier"]
    start, end = carrier["strict_wall_start"] + upper, carrier["strict_wall_end"] + lower
    verify = next(x.split()[0] for x in observation["agent"] if x.endswith(" service_verified_on_wireless_fallback"))
    verified_by = datetime.datetime.fromisoformat(verify.replace("Z", "+00:00")).timestamp() + upper

    air = packets(path/"hardware/38-wr3air.frames.gz")
    wire = packets(path/"hardware/38-wr3gw.frames.gz")
    ingress = next(t for t, src, _, _ in air if t >= start and src != SERVER)
    first_air_data, _, _, first_range = next(x for x in air if x[0] >= ingress and x[1] == SERVER and x[2] > 0)
    opportunities = []
    for t, src, size, seq in wire:
        if src != SERVER or size == 0 or not max(start, verified_by) < t < min(end, ingress):
            continue
        opportunities.append({
            "bytes": size, "prior_identical_send": any(p[0] < t and p[1] == SERVER and p[3] == seq for p in wire),
            "range_matches_first_wifi_data": seq == first_range, "ms_after_fallback_proved": round(1000*(t-verified_by), 3),
            "ms_before_flow_wifi_ingress": round(1000*(ingress-t), 3), "ms_before_strict_zero_end": round(1000*(end-t), 3)
        })
    return {"slot":label, "measured_reverse_wifi_payload_during_zero": observation["wifi"]["root_to_relay"]["mirrored_payload_during_zero"] > 0,
            "next_reverse_wifi_data_after_first_wifi_ingress_ms": round(1000*(first_air_data-ingress), 3),
            "old_gateway_data_after_verification": opportunities}

if __name__ == "__main__":
    rows = [trial(path, tag + str(int(path.name[-2:]))) for tag, folder in CAMPAIGNS.items()
            for path in sorted((HERE.parent/folder).glob("trial-*"))]
    print(json.dumps(rows, indent=2))
