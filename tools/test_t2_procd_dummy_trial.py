#!/usr/bin/env python3
"""Local dry-run and execution-gate tests for the QSDK dummy procd trial."""
import json
from pathlib import Path
import subprocess
import sys
import unittest


TOOL = Path(__file__).with_name("t2-procd-dummy-trial.py")


class HostTrialTest(unittest.TestCase):
    def test_dry_run_has_unique_service_and_cleanup_plan(self):
        p = subprocess.run([sys.executable, str(TOOL), "--role", "relay"],
                           text=True, capture_output=True)
        self.assertEqual(p.returncode, 0, p.stderr)
        result = json.loads(p.stdout)
        self.assertEqual(result["mode"], "dry_run")
        plan = result["plan"]
        self.assertEqual(plan["host"], "10.255.255.39")
        self.assertEqual(plan["timer_seconds"], 60)
        self.assertEqual(plan["service_prefix"], "cameshd-procd-trial-")
        self.assertEqual(plan["production_services_mutated"], [])
        self.assertEqual(len(plan["guard_sha256"]), 64)
        self.assertEqual(len(plan["boot_hook_sha256"]), 64)

    def test_execute_hard_stops_before_ssh(self):
        p = subprocess.run([sys.executable, str(TOOL), "--execute"],
                           text=True, capture_output=True)
        self.assertNotEqual(p.returncode, 0)
        self.assertIn("unqualified_dummy_trial", p.stderr)
        self.assertNotIn("ssh:", p.stderr)


if __name__ == "__main__":
    unittest.main()
