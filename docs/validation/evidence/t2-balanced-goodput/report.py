import json
import math
import tarfile

def measure(archive, offer):
    label = archive.stem
    with tarfile.open(archive) as t:
        def raw(suffix):
            return t.extractfile(label + '.' + suffix).read()
        start, end = map(float, raw('window').split())
        assert 17.9 <= end-start <= 25, (start, end)
        seconds = []
        legs = [{'receiver_bytes':0,'sender_tcp_retransmits':0} for _ in range(2)]
        for port in range(5202,5206):
            i = json.loads(raw(str(port)+'.json'))
            test = i['start']['test_start']
            reverse = int(port>=5204)
            assert test['reverse']==reverse and test['num_streams']==2 and test['duration']==18 and test['protocol']=='TCP'
            assert i['start'].get('target_bitrate',0)==offer//4 and len(i['start']['connected'])==2
            assert all(c['remote_port']==port and c['local_host']=='10.98.98.1' and c['remote_host']=='10.98.98.2' for c in i['start']['connected'])
            leg = legs[reverse]
            leg['receiver_bytes'] += i['end']['sum_received']['bytes']
            leg['sender_tcp_retransmits'] += i['end']['sum_sent']['retransmits']
            seconds += [i['end'][key]['seconds'] for key in ('sum_received','sum_sent')]
        p=json.loads(raw('probe.json'))
        assert (p['source'],p['target'],p['interface'],p['boot_id']) == ('10.98.98.1','10.98.98.2','br-lan','f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35')
        samples=p['samples']
        assert p['timing_valid'] and p['scheduler_misses']==0 and p['transmitted']==p['sent']==len(samples)==160
        assert [s['sequence'] for s in samples]==list(range(1,161))
        err=p['uptime_anchor_error_ms']+10
        assert min(s['sent_uptime_ms'] for s in samples)-err>(end-min(seconds))*1000
        assert max(s['sent_uptime_ms'] for s in samples)+p['reply_wait_ms']+err<(start+min(seconds))*1000
        rtt=sorted(s['rtt_ms'] for s in samples if 'reply_uptime_ms' in s)
        assert len(rtt)==p['received'] and p['lost']==160-len(rtt)
        for leg in legs:
            leg['receiver_bps']=int(leg['receiver_bytes']*8/(end-start))
        return dict(**legs[0],counterflow=legs[1],probes_sent=160,probes_received=len(rtt),loaded_p95_ms=rtt[math.ceil(.95*len(rtt))-1] if rtt else None)
