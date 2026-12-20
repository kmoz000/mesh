"""Read stored paired samples; emit CPU usage and peer deltas over each transfer's interior."""
import argparse
import gzip
import json
import re
import tarfile
from pathlib import Path

try:
    import catalog
except ModuleNotFoundError:
    catalog = None  # Public archives need only this reader and the saved raw data.

D = Path(__file__).resolve().parent
RUNS = ("a1", "b1", "b2", "a2")
PEERS = {"root": ("wmbh0", "00:03:7f:12:1b:1b"),
         "relay": ("wmbhsta0", "02:03:7f:12:dd:df")}


def parse_node(raw, which):
    lines = raw.splitlines()
    iface, mac = PEERS[which]
    if f"Station {mac} (on {iface})" not in lines or not re.search(r"^\s*authorized:\s*yes$", raw, re.M):
        raise ValueError(f"{which}: peer identity or authorization missing")
    cpus = {}
    for line in lines:
        if re.match(r"cpu\d+ ", line):
            name, *ticks = line.split()
            cpus[name] = tuple(map(int, ticks[:8]))
    fields = {}
    for field in ("tx packets", "tx retries", "tx failed"):
        m = re.search(r"^\s*"+field+r":\s*(\d+)\s*$", raw, re.M)
        if not m:
            raise ValueError(f"{which}: missing {field}")
        fields[field] = int(m[1])
    return (float(lines[0].split()[0]), float(lines[-1].split()[0]), cpus, fields)


def analyze_node(samples):
    begin, _, cpu, counts = samples[0]
    if not cpu:
        raise ValueError("no CPU records")
    prev = samples[0]
    for obs in samples:
        if obs[0] < prev[0] or obs[0] > obs[1] or obs[2].keys() != cpu.keys():
            raise ValueError("endpoint time or CPU identity mismatch")
        for core in cpu:
            if len(obs[2][core]) != 8 or any(b < a for a,b in zip(prev[2][core],obs[2][core])):
                raise ValueError("invalid CPU counter interval")
        if any(obs[3][k] < prev[3][k] for k in counts):
            raise ValueError("peer counter reset or wrap; cannot compare window")
        prev = obs
    busy, softirq = {}, {}
    for core, old in cpu.items():
        ticks = [b-a for a,b in zip(old, samples[-1][2][core])]
        total = sum(ticks)
        if total <= 0:
            raise ValueError("empty CPU interval")
        busy[core] = 100*(1-(ticks[3]+ticks[4])/total)
        softirq[core] = 100*ticks[6]/total
    busiest = max(busy, key=busy.get)
    top_softirq = max(softirq, key=softirq.get)
    diff = {k: samples[-1][3][k]-old for k,old in counts.items()}
    packets = diff["tx packets"]
    if packets <= 0:
        raise ValueError("no peer TX packet delta")
    return dict(uptime_span_s=[begin,samples[-1][1]], busiest_cpu=busiest,
                busiest_softirq_cpu=top_softirq,
                per_cpu_busy_pct={k:round(v,1) for k,v in busy.items()},
                per_cpu_softirq_pct={k:round(v,1) for k,v in softirq.items()},
                peer_tx_packets=packets, peer_tx_retries=diff["tx retries"], peer_tx_failed=diff["tx failed"],
                retries_per_100_reported_tx_packets=round(100*diff["tx retries"]/packets,4),
                failed_per_100_reported_tx_packets=round(100*diff["tx failed"]/packets,6))


def analyze(label):
    with tarfile.open(D/(label+".tgz")) as t:
        a,b = map(float,t.extractfile(label+".window").read().split())
    obs = {"root": [], "relay":[]}
    source = D/"paired-active.jsonl"
    rows = source.read_text() if source.is_file() else gzip.decompress(source.with_suffix(".jsonl.gz").read_bytes()).decode()
    for line in rows.splitlines():
        try:
            row=json.loads(line)
        except json.JSONDecodeError:
            continue
        if row.get("error") or row["root"][0] or row["relay"][0] or row["elapsed_ms"] > 750:
            continue
        data=row["root"][1].splitlines()
        if float(data[0].split()[0]) < a+1 or float(data[-1].split()[0]) > b-1:
            continue
        for node in obs:
            obs[node].append(parse_node(row[node][1],node))
    count = len(obs["root"])
    if count < 2:
        raise ValueError(f"{label}: only {count} interior samples")
    ref = catalog.rf_samples(label) if catalog and source.is_file() else None
    if ref and count != ref["samples"]:
        raise ValueError(f"{label}: sampling mismatch with catalog")
    out=dict(paired_samples=count,transfer_root_uptime_s=[a,b])
    for node,samples in obs.items():
        out[node] = analyze_node(samples)
        if ref and list(out[node]["per_cpu_busy_pct"].values()) != ref[node+"_cpu_busy_pct"]:
            raise ValueError(f"{label}: CPU accounting differs from catalog")
    return out


if __name__ == "__main__":
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument("run",nargs="*",choices=RUNS)
    args=ap.parse_args()
    result={run:analyze(run) for run in (args.run or RUNS)}
    print(json.dumps(result,indent=2))
