import importlib.util
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest


spec = importlib.util.spec_from_file_location("split_trace", Path(__file__).with_name("split_trace.py"))
split_trace = importlib.util.module_from_spec(spec)
spec.loader.exec_module(split_trace)


def trace():
    rows = []
    for i in range(1, 21):
        row = {"sample_index": i, "kernel_boot_id": "boot", "interface": "csta5",
               "ifindex": 227, "uptime_ms": i * 2000, "uptime_error_ms": 0.2}
        if i in (9, 10):
            row.update(kind="missing_peer", reason="peer_rssi_unavailable")
        else:
            sequence = i if i < 9 else i - 10
            row["rf"] = {"type": "predict_v2_shadow", "peer": "02:00:00:00:00:01",
                         "trace_sequence": sequence, "score_available": sequence >= 8}
        rows.append(row)
    return rows


def encoded(rows):
    return b"".join(json.dumps(row).encode() + b"\n" for row in rows)


class SplitTraceTest(unittest.TestCase):
    def test_leading_missing_peer_is_preserved(self):
        rows = trace()
        rows[0].pop("rf")
        rows[0].update(kind="missing_peer", reason="peer_rssi_unavailable")
        for row in rows[1:8]:
            row["rf"]["trace_sequence"] -= 1
            row["rf"]["score_available"] = False
        result = split_trace.split(encoded(rows))
        self.assertEqual(len(result["gaps"]), 3)
        self.assertEqual(result["sessions"][0][0]["rf"]["trace_sequence"], 1)

    def test_ap_mode_transition_is_a_censored_gap(self):
        rows = trace()
        rows[8]["reason"] = "interface_mode_unavailable"
        self.assertEqual(split_trace.split(encoded(rows))["gaps"][0]["reason"],
                         "interface_mode_unavailable")

    def test_preserves_gaps_and_cold_rewarm(self):
        with TemporaryDirectory() as directory:
            output = Path(directory) / "split"
            result = split_trace.write_split(encoded(trace()), output)
            self.assertEqual([item["rows"] for item in result["sessions"]], [8, 10])
            self.assertEqual([item["sample_index"] for item in result["gaps"]], [9, 10])
            second = [json.loads(line) for line in (output / "rf-002.jsonl").read_text().splitlines()]
            self.assertEqual(second[0]["rf"]["trace_sequence"], 1)
            self.assertFalse(second[0]["rf"]["score_available"])
            self.assertTrue(second[7]["rf"]["score_available"])

    def test_refuses_false_continuity(self):
        mutations = [
            lambda rows: rows[9].update(sample_index=11),
            lambda rows: rows[9].update(peer="02:00:00:00:00:ff"),
            lambda rows: rows[9].update(rf={"score_available": True}),
            lambda rows: rows[10]["rf"].update(trace_sequence=9),
            lambda rows: rows[10]["rf"].update(score_available=True),
            lambda rows: rows[10].update(uptime_ms=rows[9]["uptime_ms"] + 5000),
            lambda rows: rows[10].update(kernel_boot_id="other"),
        ]
        for mutate in mutations:
            with self.subTest(mutate=mutate):
                rows = trace()
                mutate(rows)
                with self.assertRaises(ValueError):
                    split_trace.split(encoded(rows))


if __name__ == "__main__":
    unittest.main()
