import csv
import json
import math
import sys
from pathlib import Path

raw = Path(sys.argv[1])

def core_ticks(path):
    result={}
    for row in path.read_text().splitlines():
        if not row.strip(): continue
        name,*fields=row.split()
        if name not in ['cpu0','cpu1','cpu2','cpu3']: continue
        ticks=list(map(int,fields))
        result[name]=(sum(ticks[:8]), ticks[3]+ticks[4], ticks[6])
    return result

out=csv.writer(sys.stdout,lineterminator="\n")
out.writerow(["mode","direction","receiver_bytes","whole_window_s","whole_window_Mbps","sum_receiver_Mbps","tcp_retrans","rtt_samples","rtt_timeouts","rtt_p95_ms","max_rtt_ms","root_core_busy_pct_0_1_2_3","root_core_softirq_pct_0_1_2_3","iperf_process_local_cpu_pct","iperf_process_remote_cpu_pct"])
for mode in ["single","singleP8","multi","multiZ"]:
    for direction in ["up","down"]:
        key=f"{mode}-{direction}"
        reports=[json.loads(p.read_text()) for p in sorted(raw.glob(key+'-*.json'))]
        if not reports:continue
        assert len(reports) == (1 if mode.startswith("single") else 4)
        assert all("error" not in j for j in reports)
        sums=[j["end"]["sum_received"] for j in reports]
        size=sum(j['bytes'] for j in sums)
        start,end=map(float,(raw/f"{key}.window").read_text().split())
        d=end-start
        retrans=sum(j['end']['sum_sent']['retransmits'] for j in reports)
        a=core_ticks(raw/f"{key}.before"); b=core_ticks(raw/f"{key}.after")
        busy=[];soft=[]
        for cpu in a:
            total,idle,irq=(x-y for x,y in zip(b[cpu],a[cpu]))
            busy.append(f"{100*(total-idle)/total:.1f}")
            soft.append(f"{100*irq/total:.1f}")
        rows=[r.split() for r in (raw/f"{key}.latency").read_text().splitlines() if r.strip()]
        times=sorted(float(latency) for t,rc,latency in rows if rc=='0' and latency!='timeout')
        out.writerow([mode,direction,size,f"{d:.2f}",f"{8*size/d/1e6:.3f}",f"{sum(j['bits_per_second'] for j in sums)/1e6:.3f}",retrans,len(rows),len(rows)-len(times),times[math.ceil(.95*len(times))-1],max(times),'/'.join(busy),'/'.join(soft),'/'.join(f"{j['end']['cpu_utilization_percent']['host_total']:.1f}" for j in reports),'/'.join(f"{j['end']['cpu_utilization_percent']['remote_total']:.1f}" for j in reports)])
