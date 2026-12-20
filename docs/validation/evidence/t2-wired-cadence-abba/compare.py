"""Replay one source-bound full-duplex socket per physical window."""
from collections import defaultdict
from datetime import datetime
from decimal import Decimal
import gzip
import json
from pathlib import Path
import re
import runpy
import subprocess
import sys

base = Path(__file__).resolve().parent
timing = runpy.run_path(str(base.parent / 't2-wired-retransmission-timing/replay.py'))
analyzer = base.parent / 'rc4-wired-stream-2026-11-30/physical/analyze.py'


def text(directory, name):
    return gzip.open(directory/(name+'.gz'),'rt').read()


def wall_us(value):
    sec, ns = value.removesuffix('Z').split('.')
    return int(datetime.fromisoformat(sec+'+00:00').timestamp())*1_000_000+int(ns.ljust(9,'0'))//1000


def paired_offset(directory, fault, clear):
    """Infer server UTC minus relay UTC from both directions of uniquely matched packets."""
    def index(path):
        packets = defaultdict(list)
        for line in text(directory,path).splitlines():
            stamp, packet = line.split(' ',1)
            packets[packet].append(int(Decimal(stamp)*1_000_000))
        return packets
    server, relay = index('wired.packets'), index('relay-wired.packets')
    def bounds(start,end):
        low, high = [], []
        for packet, times in server.items():
            if len(times)!=1 or len(relay[packet])!=1 or not start<=times[0]<=end:
                continue
            direction = low if packet.startswith('IP 198.18.213.1.54210 >') else high
            direction.append(times[0]-relay[packet][0])
        assert min(len(low),len(high))>=10
        assert max(low)<=min(high)
        return [max(low),min(high),len(low),len(high)]
    pre=bounds(fault[0]-2_000_000,fault[0])
    post=bounds(clear[1]+2_000_000,clear[1]+5_000_000)
    assert max(pre[0], post[0])<=min(pre[1],post[1])
    return pre,post


def summarize(directory):
    summary=json.loads(subprocess.check_output([sys.executable,str(analyzer),str(directory)]))
    assert json.loads((directory/'result.json').read_text())==summary
    detail=timing['analyze'](directory)
    log=text(directory,'agent.log')
    event=lambda k:wall_us(re.search(r'^(\S+) '+k+'$',log,re.M)[1])
    interval=lambda name:[int(line.split()[1])//1000 for line in text(directory,name).splitlines()[:2]]
    fault,clear=interval('fault'),interval('recover')
    pre,post=paired_offset(directory,fault,clear)
    # This second, narrow bound assumes clock offset remains within the surrounding envelopes.
    low,high=min(pre[0],post[0]),max(pre[1],post[1])
    delay=lambda k,t:[(event(k)+low-t[1])/1000,(event(k)+high-t[0])/1000]
    warm=round(float(text(directory,'clock-before-fault').splitlines()[0])-event('baseline_verified')/1e6,3)
    assert warm>2.25
    dirs=summary['directions']
    assert all(v['verified_records']==420 for v in dirs.values())
    assert all(summary['relay_interfaces'][p]['client_SYN_count']==num for p,num in [('wired',1),('wifi',0)])
    receipt=(directory/'receipts.txt').read_text()
    binary_hash=re.search(r'^([a-f0-9]{64})  cameshd$',receipt,re.M)[1]
    expected={'A':'fa4cd262911fa8efd1bebc0f0d921eb02a7ceec52e24c28da1d19f5dffbf53b4',
              'B':'c1a13127169481d4eb52d0cbb413ddbd638b59708b8447765e96752287d5cd8c'}
    if directory.name[0] in expected:
        assert binary_hash==expected[directory.name[0]]
    if directory.name.startswith('B'):
        assert 'wired_primary_probe_streak_unconfirmed' in log
    for path,phase in [('wired','before_fault'),('wifi','wired_block_in_place'),('wired','after_wired_unblock')]:
        assert min(summary['relay_interfaces'][path]['payload_segments'][phase].values())>0
    assert receipt.count('owned-stage-removed')==2 and receipt.count('baseline-restored')==2
    return dict(binary_sha256=binary_hash,baseline_to_prefault_marker_s=warm, wifi_verified_ms_ssh=summary['fault_to_agent_wifi_ms'],
                ethernet_verified_ms_ssh=summary['clear_to_agent_return_ms'],
                clock_offset_us_pre=pre,clock_offset_us_post=post,
                wifi_verified_ms_paired=delay('service_verified_on_wireless_fallback',fault),
                ethernet_verified_ms_paired=delay('primary_service_verified_after_return',clear),
                first_wifi_ingress_ms=detail['first_wifi_ingress']['after_fault_ms'],
                first_reverse_hole_fill_ms=detail['first_wifi_hole_fill']['after_fault_ms'],
                upload_gap_ms=dirs['client_to_server']['fault_delivery_gap_ms'],
                download_gap_ms=dirs['server_to_client']['fault_delivery_gap_ms'],
                upload_retrans=dirs['client_to_server']['sender_retrans_delta'],
                download_retrans=dirs['server_to_client']['sender_retrans_delta'])


if __name__=='__main__':
    names=sys.argv[1:] or ['A1','B1','B2','A2']
    print(json.dumps({n:summarize(base/n) for n in names},indent=2))
