"""Match per-interface SYN and application request/reply pairs against measured physical carrier."""
import csv
import gzip
from pathlib import Path
import re
import sys

p=Path(sys.argv[1])
def lines(name):
    f=p/name
    return f.read_text().splitlines() if f.is_file() else gzip.open(str(f)+'.gz','rt').read().splitlines()
def numbers(value):
    return float(value)
offsets=[]
markers={}
for line in lines('markers.log'):
    m=re.match(r'(\d+\.\d+).*ICMP echo request, id (\d+), seq 0, length 67$',line)
    if m: markers.setdefault(int(m[2]),[]).append(float(m[1]))
for row in lines('clock-brackets'):
    a,b,pid=row.split()
    matches=markers.get(int(pid)&65535,[])
    if len(matches)==1:
        offsets.append((matches[0]-float(b)-.01,matches[0]-float(a)))
if len(offsets)<3: raise ValueError('insufficient unique clock witnesses')
lo=max(a for a,b in offsets); hi=min(b for a,b in offsets)
if lo>hi: raise ValueError('clock calibration failed')
print(f'offset=[{lo:.6f},{hi:.6f}], clock witnesses={len(offsets)}, inward margin 0.1 s',file=sys.stderr)
ports=['eth0.4091','ath4.sta1']
pairs={}
for dev in ports:
    for mode in ('syn','echo','air'):
        rows=lines(dev+'.'+('packets' if mode=='syn' else mode))
        recent={}; output=[]
        for l in rows:
            t=re.match(r'^(\d+\.\d+) ',l)
            if t: stamp=float(t[1])
            if mode=='syn':
                packet=re.search(r'198\.18\.88\.(3\.\d+|1\.5201) > 198\.18\.88\.(1\.5201|3\.\d+): Flags \[(S\.?)\]',l)
                if not packet: continue
                src,dst,flag=packet.groups()
                if dst=='1.5201' and flag=='S': recent[src]=stamp
                elif src=='1.5201' and flag=='S.' and dst in recent: output.append((recent.pop(dst),stamp))
            else:
                client='3' if mode=='echo' else '5'
                service='5203' if mode=='echo' else '5204'
                pkt=re.search(r'198\.18\.88\.(\d+)\.(\d+) > 198\.18\.88\.(\d+)\.(\d+): Flags \[P\.\], seq \d+:(\d+), ack (\d+),.*length 4$',l)
                if not pkt: continue
                src,sport,dst,dport,end,ack=pkt.groups()
                if src==client and dst=='4' and dport==service: recent[(sport,end)]=stamp
                elif src=='4' and sport==service and dst==client and (dport,ack) in recent: output.append((recent.pop((dport,ack)),stamp))
        pairs[(dev,mode)] = output
files=sorted(p.glob('carrier-*.csv'),key=lambda f:int(f.stem.split('-')[1]))
states=[]
for f in files:
    rows=[(float(x),y) for x,y in list(csv.reader(f.open()))[1:]]
    down=[t for t,c in rows if c=='0']
    assert all(c=='0' for t,c in rows if min(down)<=t<=max(down))
    assert down and rows[-1][1] == '1'
    restore=next(t for t,c in rows if c=='1' and t>down[-1])
    states.append((f.stem.split('-')[1],rows[0][0],down[0],down[-1],restore))
out=csv.writer(sys.stdout,lineterminator='\n')
out.writerow(['cycle','carrier','start_epoch','end_epoch']+[dev+'_'+mode for dev in ports for mode in ('syn','echo','air')])
for i,(cycle,start,first,last,restore) in enumerate(states):
    next_start=states[i+1][1] if i+1<len(states) else restore+12
    for carrier,a,b in [(0,first,last),(1,restore,min(next_start,restore+15))]:
        a+=hi+.1; b+=lo-.1
        out.writerow([cycle,carrier,f'{a:.6f}',f'{b:.6f}']+[sum(a<=x<=y<=b for x,y in pairs[(dev,mode)]) for dev in ports for mode in ('syn','echo','air')])
