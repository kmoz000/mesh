#!/usr/bin/env python3
import importlib.util
import json
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).parent
spec = importlib.util.spec_from_file_location("roam_analyze", ROOT / "analyze.py")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


def fixture():
    probe = {"boot_id": "boot-A", "timing_valid": True, "scheduler_misses": 0,
             "interval_ms": 100, "source": "192.0.2.10", "target": "192.0.2.1",
             "interface": "wlan0", "samples": []}
    for n, at in enumerate(range(0, 10001, 100), 1):
        sample = {"sequence": n, "sent_uptime_ms": at}
        if at not in (5100, 5200):
            sample.update(reply_uptime_ms=at + 20, rtt_ms=20)
        probe["samples"].append(sample)
    header = {"kind": "header", "schema": 1, "source": "live_iw_poll", "clock": "CLOCK_BOOTTIME",
              "boot_id": "boot-A", "interface": "wlan0", "interval_ms": 100}
    watch = []
    for n, at in enumerate(range(4000, 8001, 100), 1):
        bssid = "02:00:00:00:00:01" if at <= 5000 else None if at == 5100 else "02:00:00:00:00:02"
        watch.append({"kind": "link", "sequence": n, "uptime_ms": at,
                      "scheduler_late_ms": 0, "poll_duration_ms": 5, "bssid": bssid})
    return probe, header, watch


class RoamAnalysisTests(unittest.TestCase):
    def test_rejects_probe_on_another_interface(self):
        probe, header, watch = fixture()
        probe["interface"] = "tun0"
        with self.assertRaisesRegex(ValueError, "not bound"):
            module.analyze(probe, header, watch)

    def test_measures_loss_and_tail_latency_without_claiming_field_qualification(self):
        probe, header, watch = fixture()
        result = module.analyze(probe, header, watch)
        self.assertEqual(result["trial_count"], 1)
        self.assertFalse(result["meets_min_trial_count"])
        self.assertEqual(result["trials_with_observed_probe_loss"], 1)
        trial = result["trials"][0]
        self.assertEqual((trial["old_bssid"], trial["new_bssid"]),
                         ("02:00:00:00:00:01", "02:00:00:00:00:02"))
        self.assertEqual(trial["longest_missing_samples"], 2)
        self.assertEqual(trial["longest_missing_ms_estimate"], 200)
        self.assertEqual(trial["recovery_from_first_missing_ms"], 220)
        self.assertEqual(trial["rtt_p95_ms"], 20)

    def test_rejects_bad_timebases_and_scheduler_gaps(self):
        probe, header, watch = fixture()
        probe["boot_id"] = "boot-B"
        with self.assertRaisesRegex(ValueError, "another client boot"):
            module.analyze(probe, header, watch)
        probe["boot_id"] = "boot-A"
        watch[4]["scheduler_late_ms"] = 100
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "watch.jsonl"
            path.write_text("\n".join(json.dumps(row) for row in [header, *watch]) + "\n")
            with self.assertRaisesRegex(ValueError, "missed its interval"):
                module.read_jsonl(path)

    def test_same_bssid_reconnection_is_not_roam(self):
        probe, header, watch = fixture()
        for s in watch:
            if s["bssid"] == "02:00:00:00:00:02":
                s["bssid"] = "02:00:00:00:00:01"
        self.assertEqual(module.analyze(probe, header, watch)["trial_count"], 0)

    def test_rejects_uncovered_or_unrecovered_trial(self):
        probe, header, watch = fixture()
        probe["samples"] = probe["samples"][:-30]
        with self.assertRaisesRegex(ValueError, "coverage"):
            module.analyze(probe, header, watch)
        probe, header, watch = fixture()
        for s in probe["samples"]:
            if 5100 <= s["sent_uptime_ms"] <= 7300:
                s.pop("reply_uptime_ms", None)
                s.pop("rtt_ms", None)
        with self.assertRaisesRegex(ValueError, "no observed traffic recovery"):
            module.analyze(probe, header, watch)

    def test_unfinished_association_is_reported_as_invalid(self):
        probe, header, watch = fixture()
        for s in watch:
            if s["uptime_ms"] >= 5100:
                s["bssid"] = None
        with self.assertRaisesRegex(ValueError, "did not complete"):
            module.analyze(probe, header, watch)


if __name__ == "__main__":
    unittest.main()
