"""Describe workload and observations. Forecast labels are calculated separately."""
import csv
import json
import math
import re
import statistics
import sys
from collections import Counter
from pathlib import Path

folder = Path(sys.argv[1])
read_jsonl = lambda p: [json.loads(line) for line in p.read_text().splitlines()]
service = read_jsonl(folder/'service.jsonl')
rf = read_jsonl(folder/'rf.jsonl')
baseline = json.loads((folder.parent/'preflight-rf.jsonl').read_text().splitlines()[0])
boot = baseline['kernel_boot_id']
assert all(x['kernel_boot_id']==boot for x in [*rf,*service])
assert [x['sample_index'] for x in rf]==list(range(1,len(rf)+1))
assert [x['seq'] for x in service]==list(range(len(service)))
assert all(x['interface']=='br-lan' and x['source']=='10.98.98.1' and x['destination']=='10.98.98.2:5206' for x in service)
assert all(x['interface']=='wmbh0' and x['ifindex']==61 and (x.get('kind')=='missing_peer' or x['rf']['peer']=='00:03:7f:12:1b:1b') for x in rf)
markers={}
def percentile(values,p):return sorted(values)[math.ceil(len(values)*p)-1]
for line in (folder/'markers').read_text().splitlines():
    name, _, up = line.split()
    markers[name.split('.rc=')[0]]=float(up.split('=')[1])*1000
out=csv.writer(sys.stdout,lineterminator='\n')
out.writerow(['period','receiver_Mbps_common_window','probe_count','probe_failures','elapsed_p50_ms','elapsed_p95_ms','elapsed_max_ms','n_over_10ms_or_failed','RF_samples','unscored_RF_rows','frozen_class_counts'])
def summary(name,a,b,megabits=''):
    probes=[i for i in service if a+10<=i['uptime_ms'] and i['uptime_ms']+i['elapsed_ms']<b-10]
    echoes=[i['elapsed_ms'] for i in probes if i['echo_ok']]
    radio=[i for i in rf if a+10<=i['uptime_ms']<b-10]
    cl=Counter(i['rf']['predicted_class'] for i in radio if i.get('rf',{}).get('score_available'))
    out.writerow([name, megabits,len(probes),len(probes)-len(echoes),round(percentile(echoes,.5),3),round(percentile(echoes,.95),3),round(max(echoes),3),sum(not i['echo_ok'] or i['elapsed_ms']>10 for i in probes),len(radio),len(radio)-sum(cl.values()),dict(sorted(cl.items()))])
summary('initial',markers['start'],markers['1-moderate.start'])
for n in range(1,4):
    for phase in ['moderate','heavy','recovery']:
        key=f'{n}-{phase}' if phase!='recovery' else f'{n}.{phase}'
        a,b=markers[key+'.start'],markers[key+'.end']; rate=''
        if phase!='recovery':
            reports=[json.loads(p.read_text()) for p in folder.glob(key+'-*.json')]
            assert len(reports)==(1 if phase=='moderate' else 4)
            assert all('error' not in j for j in reports)
            size=sum(j['end']['sum_received']['bytes'] for j in reports)
            rate=round(8*size/(b-a)/1000,3)
        summary(key,a,b,rate)
summary('final',markers['3.recovery.end'],markers['capture.end'])
print('total',len(service),'complete_echoes',sum(i['echo_ok'] for i in service),'late_gt_20ms',sum(i['scheduler_late_ms']>20 for i in service),'uptime_error_gt10',sum(i['uptime_error_ms']>10 for i in service),'rf',len(rf),'scored',sum(i.get('rf',{}).get('score_available',False) for i in rf),'reasons',dict(Counter(i.get('reason') for i in rf if 'reason' in i)),file=sys.stderr)
