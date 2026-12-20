import unittest
import tempfile
from pathlib import Path

from simulate import CAUSES, FEATURES, FORMULAS, HORIZON_TICKS, make_episode, open_output


class GameTest(unittest.TestCase):
    def test_reproducible_episode_and_causal_labels(self):
        self.assertEqual(len(FEATURES), len(FORMULAS))
        first = list(make_episode(20261129, 42, 96))
        self.assertEqual(first, list(make_episode(20261129, 42, 96)))
        self.assertEqual(len(first), 96)
        self.assertTrue(all(len(row["features"]) == len(FEATURES) for row in first))
        self.assertTrue(all(-1 <= value <= 1 for row in first for value in row["features"]))
        for i, row in enumerate(first):
            self.assertEqual(row["imminent"], int(not row["outage"] and any(
                future["outage"] for future in first[i + 1:i + 1 + HORIZON_TICKS])))

    def test_all_causes_in_each_split(self):
        seen = {part: set() for part in ("train", "dev", "test")}
        for episode in range(60):
            row = next(make_episode(5, episode, 64))
            seen[row["split"]].add(row["scenario"])
        for scenarios in seen.values():
            self.assertEqual(scenarios, set(CAUSES))

    def test_missing_duration_is_explicit(self):
        rows = list(make_episode(5, 7, 64))
        self.assertTrue(all(not row["duration_available"] for row in rows))
        self.assertTrue(all(row["features"][14:18] == [0.5, 0.5, 0.0, 0.0] for row in rows))

    def test_compressed_output_has_reproducible_header(self):
        with tempfile.TemporaryDirectory() as directory:
            first = Path(directory) / "first.jsonl.gz"
            second = Path(directory) / "second.jsonl.gz"
            for path in (first, second):
                with open_output(path) as out:
                    out.write('{"episode":1}\n')
            self.assertEqual(first.read_bytes(), second.read_bytes())


if __name__ == "__main__":
    unittest.main()
