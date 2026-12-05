"""Pure schedule and no-replay tests; no device or network access."""
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


TOOLS = Path(__file__).resolve().parent
MODULE = TOOLS / "t2-matched-service-pilot-ramp-v1.py"
HOST = TOOLS / "t2-matched-service-pilot-host-v1.py"
spec = importlib.util.spec_from_file_location("matched_ramp", MODULE)
ramp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ramp)


class RampTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / "unique-ramp"
        self.now = 100.0
        self.calls = []
        self.probes = 0

    def clock(self):
        return self.now

    def sleep(self, seconds):
        self.now += seconds

    def probe(self):
        self.probes += 1
        return {"healthy": True, "hosts": {"root": True, "39": True, "wired51": True}}

    def runner(self, arm, rate, path, *, bad=False):
        self.calls.append((arm, rate, path))
        path.mkdir(mode=0o700)
        trial = f"{len(self.calls):032x}"
        interval = 9_600_000 // rate
        epochs = 10_000_000_000 // interval
        received = int(epochs * 0.94) if bad else epochs
        (path / "events.jsonl").write_text(json.dumps({
            "kind": "manifest", "trial": trial, "arm": arm, "rate": rate}) + "\n")
        (path / "result.json").write_text(json.dumps({
            "exit": 0, "outcome": "pilot_arm_feasibility_complete_no_comparison_claim",
            "errors": []}))
        (path / "arm-result.json").write_text(json.dumps({
            "udp": {"sent": epochs, "skipped": 0, "received": received,
                    "comparison_delivery_eligible": not bad},
            "rtt": {"p95_ns": {"idle": 100, "load": 130 if arm == "A" else 110,
                               "post": 100}}}))
        self.now += 1
        return 0

    def test_eighteen_unique_arms_and_washout(self):
        controller = ramp.Ramp(self.root, self.runner, self.probe,
                               clock=self.clock, sleep=self.sleep)
        self.assertEqual(controller.run(), 0)
        self.assertEqual([(arm, rate) for arm, rate, _ in self.calls],
                         [(arm, rate) for rate in ramp.RATES for arm in ramp.ARMS])
        self.assertEqual(len({path for _, _, path in self.calls}), 18)
        self.assertEqual(self.probes, 17 * 5)
        ledger = [json.loads(line) for line in (self.root / "ledger.jsonl").read_text().splitlines()]
        previous = "0" * 64
        for row in ledger:
            self.assertEqual(row["prev"], previous)
            previous = ramp.sha(json.dumps(row, sort_keys=True,
                                           separators=(",", ":")).encode())
        self.assertEqual(sum(row["kind"] == "arm_intent" for row in ledger), 18)
        self.assertEqual(sum(row["kind"] == "arm_complete" for row in ledger), 18)
        self.assertEqual(ledger[-1]["selected_rate_mbps"], 192)
        self.assertEqual(sum(row["kind"] == "washout_complete" for row in ledger), 17)
        self.assertTrue(all(row["elapsed_s"] >= 20 for row in ledger
                            if row["kind"] == "washout_complete"))

    def test_receiver_loss_aborts_without_later_arm(self):
        def fail_on_second(arm, rate, path):
            return self.runner(arm, rate, path, bad=len(self.calls) == 1)
        controller = ramp.Ramp(self.root, fail_on_second, self.probe,
                               clock=self.clock, sleep=self.sleep)
        self.assertEqual(controller.run(), 2)
        self.assertEqual([(arm, rate) for arm, rate, _ in self.calls],
                         [("A", 5), ("B", 5)])
        self.assertIn("receiver_loss_over_5_percent",
                      (self.root / "ledger.jsonl").read_text())

    def test_health_abort_and_namespace_no_replay(self):
        def bad_probe():
            return {"healthy": False, "hosts": {"root": False, "39": True,
                                                  "wired51": True}}
        controller = ramp.Ramp(self.root, self.runner, bad_probe,
                               clock=self.clock, sleep=self.sleep)
        self.assertEqual(controller.run(), 2)
        self.assertEqual(len(self.calls), 1)
        with self.assertRaises(ramp.RampError):
            ramp.Ramp(self.root, self.runner, self.probe,
                      clock=self.clock, sleep=self.sleep)

    def test_reused_child_trial_aborts(self):
        def duplicate_trial(arm, rate, path):
            rc = self.runner(arm, rate, path)
            if len(self.calls) == 2:
                receipt = path / "events.jsonl"
                row = json.loads(receipt.read_text())
                row["trial"] = f"{1:032x}"
                receipt.write_text(json.dumps(row) + "\n")
            return rc
        controller = ramp.Ramp(self.root, duplicate_trial, self.probe,
                               clock=self.clock, sleep=self.sleep)
        self.assertEqual(controller.run(), 2)
        self.assertEqual(len(self.calls), 2)
        self.assertIn("manifest_or_namespace_replay",
                      (self.root / "ledger.jsonl").read_text())

    def test_both_cli_entrypoints_are_inert(self):
        self.assertFalse(ramp.LIVE_ADMISSION)
        self.assertEqual(ramp.sha(HOST.read_bytes()), ramp.HOST_SHA)
        self.assertEqual(subprocess.run([sys.executable, str(MODULE)],
                                        capture_output=True, check=False).returncode, 2)
        args = [sys.executable, str(HOST), "--arm", "A", "--rate-mbps", "5",
                "--out", str(self.root), "--key", "/does-not-exist",
                "--known-hosts", "/does-not-exist", "--known-hosts-sha", "0" * 64,
                "--known-hosts39", "/does-not-exist", "--ssh-harness", "/does-not-exist",
                "--rtt-analyzer", "/does-not-exist", "--udp-binary", "/does-not-exist",
                "--rtt-binary", "/does-not-exist", "--guard", "/does-not-exist",
                "--root-init", "/does-not-exist", "--relay-init", "/does-not-exist"]
        result = subprocess.run(args, capture_output=True, text=True, check=False)
        self.assertEqual(result.returncode, 2)
        self.assertIn("live admission is disabled", result.stderr)
        self.assertFalse(self.root.exists())


if __name__ == "__main__":
    unittest.main()
