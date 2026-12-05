#!/usr/bin/env python3
"""Lightweight source-only gates; no SSH, device access, or binary build."""

import importlib.util
import os
import signal
import tempfile
import threading
import time
import unittest
from pathlib import Path
from unittest import mock


SOURCE = Path(__file__).with_name("t2-dualflow-host.py")
spec = importlib.util.spec_from_file_location("dualflow_host", SOURCE)
host = importlib.util.module_from_spec(spec)
spec.loader.exec_module(host)


class PayloadGate(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.trial = host.Trial.__new__(host.Trial)
        self.trial.out = Path(self.temp.name)
        self.trial.fresh = {"root": {"br": "10"},
                            "relay": {"five": "11", "six": "12"}}
        self.trial.load_target = 1_000_000_000
        self.events = []
        self.trial.event = lambda *args: self.events.append(args)

    def write_flow(self, node, band, packets=4000, first_offset=100_000_000,
                   duration=9_000_000_000):
        role = "tx" if node == "root" else "rx"
        ifindex = 10 if node == "root" else (11 if band == "5" else 12)
        target = self.trial.load_target if node == "root" else 0
        first = self.trial.load_target + first_offset
        summary = (
            f"dualflow_summary role={role} flow={band} ifindex={ifindex} "
            f"target_mono_ns={target} scanned={packets} packets={packets} "
            f"bytes={packets * 1200} duplicates=0 rejected=0 "
            f"first_mono_ns={first} last_mono_ns={first + duration} "
            "cpu_user_us=50000 cpu_sys_us=10000 exit=0\n"
        )
        (self.trial.out / f"{node}-flow.{band}.err.stdout").write_text(summary)
        (self.trial.out / f"{node}-flow.{band}.csv.stdout").write_text(
            "# ready=1\n" + (f"{role},{band},0,0,1200\n" * packets))

    def seed(self):
        for node in ("root", "relay"):
            for band in ("5", "6"):
                self.write_flow(node, band)

    def test_complete_two_flow_result(self):
        self.seed()
        self.trial.validate_payload()
        self.assertEqual(self.events[0][0], "payload.validated")

    def test_start_skew_above_500ms_is_inconclusive(self):
        self.seed()
        self.write_flow("root", "5", first_offset=500_000_001)
        with self.assertRaisesRegex(RuntimeError, "start_skew"):
            self.trial.validate_payload()

    def test_missing_packet_threshold_is_inconclusive(self):
        self.seed()
        self.write_flow("relay", "6", packets=3999)
        with self.assertRaisesRegex(RuntimeError, "payload_threshold"):
            self.trial.validate_payload()

    def test_separate_relay_receive_intervals_are_inconclusive(self):
        self.seed()
        self.write_flow("relay", "6", first_offset=2_100_000_000)
        with self.assertRaisesRegex(RuntimeError, "relay_simultaneous_overlap_under_8s"):
            self.trial.validate_payload()

    def test_separate_root_send_intervals_are_inconclusive(self):
        self.seed()
        self.write_flow("root", "5", duration=8_100_000_000)
        self.write_flow("root", "6", first_offset=500_000_000,
                        duration=8_100_000_000)
        with self.assertRaisesRegex(RuntimeError, "root_simultaneous_overlap_under_8s"):
            self.trial.validate_payload()


class HostFaults(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.trial = host.Trial.__new__(host.Trial)
        self.trial.out = Path(self.temp.name)
        self.trial.key = Path("/no-device-key")
        self.trial.known_hosts = Path("/no-device-known-hosts")
        self.trial.event = lambda *_: None
        self.processes = []
        self.drained = []

        class FakeRB:
            def ssh_command(_, key, known_hosts, target, command):
                return ["/bin/sh", "-c", "sleep 20"]

            def terminate_group(_, process):
                self.drained.append(process.pid)
                os.killpg(process.pid, signal.SIGKILL)
                process.wait(timeout=2)

        self.trial.rb = FakeRB()

    def make_process(self, *args, **kwargs):
        process = self.real_popen(*args, **kwargs)
        self.processes.append(process)
        return process

    def assert_drained(self):
        self.assertEqual(len(self.processes), 1)
        self.assertEqual(self.drained, [self.processes[0].pid])
        self.assertIsNotNone(self.processes[0].poll())

    def test_selector_oserror_drains_entire_ssh_group(self):
        self.real_popen = host.subprocess.Popen
        with mock.patch.object(host.subprocess, "Popen", side_effect=self.make_process), \
             mock.patch.object(host.selectors, "DefaultSelector",
                               side_effect=OSError("injected selector read error")):
            with self.assertRaisesRegex(RuntimeError, "ssh_bounded_failure"):
                self.trial.remote("relay", "injected-oserror", "true", timeout=1)
        self.assert_drained()

    def test_timeout_drains_entire_ssh_group(self):
        self.real_popen = host.subprocess.Popen
        with mock.patch.object(host.subprocess, "Popen", side_effect=self.make_process):
            with self.assertRaisesRegex(RuntimeError, "ssh_bounded_failure"):
                self.trial.remote("relay", "injected-timeout", "true", timeout=0.2)
        self.assert_drained()

    def test_monitor_bad_during_cleanup_prevents_complete(self):
        trial = self.trial
        trial.events = []
        trial.events_lock = threading.Lock()
        trial.armed = {"root": False, "relay": False}
        trial.cleanup_ok = False
        trial.monitor_stop = threading.Event()
        trial.monitor_bad = threading.Event()
        trial.monitor_last = 0.0
        trial.monitor_thread = None
        trial.fresh = {"root": {"boot": "b", "br": "1"},
                       "relay": {"boot": "b", "five": "2", "six": "3"}}
        trial.nonce = "a" * 32
        trial.baseline = lambda: None
        trial.health = lambda phase: None
        trial.wired = lambda phase: None
        trial.readback = lambda phase: None
        trial.stage = lambda pins: None
        trial.guard = lambda *args: None if args[1] == "preflight" else (
            (_ for _ in ()).throw(RuntimeError("injected_arm_failure")))
        trial.monitor = lambda: (setattr(trial, "monitor_last", time.monotonic()),
                                 trial.monitor_stop.wait(3))
        def cleanup():
            trial.monitor_bad.set()
            trial.armed = {"root": False, "relay": False}
            trial.cleanup_ok = True
        trial.cleanup = cleanup
        result = trial.run(True, {})
        self.assertEqual(result, 1)
        self.assertIn("inconclusive", (trial.out / "RESULT.txt").read_text())

    def test_window_readback_deadline_has_no_background_worker(self):
        calls = []
        self.trial.readback = lambda phase, targets, label=None, timeout=0: (
            calls.append(targets[0]), time.sleep(0.1))
        with self.assertRaisesRegex(RuntimeError, "window_readback_deadline"):
            self.trial.window_readback("during", limit=2.05)
        self.assertEqual(calls, ["root"])


class MockTransaction(unittest.TestCase):
    """Run the full main transaction shape without an SSH command or device."""

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        t = host.Trial.__new__(host.Trial)
        self.trial = t
        t.out = Path(self.temp.name)
        t.events = []
        t.events_lock = threading.Lock()
        t.armed = {"root": False, "relay": False}
        t.cleanup_ok = False
        t.monitor_stop = threading.Event()
        t.monitor_bad = threading.Event()
        t.monitor_last = 0.0
        t.monitor_thread = None
        t.fresh = {"root": {"boot": "root-boot", "br": "10"},
                   "relay": {"boot": "relay-boot", "five": "11", "six": "12"}}
        t.nonce = "a" * 32
        self.actions = []
        self.stage_calls = []
        self.fail_at = None
        t.baseline = lambda: None
        t.health = lambda phase: None
        t.wired = lambda phase: None
        t.readback = lambda phase: None
        t.window_readback = lambda *args, **kwargs: None
        t.wait_until = lambda *args: None
        t.owner = lambda *args, **kwargs: None
        t.remaining = lambda *args: None
        t.remote = lambda *args, **kwargs: "1000000000\n"
        t.monitor = lambda: (setattr(t, "monitor_last", time.monotonic()),
                             t.monitor_stop.wait(3))
        t.stage = self.stage
        t.guard = self.guard
        t.collect = self.collect

    def stage(self, pins):
        self.stage_calls.append(pins)
        if self.fail_at == "stage":
            raise RuntimeError("injected_stage_failure")

    def guard(self, target, action, args="", timeout=18):
        self.actions.append((target, action))
        if self.fail_at == (target, action):
            raise RuntimeError("injected_guard_failure")

    def collect(self, target, band, kind):
        role = "tx" if target == "root" else "rx"
        first = self.trial.load_target + 100_000_000
        filename = self.trial.out / f"{target}-flow.{band}.{kind}.stdout"
        if kind == "csv":
            filename.write_text("# ready=1\n" +
                                (f"{role},{band},0,0,1200\n" * 4000))
        else:
            ifindex = 10 if target == "root" else (11 if band == "5" else 12)
            target_ns = self.trial.load_target if target == "root" else 0
            filename.write_text(
                f"dualflow_summary role={role} flow={band} ifindex={ifindex} "
                f"target_mono_ns={target_ns} scanned=4000 packets=4000 "
                f"bytes=4800000 duplicates=0 rejected=0 first_mono_ns={first} "
                f"last_mono_ns={first + 9_000_000_000} cpu_user_us=50000 "
                "cpu_sys_us=10000 exit=0\n")

    def test_full_happy_path_and_reverse_cleanup(self):
        self.assertEqual(self.trial.run(True, {"approved": True}), 0)
        self.assertEqual(self.stage_calls, [{"approved": True}])
        self.assertEqual(self.actions[-6:], [
            ("relay", "stop"), ("relay", "verify"), ("relay", "disarm"),
            ("root", "stop"), ("root", "verify"), ("root", "disarm")])
        self.assertIn(("root", "launch"), self.actions)
        self.assertEqual((self.trial.out / "RESULT.txt").read_text().splitlines()[0],
                         "complete")

    def test_stage_failure_never_arms(self):
        self.fail_at = "stage"
        self.assertEqual(self.trial.run(True, {}), 1)
        self.assertFalse(any(action == "arm" for _, action in self.actions))
        self.assertEqual(self.actions, [])

    def test_relay_arm_uncertain_still_cleans_both(self):
        self.fail_at = ("relay", "arm")
        self.assertEqual(self.trial.run(True, {}), 1)
        self.assertIn(("relay", "stop"), self.actions)
        self.assertIn(("root", "disarm"), self.actions)

    def test_cleanup_failure_is_inconclusive(self):
        self.fail_at = ("relay", "stop")
        with mock.patch.object(host.time, "sleep", lambda _: None):
            self.assertEqual(self.trial.run(True, {}), 1)
        self.assertEqual(self.actions.count(("relay", "stop")), 3)
        self.assertIn("exact_guard_cleanup_unverified",
                      (self.trial.out / "RESULT.txt").read_text())


if __name__ == "__main__":
    unittest.main()
