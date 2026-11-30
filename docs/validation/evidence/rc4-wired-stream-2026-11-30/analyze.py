"""Check one RC4 stream using record logs and matching interface traces."""
import csv
import gzip
import json
import re
from datetime import datetime, timezone
from itertools import pairwise
from pathlib import Path

base = Path(__file__).resolve().parent

def txt(name):
    with gzip.open(base / (name + '.gz'), 'rt') as stream:
        return stream.read()

def to_ns(s):
    a, b = s.rstrip('Z').split('.')
    return int(datetime.fromisoformat(a).replace(tzinfo=timezone.utc).timestamp()) * 10**9 + int(b.ljust(9, '0'))

marks = {k:int(v) for k,v in (s.split() for s in txt('marks').splitlines())}
events = {s.split()[1]:to_ns(s.split()[0]) for s in txt('agent.log').splitlines() if re.match(r'^\d{4}-',s)}
fallback = events['service_verified_on_wireless_fallback']
restored = events['primary_service_verified_after_return']
drop, clear = marks['after_drop'], marks['before_clear']
assert marks['before_drop'] <= drop < fallback < clear <= marks['after_clear'] < restored

def ms(ns):
    return round(ns / 1_000_000, 3)

out = {'fault_to_agent_wifi_ms': [ms(fallback-drop), ms(fallback-marks['before_drop'])],
       'clear_to_agent_return_ms': [ms(restored-marks['after_clear']), ms(restored-clear)],
       'clock': 'one guest CLOCK_REALTIME; delivery gaps measured at application reads'}
directions = {}
session = {}
sent_retrans = {}
for side, direction in [('server', 'client_to_server'), ('client', 'server_to_client')]:
    rows = list(csv.reader(txt(side + '.csv').splitlines()))
    start, end = rows[0],rows[-1]
    assert start[:2]==['socket','start'] and end[:2]==['socket','end']
    assert start[3:6]==end[3:6]
    session[side] = start[4:6]
    sent_retrans[side] = int(end[6])-int(start[6])
    records=[tuple(map(int,r[1:])) for r in rows[1:-1] if r[0]=='rx']
    assert len(records) == len(rows)-2 == 280
    assert [i for i,_,_ in records] == list(range(1,281))
    assert all(tx < rx for _,tx,rx in records)
    gaps=[(b[2]-a[2],a,b) for a,b in pairwise(records)]
    assert all(g>=0 for g,_,_ in gaps)
    loss_gap,last_good,first_good=max((g,a,b) for g,a,b in gaps if a[2]<clear and b[2]>=drop)
    return_gap=max(g for g,a,b in gaps if a[2]>=clear and b[2]<=restored+2*10**9)
    steady=max(g for g,a,b in gaps if a[2]<restored<=b[2])
    directions[direction]={'verified_records':len(records),'app_bytes':len(records)*128,
        'receiver_socket_inode':int(start[3]),
        'max_send_spacing_ms':ms(max(b[1]-a[1] for a,b in pairwise(records))),
        'max_delivery_gap_ms':ms(max(g for g,_,_ in gaps)),
        'fault_delivery_gap_ms':ms(loss_gap),'last_before_gap_seq':last_good[0],
        'first_after_gap_seq':first_good[0],
        'fault_to_first_resumed_record_ms':[ms(first_good[2]-drop),ms(first_good[2]-marks['before_drop'])],
        'max_gap_from_clear_to_2s_after_return_ms':ms(return_gap),
        'delivery_gap_straddling_agent_return_ms':ms(steady)}
assert session['client']==session['server'][::-1]
out['socket'] = session['client']
for direction,sender in [('client_to_server','client'),('server_to_client','server')]:
    directions[direction]['sender_retrans_delta'] = sent_retrans[sender]
out['directions']=directions
by_if={}
for nic in ('svc-port','ap-service'):
    packets=[]
    for line in txt(nic+'.packets').splitlines():
        m=re.match(r'(\d+)\.(\d+) IP (\S+) > (\S+): Flags \[([^]]+)\].* length (\d+)$',line)
        if not m: continue
        sec,sub,src,dst,flags,length=m.groups()
        assert {src,dst}=={'198.18.80.2.53118','198.18.88.1.8081'}
        packets.append((int(sec)*10**9 + int(sub.ljust(9,'0')), src, flags,int(length)))
    windows={'before_fault':lambda t:t<marks['before_drop'],
             'wifi_verified_while_fault_active':lambda t:fallback<t<clear,
             'after_wired_return_verified':lambda t:t>restored}
    by_if[nic]={'client_SYN_count':sum(f=='S' for _,_,f,_ in packets), 'SYN_ACK_count':sum(f=='S.' for _,_,f,_ in packets),
                'payload_segments':{phase:{side:sum(length>0 and flt(t) and src==addr for t,src,_,length in packets)
                                           for side,addr in [('client','198.18.80.2.53118'),('server','198.18.88.1.8081')]}
                                    for phase,flt in windows.items()}}
assert sum(x['client_SYN_count'] for x in by_if.values())==1
assert sum(x['SYN_ACK_count'] for x in by_if.values())==1
for nic,phase in [('svc-port','before_fault'),('ap-service','wifi_verified_while_fault_active'),('svc-port','after_wired_return_verified')]:
    assert all(n>0 for n in by_if[nic]['payload_segments'][phase].values())
out['trace']=by_if
print(json.dumps(out,indent=2))
