"""Focused source-only guards for the one-shot dual-radio host runner."""

import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


SOURCE = Path(__file__).with_name("t2-third-dual-radio-host-runner.py")
SPEC = importlib.util.spec_from_file_location("dual_radio_host_runner", SOURCE)
assert SPEC is not None and SPEC.loader is not None
runner = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(runner)


GOOD = """default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500
172.239.44.171 via 192.168.24.1 dev eth5 src 192.168.24.245
2 120 DROP icmp -- wmbhsta0 * 10.98.99.2 10.98.99.1 /* wmesh-third-dual-radio-6g-v1 */
2 120 DROP icmp -- wmbhsta1 * 10.99.99.2 10.99.99.1 /* wmesh-third-dual-radio-5g-v1 */"""


class RunnerTests(unittest.TestCase):
    def test_exact_both_tag_counters_and_wired_route(self):
        self.assertTrue(runner.Trial.loss_sample_ok(GOOD))
        self.assertFalse(runner.Trial.loss_sample_ok(GOOD.replace("2 120 DROP icmp -- wmbhsta1", "1 60 DROP icmp -- wmbhsta1")))
        self.assertFalse(runner.Trial.loss_sample_ok(GOOD.replace("metric 500", "metric 100")))
        self.assertFalse(runner.Trial.loss_sample_ok(GOOD.replace("dev eth5 src", "dev wmbhsta0 src")))
        self.assertFalse(runner.Trial.loss_sample_ok(GOOD + "\n" + GOOD.splitlines()[-1]))

    def test_sample_parser_uses_complete_device_uptime_block(self):
        with tempfile.TemporaryDirectory() as tmp:
            trial = runner.Trial.__new__(runner.Trial)
            trial.evidence = Path(tmp)
            (trial.evidence / "wired51-monitor.log").write_text(
                "SAMPLE_BEGIN 100 1000\n" + GOOD + "\nSAMPLE_END\nWIRED_TICK\n"
                "SAMPLE_BEGIN 101 1001\npartial"
            )
            self.assertEqual(trial.latest_wired_sample(), (100, 1000, GOOD))

    def test_overlay_ssh_only_after_dual_withdrawal_and_counters(self):
        trial = runner.Trial.__new__(runner.Trial)
        trial.monitors_alive = lambda: None
        trial.status = lambda: {
            "running": True, "device_running": True, "hub_reachable": True,
            "hub_last_handshake": 102, "hub_handshake_age_sec": 1,
        }
        trial.event = lambda *a, **kw: None
        trial.injected = False
        trial.outcome = "inconclusive"
        seen = []

        def remote(label, host, script, **kwargs):
            seen.append(label)
            if label == "fault-clock":
                return "epoch=100\nuptime=99\n"
            if label == "overlay-during":
                return runner.BOOT51 + "\nssh_connection=10.255.255.52 123 10.255.255.51 22001\n"
            return "dual_probe=injected\n"

        trial.remote = remote
        samples = iter([(100, 101, GOOD), (101, 102, GOOD)])
        trial.latest_wired_sample = lambda: next(samples)
        trial.observe()
        self.assertLess(seen.index("actor-inject"), seen.index("overlay-during"))
        self.assertEqual(trial.outcome, "route_plus_fresh_overlay_inference")

        seen.clear()
        trial.injected = False
        trial.outcome = "inconclusive"
        bad = GOOD.replace("metric 500", "metric 100")
        trial.latest_wired_sample = lambda: (100, 101, bad)
        with patch.object(runner.time, "sleep", return_value=None):
            with self.assertRaisesRegex(RuntimeError, "dual_withdrawal"):
                trial.observe()
        self.assertNotIn("overlay-during", seen)

    def test_pre_withdrawal_handshake_cannot_pass(self):
        trial = runner.Trial.__new__(runner.Trial)
        trial.monitors_alive = lambda: None
        trial.event = lambda *a, **kw: None
        trial.status = lambda: {
            "running": True, "device_running": True, "hub_reachable": True,
            "hub_last_handshake": 100, "hub_handshake_age_sec": 1,
        }
        trial.remote = lambda label, host, script, **kwargs: (
            "epoch=99\nuptime=99\n" if label == "fault-clock" else
            runner.BOOT51 + "\nssh_connection=10.255.255.52 123 10.255.255.51 22001\n"
            if label == "overlay-during" else "dual_probe=injected\n"
        )
        samples = iter([(100, 100, GOOD), (101, 101, GOOD)])
        trial.latest_wired_sample = lambda: next(samples)
        trial.injected = False
        trial.outcome = "inconclusive"
        with self.assertRaisesRegex(RuntimeError, "fresh_handshake_not_observed"):
            trial.observe()

    def test_relay_clock_step_makes_handshake_inconclusive(self):
        trial = runner.Trial.__new__(runner.Trial)
        trial.monitors_alive = lambda: None
        trial.event = lambda *a, **kw: None
        trial.status = lambda: {
            "running": True, "device_running": True, "hub_reachable": True,
            "hub_last_handshake": 250, "hub_handshake_age_sec": 1,
        }
        trial.remote = lambda label, host, script, **kwargs: (
            "epoch=99\nuptime=99\n" if label == "fault-clock" else
            runner.BOOT51 + "\nssh_connection=10.255.255.52 123 10.255.255.51 22001\n"
            if label == "overlay-during" else "dual_probe=injected\n"
        )
        samples = iter([(100, 100, GOOD), (101, 200, GOOD)])
        trial.latest_wired_sample = lambda: next(samples)
        trial.injected = False
        trial.outcome = "inconclusive"
        with self.assertRaisesRegex(RuntimeError, "relay_clock_step_during_fault"):
            trial.observe()

    def test_backward_clock_step_before_loss_cannot_fake_fresh_handshake(self):
        trial = runner.Trial.__new__(runner.Trial)
        trial.monitors_alive = lambda: None
        trial.event = lambda *a, **kw: None
        trial.status = lambda: {"hub_last_handshake": 950}
        seen = []

        def remote(label, host, script, **kwargs):
            seen.append(label)
            return "epoch=1000\nuptime=99\n" if label == "fault-clock" else "dual_probe=injected\n"

        trial.remote = remote
        trial.latest_wired_sample = lambda: (100, 100, GOOD)
        trial.injected = False
        trial.outcome = "inconclusive"
        with self.assertRaisesRegex(RuntimeError, "relay_clock_step_before_loss"):
            trial.observe()
        self.assertNotIn("overlay-during", seen)

    def test_stale_wired_monitor_fails_closed(self):
        with tempfile.TemporaryDirectory() as tmp:
            trial = runner.Trial.__new__(runner.Trial)
            trial.evidence = Path(tmp)
            trial.monitors = {"root": type("P", (), {"poll": lambda self: None})(),
                              "relay39": type("P", (), {"poll": lambda self: None})(),
                              "wired51": type("P", (), {"poll": lambda self: None})()}
            (trial.evidence / "root-monitor.log").write_text("ROOT_WAN_OK\n")
            (trial.evidence / "relay39-monitor.log").write_text("PRIMARY_OK\n")
            wired = trial.evidence / "wired51-monitor.log"
            wired.write_text("MON_READY\nWIRED_TICK\n")
            import os
            os.utime(wired, (1, 1))
            with self.assertRaisesRegex(RuntimeError, "wired_monitor_unhealthy_or_stale"):
                trial.monitors_alive()

    def test_cleanup_keeps_watcher_if_routes_not_restored(self):
        trial = runner.Trial.__new__(runner.Trial)
        trial.arm_attempted = True
        trial.watch_owner = (runner.BOOT51, "123", "456")
        trial.output_before = "\n-A OUTPUT -o lo -j ACCEPT\n"
        trial.event = lambda *a, **kw: None
        seen = []

        def remote(label, host, script, **kwargs):
            seen.append(label)
            if label.startswith("wired-post-"):
                return "default via 192.168.24.1 dev eth5 metric 500\n"
            return "ok\n"

        trial.remote = remote
        with patch.object(runner.time, "sleep", return_value=None):
            with self.assertRaisesRegex(RuntimeError, "routes_not_restored"):
                trial.cleanup()
        self.assertNotIn("watch-init-stop", seen)

    def test_cleanup_checks_poststop_respawned_watcher_pid(self):
        trial = runner.Trial.__new__(runner.Trial)
        trial.arm_attempted = True
        trial.watch_owner = (runner.BOOT51, "100", "10")
        trial.output_before = "\n-A OUTPUT -o lo -j ACCEPT\n"
        trial.event = lambda *a, **kw: None
        trial.service_gone = lambda: True
        owners = iter([(runner.BOOT51, "200", "20"),
                       (runner.BOOT51, "300", "30")])
        trial.owner = lambda: next(owners)
        seen = []
        post = (
            "default via 10.98.99.1 dev wmbhsta0 metric 100\n"
            "default via 10.99.99.1 dev wmbhsta1 metric 300\n"
            "default via 192.168.24.1 dev eth5 metric 500\n"
            "172.239.44.171 via 10.98.99.1 dev wmbhsta0 src 10.98.99.2\n"
            "-P OUTPUT" + trial.output_before
        )

        def remote(label, host, script, **kwargs):
            seen.append(label)
            if label.startswith("wired-post-"):
                return post
            if label == "watch-poststop-pid-post":
                raise RuntimeError("watch_pid_300_still_alive")
            return "WATCH_EXITED\n"

        trial.remote = remote
        with self.assertRaisesRegex(RuntimeError, "watch_pid_300_still_alive"):
            trial.cleanup()
        self.assertIn("watch-poststop-pid-post", seen)
        self.assertNotIn("root-post", seen)

    def test_unreadable_pid_stat_never_proves_exit(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            stat = base / "stat"
            stat.write_text("simulated process still present\n")
            awk = base / "awk"
            script = runner.Trial.pid_exit_script("123", "456").replace(
                "/proc/123/stat", str(stat))
            env = dict(os.environ, PATH=str(base) + os.pathsep + os.environ.get("PATH", ""))
            for body in ("#!/bin/sh\nexit 2\n", "#!/bin/sh\nexit 0\n"):
                awk.write_text(body)
                awk.chmod(0o700)
                result = subprocess.run(["sh", "-c", script], env=env,
                                        capture_output=True, text=True, check=False)
                self.assertEqual(result.returncode, 8)
                self.assertNotIn("WATCH_EXITED", result.stdout)


if __name__ == "__main__":
    unittest.main()
