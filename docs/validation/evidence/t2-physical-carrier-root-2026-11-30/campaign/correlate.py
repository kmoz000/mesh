"""Print per-cycle root-clock witnesses from tcpdump text (optionally gzip-compressed)."""
import csv
import gzip
import math
import re
import sys
from collections import Counter
from pathlib import Path

folder = Path(sys.argv[1])
ports = ("eth0.4091", "ath4.sta1")


def lines(name):
    path = folder / name
    if path.exists():
        return path.read_text().splitlines()
    with gzip.open(str(path) + ".gz", "rt") as stream:
        return stream.read().splitlines()


# Each ICMP request is kernel-timestamped on the same root clock as the TCP
# captures. Its identifier is the known relay ping PID. Relay uptime was
# sampled before launching ping and after receipt of its reply.
observed = {}
for line in lines("markers.log"):
    m = re.match(r"(\d+\.\d+).*ICMP echo request, id (\d+), seq 0, length 67$", line)
    if m:
        observed.setdefault(int(m[2]), []).append(float(m[1]))
offsets = []
for row in lines("clock-brackets"):
    a, b, pid = row.split()
    receipts = observed[int(pid) & 65535]
    if len(receipts) != 1:
        raise ValueError("Clock marker must identify one echo")
    # Kernel prints uptime in 10-ms units, truncated.
    offsets.append((receipts[0] - float(b) - 0.01, receipts[0] - float(a)))
offset_lo = max(a for a, b in offsets)
offset_hi = min(b for a, b in offsets)
if offset_lo > offset_hi:
    raise ValueError("Clock offset intervals did not intersect")
# Inset each boundary by an additional 100ms. This also excludes transition
# samples, allowing for clock drift between the carrier run and calibration.
padding = 0.1
carrier = []
last_up_before_loss = []
for n in range(1, 11):
    rows = [tuple(r.split(",")) for r in lines(f"carrier-{n}.csv")[1:]]
    drops = [float(t) for t, c in rows if c == "0"]
    if not drops or rows[-1][1] != "1":
        raise ValueError(f"Missing physical carrier receipts for cycle {n}")
    first_restored = next(float(t) for t, c in rows if c == "1" and float(t) > drops[-1])
    last_up_before_loss.append(max((float(t) for t, c in rows if c == "1" and float(t) < drops[0]), default=None))
    carrier.append((float(rows[0][0]), drops[0], drops[-1], first_restored, len(drops)))
spans = []
for i, (begin, down, last_down, restored, samples) in enumerate(carrier):
    if i + 1 < len(carrier):
        end = carrier[i + 1][0]
    else:
        end = restored + 14
    spans.append((i + 1, False, down + offset_hi + padding, last_down + offset_lo - padding, samples))
    spans.append((i + 1, True, restored + offset_hi + padding, end + offset_lo - padding, ""))
print(f"relay_uptime_to_root_unix_offset=[{offset_lo:.6f},{offset_hi:.6f}], witnesses={len(offsets)}, inward_margin_s={padding}", file=sys.stderr)

pairs = {}
frames = {}
flow_bytes = Counter()
for port in ports:
    pairs[port] = []
    pending = {}
    for line in lines(port + ".packets"):
        head = re.match(r"^(\d+\.\d+) ", line)
        if head:
            stamp = float(head[1])
        tcp = re.search(r"198\.18\.88\.(3\.\d+|1\.5201) > 198\.18\.88\.(1\.5201|3\.\d+): Flags \[(S\.?)\]", line)
        if not tcp:
            continue
        src, dst, flags = tcp.groups()
        if dst == "1.5201" and flags == "S":
            pending[src] = stamp
        elif flags == "S." and src == "1.5201" and dst in pending:
            pairs[port].append((pending.pop(dst), stamp))
    frames[port] = []
    for line in lines(port + ".data"):
        tcp = re.match(r"(\d+\.\d+) IP 198\.18\.88\.(3\.\d+|4\.5202) > 198\.18\.88\.(4\.5202|3\.\d+): (.*)", line)
        if not tcp:
            continue
        t, src, dst, rest = tcp.groups()
        client_sends = dst == "4.5202"
        sport = src if client_sends else dst
        length = re.search(r"length (\d+)\b", rest)
        ack = re.search(r"\back (\d+)\b", rest)
        n = int(length[1]) if length else 0
        if client_sends:
            flow_bytes[sport] += n
        frames[port].append((float(t), sport, client_sends, n, int(ack[1]) if ack else None))
if not flow_bytes:
    raise SystemExit("No client data flow found")
sport = flow_bytes.most_common(1)[0][0]


def counts(port, first, last):
    received = [a for t, s, out, _, a in frames[port] if first <= t <= last and s == sport and not out and a is not None]
    ack_delta = ((received[-1] - received[0]) % (1 << 32)) if len(received) >= 2 else 0
    return (
        sum(first <= start <= end <= last for start, end in pairs[port]),
        sum(1 for t, s, out, n, _ in frames[port] if first <= t <= last and s == sport and out and n > 0),
        ack_delta,
    )


writer = csv.writer(sys.stdout, lineterminator="\n")
if sys.argv[2:] == ["--latency"]:
    writer.writerow(["cycle", "wifi_tcp_upper_ms", "wired_tcp_upper_ms"])
    for i, row in enumerate(carrier):
        bounds = []
        # Physical transitions occur after the last old-state reading.
        # Use the earliest plausible time for that reading and require both
        # packets of each new-path handshake inside the strict new-state window.
        for phase, (port, old) in enumerate(((ports[1], last_up_before_loss[i]), (ports[0], row[2]))):
            if old is None:
                bounds.append("")
                continue
            _, _, first, last, _ = spans[2 * i + phase]
            confirmed = min(b for a, b in pairs[port] if first <= a <= b <= last)
            bounds.append(math.ceil(1000 * (confirmed - (old + offset_lo - padding))))
        writer.writerow([i + 1, *bounds])
    sys.exit(0)

writer.writerow(["cycle", "carrier", "first_utc_epoch", "last_utc_epoch", "state_samples", "vlan_syn_pairs", "wds_syn_pairs", "flow_client_port", "vlan_data_packets", "wds_data_packets", "vlan_ack_progress_bytes", "wds_ack_progress_bytes"])
for cycle, up, start, end, sample_count in spans:
    v, w = (counts(port, start, end) for port in ports)
    writer.writerow([cycle, int(up), f"{start:.6f}", f"{end:.6f}", sample_count, v[0], w[0], sport.split(".")[1], v[1], w[1], v[2], w[2]])
