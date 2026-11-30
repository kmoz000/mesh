#!/usr/bin/env python3
"""Local dry-run and execution-gate tests for the QSDK dummy procd trial."""
import json
import importlib.util
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import time
import unittest
from unittest.mock import patch


TOOL = Path(__file__).with_name("t2-procd-dummy-trial.py")
spec = importlib.util.spec_from_file_location("dummy_trial", TOOL)
dummy_trial = importlib.util.module_from_spec(spec)
spec.loader.exec_module(dummy_trial)


class HostTrialTest(unittest.TestCase):
    def test_service_actions_reach_guard(self):
        name = "cameshd-procd-trial-0123456789abcdef"
        with patch.object(dummy_trial, "ssh", return_value="ok") as remote:
            self.assertEqual(dummy_trial.service_set("relay", name, 20), "ok")
            self.assertEqual(dummy_trial.service_delete("relay", name), "ok")
        self.assertIn("service-set 0123456789abcdef 20", remote.call_args_list[0].args[1])
        self.assertIn("service-delete 0123456789abcdef", remote.call_args_list[1].args[1])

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
        self.assertEqual(plan["staging_timer_seconds"], 180)

    def test_execute_requires_exact_ci_helper_before_ssh(self):
        p = subprocess.run([sys.executable, str(TOOL), "--execute"],
                           text=True, capture_output=True)
        self.assertNotEqual(p.returncode, 0)
        self.assertIn("--execute requires --helper", p.stderr)
        self.assertNotIn("ssh:", p.stderr)

    def test_lost_host_at_each_staging_step_leaves_no_files(self):
        for staged in ((), ("guard.sh",), ("guard.sh", "guard-exec")):
            with self.subTest(staged=staged):
                remote = Path("/tmp") / f"cameshd-procd-dummy-{secrets.token_hex(8)}"
                process = subprocess.Popen(["sh", "-c", dummy_trial.stage_init_command(str(remote), 1) + "; sleep 10"],
                                           stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                                           stderr=subprocess.DEVNULL)
                try:
                    for _ in range(50):
                        if remote.is_dir():
                            break
                        time.sleep(.01)
                    self.assertTrue(remote.is_dir())
                    for name in staged:
                        (remote / name).write_text("partial")
                    process.kill()
                    process.wait(timeout=2)
                    for _ in range(60):
                        if not remote.exists():
                            break
                        time.sleep(.05)
                    self.assertFalse(remote.exists(), "staging timer did not clean after host loss")
                finally:
                    process.kill() if process.poll() is None else None
                    shutil.rmtree(remote, ignore_errors=True)


if __name__ == "__main__":
    unittest.main()
