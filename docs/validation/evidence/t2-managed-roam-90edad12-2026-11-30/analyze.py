"""Calculate same-interface client SYN/SYN-ACK pairs and request-associated service gaps."""
import csv
import gzip
import re
from bisect import bisect_left
from pathlib import Path

data = Path(__file__).resolve().parent
offsets = [line.split() for line in (data / "offset").read_text().splitlines()]
# Each UTC integer second boundary is bracketed by two readings of root /proc/uptime.
offset = sum(float(ts) - (float(lo) + float(hi)) / 2 for ts, lo, hi in offsets) / len(offsets)
ready = (data / "ready").read_text()
ifaces = re.findall(r"(?:^|:)ENDPOINT iface=(\S+)", ready, re.M)
assert len(ifaces) == 2
bridge = re.search(r"^ROAM_READY .*mac=(\S+)", ready, re.M)[1]
station = "06:03:7f:12:83:83"
packets = {}
for side, iface in zip("ab", ifaces):
    seen, pairs = {}, []
    with gzip.open(data / (iface + ".packets.gz"), "rt") as f:
        for line in f:
            if f"{station} > {bridge}" in line:
                syn = re.search(r"198\.18\.88\.2\.(\d+) > 198\.18\.88\.1\.5201: Flags \[S\], seq (\d+)", line)
                if syn:
                    seen[(int(syn[1]), (int(syn[2]) + 1) % 2**32)] = float(line.split()[0])
            elif f"{bridge} > {station}" in line:
                ack = re.search(r"198\.18\.88\.1\.5201 > 198\.18\.88\.2\.(\d+): Flags \[S\.\], seq \d+, ack (\d+)", line)
                if ack and (key := tuple(map(int, ack.groups()))) in seen:
                    ts = float(line.split()[0])
                    if 0 <= ts - seen.pop(key) < 1:
                        pairs.append(ts)
    packets[side] = sorted(pairs)
attempts = []
for receipt in sorted(data.glob("receipt.[12]")):
    report = receipt.read_text()
    req = re.search(r"uptime=([.\d]+) source=(\S+) target=(\S+).*?flags=([^\n]+)", report)
    assert req, receipt
    uptime = float(req[1])
    sides = {"06:03:7f:12:15:15": "a", "0a:03:7f:12:15:15": "b"}
    source, target = [sides[mac] for mac in req.groups()[1:3]]
    assert source != target and "[AUTHORIZED]" in req[4] and "[MFP]" in req[4]
    auth = re.search(r"target_authorized uptime=([.\d]+)", report)
    attempts.append((int(receipt.suffix[1:]), uptime, source, target, auth and float(auth[1]), "hostapd_accepted=true" in report))
with (data / "attempts.csv").open("w", newline="") as f:
    writer = csv.writer(f, lineterminator="\n")
    writer.writerow(["attempt", "source", "target", "invite_uptime_s", "hostapd_accepted", "target_authorized_mfp_after_s", "last_source_synack_utc", "first_target_synack_utc", "root_synack_gap_s", "target_pairs_before_next_invite"])
    for idx, (n, up, src, dst, auth, ok) in enumerate(attempts):
        epoch = up + offset
        limit = attempts[idx + 1][1] + offset if idx + 1 < len(attempts) else float("inf")
        d = packets[dst]
        lo, hi = bisect_left(d, epoch), bisect_left(d, limit)
        # Last reply on source before first verified target service. Keep post-request source service.
        t = d[lo] if lo < hi else None
        s = packets[src]
        prev = bisect_left(s, t if t else epoch) - 1
        p = s[prev] if prev >= 0 else None
        writer.writerow([n, src, dst, f"{up:.2f}", ok, f"{auth-up:.2f}" if auth else "", f"{p:.6f}" if p else "", f"{t:.6f}" if t else "", f"{t-p:.6f}" if t and p else "", hi-lo])
print("matched SYN/SYN-ACK pairs", {side:len(rows) for side, rows in packets.items()})
