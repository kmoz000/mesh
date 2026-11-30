"""Replay reverse application offers and egress on the two service-side veths."""
import csv
import gzip
import json
from pathlib import Path
import re
import sys


def read(path):
    if path.is_file():
        return path.read_text()
    with gzip.open(str(path) + ".gz", "rt") as source:
        return source.read()


def packets(path, port):
    pattern = re.compile(
        r"^(\d+\.\d+) IP ([\d.]+) > ([\d.]+): Flags \[([^\]]+)\].* length (\d+)$"
    )
    server = "198.18.213.1.54210"
    client = f"198.18.210.2.{port}"
    result = []
    for line in read(path).splitlines():
        match = pattern.match(line)
        if not match or (match[2], match[3]) not in ((server, client), (client, server)):
            continue
        seq = re.search(r"seq (\d+):(\d+)", line)
        result.append((float(match[1]), match[2] == server, int(match[5]), seq[0] if seq else None))
    return result


def measure(folder, port):
    observed = json.loads(read(folder / "observed.json"))
    lower, upper = observed["wire_gateway"]["root_minus_relay_seconds_pre_fault"]
    start = observed["carrier"]["strict_wall_start"] + upper
    end = observed["carrier"]["strict_wall_end"] + lower
    hardware = folder / "hardware"
    wired = packets(hardware / "38-wr3gw.frames", port)
    wifi = packets(hardware / "38-wr3air.frames", port)
    first_ingress = next(t for t, reverse, _, _ in wifi if not reverse)
    first_ack = next(t for t, reverse, size, _ in wifi if reverse and size == 0)
    first_wifi_data = next(p for p in wifi if p[1] and p[2])
    wire_attempts = [p for p in wired if p[1] and p[2] and start < p[0] < end]
    assert all(p[3] == first_wifi_data[3] for p in wire_attempts)
    records = [int(row[1]) for row in csv.reader(read(hardware / "39-client.csv").splitlines())
               if row[0] == "rx" and start < int(row[2]) / 1e9 < end]
    return dict(root_strict_zero_seconds=round(end-start, 3),
                root_records_timestamped_before_write=[min(records), max(records), len(records)],
                wired_data_attempts_in_zero=len(wire_attempts),
                same_tcp_range=first_wifi_data[3],
                last_wired_data_before_first_wifi_ingress_ms=round((first_ingress-wire_attempts[-1][0])*1000, 3),
                wifi_ack_after_first_wifi_ingress_ms=round((first_ack-first_ingress)*1000, 3),
                wifi_data_after_first_wifi_ingress_ms=round((first_wifi_data[0]-first_ingress)*1000, 3),
                first_wifi_data_relative_to_strict_zero_end_ms=round((first_wifi_data[0]-end)*1000, 3))


if __name__ == "__main__":
    location = Path(__file__).resolve().parent
    print(json.dumps({f"D{i}": measure(location / f"trial-{i:02d}", 53123+i)
                      for i in range(1, 4)}, indent=2))
