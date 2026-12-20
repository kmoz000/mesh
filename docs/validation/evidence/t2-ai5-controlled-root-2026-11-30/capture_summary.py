"""Check sequence integrity and summarize the service observations independently of interventions."""
import collections
import itertools
import json
from pathlib import Path
import sys

base = Path(sys.argv[1])
rows = [json.loads(line) for line in (base/'service.jsonl').read_text().splitlines()]
assert all(r['seq']==n for n,r in enumerate(rows))
assert len({r['kernel_boot_id'] for r in rows})==1
assert all(r['source']=='198.18.88.5' and r['destination']=='198.18.88.4:5202' for r in rows)
assert all(r['unix_ns'] < s['unix_ns'] and r['uptime_ms'] <= s['uptime_ms'] for r,s in zip(rows,rows[1:]))
assert all(not r['echo_ok'] or r['reply_bytes']==1024 and r['connected'] for r in rows)
bad = [r for r in rows if not r['echo_ok']]
print('attempts',len(rows),'TCP_connected',sum(r['connected'] for r in rows),'exact_echo',len(rows)-len(bad),'scheduler_late_over_20ms',sum(r['scheduler_late_ms']>20 for r in rows))
print('same_boot',rows[0]['kernel_boot_id'],'clock_offset_ms_minmax',*[round(fn(r['unix_ns']/1e6-r['uptime_ms'] for r in rows),2) for fn in (min,max)])
incidents=[]
for failed, grouped in itertools.groupby(rows, lambda r:r['scheduler_late_ms']<=20 and not r['echo_ok']):
    g=list(grouped)
    if failed and len(g)>=3:
        incidents.append(g)
        print('three_or_more_consecutive_misses',g[0]['seq'],g[-1]['seq'],round(g[0]['uptime_ms']),round(g[-1]['uptime_ms']),len(g))
print('qualifying_raw_failure_runs',len(incidents))
rf=[json.loads(line) for line in (base/'rf.jsonl').read_text().splitlines()]
print('rf_rows',len(rf),'scored',sum(r['rf']['score_available'] for r in rf),'classes',dict(collections.Counter(r['rf']['predicted_class'] for r in rf if r['rf']['score_available'])))
for rfpath in sorted(base.glob('predict-*.jsonl')):
    stream=[json.loads(line) for line in rfpath.read_text().splitlines()]
    assert all(r['kernel_boot_id']==rows[0]['kernel_boot_id'] for r in stream)
    assert all(r['interface']=='csta5' and r['rf']['peer']=='06:03:7f:12:46:46' for r in stream)
    if stream:
        print(rfpath.name,'rows',len(stream),'first_uptime_ms',stream[0]['uptime_ms'],'last_uptime_ms',stream[-1]['uptime_ms'])
