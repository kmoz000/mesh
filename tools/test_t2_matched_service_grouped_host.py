#!/usr/bin/env python3
"""Pure source-only grouped host fault tests; no SSH or T2 access."""
from __future__ import annotations

import importlib.util
from pathlib import Path
import threading
import time
import unittest


SOURCE = Path(__file__).with_name("t2-matched-service-pilot-host-v1.py")
spec = importlib.util.spec_from_file_location("grouped_host", SOURCE)
assert spec and spec.loader
host = importlib.util.module_from_spec(spec)
spec.loader.exec_module(host)


class Monitor:
    bad = False

    def ready(self) -> bool:
        return not self.bad


class GroupedHostTests(unittest.TestCase):
    def test_relay_overlap_exact_edge_and_one_ns_late(self):
        relay = 1_000_000_000
        prepare = relay + 12_000_000_000
        self.assertEqual(host.grouped_relay_overlap_margin_ns(relay, prepare), 0)
        self.assertEqual(host.grouped_relay_overlap_margin_ns(relay, prepare + 1), -1)
        self.assertEqual(host.GROUPED_AUTO_TARGET_LEAD_NS, 15_000_000_000)

    def trial(self, *, commit_loss: bool = False, health_loss: bool = False):
        run = host.Run.__new__(host.Run)
        run.trial = "1" * 32
        run.boots = {"root": "root-boot", "relay": "relay-boot"}
        run.armed = {"root", "relay"}
        run.arm_request_host_ns = {
            "root": time.monotonic_ns(), "relay": time.monotonic_ns()}
        run.monitors = [Monitor()]
        run.grouped_abort_lock = threading.Lock()
        run.grouped_abort_sent = False
        run.grouped_abort_error = ""
        run.grouped_started = False
        run.cleanup_deadline = None
        run.target_root_mono_ns = None
        run.stage = lambda role: f"/vm/{role}"
        events: list[tuple[str, object]] = []
        calls: list[tuple[str, str, int | None]] = []
        stopped = threading.Event()
        run.event = lambda label, **fields: events.append((label, fields))

        def guard_call(role: str, action: str, *args, cleanup: bool = False):
            calls.append((role, action, None))
            if action == "prepare":
                return f"prepared {run.boots['root']} {run.trial} 999999999"
            if action == "stop":
                stopped.set()
                return "matched_service=stopped"
            raise AssertionError(action)

        def call(role: str, name: str, command: str, *, timeout: int):
            calls.append((role, name, timeout))
            if name == "grouped-commit":
                if health_loss:
                    run.monitors[0].bad = True
                    self.assertTrue(stopped.wait(3), "health abort must stop during commit")
                    return f"committed {run.boots['root']} {run.trial} 123"
                if commit_loss:
                    raise TimeoutError("simulated_lost_commit_reply")
                return f"committed {run.boots['root']} {run.trial} 123"
            if name == "transact":
                if commit_loss or health_loss:
                    self.assertTrue(stopped.wait(3), "stop must release transaction")
                    raise host.TrialError("simulated_aborted_transaction")
                return (f"transact_disarmed {run.boots[role]} {run.trial} "
                        f"{role} 11 22 {'123' if role == 'root' else '-'}")
            raise AssertionError(name)

        run.guard_call = guard_call
        run.call = call
        return run, calls, events

    def test_commit_response_has_distinct_bound(self):
        self.assertEqual(host.GROUPED_APPROVAL_LEASE_SECONDS, 6)
        self.assertGreater(host.GROUPED_COMMIT_RESPONSE_SECONDS,
                           host.GROUPED_APPROVAL_LEASE_SECONDS)
        run, calls, _ = self.trial()
        self.assertEqual(set(run.grouped_transact_pair()), {"root", "relay"})
        self.assertEqual([c for c in calls if c[1] == "grouped-commit"],
                         [("root", "grouped-commit", 25)])

    def test_unknown_commit_reply_stops_both_without_replay(self):
        run, calls, events = self.trial(commit_loss=True)
        with self.assertRaisesRegex(TimeoutError, "lost_commit_reply"):
            run.grouped_transact_pair()
        self.assertEqual(len([c for c in calls if c[1] == "grouped-commit"]), 1)
        self.assertEqual({c[0] for c in calls if c[1] == "stop"},
                         {"root", "relay"})
        self.assertTrue(run.grouped_abort_sent)
        self.assertIn("grouped_known_abort", [label for label, _ in events])

    def test_health_loss_during_commit_stops_before_completion(self):
        run, calls, _ = self.trial(health_loss=True)
        with self.assertRaises(host.TrialError):
            run.grouped_transact_pair()
        self.assertTrue(run.grouped_abort_sent)
        self.assertEqual({c[0] for c in calls if c[1] == "stop"},
                         {"root", "relay"})


if __name__ == "__main__":
    unittest.main()
