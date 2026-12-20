import csv,json,math,statistics,sys
from pathlib import Path
root=Path(sys.argv[1])
writer=csv.writer(sys.stdout,lineterminator='\n')
writer.writerow(['phase','test','receiver_bytes','receiver_seconds','receiver_mbps','retransmits','ping_attempts','ping_losses','min_ms','median_ms','p95_ms','max_ms'])
for phase in ('A1','B','A2'):
 bench=root/phase/'bench'
 for test in ['idle','P1-up','P1-down','P4-up','P4-down']:
  f=bench/f'{test}.latency'
  if not f.exists():continue
  samples=[l.split() for l in f.read_text().splitlines()]
  ms=sorted(float(r[2]) for r in samples if len(r)==3 and r[1]=='0' and r[2]!='timeout')
  latency=[len(samples),len(samples)-len(ms)]+([ms[0],statistics.median(ms),ms[math.ceil(.95*len(ms))-1],ms[-1]] if ms else ['']*4)
  numbers=['']*4
  f=bench/f'{test}.json'
  if f.exists() and f.stat().st_size:
   data=json.load(f.open())
   if 'sum_received' in data.get('end',{}):
    recv=data['end']['sum_received']
    numbers=[recv['bytes'],recv['seconds'],round(recv['bits_per_second']/1e6,3),data['end']['sum_sent'].get('retransmits','')]
  writer.writerow([phase,test,*numbers,*latency])
