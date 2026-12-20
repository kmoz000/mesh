import csv
import json
from pathlib import Path
import sys

data = Path(sys.argv[1])
writer = csv.writer(sys.stdout)
writer.writerow(["phase", "direction", "port", "sender", "reverse", "client_target_bps", "server_target_bps", "stream", "sender_bytes", "sender_bps", "receiver_bytes"])
for phase in ("A1", "B", "A2"):
    expected = 265_000_000 if phase == "B" else 0
    for direction in ("up", "down"):
        reverse = int(direction == "down")
        for port in range(5202, 5206):
            trial = json.loads((data / phase / f"{direction}.{port}.json").read_text())
            server = trial["server_output_json"]
            client_target = trial["start"].get("target_bitrate", 0)
            server_target = server["start"].get("target_bitrate", 0)
            for report in (trial, server):
                start = report["start"]["test_start"]
                assert (start["protocol"], start["num_streams"], start["reverse"]) == ("TCP", 2, reverse)
            assert client_target == server_target == expected, (phase, direction, port, client_target, server_target)
            sender = server if reverse else trial
            receiver = trial if reverse else server
            sender_addr = "198.18.96.1" if reverse else "198.18.96.2"
            assert all(s["local_host"] == sender_addr for s in sender["start"]["connected"])
            for idx in range(2):
                sent = sender["end"]["streams"][idx]["sender"]
                rec = receiver["end"]["streams"][idx]["receiver"]
                assert sent["bytes"] > 0 and rec["bytes"] > 0
                writer.writerow([phase, direction, port, sender_addr, reverse, client_target, server_target,
                                 idx + 1, sent["bytes"], round(sent["bits_per_second"]), rec["bytes"]])
