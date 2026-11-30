"""Score the 5 GHz UDP windows from receiver sequence counts and 1,400-byte blocks."""
import csv
import json
import math
import re
import sys
from pathlib import Path


def udp(path):
    lines = [line.split()[1:] for line in path.read_text().splitlines() if line.startswith("Udp:")]
    fields, values = lines
    return dict(zip(fields, map(int, values), strict=True))


def cpu(path):
    return {c[0]: list(map(int, c[1:9])) for c in map(str.split, path.read_text().splitlines())
            if c and re.fullmatch(r"cpu[0-9]+", c[0])}


def busiest(before, after):
    a, b = cpu(before), cpu(after)
    values = []
    for name in a:
        delta = [j-i for i,j in zip(a[name], b[name])]
        values.append((100*(1-(delta[3]+delta[4])/sum(delta)), name))
    pct, name = max(values)
    return f"{name}/{pct:.1f}"


def score(directory):
    bench = directory / "bench"
    writer = csv.writer(sys.stdout)
    writer.writerow(("offer_mbps", "direction", "common_s", "sender_sequence_packets", "receiver_sequence_loss",
                     "received_payload_bytes", "iperf_receiver_interval_or_server_bytes", "actual_sender_mbps", "receiver_mbps", "loss_pct", "out_of_order",
                     "ns_udp_deliveries", "ns_rcvbuf_errors", "ns_udp_tx", "p95_rtt_ms", "rtt_missing",
                     "rtt_samples", "root_busiest_pct", "relay_busiest_pct"))
    for offer in (1600, 2050, 2250):
        for direction in ("up", "down"):
            key = f"U{offer}-{direction}"
            begin, end = map(float, (bench / f"{key}.window").read_text().split())
            span = end - begin
            sender = received = lost = reordered = 0
            for port in range(5202, 5206):
                data = json.loads((bench / f"{key}-{port}.json").read_text())
                settings = data["start"]["test_start"]
                assert (settings["protocol"], settings["blksize"], settings["reverse"]) == ("UDP",1400,int(direction=="down"))
                row = data["end"]["sum"]
                assert row["bytes"] == 1400*row["packets"]
                if direction == "up":
                    # Old iperf3 reports sender bytes in the JSON final sum even with loss.
                    summary = re.search(r"(\d+)/(\d+) \([^)]+\)\s+receiver", data["server_output_text"])
                    nloss, total = map(int, summary.groups())
                    assert nloss == row["lost_packets"]
                    assert total <= row["packets"]
                else:
                    # The client received; local interval bytes are the receiver's actual bytes.
                    total = row["packets"]
                    nloss = row["lost_packets"]
                # A sender may transmit trailing packets beyond the receiver's final sequence.
                # On reverse runs use actual received interval bytes to cover this edge.
                rx = (total - nloss)*1400 if direction=="up" else sum(x["sum"]["bytes"] for x in data["intervals"] if not x["sum"].get("omitted"))
                sender += row["packets"]
                received += rx
                lost += nloss
                reordered += row.get("out_of_order",0)
            local = [bench/f"{key}.{s}" for s in ("before","after")]
            relay = [directory/f"{key}.relay-{s}" for s in ("start","stop")]
            a,b = map(udp,relay if direction=="up" else local)
            sa,sb=map(udp,local if direction=="up" else relay)
            # In each isolated, single-purpose receiver namespace there is one UDP
            # connect handshake per socket. The sender counts independently confirm
            # these four control datagrams in addition to all 1400-byte data blocks.
            emitted = sb["OutDatagrams"]-sa["OutDatagrams"]
            assert emitted == sender + 4
            delivered = b["InDatagrams"] - a["InDatagrams"] - 4
            assert 0 < delivered <= sender
            samples = [r for r in csv.DictReader((bench/f"{key}.latency").open()) if begin<=float(r["sent_boottime_s"])<end]
            rtt=sorted(float(r["rtt_ms"]) for r in samples if r["rtt_ms"])
            writer.writerow((offer,direction,f"{span:.3f}",sender,lost,delivered*1400,received,
                             f"{sender*1400*8/span/1e6:.3f}",f"{delivered*1400*8/span/1e6:.3f}",
                             f"{100*(1-delivered/sender):.4f}",reordered,b["InDatagrams"]-a["InDatagrams"],
                             b["RcvbufErrors"]-a["RcvbufErrors"],sb["OutDatagrams"]-sa["OutDatagrams"],
                             f"{rtt[math.ceil(.95*len(rtt))-1]:.3f}",len(samples)-len(rtt),len(samples),
                             busiest(*local),busiest(*relay)))

if __name__ == "__main__":
    score(Path(sys.argv[1]))
