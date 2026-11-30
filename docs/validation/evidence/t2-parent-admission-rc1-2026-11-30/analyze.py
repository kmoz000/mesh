"""Join the authenticated controller state to cleartext v3 report header identities."""
import csv
import json
from pathlib import Path

base = Path(__file__).resolve().parent
nodes = list(csv.DictReader((base / "accepted.csv").open()))
headers = list(csv.DictReader((base / "headers.csv").open()))
key = lambda r: (r["sender_node"], r["boot"], int(r["sequence"]))
reports = {key(r): float(r["utc"]) for r in headers if r["wire_version"] == "3" and r["type"] == "3"}
confirmed = {k: ts for k, ts in reports.items() if any(key(r) == k and r["stale"] == "False" and int(r["reports"]) > 0 for r in nodes)}
groups = sorted({(n, b) for n, b, _ in reports})
assert len(groups) == 1
assert all(n == "39000000000000000000000000000039" for n, _ in groups)
times = sorted(confirmed.values())
acks = {r["exchange_group"]: float(r["utc"]) for r in headers if r["wire_version"] == "3" and r["type"] == "4" and r["sender_node"] == "38000000000000000000000000000038"}
paired = sum(0 <= acks.get(r["exchange_group"], 0) - float(r["utc"]) < 1 for r in headers if key(r) in reports and r["type"] == "3" and r["wire_version"] == "3")
pings = (base / "pings.txt").read_text().splitlines()
print(json.dumps({"unique_v3_reports":len(reports),"independently_matched_fresh_sequences":len(confirmed),
                  "matched_span_seconds":round(times[-1]-times[0],3) if times else 0,
                  "v3_report_ack_exchange_matches":paired,
                  "v3_acks":sum(r["wire_version"]=="3" and r["type"]=="4" for r in headers),
                  "queued_parent_trials":(base / "controller.log").read_text().count("parent-trial: queued"),
                  "ping_summary":next((l for l in pings if "packets transmitted" in l),None)},indent=2))
