#!/usr/bin/env python3
"""Audit one T2 deauth trial from its monotonic root marker and 100 ms probe."""
import argparse
import json
import math
import re
import statistics


def percentile(values, q):
    values = sorted(values)
    p = (len(values) - 1) * q
    lo = math.floor(p)
    hi = math.ceil(p)
    return values[lo] + (values[hi] - values[lo]) * (p - lo)


def audit(probe, events, trial, actual):
    assert probe['timing_valid'] and probe['scheduler_misses'] == 0
    assert probe['interval_ms'] == 100
    samples = probe['samples']
    assert probe['sent'] == probe['transmitted'] == len(samples)
    assert [s['sequence'] for s in samples] == list(range(1, len(samples) + 1))
    times = [s['sent_uptime_ms'] for s in samples]
    assert all(b > a for a, b in zip(times, times[1:]))
    boot = probe['boot_id']
    markers = {}
    for line in events.splitlines():
        m = re.fullmatch(r'(\S+) boot=(\S+) uptime_s=([\d.]+) utc=(\S+)', line)
        assert m, line
        name, marker_boot, uptime, _ = m.groups()
        assert marker_boot == boot
        markers[name] = float(uptime) * 1000
    fault_name = f'root_trial_{trial}_fault_command'
    fault = markers[fault_name]
    # /proc/uptime markers have 10 ms precision; allow one rounding unit.
    assert times[0] <= fault - 1990 and times[-1] >= fault + 10000
    outage = 0
    longest = 0
    first_lost = None
    last_lost = None
    rtts = []
    for s in samples:
        if s.get('reply_uptime_ms') is None:
            outage += 1
            longest = max(longest, outage)
            if s['sent_uptime_ms'] >= fault:
                first_lost = first_lost or s['sent_uptime_ms']
                last_lost = s['sent_uptime_ms']
        else:
            outage = 0
            rtts.append(s['rtt_ms'])
    assert probe['lost'] == len(samples) - len(rtts)
    recovery_ms = None
    if last_lost is not None:
        after = [s for s in samples if s['sent_uptime_ms'] > last_lost]
        for a, b, c in zip(after, after[1:], after[2:]):
            if all(s.get('reply_uptime_ms') is not None for s in (a, b, c)):
                recovery_ms = a['reply_uptime_ms'] - fault
                break
    if actual:
        assert f'root_trial_{trial}_association_down' in markers
        assert first_lost is not None, 'no 100 ms forwarding loss observed'
        assert recovery_ms is not None, 'forwarding did not recover'
        assert recovery_ms <= 10000, 'forwarding recovery exceeded 10 seconds'
    return {
        'trial': trial, 'mode': 'actual' if actual else 'dry', 'sent': len(samples),
        'loss_percent': 100 * probe['lost'] / len(samples),
        'longest_no_answer_ms': longest * 100,
        'first_loss_after_fault_ms': None if first_lost is None else first_lost - fault,
        'recovery_to_3_replies_ms': recovery_ms,
        'rtt_p50_ms': statistics.median(rtts), 'rtt_p95_ms': percentile(rtts, .95),
        'rtt_max_ms': max(rtts),
    }


def synthetic():
    boot = 'test-boot'
    samples = []
    for n in range(200):
        lost = 33 <= n < 38
        samples.append({'sequence': n + 1, 'sent_uptime_ms': 100000 + n * 100,
                        'reply_uptime_ms': None if lost else 100002 + n * 100,
                        'rtt_ms': None if lost else 2})
    probe = {'timing_valid': True, 'scheduler_misses': 0, 'interval_ms': 100,
             'sent': 200, 'transmitted': 200, 'lost': 5, 'samples': samples, 'boot_id': boot}
    events = ('root_trial_1_fault_command boot=test-boot uptime_s=103 utc=x\n'
              'root_trial_1_association_down boot=test-boot uptime_s=103.1 utc=x')
    result = audit(probe, events, 1, True)
    assert result['longest_no_answer_ms'] == 500
    assert 800 <= result['recovery_to_3_replies_ms'] <= 802
    dry = json.loads(json.dumps(probe))
    dry['lost'] = 0
    for s in dry['samples']:
        if s['reply_uptime_ms'] is None:
            s['reply_uptime_ms'] = s['sent_uptime_ms'] + 2
            s['rtt_ms'] = 2
    assert audit(dry, events.splitlines()[0], 1, False)['recovery_to_3_replies_ms'] is None
    print('synthetic_audit=pass')


if __name__ == '__main__':
    ap = argparse.ArgumentParser()
    ap.add_argument('--probe')
    ap.add_argument('--events')
    ap.add_argument('--trial', type=int, default=1)
    ap.add_argument('--actual', action='store_true')
    ap.add_argument('--synthetic', action='store_true')
    args = ap.parse_args()
    if args.synthetic:
        synthetic()
    else:
        with open(args.probe) as f:
            probe = json.load(f)
        with open(args.events) as f:
            events = f.read()
        print(json.dumps(audit(probe, events, args.trial, args.actual), indent=2))
