"""Verify reverse TCP receiver rates and concurrent application response times."""
import json
import math
from pathlib import Path
import tarfile


def score(slot, path, per_stream_offer=None, receiver_floor=2_000_000_000):
    received = retransmits = 0
    durations = []
    with tarfile.open(path) as archive:
        def read(name):
            return archive.extractfile(f"{slot}.{name}").read()

        start, end = map(float, read("window").split())
        if not 17.9 <= end - start < 25:
            raise ValueError(f"{slot}: invalid common wall clock")
        for port in range(5202, 5206):
            report = json.loads(read(f"{port}.json"))
            setup = report["start"]["test_start"]
            peers = report["start"]["connected"]
            expected = dict(reverse=1, num_streams=2, protocol="TCP", duration=18, blksize=131072)
            if not all(setup[k] == v for k, v in expected.items()) or len(peers) != 2:
                raise ValueError(f"{slot}/{port}: unexpected iperf3 workload")
            expected_rate = 262500000 if slot.startswith("b") else 0
            if per_stream_offer is not None:
                expected_rate = per_stream_offer
            if report["start"].get("target_bitrate", 0) != expected_rate:
                raise ValueError(f"{slot}/{port}: wrong offered rate")
            if any((p["local_host"], p["remote_host"], p["remote_port"]) !=
                   ("10.98.98.1", "10.98.98.2", port) for p in peers):
                raise ValueError(f"{slot}/{port}: wrong path")
            received += report["end"]["sum_received"]["bytes"]
            retransmits += report["end"]["sum_sent"]["retransmits"]
            durations.extend(report["end"][key]["seconds"] for key in ("sum_received", "sum_sent"))
        rows = [json.loads(line) for line in read("service.jsonl").splitlines()]

    if [row["seq"] for row in rows] != list(range(160)):
        raise ValueError(f"{slot}: incomplete echo schedule")
    identity = dict(kernel_boot_id="f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35", interface="br-lan",
                    source="10.98.98.1", destination="10.98.98.2:5206", deadline_ms=80)
    for row in rows:
        if any(row[k] != v for k, v in identity.items()):
            raise ValueError(f"{slot}: unexpected probe identity")
        uncertainty = row["uptime_error_ms"] + 10
        if (row["uptime_ms"] - uncertainty <= (end - min(durations)) * 1000 or
                row["uptime_ms"] + uncertainty + 80 >= (start + min(durations)) * 1000):
            raise ValueError(f"{slot}: probe outside confirmed bulk load")
        if row["echo_ok"] and (not row["connected"] or row["reply_bytes"] != 1024 or
                               row["error"] or not (math.isfinite(row["elapsed_ms"]) and row["elapsed_ms"] >= 0)):
            raise ValueError(f"{slot}: invalid successful echo")

    elapsed = sorted(row["elapsed_ms"] for row in rows if row["echo_ok"] and row["elapsed_ms"] <= 80)
    rank = math.ceil(.95 * len(rows))
    p95 = elapsed[rank - 1] if rank <= len(elapsed) else None
    timely = (all(0 <= r["scheduler_late_ms"] <= 20 and 0 <= r["uptime_error_ms"] <= 10 for r in rows)
              and all(80 <= b["uptime_ms"] - a["uptime_ms"] <= 120 for a, b in zip(rows, rows[1:])))
    rate = int(received * 8 / (end - start))
    return dict(receiver_bps=rate, receiver_bytes=received, transfer_seconds=round(end-start, 3),
                retransmits=retransmits, attempts=len(rows), echoes=len(elapsed),
                complete_replies=sum(r["echo_ok"] for r in rows), within_10ms=sum(t <= 10 for t in elapsed), all_attempt_p95_ms=p95,
                timing_valid=timely, maximum_schedule_lateness_ms=max(r["scheduler_late_ms"] for r in rows),
                qualified=timely and rate >= receiver_floor and len(elapsed) == len(rows) and p95 <= 10 and retransmits == 0)


if __name__ == "__main__":
    directory = Path(__file__).resolve().parent
    print(json.dumps({s: score(s, directory / (s + ".tgz")) for s in ("a1", "b1", "b2", "a2")}, indent=2))
