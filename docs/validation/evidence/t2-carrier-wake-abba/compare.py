"""Replay carrier-to-service intervals, application timing and packet continuity."""
from pathlib import Path
from datetime import datetime
import gzip
import json
import sys


def text(path):
    if path.exists():
        return path.read_text()
    with gzip.open(str(path)+".gz","rt") as f:
        return f.read()


def summarize(directory):
    rows = []
    for slot in json.loads(text(directory/"ledger.json")):
        d = directory/f"trial-{slot['trial']:02d}"
        if slot["status"] == "not_run" or not d.exists():
            rows.append(slot)
            continue
        file = d/"observed.json"
        if (d/"summary.json").exists():
            file = d/"summary.json"
        if not file.exists() and not Path(str(file)+".gz").exists():
            rows.append({**slot,"unmeasured":True})
            continue
        o = json.loads(text(file))
        c = o["carrier"]
        anchors = [list(map(float,text(d/"hardware"/n).splitlines()[1].split()))
                   for n in ("39-clock-before-fault","39-clock-after-recover")]
        earliest = c["last_prior_one"] + min(a-u-.010 for a,u,b in anchors)
        latest = c["first_zero"] + max(b-u for a,u,b in anchors)
        def since_fall(marker):
            stamps = [datetime.fromisoformat(line.split()[0]).timestamp() for line in o["agent"] if line.endswith(" "+marker)]
            if len(stamps) != 1:
                return None
            return [round((stamps[0]-edge)*1000,1) for edge in (latest,earliest)]
        directions = ("relay_to_root","root_to_relay")
        rows.append({**slot, "withdrawal_ms":since_fall("wired_carrier_down_service_route_withdrawn"),
                     "wifi_verified_ms":since_fall("service_verified_on_wireless_fallback"),
                     "worst_wire_return_seconds":[round(o['wire_gateway'][n]['from_actual_up_edge_seconds'][1],3) for n in directions],
                     "strict_wifi_segments":[o['wifi'][n]['mirrored_payload_during_zero'] for n in directions],
                     "records":[o[n]['received'] for n in ('38-server.csv','39-client.csv')],
                     "max_receive_gaps_ms":[round(o[n]['max_local_receive_gap_ms'][0],1) for n in ('38-server.csv','39-client.csv')],
                     "management":o['wifi_management']})
    return rows

if __name__ == "__main__":
    print(json.dumps(summarize(Path(sys.argv[1])),indent=2))
