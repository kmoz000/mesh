import csv
import json
import math
import pathlib
import sys

p = pathlib.Path(sys.argv[1])
for direction in ("up", "down"):
    windows = (p / f"{direction}.window").read_text().split()
    start, finish = map(float, windows)
    by_port = []
    for port in range(5202, 5206):
        data = json.loads((p / f"{direction}.{port}.json").read_text())
        if data.get("error"):
            raise ValueError(data["error"])
        peers = data["start"]["connected"]
        assert len(peers) == 2 and all(
            x["local_host"] == "198.18.96.2" and x["remote_host"] == "198.18.96.1" for x in peers
        )
        assert data["start"]["test_start"]["num_streams"] == 2
        assert bool(data["start"]["test_start"]["reverse"]) == (direction == "down")
        recv = data["end"]["sum_received"]
        assert recv["bytes"] > 0 and recv["seconds"] > 7
        by_port.append(recv["bytes"])
    with (p / f"{direction}.latency").open() as f:
        probes = [r for r in csv.DictReader(f) if start <= float(r["sent_boottime_s"]) <= finish]
    rtt = sorted(float(r["rtt_ms"]) for r in probes if r["rtt_ms"])
    assert rtt and len(rtt) <= len(probes)
    print(json.dumps(dict(direction=direction, streams=8, receiver_bytes=sum(by_port),
          common_elapsed_seconds=round(finish-start,3), goodput_gbps=round(sum(by_port)*8/(finish-start)/1e9,4),
          probes=len(probes), replies=len(rtt), p95_ms=rtt[math.ceil(0.95*len(rtt))-1])))
