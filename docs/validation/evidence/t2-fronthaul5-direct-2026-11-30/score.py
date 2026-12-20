import csv
import json
import math
import sys
from pathlib import Path

directory = Path(sys.argv[1])
bench = directory / "bench"
writer = csv.writer(sys.stdout, lineterminator="\n")
writer.writerow(("phase", "direction", "mtu", "mss", "servers", "receiver_bytes", "common_window_s", "mbps", "tcp_retransmits", "rtt_received", "rtt_missing", "p95_rtt_ms"))
for phase in ("A1", "B", "A2"):
    for direction in ("up", "down"):
        test = f"{phase}-{direction}"
        transfers = [json.loads(p.read_text()) for p in sorted(bench.glob(f"{test}-*.json"))]
        if len(transfers) != 4 or any("error" in t for t in transfers):
            raise ValueError(f"incomplete receiver results for {test}")
        for offset, result in enumerate(transfers):
            start = result["start"]
            args = start["test_start"]
            if args["protocol"] != "TCP" or args["num_streams"] != 2 or args["duration"] != 6 or bool(args["reverse"]) != (direction == "down"):
                raise ValueError(f"unexpected test shape for {test}")
            peers = start["connected"]
            if len(peers) != 2 or any((p["local_host"], p["remote_host"], p["remote_port"]) !=
                                      ("198.18.88.5", "198.18.88.2", 5202 + offset) for p in peers):
                raise ValueError(f"unexpected payload path for {test}")
        begin, end = map(float, (bench / f"{test}.window").read_text().split())
        samples = [r for r in csv.DictReader((bench / f"{test}.latency").open()) if begin <= float(r["sent_boottime_s"]) < end]
        rtt = sorted(float(r["rtt_ms"]) for r in samples if r["rtt_ms"])
        size = sum(t["end"]["sum_received"]["bytes"] for t in transfers)
        retry = sum(t["end"]["sum_sent"]["retransmits"] for t in transfers)
        mss = "/".join(str(s) for s in sorted({t["start"]["tcp_mss_default"] for t in transfers}))
        writer.writerow((phase, direction, 1500, mss, len(transfers), size, f"{end-begin:.3f}", f"{size*8/1e6/(end-begin):.3f}", retry, len(rtt), len(samples)-len(rtt), f"{rtt[math.ceil(.95*len(rtt))-1]:.3f}" if rtt else ""))
