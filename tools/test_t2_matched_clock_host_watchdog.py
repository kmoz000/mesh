#!/usr/bin/env python3
"""Inert local watchdog lifecycle and hang fixtures; never contacts T2."""

import importlib.util
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock

SOURCE = Path(__file__).with_name("t2-matched-clock-host-watchdog.py")
SPEC = importlib.util.spec_from_file_location("clock_watchdog", SOURCE)
WATCH = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(WATCH)


class WatchdogFixture(unittest.TestCase):
    def test_explicit_900_second_bound_and_901_rejection(self):
        args = ["watchdog", "--host", "/tmp/inert-host", "--receipt-dir", "/tmp/inert.receipt",
                "--wall-seconds", "900", "--", "--run-token", WATCH.RUN_TOKEN]
        with mock.patch.object(sys, "argv", args), \
             mock.patch.object(WATCH, "validate_host"), \
             mock.patch.object(WATCH, "supervise", return_value=0) as supervise:
            self.assertEqual(WATCH.main(), 0)
        self.assertEqual(supervise.call_args.args[2], 900)
        args[args.index("900")] = "901"
        with mock.patch.object(sys, "argv", args), \
             mock.patch.object(WATCH, "supervise") as supervise:
            with self.assertRaisesRegex(WATCH.WatchError, "watchdog_bound_or_path"):
                WATCH.main()
        supervise.assert_not_called()

    def worker(self, directory: Path, body: str) -> list[str]:
        script = directory / "inert-worker.py"
        script.write_text(body)
        return [sys.executable, str(script)]

    def test_owner_is_fsynced_before_release(self):
        with tempfile.TemporaryDirectory() as temporary:
            base = Path(temporary)
            marker = base / "ran"
            command = self.worker(base, f"from pathlib import Path\nimport sys\nPath({str(marker)!r}).write_text('|'.join(sys.argv))\n")
            command.append("exact-argument")
            original = WATCH.private_write
            def checked(directory, name, value):
                if name == "owner.json":
                    self.assertFalse(marker.exists())
                return original(directory, name, value)
            with mock.patch.object(WATCH, "private_write", side_effect=checked):
                self.assertEqual(WATCH.supervise(command, base / "receipt", 3), 0)
            self.assertEqual(marker.read_text(), str(base / "inert-worker.py") + "|exact-argument")
            owner = json.loads((base / "receipt/owner.json").read_text())
            terminal = json.loads((base / "receipt/terminal.json").read_text())
            self.assertGreater(owner["start"][0], 0)
            self.assertEqual(owner["pid"], owner["pgid"])
            self.assertEqual(terminal["local_terminal"], "verified_local_terminal")
            self.assertEqual(terminal["remote_terminal"], "unresolved_requires_device_guardian_receipts")

    def test_owner_sync_failure_never_releases_gate(self):
        with tempfile.TemporaryDirectory() as temporary:
            base = Path(temporary)
            marker = base / "ran"
            command = self.worker(base, f"from pathlib import Path\nPath({str(marker)!r}).write_text('yes')\n")
            original = WATCH.private_write
            def fail_owner(directory, name, value):
                if name == "owner.json":
                    raise OSError("synthetic_fsync_failure")
                return original(directory, name, value)
            with mock.patch.object(WATCH, "private_write", side_effect=fail_owner):
                with self.assertRaises(OSError):
                    WATCH.supervise(command, base / "receipt", 3)
            self.assertFalse(marker.exists())
            terminal = json.loads((base / "receipt/terminal.json").read_text())
            self.assertIn(terminal["local_terminal"],
                          ("verified_local_terminal", "verified_unreleased_gate_terminal"))

    def test_birth_read_failure_never_releases_gate(self):
        with tempfile.TemporaryDirectory() as temporary:
            base = Path(temporary)
            marker = base / "ran"
            command = self.worker(base, f"from pathlib import Path\nPath({str(marker)!r}).write_text('yes')\n")
            with mock.patch.object(WATCH, "kernel_birth", side_effect=WATCH.WatchError("synthetic_proc_failure")):
                with self.assertRaises(WATCH.WatchError):
                    WATCH.supervise(command, base / "receipt", 3)
            self.assertFalse(marker.exists())
            terminal = json.loads((base / "receipt/terminal.json").read_text())
            self.assertEqual(terminal["local_terminal"], "verified_unreleased_gate_terminal")

    def test_active_phase_stalls_are_killed_and_remote_unknown(self):
        # These model a host stuck in subprocess.Popen, fsync or ps readback
        # after release. The watchdog need not understand the host's phase.
        for phase in ("popen", "fsync", "ps"):
            with self.subTest(phase=phase), tempfile.TemporaryDirectory() as temporary:
                base = Path(temporary)
                command = self.worker(base, f"import time\nprint({phase!r}, flush=True)\ntime.sleep(30)\n")
                with self.assertRaises(WATCH.WatchError):
                    WATCH.supervise(command, base / "receipt", 1)
                terminal = json.loads((base / "receipt/terminal.json").read_text())
                self.assertEqual(terminal["local_terminal"], "verified_local_terminal")
                self.assertEqual(terminal["remote_terminal"], "unresolved_requires_device_guardian_receipts")


if __name__ == "__main__":
    unittest.main()
