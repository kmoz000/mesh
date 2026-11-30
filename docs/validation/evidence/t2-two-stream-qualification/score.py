"""Replay the common load window, independently echoed RTTs and firmware rate counts."""
import csv
import json
import math
from pathlib import Path
import re
import sys
import tarfile

class Evidence:
    def __init__(self, path):
        self.path = path
        self.archive = tarfile.open(path, "r:gz") if path.is_file() else None

    def text(self, name):
        if self.archive:
            return self.archive.extractfile(name).read().decode()
        return (self.path / name).read_text()

def hist(data, key):
    m = re.search(r"^" + key + r"\s*=([^\n]+)", data, re.M)
    assert m, key
    return {int(k): int(v) for k, v in re.findall(r"(\d+):(\d+)", m.group(1))}

def score(data, phase, direction, expected_pace=None, client_mac="00:03:7f:12:1b:1b"):
    prefix = phase + "-" + direction
    reverse = direction == "down"
    if expected_pace is None:
        expected_pace = 265_000_000 if phase == "paced" else 0
    expected_interface = "wmbh0" if reverse else "csta6"
    sender_ip, destination = ("198.18.96.1", "198.18.96.2") if reverse else ("198.18.96.2", "198.18.96.1")
    start, end = map(float, data.text("39-" + prefix + "-window").split())
    receiver_bytes = retransmissions = 0
    for port in range(5202, 5206):
        client = json.loads(data.text(f"39-{prefix}-{port}.json"))
        server = client["server_output_json"]
        sender, receiver = (server, client) if reverse else (client, server)
        for report in [sender, receiver]:
            assert report["start"]["test_start"]["num_streams"] == 2
            assert bool(report["start"]["test_start"]["reverse"]) == reverse
            assert report["start"].get("target_bitrate", 0) == expected_pace
        assert all(s["local_host"] == sender_ip for s in sender["start"]["connected"])
        assert all(s["local_host"] == destination for s in receiver["start"]["connected"])
        receiver_bytes += sum(s["receiver"]["bytes"] for s in receiver["end"]["streams"])
        retransmissions += sum(s["sender"]["retransmits"] for s in sender["end"]["streams"])
    samples = list(csv.DictReader(data.text("39-" + prefix + "-ping").splitlines()))
    assert len(samples) == 85
    scheduled = [s for s in samples if start <= float(s["sent_boottime_s"]) <= end]
    rtt = sorted(float(s["rtt_ms"]) for s in scheduled if s["rtt_ms"])
    assert len(scheduled) >= 75 and rtt
    p95 = rtt[math.ceil(.95 * len(rtt)) - 1]
    modes = {}
    for node, nic in [("38", "wmbh0"), ("39", "csta6")]:
        raw = data.text(node + "-" + prefix + "-during-htt")
        wanted = client_mac if node == "38" else "02:03:7f:12:dd:df"
        assert "mac_addr = " + wanted in raw
        mask = "0" if phase == "baseline" else "b"
        for marker in ["before", "after"]:
            masks = data.text(node + "-" + prefix + "-" + marker)
            assert all(f"/sys/class/net/{nic}/queues/rx-{q}/rps_cpus {mask}\n" in masks for q in range(4))
        axis = "tx" if nic == expected_interface else "rx"
        nss = hist(raw, axis + "_nss")
        assert nss[2] > 0 and sum(n for k, n in nss.items() if k > 2) == 0
        mcs = hist(raw, axis + "_mcs")
        modes[nic+"_"+axis] = {"nss1": nss[1], "nss2": nss[2], "nss_over_2": 0, "modal_mcs": max(mcs, key=mcs.get)}
    return {"phase":phase, "direction":direction, "receiver_bytes":receiver_bytes,
            "elapsed_s":round(end-start,2), "common_receiver_gbps":round(8e-9*receiver_bytes/(end-start), 5),
            "loaded_icmp_sent":len(scheduled), "loaded_icmp_received":len(rtt), "loaded_p95_ms":p95,
            "tcp_retransmissions":retransmissions, "in_load_peer_histogram":modes}

if __name__ == "__main__":
    data = Evidence(Path(sys.argv[1]) if len(sys.argv)>1 else Path(__file__).with_name("matched.tar.gz"))
    print(json.dumps([score(data, phase, d) for phase in ["baseline","steered","paced"] for d in ["up","down"]], indent=2))
