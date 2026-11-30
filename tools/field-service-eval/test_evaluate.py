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
    def test_summary_refuses_duplicate_session(self):
        base = dict(boot='b', interface='i', peer='p', model_sha256='m', service_sha256='s',
                    role='holdout', rf_sha256='r', service_onset_uptime_ms=[],
                    provenance=dict(service_stop_uptime_ms=100, excluded_fixture_teardown_attempts=0, kind='controlled'),
                    window_rows=[], rf_presence_masks={}, scored_rf=0, missing_counters=0,
                    windows=dict(positive=0, negative=0, censored=0),
                    models=dict(frozen={}))
        with self.assertRaises(ValueError):
            s.summarize([base, base])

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
