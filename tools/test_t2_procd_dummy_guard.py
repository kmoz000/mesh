#!/usr/bin/env python3
"""Disposable fake-ubus tests for the unique-service T2 procd trial guard."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest


HERE = Path(__file__).resolve().parent
GUARD = HERE / "t2-procd-dummy-guard.sh"
TOKEN = "0123456789abcdef"
SERVICE = f"cameshd-procd-trial-{TOKEN}"


class DummyGuardTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        for part in ("root", "etc/init.d", "etc/rc.d", "tmp"):
            (self.root / part).mkdir(parents=True, exist_ok=True)
        if shutil.which("flock") is None:
            (self.root / "tmp/bin").mkdir()
            fake_flock = self.root / "tmp/bin/flock"
            fake_flock.write_text("#!/bin/sh\nexit 0\n")
            fake_flock.chmod(0o700)
        self.service = self.root / "tmp/dummy-service.json"
        self.ubus = self.root / "tmp/fake-ubus"
        self.ubus.write_text("#!/bin/sh\ncase \"$*\" in\n  'call service list '* )\n"
                             "    if test -f \"$CAMESHD_DUMMY_TEST_ROOT/tmp/dummy-service.json\"; then "
                             "cat \"$CAMESHD_DUMMY_TEST_ROOT/tmp/dummy-service.json\"; else echo '{}'; fi;;\n"
                             "  'call service delete '* ) rm -f \"$CAMESHD_DUMMY_TEST_ROOT/tmp/dummy-service.json\"; echo '{}';;\n"
                             "  'call service set '* ) echo \"$4\" > \"$CAMESHD_DUMMY_TEST_ROOT/tmp/dummy-service.json\"; echo '{}';;\n"
                             "  * ) exit 2;;\nesac\n")
        self.ubus.chmod(0o700)
        hook = self.root / "etc/init.d/cameshd-procd-dummy-cleanup"
        hook.write_bytes((HERE / "t2-procd-dummy-boot.sh").read_bytes())
        hook.chmod(0o700)
        guard_copy = self.root / "root/t2-procd-dummy-guard.sh"
        guard_copy.write_bytes(GUARD.read_bytes())
        guard_copy.chmod(0o700)
        trial_tmp = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}"
        trial_tmp.mkdir()
        helper = trial_tmp / "guard-exec"
        helper_source = os.environ.get("CAMESHD_DUMMY_TEST_HELPER")
        if helper_source:
            shutil.copyfile(helper_source, helper)
        else:
            helper.write_text("#!/bin/sh\nexit 0\n")
        helper.chmod(0o700)
        self.env = dict(os.environ, CAMESHD_DUMMY_TEST="1",
                        CAMESHD_GUARD_TEST="1",
                        CAMESHD_DUMMY_TEST_ROOT=str(self.root),
                        CAMESHD_DUMMY_TEST_UBUS=str(self.ubus))
        if shutil.which("flock") is None:
            self.env["PATH"] = str(self.root / "tmp/bin") + os.pathsep + self.env.get("PATH", "")

    def call(self, action, token=TOKEN, *args, ok=True):
        result = subprocess.run(["sh", str(GUARD), action, token, *args],
                                env=self.env, text=True, capture_output=True)
        if ok:
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        else:
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        return result

    def arm(self, duration="60"):
        self.call("arm", TOKEN, duration)
        self.addCleanup(self.stop_watch)

    def stop_watch(self):
        pidfile = self.root / f"root/cameshd-procd-dummy-{TOKEN}/watch.pid"
        if pidfile.exists():
            try:
                os.kill(int(pidfile.read_text()), 15)
            except (ValueError, OSError):
                pass

    def register_dummy(self):
        self.service.write_text(f'{{"{SERVICE}":{{"instances":{{"instance1":{{"running":true}}}}}}}}')

    def test_preflight_rejects_existing_service(self):
        self.register_dummy()
        self.call("preflight", ok=False)
        self.assertTrue(self.service.exists())

    def test_timer_cleans_after_host_loss(self):
        self.arm("2")
        self.register_dummy()
        for _ in range(60):
            if (not (self.root / "etc/cameshd-procd-dummy.active").exists() and
                    not (self.root / "root/t2-procd-dummy-guard.sh").exists()):
                break
            time.sleep(.1)
        self.assertFalse(self.service.exists())
        self.assertFalse((self.root / "etc/cameshd-procd-dummy.active").exists())
        self.assertFalse((self.root / "root/t2-procd-dummy-guard.sh").exists())
        self.assertFalse((self.root / "etc/init.d/cameshd-procd-dummy-cleanup").exists())

    def test_boot_cleans_owned_service(self):
        self.arm()
        self.register_dummy()
        self.call("boot")
        self.assertFalse(self.service.exists())

    def test_wrong_token_cannot_delete_owned_service(self):
        self.arm()
        self.register_dummy()
        self.call("cleanup", "0000000000000000", ok=False)
        self.assertTrue(self.service.exists())
        self.call("cleanup")
        self.assertFalse(self.service.exists())

    def test_status_requires_live_watch(self):
        self.arm()
        self.call("status")
        self.stop_watch()
        time.sleep(.1)
        self.call("status", ok=False)
        self.call("cleanup")

    @unittest.skipUnless(os.environ.get("CAMESHD_DUMMY_TEST_HELPER"), "requires Linux guard helper")
    def test_timer_cancels_pending_late_registration_after_host_loss(self):
        self.arm("3")
        script = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/late-12.sh"
        script.write_text("#!/bin/sh\nsleep 5\n\"$CAMESHD_DUMMY_TEST_UBUS\" call service set '{\"name\":\"" + SERVICE + "\"}'\n")
        script.chmod(0o700)
        self.call("late-start", TOKEN, "12")
        state = self.root / f"root/cameshd-procd-dummy-{TOKEN}"
        self.assertTrue((state / "restart.group").exists())
        for _ in range(80):
            if not (self.root / "etc/cameshd-procd-dummy.active").exists():
                break
            time.sleep(.1)
        self.assertFalse((self.root / "etc/cameshd-procd-dummy.active").exists())
        time.sleep(3)
        self.assertFalse(self.service.exists(), "late action registered after timer cleanup")


if __name__ == "__main__":
    unittest.main()
