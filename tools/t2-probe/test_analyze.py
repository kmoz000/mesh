import json
import tempfile
import unittest
from pathlib import Path

from analyze import analyze_probe, analyze_restarts


class RestartAlignmentTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.probe = Path(self.temp.name) / "probe.json"
        self.log = Path(self.temp.name) / "restarts.txt"
        self.probe.write_text(json.dumps({
            "boot_id": "same-boot",
            "uptime_anchor_error_ms": 10,
            "samples": [
                {"sent_uptime_ms": 100.0, "reply_uptime_ms": 102.0},
                {"sent_uptime_ms": 200.0, "reply_uptime_ms": 202.0},
                {"sent_uptime_ms": 300.0},
                {"sent_uptime_ms": 400.0, "reply_uptime_ms": 402.0},
                {"sent_uptime_ms": 500.0, "reply_uptime_ms": 502.0},
                {"sent_uptime_ms": 600.0, "reply_uptime_ms": 602.0},
            ],
        }))
        self.log.write_text("\n".join((
            "trials=2", "router_boot_id=same-boot",
            "trial=1 restart_at=wrong-wall-time restart_uptime_ms=150 old_pid=1",
            "PASS trial=1 ready_at=wrong-wall-time ready_uptime_ms=350 new_pid=2",
            "trial=2 restart_at=wrong-wall-time restart_uptime_ms=450 old_pid=2",
            "PASS trial=2 ready_at=wrong-wall-time ready_uptime_ms=550 new_pid=3",
            "finished_at=wrong-wall-time", "",
        )))

    def test_uses_uptime_despite_bad_wall_clock(self):
        result = analyze_restarts(self.probe, self.log)
        self.assertEqual([t["lost_during_restart"] for t in result["trials"]], [1, 0])
        self.assertEqual(result["total_probe_lost"], 1)

    def test_rejects_different_boot(self):
        self.log.write_text(self.log.read_text().replace("same-boot", "different-boot"))
        with self.assertRaisesRegex(ValueError, "different boots"):
            analyze_restarts(self.probe, self.log)

    def test_rejects_uncovered_trial(self):
        self.log.write_text(self.log.read_text().replace("restart_uptime_ms=150", "restart_uptime_ms=50"))
        with self.assertRaisesRegex(ValueError, "not covered"):
            analyze_restarts(self.probe, self.log)

    def test_rejects_scheduler_miss(self):
        data = json.loads(self.probe.read_text())
        data["timing_valid"] = False
        self.probe.write_text(json.dumps(data))
        with self.assertRaisesRegex(ValueError, "scheduler missed"):
            analyze_restarts(self.probe, self.log)
        with self.assertRaisesRegex(ValueError, "scheduler missed"):
            analyze_probe(self.probe, {})


if __name__ == "__main__":
    unittest.main()
