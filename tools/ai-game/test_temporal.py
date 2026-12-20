import unittest

import numpy as np

from simulate import make_episode
from temporal import FEATURES, evaluate, materialize, temporal_features


class TemporalTest(unittest.TestCase):
    def test_features_are_causal(self):
        sequence = list(make_episode(17, 10, 80))
        prefix = temporal_features(sequence[:30])
        sequence[35]["features"] = [1.0] * 20
        np.testing.assert_array_equal(prefix, temporal_features(sequence)[:30])
        self.assertEqual(prefix.shape, (30, len(FEATURES)))

    def test_alarm_requires_two_ticks_and_counts_event_once(self):
        sequence = list(make_episode(17, 10, 80))
        for row in sequence:
            row["outage"] = 0
        sequence[40]["outage"] = sequence[41]["outage"] = 1
        scores = np.zeros(len(sequence), dtype=np.float32)
        scores[35] = scores[36] = 1
        result = evaluate([sequence], scores, 0.5)
        self.assertEqual(result["events"], 1)
        self.assertEqual(result["hits"], 1)
        self.assertEqual(result["false_alarms"], 0)
        self.assertEqual(result["median_lead_seconds"], 8)

    def test_whole_episodes_materialized(self):
        grouped, x, y = materialize(list(make_episode(7, 11, 80)))
        self.assertEqual(len(grouped), 1)
        self.assertEqual(x.shape, (80, len(FEATURES)))
        self.assertEqual(y.shape, (80,))


if __name__ == "__main__":
    unittest.main()
