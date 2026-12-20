"""Score source-bound receiver payload and independently check wireless access categories."""
import csv
import json
import math
from pathlib import Path
import re
import sys


def counter_delta(before, after, direction):
    names = ("Best effort", "Background", "Video", "Voice")
    def parse(path):
        text = path.read_text().split(f"{direction} Data Packets per AC:", 1)[1]
        rows = re.findall(r"(?m)^\s*(Best effort|Background|Video|Voice)\s*=\s*(\d+)\s*$", text)
        if [name for name, value in rows[:4]] != list(names):
            raise ValueError(f"incomplete AC counters in {path}")
        return [int(value) for name, value in rows[:4]]
    delta = [b-a for a,b in zip(parse(before), parse(after))]
    if min(delta)<0 or sum(delta)<10000:
        raise ValueError(f"counter reset or insufficient wireless packets for {after}")
    return delta


def score(directory):
    bench = directory / "bench"
    result = []
    for phase in ("A1","B","A2"):
        for direction in ("up","down"):
            key = f"{phase}-{direction}"
            start, end = map(float,(bench/f"{key}.window").read_text().split())
            if not 6<=end-start<=10:
                raise ValueError(f"invalid common window in {key}")
            byte_counts = []
            retrans = 0
            for port in range(5202,5206):
                transfer=json.loads((bench/f"{key}-{port}.json").read_text())
                setup=transfer["start"]
                opts=setup["test_start"]
                tos=128 if phase=="B" and port>=5204 else 0
                paths=setup["connected"]
                if ("error" in transfer or opts["protocol"]!="TCP" or opts["tos"]!=tos or
                    bool(opts["reverse"])!=(direction=="down") or opts["num_streams"]!=2 or
                    opts["duration"]!=6 or setup["tcp_mss_default"]!=1448 or len(paths)!=2 or
                    any((p["local_host"],p["remote_host"],p["remote_port"])!=("198.18.88.5","198.18.88.2",port) for p in paths)):
                    raise ValueError(f"unexpected transport in {key}/{port}")
                byte_counts.append(transfer["end"]["sum_received"]["bytes"])
                retrans+=transfer["end"]["sum_sent"]["retransmits"]
            if min(byte_counts)<=0:
                raise ValueError(f"missing receiver in {key}")
            classes = {}
            for node in ("sta","ap"):
                payload_dir = "Tx" if (node=="sta")==(direction=="up") else "Rx"
                classes[node]=counter_delta(directory/f"{key}.{node}.before",directory/f"{key}.{node}.after",payload_dir)
            # Require meaningful data-plane traffic from both active categories
            # in B at both peers. These are ACs, not negotiated per-TID BA windows.
            def matches(v):
                be,bk,vi,vo=v
                if phase=="B":
                    return min(be,vi)>=.10*sum(v) and be+vi>=.99*sum(v)
                return be>=.99*sum(v)
            with (bench/f"{key}.latency").open() as f:
                rows=[r for r in csv.DictReader(f) if start<=float(r["sent_boottime_s"])<end]
            valid=sorted(float(r["rtt_ms"]) for r in rows if r["rtt_ms"])
            result.append(dict(phase=phase,direction=direction,verified_ac=all(matches(v) for v in classes.values()),
                               receiver_bytes=sum(byte_counts),seconds=round(end-start,3),
                               mbps=round(sum(byte_counts)*8/1e6/(end-start),3),retransmits=retrans,
                               rtt_attempts=len(rows),rtt_misses=len(rows)-len(valid),
                               p95_rtt_ms=valid[math.ceil(.95*len(valid))-1] if valid else None,
                               receiver_bytes_by_server=byte_counts,station_ac=classes["sta"],ap_ac=classes["ap"]))
    return result


if __name__=="__main__":
    print(json.dumps(score(Path(sys.argv[1])),indent=2))
