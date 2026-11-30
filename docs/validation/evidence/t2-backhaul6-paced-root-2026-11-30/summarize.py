import csv, json, math, sys
from pathlib import Path
root=Path(sys.argv[1])
def pct(values,p):
    return sorted(values)[math.ceil(p*len(values))-1]
out=csv.writer(sys.stdout,lineterminator="\n")
out.writerow(["phase","direction","bytes_received","common_window_s","Mbps","p50_ms","p95_ms","max_ms","probe_count","missing","max_scheduler_late_ms","retrans","per_stream_peak_Mbps","target_bps_per_stream","meets_both"])
for mode in ("A1","B","A2"):
    for direction in ("up","down"):
        k=f"{mode}-{direction}"
        begin,end=map(float,(root/f"{k}.window").read_text().split())
        reports=[json.loads(p.read_text()) for p in sorted(root.glob(k+"-*.json"))]
        assert len(reports)==4 and all("error" not in j for j in reports)
        counts=[j["end"]["sum_received"]["bytes"] for j in reports]
        targets={j["start"].get("target_bitrate",j["start"]["test_start"].get("target_bitrate",0)) for j in reports}
        assert targets=={270000000 if mode=="B" else 0},(k,targets)
        size=sum(counts); rate=8*size/(end-begin)/1e6
        losses=sum(j["end"]["sum_sent"]["retransmits"] for j in reports)
        senders=[s["sender"]["bits_per_second"]/1e6 for j in reports for s in j["end"]["streams"]]
        assert len(senders)==8
        with (root/f"{k}.rtt.csv").open() as f:
            # /proc/uptime rounds down to 10ms. Use probes confidently inside this transfer.
            probes=[r for r in csv.DictReader(f) if begin+.010<=float(r["sent_boottime_s"])<end]
        rtts=[float(r["rtt_ms"]) if r["rtt_ms"] else float("inf") for r in probes]
        late=max(float(r["scheduler_late_ms"]) for r in probes); r95=pct(rtts,.95)
        out.writerow([mode,direction,size,f"{end-begin:.2f}",f"{rate:.3f}",f"{pct(rtts,.50):.3f}",f"{r95:.3f}",f"{max(rtts):.3f}",len(rtts),sum(not r["rtt_ms"] for r in probes),f"{late:.3f}",losses,f"{max(senders):.3f}",targets.pop(),rate>=2000 and r95<=10])
