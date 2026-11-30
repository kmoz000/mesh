"""Identify passive observations of the established flow and its first reset."""
from pathlib import Path
import gzip,json,re,sys
from collections import Counter
def raw(path):
 if path.is_file():return path.read_text()
 with gzip.open(str(path)+'.gz','rt') as f:return f.read()
def parse(path,port):
 stamp=None;ttl=None;ip_id=None;tagged=False;packets=[]
 for line in raw(path).splitlines()[1:]:
  m=re.match(r'(\d+\.\d+)\s',line)
  if m:
   stamp=float(m[1]);tagged="vlan 4087," in line;h=re.search(r'ttl (\d+), id (\d+)',line);ttl,ip_id=(int(h[1]),int(h[2])) if h else (None,None)
  detail=re.search(r'(198\.18\.[0-9.]+) > (198\.18\.[0-9.]+): Flags \[([^]]+)\]',line)
  if not detail:continue
  a,b,flags=detail.groups()
  pair=(f'198.18.210.2.{port}','198.18.213.1.54210')
  if (a,b) not in (pair,pair[::-1]):continue
  length=re.search(r'length (\d+)(?:$|:)',line)
  if length is None:continue
  seq=re.search(r' seq (\d+)(?::(\d+))?',line);ack=re.search(r' ack (\d+)',line)
  packets.append(dict(time=stamp,ttl=ttl,id=ip_id,vlan4087=tagged,direction='relay_to_root' if (a,b)==pair else 'root_to_relay',
                      flags=flags,bytes=int(length[1]),seq=int(seq[1]) if seq else None,ack=int(ack[1]) if ack else None))
 return packets
folder=Path(sys.argv[1]);port=int(sys.argv[2]);hw=folder/'hardware'
result={}
for node,taps in [('39',['in','out']),('38',['vlan','backend','service'])]:
 for tap in taps:
  packets=parse(hw/f'{node}-diag-{tap}.frames',port)
  result[node+'-'+tap]=dict(payloads=dict(Counter(p['direction'] for p in packets if p['bytes']>0)),tagged_payloads=dict(Counter(p['direction'] for p in packets if p['bytes']>0 and p['vlan4087'])),resets=[p for p in packets if 'R' in p['flags']],fins=[p for p in packets if 'F' in p['flags']],first=packets[0]['time'] if packets else None,last=packets[-1]['time'] if packets else None)
print(json.dumps(result,indent=2))
