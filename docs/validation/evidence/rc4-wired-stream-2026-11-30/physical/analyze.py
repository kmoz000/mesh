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

def edge_marks(operation):
    return [int(v) for k,v in (r.split() for r in txt(operation).splitlines()) if k.startswith(('before_', 'after_'))]
def relay_wall(which):
    return int(round(float(txt('clock-'+which).splitlines()[0]) * 1e9))

wire_lost = edge_marks('fault')
wire_back = edge_marks('recover')
marks = dict(before_drop=relay_wall('before-fault'), after_drop=relay_wall('after-fault'),
             before_clear=relay_wall('before-recover'), after_clear=relay_wall('after-recover'))
events = {s.split()[1]:to_ns(s.split()[0]) for s in txt('agent.log').splitlines() if re.match(r'^\d{4}-',s)}
fallback = events['service_verified_on_wireless_fallback']
restored = events['primary_service_verified_after_return']
drop, clear = marks['after_drop'], marks['before_clear']
assert marks['before_drop'] <= drop < fallback < clear <= marks['after_clear'] < restored

def ms(ns):
    return round(ns / 1_000_000, 3)

out = {'fault_to_agent_wifi_ms': [ms(fallback-drop), ms(fallback-marks['before_drop'])],
       'clear_to_agent_return_ms': [ms(restored-marks['after_clear']), ms(restored-clear)],
       'clock': 'Two router clocks. Each delivery gap uses the receiver clock. Watcher transitions use relay clock brackets around root actions. No cross-router one-way latency.'}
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
    assert len(records) == len(rows)-2 == 420
    assert [i for i,_,_ in records] == list(range(1,421))
    # Sender and receiver run on separate clocks.
    drop_l,drop_h=wire_lost if side=='server' else (marks['before_drop'],drop)
    clear_l,clear_h=wire_back if side=='server' else (clear,marks['after_clear'])
    gaps=[(b[2]-a[2],a,b) for a,b in pairwise(records)]
    assert all(g>=0 for g,_,_ in gaps)
    loss_gap,last_good,first_good=max((g,a,b) for g,a,b in gaps if a[2]<clear_l and b[2]>=drop_h)
    return_gap=max(g for g,a,b in gaps if a[2]>=clear_h)
    directions[direction]={'verified_records':len(records),'app_bytes':len(records)*128,
        'receiver_socket_inode':int(start[3]),
        'max_send_spacing_ms':ms(max(b[1]-a[1] for a,b in pairwise(records))),
        'max_delivery_gap_ms':ms(max(g for g,_,_ in gaps)),
        'fault_delivery_gap_ms':ms(loss_gap),'last_before_gap_seq':last_good[0],
        'first_after_gap_seq':first_good[0],
        'fault_to_first_resumed_record_ms':[ms(first_good[2]-drop_h),ms(first_good[2]-drop_l)],
        'max_delivery_gap_after_wired_unblock_ms':ms(return_gap)}
assert session['client']==session['server'][::-1]
out['socket'] = session['client']
for direction,sender in [('client_to_server','client'),('server_to_client','server')]:
    directions[direction]['sender_retrans_delta'] = sent_retrans[sender]
out['directions']=directions
by_if={}
for nic in ('wired','wifi'):
    packets=[]
    for line in txt(nic+'.packets').splitlines():
        m=re.match(r'(\d+)\.(\d+) IP (\S+) > (\S+): Flags \[([^]]+)\].* length (\d+)$',line)
        if not m: continue
        sec,sub,src,dst,flags,length=m.groups()
        assert {src,dst}=={'198.18.210.2.53118','198.18.213.1.54210'}
        packets.append((int(sec)*10**9 + int(sub.ljust(9,'0')), src, flags,int(length)))
    windows={'before_fault':lambda t:t<wire_lost[0],
             'wired_block_in_place':lambda t:wire_lost[1]<t<wire_back[0],
             'after_wired_unblock':lambda t:t>wire_back[1]}
    by_if[nic]={'client_SYN_count':sum(f=='S' for _,_,f,_ in packets), 'SYN_ACK_count':sum(f=='S.' for _,_,f,_ in packets),
                'payload_segments':{phase:{side:sum(length>0 and flt(t) and src==addr for t,src,_,length in packets)
                                           for side,addr in [('client','198.18.210.2.53118'),('server','198.18.213.1.54210')]}
                                    for phase,flt in windows.items()}}
assert sum(x['client_SYN_count'] for x in by_if.values())==1
assert sum(x['SYN_ACK_count'] for x in by_if.values())==1
for nic,phase in [('wired','before_fault'),('wifi','wired_block_in_place'),('wired','after_wired_unblock')]:
    assert all(n>0 for n in by_if[nic]['payload_segments'][phase].values())
out['trace']=by_if
print(json.dumps(out,indent=2))
