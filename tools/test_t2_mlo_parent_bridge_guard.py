#!/usr/bin/env python3
"""Root-only, fake-sysfs fault cases; never touches a router interface."""
import json
import os
import signal
from pathlib import Path
import subprocess
import tempfile
import time
import unittest

SCRIPT = Path(__file__).with_name("t2-mlo-parent-bridge-guard.sh")
MAC = "02:03:7f:12:dd:d0"


class BridgeGuardTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        runner_dir = tempfile.TemporaryDirectory()
        cls.addClassCleanup(runner_dir.cleanup)
        cls.runner = Path(runner_dir.name) / "runner"
        subprocess.run(["go", "build", "-o", str(cls.runner), "./cmd/mlo-bridge-runner"],
                       cwd=SCRIPT.parent.parent, check=True)

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.sys = self.root / "sys"
        self.parent = self.sys / "wmmld0"
        self.parent.mkdir(parents=True)
        (self.sys / "br-lan").mkdir()
        (self.parent / "ifindex").write_text("39\n")
        (self.parent / "address").write_text(MAC + "\n")
        self.boot = self.root / "boot"
        self.boot.write_text("11111111-2222-3333-4444-555555555555\n")
        self.probe = self.root / "probe"
        self.probe.write_text("#!/bin/sh\nexit 0\n")
        self.probe.chmod(0o700)
        self.ip = self.root / "ip"
        self.ip.write_text("#!/bin/sh\nset -eu\n"
                           "case \"$5\" in\n"
                           "master) ln -s \"$MOCK_SYS/$6\" \"$MOCK_PARENT/master\";;\n"
                           "nomaster) rm \"$MOCK_PARENT/master\";;\n"
                           "*) exit 2;;\nesac\n")
        self.ip.chmod(0o700)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        flock = self.bin / "flock"
        flock.write_text("#!/bin/sh\nexec python3 -c 'import fcntl,sys; fcntl.flock(9, fcntl.LOCK_UN if sys.argv[1] == \"-u\" else fcntl.LOCK_EX)' \"$1\"\n")
        flock.chmod(0o700)
        self.state = self.root / "state"
        self.env = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ["PATH"],
                        WMESH_MLO_BRIDGE_TEST="1", WMESH_MLO_BRIDGE_STATE=str(self.state),
                        WMESH_MLO_BRIDGE_SYSROOT=str(self.sys),
                        WMESH_MLO_BRIDGE_BOOTFILE=str(self.boot),
                        WMESH_MLO_BRIDGE_IP=str(self.ip), WMESH_MLO_BRIDGE_RUNNER=str(self.runner),
                        MOCK_PARENT=str(self.parent),
                        MOCK_SYS=str(self.sys))

    def call(self, *args, good=True):
        p = subprocess.run(["sh", str(SCRIPT), *args], env=self.env,
                           stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, timeout=8)
        if good and p.returncode:
            self.fail(f"{args}: {p.returncode}: {p.stdout} {p.stderr}")
        return p

    def start(self, seconds="5", good=True):
        return self.call("start", "wmmld0", "39", MAC, "br-lan",
                         self.boot.read_text().strip(), seconds, str(self.probe), good=good)

    def test_private_bridge_binding_and_foreign_port_refusal(self):
        br = self.sys / "trialbr"
        (br / "brif").mkdir(parents=True)
        (br / "bridge").mkdir()
        (br / "ifindex").write_text("77")
        foreign = br / "brif" / "eth0"
        foreign.touch()
        args = ["start-private", "wmmld0", "39", MAC, "trialbr",
                self.boot.read_text().strip(), "12", str(self.probe), "77"]
        self.assertNotEqual(self.call(*args, good=False).returncode, 0)
        self.assertFalse(self.state.exists())
        foreign.unlink()
        # Model the kernel's bridge port readback on its successful attach.
        self.ip.write_text(self.ip.read_text().replace('master) ln -s ', 'master) touch "$MOCK_SYS/$6/brif/wmmld0"; ln -s '))
        self.call(*args)
        receipt = json.loads((self.state / "receipt.json").read_text())
        self.assertEqual(receipt["private_bridge_ifindex"], 77)
        (br / "ifindex").write_text("78")
        self.assertNotEqual(self.call("stop", good=False).returncode, 0)
        self.assertTrue((self.parent / "master").is_symlink())
        (br / "ifindex").write_text("77")
        self.call("stop")
        self.assertFalse((self.parent / "master").is_symlink())

    def test_attach_receipt_stop(self):
        self.start()
        r = json.loads((self.state / "receipt.json").read_text())
        self.assertEqual((r["mld_ifindex"], r["mld_address"], r["bridge"]), (39, MAC, "br-lan"))
        self.assertEqual((self.parent / "master").resolve(), (self.sys / "br-lan").resolve())
        self.call("status")
        self.call("stop")
        self.assertFalse((self.parent / "master").exists())
        self.assertFalse(self.state.exists())

    def test_refuse_wrong_identity_and_foreign_master(self):
        (self.parent / "ifindex").write_text("40\n")
        self.assertNotEqual(self.start(good=False).returncode, 0)
        (self.parent / "ifindex").write_text("39\n")
        (self.parent / "address").write_text("02:00:00:00:00:01\n")
        self.assertNotEqual(self.start(good=False).returncode, 0)

    def test_failed_attach_and_probe_leave_no_owned_bridge(self):
        self.ip.write_text("#!/bin/sh\nexit 7\n")
        self.assertNotEqual(self.start(good=False).returncode, 0)
        self.assertFalse((self.parent / "master").exists())
        self.assertFalse(self.state.exists())
        self.probe.write_text("#!/bin/sh\nexit 8\n")
        self.assertNotEqual(self.start(good=False).returncode, 0)
        self.assertFalse(self.state.exists())

    def test_foreign_master_retains_recovery_state(self):
        self.start()
        (self.parent / "master").unlink()
        (self.sys / "foreign").mkdir()
        (self.parent / "master").symlink_to(self.sys / "foreign")
        self.assertNotEqual(self.call("stop", good=False).returncode, 0)
        self.assertTrue(self.state.exists())
        (self.parent / "master").unlink()
        (self.parent / "master").symlink_to(self.sys / "br-lan")
        self.call("stop")

    def test_watchdog_detaches_after_timeout(self):
        self.start()
        for _ in range(75):
            if not self.state.exists():
                break
            time.sleep(0.1)
        self.assertFalse(self.state.exists())
        self.assertFalse((self.parent / "master").exists())

    def test_fallback_loss_after_receipt_detaches_early(self):
        unavailable = self.root / "fallback-down"
        self.probe.write_text(f"#!/bin/sh\ntest ! -e '{unavailable}'\n")
        self.start(seconds="20")
        self.assertTrue((self.parent / "master").exists())
        unavailable.touch()
        try:
            deadline = time.monotonic() + 7
            while self.state.exists() and time.monotonic() < deadline:
                time.sleep(.1)
            self.assertFalse(self.state.exists(), "fallback failure did not restore before lease expiry")
            self.assertFalse((self.parent / "master").exists())
        finally:
            self.call("stop")

    def test_backup_watchdog_detaches_after_primary_sigkill(self):
        self.start()
        receipt = json.loads((self.state / "receipt.json").read_text())
        self.assertNotEqual(receipt["watchdog_pid"], receipt["backup_watchdog_pid"])
        os.kill(receipt["watchdog_pid"], signal.SIGKILL)
        for _ in range(80):
            if not self.state.exists():
                break
            time.sleep(0.1)
        self.assertFalse(self.state.exists(), "backup timer did not restore bridge")
        self.assertFalse((self.parent / "master").exists())

    def test_slow_second_probe_cannot_orphan_attachment(self):
        counter = self.root / "probe-count"
        self.probe.write_text("#!/bin/sh\n"
                              f"echo x >> '{counter}'\n"
                              f"[ $(wc -l < '{counter}') -eq 1 ] || sleep 6\n")
        self.assertNotEqual(self.start(good=False).returncode, 0)
        self.assertFalse((self.parent / "master").exists())
        self.assertFalse(self.state.exists())

    def test_slow_probe_grandchild_cannot_act_after_guard(self):
        counter = self.root / "probe-count"
        marker = self.root / "late-action"
        self.probe.write_text("#!/bin/sh\n"
                              f"echo x >> '{counter}'\n"
                              f"if [ $(wc -l < '{counter}') -eq 2 ]; then (sleep 3; touch '{marker}') & sleep 6; fi\n")
        self.assertNotEqual(self.start(good=False).returncode, 0)
        self.assertFalse((self.parent / "master").exists())
        time.sleep(3.5)
        self.assertFalse(marker.exists(), "probe grandchild survived process-group timeout")

    def test_deadline_race_before_attach_cannot_orphan(self):
        clock = self.root / "uptime"
        clock.write_text(str(int(time.monotonic())))
        self.env["WMESH_MLO_BRIDGE_TEST_UPTIMEFILE"] = str(clock)
        counter = self.root / "probe-count"
        self.probe.write_text("#!/bin/sh\n"
                              f"echo x >> '{counter}'\n"
                              f"if [ $(wc -l < '{counter}') -eq 2 ]; then echo 999999999 > '{clock}'; sleep 1; fi\n")
        self.assertNotEqual(self.start(good=False).returncode, 0)
        self.assertFalse((self.parent / "master").exists())
        self.assertFalse(self.state.exists())

    def test_post_attach_probe_failure_rolls_back(self):
        counter = self.root / "probe-count"
        self.probe.write_text("#!/bin/sh\n"
                              f"echo x >> '{counter}'\n"
                              f"[ $(wc -l < '{counter}') -lt 3 ]\n")
        self.assertNotEqual(self.start(good=False).returncode, 0)
        self.assertFalse((self.parent / "master").exists())
        self.assertFalse(self.state.exists())

    def test_stop_waits_for_inflight_attach(self):
        counter = self.root / "probe-count"
        entered, release = self.root / "attach-entered", self.root / "release"
        self.probe.write_text("#!/bin/sh\n"
                              f"echo x >> '{counter}'\n"
                              f"if [ $(wc -l < '{counter}') -eq 2 ]; then\n"
                              f"  touch '{entered}'\n"
                              f"  while [ ! -e '{release}' ]; do sleep 0.02; done\n"
                              "fi\n")
        args = ["sh", str(SCRIPT), "start", "wmmld0", "39", MAC, "br-lan",
                self.boot.read_text().strip(), "12", str(self.probe)]
        start = subprocess.Popen(args, env=self.env, stdout=subprocess.PIPE,
                                 stderr=subprocess.PIPE, text=True)
        stop = None
        try:
            # The first probe runs before the watchdogs arm. Wait for the
            # second probe, inside the transition lock, before issuing stop.
            until = time.monotonic() + 8
            while not entered.exists() and start.poll() is None and time.monotonic() < until:
                time.sleep(0.02)
            self.assertTrue(entered.exists(), "start never entered the locked attach transition")
            self.assertNotEqual(subprocess.run(["flock", "-n", str(self.state / "lock"), "true"]).returncode, 0)
            stop = subprocess.Popen(["sh", str(SCRIPT), "stop"], env=self.env,
                                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
            release.touch()
            for process in (start, stop):
                stdout, stderr = process.communicate(timeout=8)
                self.assertEqual(process.returncode, 0, (stdout, stderr))
            self.assertFalse((self.parent / "master").exists())
            self.assertFalse(self.state.exists())
        finally:
            release.touch()
            for process in (start, stop):
                if process is not None and process.poll() is None:
                    process.kill()
                    process.wait()

    def test_new_boot_clears_receipt_without_interface_mutation(self):
        self.start()
        self.boot.write_text("aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee\n")
        self.call("boot-restore")
        self.assertFalse(self.state.exists())
        self.assertTrue((self.parent / "master").exists())


if __name__ == "__main__":
    unittest.main()
