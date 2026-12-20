import unittest
import json
import tempfile
from pathlib import Path

from train import episode_metrics, load_rows
from simulate import SCHEMA


def row(tick, outage=0, episode=1, scenario="fade"):
    return dict(tick=tick, outage=outage, episode=episode, scenario=scenario)


class EvaluationTest(unittest.TestCase):
    def test_split_loader_rejects_same_episode_in_two_splits(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "leak.jsonl"
            rows = [dict(schema=SCHEMA, world_seed=1, episode=1, tick=0,
                         features=[0.5] * 20, imminent=0, outage=0, split=part)
                    for part in ("train", "dev", "test")]
            path.write_text("".join(json.dumps(row) + "\n" for row in rows))
            with self.assertRaisesRegex(ValueError, "episode leakage"):
                load_rows(path)

    def test_early_alarm_and_false_alarm_are_separate(self):
        rows = [row(i, int(12 <= i <= 14)) for i in range(60)]
        probabilities = [0.0] * len(rows)
        probabilities[8] = probabilities[9] = 0.9
        probabilities[30] = probabilities[31] = 0.9
        result = episode_metrics(rows, probabilities, 0.8)
        self.assertEqual(result["outage_events"], 1)
        self.assertEqual(result["predicted_events"], 1)
        self.assertEqual(result["false_alarms"], 1)
        self.assertEqual(result["median_lead_seconds"], 6)
        self.assertEqual(result["alarm_precision"], 0.5)

    def test_alarm_during_outage_consumes_cooldown(self):
        rows = [row(i, int(1 <= i <= 2)) for i in range(30)]
        probs = [float(i < 6) for i in range(len(rows))]
        result = episode_metrics(rows, probs, 0.5)
        self.assertEqual(result["late_alarms"], 1)
        self.assertEqual(result["false_alarms"], 0)
        self.assertEqual(result["predicted_events"], 0)
        self.assertEqual(result["alarm_precision"], 0.0)

    def test_close_outage_flaps_count_as_one_incident(self):
        rows = [row(i, int(i in (12, 13, 17, 18))) for i in range(60)]
        probabilities = [0.0] * len(rows)
        result = episode_metrics(rows, probabilities, 0.8)
        self.assertEqual(result["outage_events"], 1)
        self.assertEqual(result["predicted_events"], 0)


if __name__ == "__main__":
    unittest.main()
