import unittest

from refine import incident_starts, trend_scores


class RefinedAlarmTest(unittest.TestCase):
    def test_incident_requires_thirty_clean_seconds(self):
        outage_ticks = {5, 6, 13, 28, 44}
        rows = [{"outage": int(i in outage_ticks)} for i in range(50)]
        self.assertEqual(incident_starts(rows), [5, 44])

    def test_trend_uses_past_only(self):
        rows = [{"features": [0.3, 0, ema]} for ema in (0.5, 0.49, 0.45, 0.40, 0.39)]
        self.assertEqual(trend_scores(rows, 2, 0.049, 0.35), [0, 0, 1, 1, 1])


if __name__ == "__main__":
    unittest.main()
