#!/usr/bin/env python3
"""Disposable fake-ubus tests for the unique-service T2 procd trial guard."""
import os
import secrets
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest


HERE = Path(__file__).resolve().parent
GUARD = HERE / "t2-procd-dummy-guard.sh"
TOKEN = secrets.token_hex(8)
SERVICE = f"cameshd-procd-trial-{TOKEN}"


class DummyGuardTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        for part in ("tmp",):
            (self.root / part).mkdir(parents=True, exist_ok=True)
        self.bin_dir = self.root / "tmp/bin"
        self.bin_dir.mkdir()
        if shutil.which("flock") is None:
            fake_flock = self.bin_dir / "flock"
            fake_flock.write_text("#!/bin/sh\nexit 0\n")
            fake_flock.chmod(0o700)
        self.service = self.root / "tmp/dummy-service.json"
        self.ubus = self.root / "tmp/fake-ubus"
        self.ubus.write_text("#!/bin/sh\ncase \"$*\" in\n  'call service list '* )\n"
                             "    if test -f \"$CAMESHD_DUMMY_TEST_ROOT/tmp/dummy-service.json\"; then "
                             "cat \"$CAMESHD_DUMMY_TEST_ROOT/tmp/dummy-service.json\"; else printf '{\\n\\t\\n}\\n'; fi;;\n"
                             "  'call service delete '* ) rm -f \"$CAMESHD_DUMMY_TEST_ROOT/tmp/dummy-service.json\"; echo '{}';;\n"
                             "  'call service set '* ) echo \"$4\" > \"$CAMESHD_DUMMY_TEST_ROOT/tmp/dummy-service.json\"; echo '{}';;\n"
                             "  * ) exit 2;;\nesac\n")
        self.ubus.chmod(0o700)
        trial_tmp = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}"
        trial_tmp.mkdir()
        (trial_tmp / "stage_start").write_text(str(int(time.time())) + "\n")
        guard_copy = trial_tmp / "guard.sh"
        guard_copy.write_bytes(GUARD.read_bytes())
        guard_copy.chmod(0o700)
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
        self.env["PATH"] = str(self.bin_dir) + os.pathsep + self.env.get("PATH", "")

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
        pidfile = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/state/watch.pid"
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
            if not (self.root / f"tmp/cameshd-procd-dummy-{TOKEN}").exists():
                break
            time.sleep(.1)
        self.assertFalse(self.service.exists())
        self.assertFalse((self.root / f"tmp/cameshd-procd-dummy-{TOKEN}").exists())

    def test_reboot_clears_tmpfs_and_procd_runtime(self):
        self.arm()
        self.register_dummy()
        self.stop_watch()
        self.service.unlink()
        shutil.rmtree(self.root / f"tmp/cameshd-procd-dummy-{TOKEN}")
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

    def test_host_resume_after_timer_cannot_register_service(self):
        self.arm("2")
        for _ in range(60):
            if not (self.root / f"tmp/cameshd-procd-dummy-{TOKEN}").exists():
                break
            time.sleep(.1)
        self.assertFalse((self.root / f"tmp/cameshd-procd-dummy-{TOKEN}").exists())
        self.call("service-set", TOKEN, "20", ok=False)
        self.assertFalse(self.service.exists())

    def test_stage_timer_cleans_if_main_watcher_dies(self):
        self.arm("60")
        self.register_dummy()
        self.stop_watch()
        time.sleep(.1)
        self.call("stage-watch")
        self.assertFalse(self.service.exists())
        self.assertFalse((self.root / f"tmp/cameshd-procd-dummy-{TOKEN}").exists())

    def test_cleanup_accepts_completed_late_action_receipt(self):
        self.arm()
        self.register_dummy()
        state = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/state"
        receipt = "mock-boot 123 123 456\n"
        (state / "late.pending").write_text(receipt)
        (state / "restart.done").write_text(receipt)
        self.call("cleanup")
        self.assertFalse(self.service.exists())

    def test_cleanup_rejects_pending_without_matching_receipt(self):
        self.arm()
        self.register_dummy()
        state = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/state"
        (state / "late.pending").write_text("mock-boot 123 123 456\n")
        self.call("cleanup", ok=False)
        self.assertTrue(self.service.exists())
        self.assertTrue((self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/active").exists())
        (state / "restart.done").write_text("mock-boot 123 123 789\n")
        self.call("cleanup", ok=False)
        self.assertTrue(self.service.exists())
        (state / "restart.done").write_text("mock-boot 123 123 456\n")
        self.call("cleanup")

    def test_owner_record_disappears_between_check_and_copy(self):
        trial_tmp = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}"
        helper = trial_tmp / "guard-exec"
        helper.write_text("#!/bin/sh\nif test \"$1\" = run; then "
                          "echo 'mock-boot 123 123 456' > \"$2/restart.group\"; "
                          "sleep 2; fi\n")
        helper.chmod(0o700)
        late = trial_tmp / "late-3.sh"
        late.write_text("#!/bin/sh\nexit 0\n")
        late.chmod(0o700)
        cp_shim = self.bin_dir / "cp"
        cp_shim.write_text("#!/bin/sh\ncase \"$1\" in */restart.group) "
                           "/bin/cp \"$1\" \"${1%/*}/restart.done\"; "
                           "rm -f \"$1\";; esac\nexec /bin/cp \"$@\"\n")
        cp_shim.chmod(0o700)
        self.arm()
        self.call("late-start", TOKEN, "3")
        state = trial_tmp / "state"
        self.assertEqual((state / "late.pending").read_text(),
                         (state / "restart.done").read_text())
        time.sleep(2.1)
        self.call("cleanup")

    @unittest.skipUnless(os.environ.get("CAMESHD_DUMMY_TEST_HELPER"), "requires Linux guard helper")
    def test_timer_cancels_pending_late_registration_after_host_loss(self):
        self.arm("3")
        script = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/late-16.sh"
        script.write_text("#!/bin/sh\nsleep 5\n\"$CAMESHD_DUMMY_TEST_UBUS\" call service set '{\"name\":\"" + SERVICE + "\"}'\n")
        script.chmod(0o700)
        self.call("late-start", TOKEN, "16")
        state = self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/state"
        self.assertTrue((state / "restart.group").exists())
        for _ in range(80):
            if not (self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/active").exists():
                break
            time.sleep(.1)
        self.assertFalse((self.root / f"tmp/cameshd-procd-dummy-{TOKEN}/active").exists())
        time.sleep(3)
        self.assertFalse(self.service.exists(), "late action registered after timer cleanup")


if __name__ == "__main__":
    unittest.main()
