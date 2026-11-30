import csv,re,sys
from pathlib import Path
raw=Path(sys.argv[1])
def read(p):
    t=p.read_text()
    lines=t.split('softnet_cpu_order\n')[1].splitlines()
    soft=[[int(x,16) for x in line.split()] for line in lines[:4]]
    rx=list(map(int,re.search(r'NET_RX:\s*([0-9 ]+)',t)[1].split()))
    return soft,rx
w=csv.writer(sys.stdout,lineterminator="\n")
w.writerow(['phase','direction','cpu','net_rx_softirq_delta','softnet_processed_delta','softnet_dropped_delta','softnet_squeeze_delta','softnet_received_rps_delta'])
for phase in ['A1','B','A2']:
    for direction in ['up','down']:
        k=f'{phase}-{direction}'
        a,ra=read(raw/(k+'.before'))
        b,rb=read(raw/(k+'.after'))
        for cpu in range(4):
            w.writerow([phase,direction,cpu,rb[cpu]-ra[cpu],*[b[cpu][n]-a[cpu][n] for n in [0,1,2,9]]])
