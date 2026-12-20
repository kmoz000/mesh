"""Read raw, uncompressed guest slot directories exported by host.py."""
import datetime
import json
from pathlib import Path
import re
import sys

def evaluate(slot):
    log = (slot/"run.log").read_text()
    assert "PASS 220 ordered bidirectional frames on original sockets" in log and "Guest cleanup verified" in log
    zero = int(re.search(r"^first_zero_ns=(\d+)", log, re.M)[1])
    confirmed = int(re.search(r"^return_treatment_readback_ns=(\d+)", log, re.M)[1])
    limits = {}
    for key in ("asymmetric-end", "last-zero"):
        if (slot/key).is_file():
            limits[key] = int((slot/key).read_text())
    report = {"slot":slot.name,"guard_ms_after_first_zero":round((confirmed-zero)/1e6,3)}
    for role,direction in (("client","reverse"),("server","forward")):
        rows = [l.split(",") for l in (slot/f"{role}.csv").read_text().splitlines()]
        assert rows[0][0:2]==["socket","start"] and rows[-1][0:2]==["socket","end"]
        assert rows[0][3:6]==rows[-1][3:6]
        delivered = [(int(r[1]),int(r[2]),int(r[3])) for r in rows if r[0]=="rx"]
        assert [r[0] for r in delivered]==list(range(1,221))
        fresh = [end for _,start,end in delivered if start >= zero]
        report[direction] = {"first_new_record_delivered_ms":round((fresh[0]-zero)/1e6,3),
                             "max_delivery_gap_ms":round(max(b[2]-a[2] for a,b in zip(delivered,delivered[1:]))/1e6,3)}
        for key,limit in limits.items():
            report[direction][f"new_records_before_{key}"]=sum(t<limit for t in fresh)
    if limits:
        report["ingress_unblocked_ms"] = round((limits["asymmetric-end"]-zero)/1e6,3)
        report["carrier_last_zero_ms"] = round((limits["last-zero"]-zero)/1e6,3)
        report["suppressed_ingress_packets"] = int(re.search(r"counter packets (\d+)",(slot/"asymmetric-count").read_text())[1])
    counter=re.search(r"sport 8081 counter packets (\d+) bytes (\d+)",log)
    report["owned_override_packets"] = int(counter[1]) if counter else 0
    for nic in ("ap-service", "svc-port"):
        assert "0 packets dropped by kernel" in (slot/f"{nic}.stats").read_text()
    return report

if __name__ == "__main__":
    directory=Path(sys.argv[1])
    print(json.dumps({name:[evaluate(d) for d in sorted((directory / sub).glob("[1-4][ab]"))]
                      for name,sub in (("natural","."),("app_ingress_held","edge"))},indent=2))
