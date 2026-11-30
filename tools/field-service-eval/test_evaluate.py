import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('evaluate', Path(__file__).with_name('evaluate.py'))
e = importlib.util.module_from_spec(spec)
spec.loader.exec_module(e)
ss = importlib.util.spec_from_file_location('summarize', Path(__file__).with_name('summarize.py'))
s = importlib.util.module_from_spec(ss)
ss.loader.exec_module(s)


def probes(fail_start=None, late=None):
    out = []
    for i in range(250):
        out.append(dict(seq=i+1, kernel_boot_id='boot', interface='csta5', source='192.0.2.5',
                        destination='192.0.2.4', uptime_ms=i*100, uptime_error_ms=10,
                        scheduler_late_ms=30 if i == late else 0, deadline_ms=80,
                        echo_ok=not(fail_start is not None and fail_start <= i < fail_start+4)))
    return out


class FieldEvaluationTest(unittest.TestCase):
    def test_rolling_congestion_completion_rearm_and_gap_censor(self):
        rows = probes() + [dict(p, seq=p['seq']+250, uptime_ms=p['uptime_ms']+25000)
                           for p in probes()]
        for i in (50, 51, 52, 170, 171, 172, 270, 271, 272):
            rows[i]['elapsed_ms'] = 15
        for i, p in enumerate(rows):
            p.setdefault('elapsed_ms', 5)
        events, states = e.congestion_events(rows)
        self.assertEqual(events[:2], [5215, 17215])
        self.assertFalse(states[160])
        self.assertTrue(states[172])
        # A censored attempt breaks the full ten seconds of quiet needed to
        # re-arm, so the second burst cannot become another onset.
        rows[120]['scheduler_late_ms'] = 21
        events, states = e.congestion_events(rows)
        self.assertEqual(events[0], 5215)
        self.assertNotIn(17215, events)
        self.assertIsNone(states[120])
        self.assertIsNone(states[128])
        self.assertFalse(e.congestion_coverage(rows, 9000, 18000))
        for i in (300, 301, 302, 303):
            rows[i]['echo_ok'] = False
        self.assertEqual(e.congestion_outages(rows), [30000])

    def test_congestion_forecast_denominators_and_rf_warmup(self):
        service = probes() + [dict(p, seq=p['seq']+250, uptime_ms=p['uptime_ms']+25000)
                              for p in probes()]
        for p in service:
            p['elapsed_ms'] = 5
        for i in (50, 51, 52, 170, 171, 172):
            service[i]['elapsed_ms'] = 15
        rows = [dict(sequence=i+1, uptime_ms=i*2000, uptime_error_ms=0,
                     scored=False, presence_mask=3, missing_rule_counters=False)
                for i in range(7)]
        rows += [dict(sequence=8, uptime_ms=14000, uptime_error_ms=0, scored=True,
                      presence_mask=3, missing_rule_counters=False,
                      frozen=1, preupdate_student=0, previous_teacher=0, always_healthy=0),
                 dict(sequence=9, uptime_ms=25000, uptime_error_ms=0, scored=True,
                      presence_mask=3, missing_rule_counters=False,
                      frozen=0, preupdate_student=0, previous_teacher=0, always_healthy=0)]
        replay = dict(boot='boot', interface='csta5', peer='02:00:00:00:00:01',
                      raw_trace_sha256='rf', weights_sha256='model', rows=rows)
        result = e.evaluate_congestion(replay, service, 'holdout',
                                       dict(service_sha256='service', kind='controlled'))
        self.assertEqual(result['rf_warmup_rows'], 7)
        self.assertEqual([r['sequence'] for r in result['unscored_service_windows']], list(range(1, 8)))
        self.assertTrue(any(r['outcome'] == 'positive' for r in result['unscored_service_windows']))
        self.assertEqual(result['windows'], dict(positive=1, negative=1, censored=0))
        self.assertEqual(result['service_onset_uptime_ms'], [5215, 17215])
        self.assertEqual(result['service_outage_onset_uptime_ms'], [])
        self.assertEqual(result['models']['frozen']['onsets_warned'], 1)
        self.assertEqual(result['models']['frozen']['onsets_unobservable'], 1)
        self.assertEqual(result['models']['always_healthy']['onsets_missed'], 1)
        # One uncertain service clock censors a would-be negative window.
        service[300]['uptime_error_ms'] = 11
        result = e.evaluate_congestion(replay, service, 'holdout',
                                       dict(service_sha256='service', kind='controlled'))
        self.assertEqual(result['windows']['negative'], 0)
        self.assertEqual(result['windows']['censored'], 1)

    def test_congestion_service_validation_keeps_uncertain_rows_for_censoring(self):
        import json
        rows = probes()[:3]
        for p in rows:
            p['elapsed_ms'] = 5
        rows[1]['uptime_error_ms'] = 11
        raw = b'\n'.join(json.dumps(p).encode() for p in rows)
        self.assertEqual(len(e.validate_service(raw, 'boot', 'csta5', '192.0.2.5',
                                                '192.0.2.4', congestion=True)), 3)
        rows[2]['seq'] = 5
        gap = b'\n'.join(json.dumps(p).encode() for p in rows)
        self.assertEqual(len(e.validate_service(gap, 'boot', 'csta5', '192.0.2.5',
                                                '192.0.2.4', congestion=True)), 3)
        self.assertIsNone(e.congestion_events(rows)[1][2])
        with self.assertRaises(ValueError):
            e.validate_service(raw, 'boot', 'csta5', '192.0.2.5', '192.0.2.4')

    def test_summary_refuses_duplicate_session(self):
        base = dict(boot='b', interface='i', peer='p', model_sha256='m', service_sha256='s',
                    role='holdout', rf_sha256='r', service_onset_uptime_ms=[],
                    provenance=dict(service_stop_uptime_ms=100, excluded_fixture_teardown_attempts=0, kind='controlled'),
                    window_rows=[], rf_presence_masks={}, scored_rf=0, missing_counters=0,
                    windows=dict(positive=0, negative=0, censored=0),
                    models=dict(frozen={}))
        with self.assertRaises(ValueError):
            s.summarize([base, base])
        other = dict(base, rf_sha256='other', outcome='rolling_congestion')
        with self.assertRaises(ValueError):
            s.summarize([base, other])

    def test_qualified_onset_and_scheduler_censor(self):
        self.assertEqual(e.onsets(probes(60)), [6000])
        self.assertEqual(e.onsets(probes(60, 61)), [])
        at_start = probes()
        for p in at_start[:4]:
            p['echo_ok'] = False
        self.assertEqual(e.onsets(at_start), [])
        after_gap = probes()
        for p in after_gap[60:64]:
            p['echo_ok'] = False
        after_gap[59]['scheduler_late_ms'] = 30
        self.assertEqual(e.onsets(after_gap), [])
        self.assertTrue(e.covered_before_onset(probes(60), 2000, 6000))
        with_gap = probes(60)
        with_gap[30]['scheduler_late_ms'] = 30
        self.assertFalse(e.covered_before_onset(with_gap, 2000, 6000))
        clipped = [p for p in probes(60) if p['uptime_ms'] < 5900]
        self.assertEqual(e.onsets(clipped), [])
        self.assertFalse(e.complete_zero_loss(clipped, 2000, 14000))

    def test_identity_and_sequence_refusal(self):
        import json
        raw = b'\n'.join(json.dumps(p).encode() for p in probes()[:3])
        self.assertEqual(len(e.validate_service(raw, 'boot', 'csta5', '192.0.2.5', '192.0.2.4')), 3)
        with self.assertRaises(ValueError):
            e.validate_service(raw, 'other', 'csta5', '192.0.2.5', '192.0.2.4')
        broken = probes()[:3]
        broken[1]['seq'] = 4
        with self.assertRaises(ValueError):
            e.validate_service(b'\n'.join(json.dumps(p).encode() for p in broken), 'boot', 'csta5', '192.0.2.5', '192.0.2.4')

    def test_pre_outage_warning_and_negative_baseline(self):
        rows = [dict(sequence=i+1, uptime_ms=t, uptime_error_ms=10, scored=True,
                     presence_mask=3, missing_rule_counters=False,
                     frozen=1 if t == 2000 else 0, preupdate_student=0,
                     previous_teacher=0, always_healthy=0) for i, t in enumerate((2000, 10000))]
        replay = dict(boot='boot', interface='csta5', peer='02:00:00:00:00:01',
                      raw_trace_sha256='rf', weights_sha256='model', rows=rows)
        result = e.evaluate(replay, probes(60), 'holdout', dict(service_sha256='service', kind='controlled'))
        self.assertEqual(result['windows']['positive'], 1)
        self.assertEqual(result['models']['frozen']['onsets_warned'], 1)
        self.assertEqual(result['models']['always_healthy']['onsets_warned'], 0)
        self.assertEqual(result['models']['always_healthy']['onsets_missed'], 1)
        self.assertEqual(result['models']['always_healthy']['onsets_unobservable'], 0)
        self.assertEqual(result['windows']['negative'], 1)
        self.assertEqual(result['models']['frozen']['negative_warnings'], 0)
        result = e.evaluate(replay, probes(60), 'holdout',
                            dict(service_sha256='service', kind='controlled', service_stop_uptime_ms=9000))
        self.assertEqual(result['window_rows'][-1]['outcome'], 'censored_fixture_teardown')


if __name__ == '__main__':
    unittest.main()
