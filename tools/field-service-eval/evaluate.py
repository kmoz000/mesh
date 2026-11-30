#!/usr/bin/env python3
"""Causal read-only field score versus independent scheduled TCP echo attempts.

RF sessions are verified and scored by production Go code. One invocation covers
one uninterrupted predict-sample sequence; join only within the same kernel boot.
"""
import argparse
import gzip
import hashlib
import json
import math
import subprocess
from pathlib import Path


def read_bytes(path):
    raw = Path(path).read_bytes()
    return gzip.decompress(raw) if str(path).endswith('.gz') else raw


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def validate_service(raw, boot, interface, source, destination, congestion=False):
    rows = [json.loads(line) for line in raw.splitlines() if line.strip()]
    if not rows:
        raise ValueError('empty service capture')
    last_seq, last_time = None, None
    for row in rows:
        required = ('seq', 'kernel_boot_id', 'uptime_ms', 'uptime_error_ms',
                    'scheduler_late_ms', 'source', 'destination', 'interface',
                    'echo_ok') + (('elapsed_ms',) if congestion else ('deadline_ms',))
        if any(k not in row for k in required):
            raise ValueError('missing service field')
        if row['kernel_boot_id'] != boot or row['interface'] != interface or row['source'] != source or row['destination'] != destination:
            raise ValueError('service identity mismatch')
        if last_seq is not None and ((row['seq'] <= last_seq if congestion else row['seq'] != last_seq + 1)
                                     or row['uptime_ms'] <= last_time):
            raise ValueError('service sequence or monotonic time break')
        if row['uptime_error_ms'] < 0 or (not congestion and row['uptime_error_ms'] > 10) or (
            congestion and (not isinstance(row['elapsed_ms'], (int, float)) or
                            not math.isfinite(row['elapsed_ms']) or row['elapsed_ms'] < 0)) or (
            not congestion and row['deadline_ms'] <= 0):
            raise ValueError('invalid service clock/deadline')
        last_seq, last_time = row['seq'], row['uptime_ms']
    return rows


def qualify_attempt(row):
    return row['scheduler_late_ms'] >= 0 and row['scheduler_late_ms'] <= 20 and row['uptime_error_ms'] <= 10


def congestion_events(probes):
    """Return prespecified 10-attempt rolling onsets and observed window states.

    A state is unknown after any missing/late/uncertain attempt until ten
    consecutive scheduled attempts have been observed again. Only a continuous
    ten-second sequence of noncongested complete windows rearms after onset.
    """
    events, states, window = [], [], []
    armed, quiet_since, previous = True, None, None
    for p in probes:
        valid = qualify_attempt(p) and (previous is None or
            p['seq'] == previous['seq'] + 1 and 80 <= p['uptime_ms'] - previous['uptime_ms'] <= 120)
        if not valid:
            window, quiet_since = [], None
        else:
            window = (window + [p])[-10:]
        previous = p if qualify_attempt(p) else None
        if len(window) < 10:
            states.append(None)
            continue
        congested = sum((not q['echo_ok']) or q['elapsed_ms'] > 10 for q in window) >= 3
        states.append(congested)
        completed = p['uptime_ms'] + p['elapsed_ms']
        if congested:
            quiet_since = None
            if armed:
                events.append(completed)
                armed = False
        else:
            if quiet_since is None:
                quiet_since = completed
            if not armed and completed - quiet_since >= 10000:
                armed = True
    return events, states


def congestion_outages(probes):
    """Separate exact-echo outages: first failed start in each 3+ failure run."""
    events, run, previous = [], [], None
    for p in probes:
        continuous = previous is None or (p['seq'] == previous['seq'] + 1 and
            80 <= p['uptime_ms']-previous['uptime_ms'] <= 120)
        if not qualify_attempt(p) or not continuous or p['echo_ok']:
            run = []
        else:
            run.append(p)
            if len(run) == 3:
                events.append(run[0]['uptime_ms'])
        previous = p if qualify_attempt(p) else None
    return events


def congestion_coverage(probes, start, end):
    """Require every scheduled service observation from RF time to horizon."""
    covered = [p for p in probes if start < p['uptime_ms'] <= end]
    before = [p for p in probes if p['uptime_ms'] <= start]
    if not before or not covered or not qualify_attempt(before[-1]) or (
        covered[0]['seq'] != before[-1]['seq'] + 1 or
        not 80 <= covered[0]['uptime_ms']-before[-1]['uptime_ms'] <= 120) or (
        covered[0]['uptime_ms'] - start > 120) or end - (
        covered[-1]['uptime_ms'] + covered[-1]['elapsed_ms']) > 120:
        return False
    return all(qualify_attempt(p) for p in covered) and all(
        b['seq'] == a['seq'] + 1 and 80 <= b['uptime_ms']-a['uptime_ms'] <= 120
        for a, b in zip(covered, covered[1:]))


def evaluate_congestion(replay, probes, role, provenance):
    events, states = congestion_events(probes)
    names = ('frozen', 'preupdate_student', 'previous_teacher', 'always_healthy')
    result = {'outcome': 'rolling_congestion', 'role': role, 'provenance': provenance,
              'boot': replay['boot'], 'interface': replay['interface'], 'peer': replay['peer'],
              'rf_sha256': replay['raw_trace_sha256'], 'model_sha256': replay['weights_sha256'],
              'service_sha256': provenance['service_sha256'], 'service_attempts': len(probes),
              'service_onsets': len(events), 'service_onset_uptime_ms': events,
              'service_outage_onset_uptime_ms': congestion_outages(probes),
              'rf_warmup_rows': sum(not r['scored'] for r in replay['rows']),
              'unscored_service_windows': [],
              'scored_rf': 0, 'missing_counters': 0, 'rf_presence_masks': {},
              'windows': {'positive': 0, 'negative': 0, 'censored': 0}, 'window_rows': [],
              'models': {n: {'positive_warnings': 0, 'negative_warnings': 0,
                             'onsets_warned': 0, 'onsets_with_eligible_rf': 0,
                             'negative_hours': 0.0} for n in names}}
    eligible, warned = {n: set() for n in names}, {n: set() for n in names}
    for rf in replay['rows']:
        t = rf['uptime_ms']
        detail = {'sequence': rf['sequence'], 'uptime_ms': t,
                  'presence_mask': rf['presence_mask'], 'teacher': rf.get('teacher'),
                  'scores': {n: rf.get(n) for n in names}}
        cutoff = provenance.get('service_stop_uptime_ms')
        if cutoff is not None and t >= cutoff:
            outcome = 'censored_fixture_teardown'
        elif rf['uptime_error_ms'] > 10:
            outcome = 'censored_clock'
        else:
            # An event may be forecast only when all service attempts between
            # the RF timestamp and its completed closing attempt are observed.
            candidates = [i for i, onset in enumerate(events)
                          if 2000 <= onset-t <= 10000 and congestion_coverage(probes, t, onset)]
            if candidates:
                outcome = 'positive'
                detail['onset_uptime_ms'] = events[candidates[0]]
                for n, counts in result['models'].items():
                    score = rf.get(n) if rf['scored'] else None
                    if score is None:
                        continue
                    eligible[n].update(candidates)
                    if score >= 1:
                        counts['positive_warnings'] += 1
                        warned[n].update(candidates)
            else:
                # The RF timestamp itself must be in a fully observed healthy
                # rolling window; future service must remain observed/healthy.
                at = [i for i, p in enumerate(probes) if p['uptime_ms'] <= t]
                current = at[-1] if at else None
                future = [i for i, p in enumerate(probes) if t < p['uptime_ms'] <= t+12000]
                healthy = current is not None and states[current] is False and all(
                    states[i] is False for i in future)
                if (healthy and congestion_coverage(probes, t, t+12000)
                    and not any(0 <= onset-t <= 12000 for onset in events)):
                    outcome = 'negative'
                    for n, counts in result['models'].items():
                        score = rf.get(n) if rf['scored'] else None
                        if score is None:
                            continue
                        counts['negative_hours'] += 2/3600
                        if score >= 1:
                            counts['negative_warnings'] += 1
                else:
                    outcome = 'censored_service_or_lead'
        detail['outcome'] = outcome
        if not rf['scored']:
            # Service outcomes remain observable when this particular RF
            # comparator abstains. Preserve its historical scored denominators.
            result['unscored_service_windows'].append({
                k: detail[k] for k in ('sequence', 'uptime_ms', 'outcome', 'onset_uptime_ms') if k in detail})
            continue
        result['scored_rf'] += 1
        result['missing_counters'] += bool(rf['missing_rule_counters'])
        key = str(rf['presence_mask'])
        result['rf_presence_masks'][key] = result['rf_presence_masks'].get(key, 0) + 1
        result['windows']['positive' if outcome == 'positive' else 'negative' if outcome == 'negative' else 'censored'] += 1
        result['window_rows'].append(detail)
    for n, counts in result['models'].items():
        counts['onsets_with_eligible_rf'] = len(eligible[n])
        counts['onsets_warned'] = len(warned[n])
        counts['onsets_missed'] = len(eligible[n]-warned[n])
        counts['onsets_unobservable'] = len(events)-len(eligible[n])
        counts['false_warnings_per_observed_hour'] = (
            counts['negative_warnings']/counts['negative_hours'] if counts['negative_hours'] else None)
    return result


def onsets(probes):
    """First miss of each independently observed 3+ consecutive miss run."""
    found = []
    run = []
    prior = None
    for p in probes:
        if not qualify_attempt(p) or (prior and p['uptime_ms']-prior['uptime_ms'] > 210):
            run = []
            prior = p if qualify_attempt(p) else None
            continue
        if p['echo_ok']:
            run = []
        else:
            if run:
                run.append(p)
            elif prior is not None and prior['echo_ok']:
                run = [p]
            if len(run) == 3:
                found.append(run[0]['uptime_ms'])
        prior = p
    return found


def covered_before_onset(probes, start, onset):
    """A score can precede an onset only across observed successful service."""
    covered = [p for p in probes if start < p['uptime_ms'] < onset]
    if len(covered) < int((onset-start)/100) - 2 or not covered:
        return False
    if any(not qualify_attempt(p) or not p['echo_ok'] for p in covered):
        return False
    return (covered[0]['uptime_ms']-start <= 210 and
            onset-covered[-1]['uptime_ms'] <= 210 and
            all(b['uptime_ms']-a['uptime_ms'] <= 210 for a, b in zip(covered, covered[1:])))


def complete_zero_loss(probes, start, end):
    covered = [p for p in probes if start < p['uptime_ms'] <= end]
    if len(covered) < int((end-start)/100) - 2 or any(not qualify_attempt(p) or not p['echo_ok'] for p in covered):
        return False
    return covered[0]['uptime_ms'] - start <= 210 and end - covered[-1]['uptime_ms'] <= 210 and all(
        b['uptime_ms'] - a['uptime_ms'] <= 210 for a, b in zip(covered, covered[1:]))


def evaluate(replay, probes, role, provenance):
    events = onsets(probes)
    result = {'role': role, 'provenance': provenance, 'boot': replay['boot'],
              'interface': replay['interface'], 'peer': replay['peer'],
              'rf_sha256': replay['raw_trace_sha256'], 'model_sha256': replay['weights_sha256'],
              'service_sha256': provenance['service_sha256'], 'service_attempts': len(probes),
              'service_onsets': len(events), 'service_onset_uptime_ms': events,
              'scored_rf': 0, 'missing_counters': 0,
              'rf_presence_masks': {}, 'windows': {'positive': 0, 'negative': 0, 'censored': 0},
              'window_rows': [],
              'models': {name: {'positive_warnings': 0, 'negative_warnings': 0, 'onsets_warned': 0,
                                'onsets_with_eligible_rf': 0, 'negative_hours': 0.0}
                         for name in ('frozen', 'preupdate_student', 'previous_teacher', 'always_healthy')}}
    eligible_onsets = {name: set() for name in result['models']}
    warned_onsets = {name: set() for name in result['models']}
    rows = replay['rows']
    for rf in rows:
        if not rf['scored']:
            continue
        result['scored_rf'] += 1
        result['missing_counters'] += bool(rf['missing_rule_counters'])
        key = str(rf['presence_mask'])
        result['rf_presence_masks'][key] = result['rf_presence_masks'].get(key, 0) + 1
        t = rf['uptime_ms']
        detail = {'sequence': rf['sequence'], 'uptime_ms': t,
                  'presence_mask': rf['presence_mask'],
                  'teacher': rf.get('teacher'),
                  'scores': {name: rf.get(name) for name in result['models']}}
        cutoff = provenance.get('service_stop_uptime_ms')
        if cutoff is not None and t >= cutoff:
            result['windows']['censored'] += 1
            detail['outcome'] = 'censored_fixture_teardown'
            result['window_rows'].append(detail)
            continue
        if rf['uptime_error_ms'] > 10:
            result['windows']['censored'] += 1
            detail['outcome'] = 'censored_clock'
            result['window_rows'].append(detail)
            continue
        candidates = [i for i, onset in enumerate(events)
                      if 2000 <= onset-t <= 10000 and covered_before_onset(probes, t, onset)]
        if candidates:
            result['windows']['positive'] += 1
            detail['outcome'] = 'positive'
            detail['onset_uptime_ms'] = events[candidates[0]]
            for name, counts in result['models'].items():
                score = rf.get(name)
                if score is None:
                    continue
                eligible_onsets[name].update(candidates)
                if score >= 1:
                    counts['positive_warnings'] += 1
                    warned_onsets[name].update(candidates)
        elif complete_zero_loss(probes, t, t+12000) and not any(0 <= onset-t <= 12000 for onset in events):
            result['windows']['negative'] += 1
            detail['outcome'] = 'negative'
            for name, counts in result['models'].items():
                score = rf.get(name)
                if score is None:
                    continue
                counts['negative_hours'] += 2/3600 # overlapping 2 s windows; observation time, not probe time
                if score >= 1:
                    counts['negative_warnings'] += 1
        else:
            result['windows']['censored'] += 1
            detail['outcome'] = 'censored_service_or_lead'
        result['window_rows'].append(detail)
    for name, counts in result['models'].items():
        counts['onsets_with_eligible_rf'] = len(eligible_onsets[name])
        counts['onsets_warned'] = len(warned_onsets[name])
        counts['onsets_missed'] = len(eligible_onsets[name] - warned_onsets[name])
        counts['onsets_unobservable'] = len(events) - len(eligible_onsets[name])
        counts['false_warnings_per_observed_hour'] = (counts['negative_warnings']/counts['negative_hours'] if counts['negative_hours'] else None)
    return result


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--trace', required=True)
    ap.add_argument('--service', required=True)
    ap.add_argument('--model', required=True)
    ap.add_argument('--source', required=True)
    ap.add_argument('--destination', required=True)
    ap.add_argument('--service-interface', required=True,
                    help='Exact client interface carrying the independent probe')
    ap.add_argument('--role', choices=('development', 'holdout'), required=True)
    ap.add_argument('--provenance', choices=('natural', 'controlled', 'unknown'), default='unknown')
    ap.add_argument('--outcome', choices=('outage', 'congestion'), default='outage',
                    help='Independent service label; default preserves three-failed-echo outage scoring')
    ap.add_argument('--service-stop-uptime-ms', type=float,
                    help='Verified fixture teardown time on the same kernel boot; exclude it and later probes')
    ap.add_argument('--output', required=True)
    args = ap.parse_args()
    raw_rf = read_bytes(args.trace)
    raw_service = read_bytes(args.service)
    proc = subprocess.run(['go', 'run', './tools/field-v2-score', args.model, 'current-rules-rows'],
                          input=raw_rf, capture_output=True, cwd=Path(__file__).resolve().parents[2])
    if proc.returncode:
        raise SystemExit(proc.stderr.decode())
    replay = json.loads(proc.stdout)
    if replay['raw_trace_sha256'] != digest(raw_rf):
        raise ValueError('RF content hash mismatch')
    probes = validate_service(raw_service, replay['boot'], args.service_interface, args.source,
                              args.destination, congestion=args.outcome == 'congestion')
    excluded = 0
    if args.service_stop_uptime_ms is not None:
        excluded = sum(p['uptime_ms'] >= args.service_stop_uptime_ms for p in probes)
        probes = [p for p in probes if p['uptime_ms'] < args.service_stop_uptime_ms]
    evaluator = evaluate_congestion if args.outcome == 'congestion' else evaluate
    report = evaluator(replay, probes, args.role, {'trace_path': args.trace, 'service_path': args.service,
                        'model_path': args.model, 'service_interface': args.service_interface,
                        'service_source': args.source, 'service_destination': args.destination,
                        'service_sha256': digest(raw_service), 'kind': args.provenance,
                        'service_stop_uptime_ms': args.service_stop_uptime_ms,
                        'excluded_fixture_teardown_attempts': excluded})
    Path(args.output).write_text(json.dumps(report, indent=2, sort_keys=True)+'\n')


if __name__ == '__main__':
    main()
