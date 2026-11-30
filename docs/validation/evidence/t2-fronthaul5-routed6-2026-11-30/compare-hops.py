"""Match TCP SYNs and SYN-ACKs at the isolated wireless client and real root intake."""
import collections
import csv
from pathlib import Path
import re
import sys

p=Path(sys.argv[1])
def packets(interface):
    path=p/(interface+'.headers')
    result={}
    last=None
    for line in path.read_text().splitlines():
        header=re.match(r'^(\d+\.\d+) (\S+) > (\S+), .*?ttl (\d+), id (\d+)',line)
        if header:
            last=header.groups()
        tcp=re.search(r'(198\.18\.88\.5\.\d+|10\.98\.98\.1\.5202) > (198\.18\.88\.5\.\d+|10\.98\.98\.1\.5202): Flags \[(S\.?)\].*?seq (\d+)',line)
        if tcp and last:
            src,dst,flags,seq=tcp.groups()
            result[(src,dst,flags,seq,last[4])]=(float(last[0]),int(last[3]),last[1],last[2])
    return result
sources={i:packets(i) for i in ['cawlan5','wmbh0','br-lan','eth0']}
writer=csv.writer(sys.stdout,lineterminator='\n')
writer.writerow(['client','server','flags','seq','ip_id','client_ttl','backhaul_ttl','client_time','backhaul_time','client_source_mac','client_next_hop','backhaul_source_mac','backhaul_destination_mac','seen_on_root_bridge','seen_on_ethernet'])
for key,client in sources['cawlan5'].items():
    if key not in sources['wmbh0']:
        continue
    back=sources['wmbh0'][key]
    writer.writerow([*key,client[1],back[1],client[0],back[0],*client[2:],*back[2:],int(key in sources['br-lan']),int(key in sources['eth0'])])
print('distinct SYN/SYN-ACKs by interface', {i:len(v) for i,v in sources.items()}, file=sys.stderr)
