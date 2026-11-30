"""Rebuild per-port client handshake counts for the isolated T2 campaign."""

import csv
import gzip
import sys
from collections import defaultdict
from pathlib import Path


def summarize(folder, output):
    bounds = [
        list(map(float, line.split()))
        for line in (folder / "clock-bounds.txt").read_text().splitlines()
    ]
    earliest = min(pair[0] for pair in bounds)
    latest = max(pair[1] for pair in bounds)
    marks = {}
    for line in (folder / "campaign.log").read_text().splitlines():
        fields = line.split()
        if len(fields) == 9 and fields[0].isdigit():
            cycle, phase, uptime, _, _, phy, vlan, rx, tx = fields
            marks[int(cycle), phase] = float(uptime), int(phy), int(vlan), int(rx), int(tx)

    with gzip.open(folder / "client-syn.tsv.gz", "rt") as stream:
        events = list(csv.DictReader(stream, delimiter="\t"))

    writer = csv.writer(output, delimiter="\t", lineterminator="\n")
    writer.writerow(("cycle", "phase", "uptime_start_s", "uptime_end_s",
                     "carrier_at_both_marks", "vlan_syn_synack_pairs",
                     "gre_syn_synack_pairs", "gre_rx_frames", "gre_tx_frames"))
    for cycle in range(1, 11):
        for phase in ("down", "up"):
            start = marks[cycle, phase]
            end = marks[cycle, phase + "_end"]
            # Exclude 20 ms on each side in addition to measured clock uncertainty.
            low, high = start[0] + latest + .02, end[0] + earliest - .02
            flags = defaultdict(set)
            for event in events:
                if low <= float(event["epoch_s"]) < high:
                    flags[event["iface"], event["client_port"]].add(event["flags"])
            counts = [sum(iface == port and pair == {"S", "S."}
                          for (iface, _), pair in flags.items())
                      for port in ("eth0.4091", "cag90")]
            writer.writerow((cycle, phase, start[0], end[0],
                             int(all(start[1:3] + end[1:3])), *counts,
                             end[3] - start[3], end[4] - start[4]))


if __name__ == "__main__":
    summarize(Path(sys.argv[1]), sys.stdout)
