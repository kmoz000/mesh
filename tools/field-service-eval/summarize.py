#!/usr/bin/env python3
"""Combine verified uninterrupted RF sessions against the same service trace."""
import argparse
import json
from collections import Counter
from pathlib import Path


def summarize(reports):
    if not reports:
        raise ValueError('no reports')
    first = reports[0]
    keys = ('boot', 'interface', 'peer', 'model_sha256', 'service_sha256', 'role')
    if any(any(r[k] != first[k] for k in keys) for r in reports):
        raise ValueError('identity, model, service, or holdout role mismatch')
    if len(set(r['rf_sha256'] for r in reports)) != len(reports):
        raise ValueError('duplicate RF trace')
    if any(r.get('outcome', 'outage') != first.get('outcome', 'outage') for r in reports):
        raise ValueError('different service outcome definitions')
    if any(r['provenance']['service_stop_uptime_ms'] != first['provenance']['service_stop_uptime_ms'] for r in reports):
        raise ValueError('different service cutoffs')
    events = first['service_onset_uptime_ms']
    if any(r['service_onset_uptime_ms'] != events for r in reports):
        raise ValueError('different service onsets')
    outages = first.get('service_outage_onset_uptime_ms', [])
    if any(r.get('service_outage_onset_uptime_ms', []) != outages for r in reports):
        raise ValueError('different service outage onsets')
    rows = [w for r in reports for w in r['window_rows']]
    times = [w['uptime_ms'] for w in rows]
    if len(times) != len(set(times)):
        raise ValueError('overlapping RF rows')
    masks = Counter()
    for r in reports:
        masks.update(r['rf_presence_masks'])
    result = dict(outcome=first.get('outcome', 'outage'), boot=first['boot'], interface=first['interface'], peer=first['peer'],
                  model_sha256=first['model_sha256'], service_sha256=first['service_sha256'],
                  role=first['role'], provenance=first['provenance']['kind'],
                  service_stop_uptime_ms=first['provenance']['service_stop_uptime_ms'],
                  excluded_fixture_teardown_attempts=first['provenance']['excluded_fixture_teardown_attempts'],
                  service_onset_uptime_ms=events, service_outage_onset_uptime_ms=outages,
                  rf_sessions=len(reports), rf_warmup_rows=sum(r.get('rf_warmup_rows', 0) for r in reports),
                  scored_rf=sum(r['scored_rf'] for r in reports),
                  missing_rule_counters=sum(r['missing_counters'] for r in reports),
                  rf_presence_masks=dict(masks),
                  windows={k: sum(r['windows'][k] for r in reports) for k in first['windows']},
                  rf_trace_sha256=[r['rf_sha256'] for r in reports], models={})
    for name in first['models']:
        positives = [w for w in rows if w['outcome'] == 'positive' and w['scores'][name] is not None]
        negatives = [w for w in rows if w['outcome'] == 'negative' and w['scores'][name] is not None]
        censored = [w for w in rows if w['outcome'].startswith('censored') and w['scores'][name] is not None]
        eligible = {w['onset_uptime_ms'] for w in positives}
        warned = {w['onset_uptime_ms'] for w in positives if w['scores'][name] >= 1}
        result['models'][name] = dict(eligible_onsets=len(eligible), warned_onsets=len(warned),
            missed_onsets=len(eligible-warned), unobservable_onsets=len(events)-len(eligible),
            positive_windows=len(positives), positive_warnings=sum(w['scores'][name] >= 1 for w in positives),
            negative_windows=len(negatives), negative_warnings=sum(w['scores'][name] >= 1 for w in negatives),
            censored_windows=len(censored), censored_warnings=sum(w['scores'][name] >= 1 for w in censored),
            negative_observed_hours=len(negatives)*2/3600)
    return result


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument('reports', nargs='+')
    ap.add_argument('--output', required=True)
    args = ap.parse_args()
    report = summarize([json.loads(Path(p).read_text()) for p in args.reports])
    Path(args.output).write_text(json.dumps(report, indent=2, sort_keys=True)+'\n')


if __name__ == '__main__':
    main()
