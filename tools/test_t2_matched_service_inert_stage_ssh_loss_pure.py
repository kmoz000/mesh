#!/usr/bin/env python3
"""Local fault injection for SSH caller launch identity failure; no network."""
import importlib.util
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch

SOURCE = Path(__file__).with_name("test_t2_matched_service_inert_stage_ssh_loss_host.py")
spec = importlib.util.spec_from_file_location("ssh_loss_host", SOURCE)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class CallerIdentityFailureTest(unittest.TestCase):
    def test_qemu_admission_command_has_no_nul_and_shell_parses(self):
        command = module.qemu_admission_command()
        self.assertNotIn("\x00", command)
        self.assertIn("tr '\\000' '\\n'", command)
        parsed = subprocess.run(["sh", "-n"], input=command, text=True,
                                capture_output=True, check=False)
        self.assertEqual(parsed.returncode, 0, parsed.stderr)

    def test_nul_rejected_before_popen(self):
        with patch.object(module.subprocess, "Popen") as launched:
            with self.assertRaisesRegex(RuntimeError, "ssh_command_contains_nul"):
                module.checked_start(["ssh", "bad\x00command"],
                                     stdin=subprocess.DEVNULL,
                                     stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE)
            launched.assert_not_called()

    def test_unreadable_proc_after_popen_kills_and_reaps_exact_child(self):
        created = []
        real_popen = subprocess.Popen

        def record(*args, **kwargs):
            child = real_popen(*args, **kwargs)
            created.append(child)
            return child

        with patch.object(module.subprocess, "Popen", side_effect=record), \
             patch.object(module, "proc_pair", side_effect=OSError("injected_proc_read")):
            with self.assertRaisesRegex(OSError, "injected_proc_read"):
                module.checked_start(["/bin/sleep", "60"],
                                     stdin=subprocess.DEVNULL,
                                     stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE)
        self.assertEqual(len(created), 1)
        self.assertIsNotNone(created[0].poll())
        self.assertTrue(created[0].stdout.closed)
        self.assertTrue(created[0].stderr.closed)


if __name__ == "__main__":
    unittest.main()
