#!/usr/bin/env python3
"""Mock fault tests for the router-local cameshd trial guard."""
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import time
import unittest


GUARD = Path(__file__).with_name("t2-cameshd-rollout-guard.sh")
TOKEN = "a1b2c3d4e5f60708"


def sha(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


class GuardTrial(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        for name in ("usr/sbin", "etc/init.d", "etc/config", "etc/rc.d", "root", "tmp"):
            (self.root / name).mkdir(parents=True, exist_ok=True)
        self.old = b"old-wmeshd-unchanged\n"
        self.service = b"#!/bin/sh\ncase \"$1\" in restart) test ! -e \"$CAMESHD_GUARD_TEST_ROOT/tmp/fail.restart\";; status) exit 0;; stop|disable) exit 0;; *) exit 1;; esac\n"
        self.config = b"config wmesh 'global'\n"
        self.new = b"new-cameshd\n"
        self.newservice = self.service + b"# new version\n"
        self.write("usr/sbin/wmeshd", self.old)
        self.write("etc/init.d/wmeshd", self.service, 0o755)
        self.write("etc/config/wmesh", self.config)
        self.write("etc/init.d/cameshd-rollout-rollback", b"#!/bin/sh\nexit 0\n", 0o755)
        self.stage = f"tmp/cameshd-rollout-{TOKEN}"
        self.write(f"{self.stage}/bin/cameshd", self.new, 0o755)
        self.write(f"{self.stage}/files/etc/init.d/wmeshd", self.newservice, 0o755)
        self.env = dict(os.environ, CAMESHD_GUARD_TEST_ROOT=str(self.root), CAMESHD_GUARD_TEST="1")

    def write(self, name, data, mode=0o644):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        path.chmod(mode)

    def run_guard(self, action, *args, ok=True):
        p = subprocess.run(["sh", str(GUARD), action, "relay", TOKEN, *args],
                           env=self.env, text=True, capture_output=True)
        if ok:
            self.assertEqual(p.returncode, 0, p.stdout + p.stderr)
        else:
            self.assertNotEqual(p.returncode, 0, p.stdout + p.stderr)
        return p

    def arm(self, seconds="240"):
        self.run_guard("arm", seconds, sha(self.old))

    def ready(self):
        self.write(f"root/cameshd-rollout-{TOKEN}/watch.ready", b"")

    def apply(self, ok=True):
        self.run_guard("apply", sha(self.new), sha(self.newservice), ok=ok)

    def assert_old(self):
        self.assertEqual((self.root / "usr/sbin/wmeshd").read_bytes(), self.old)
        self.assertEqual((self.root / "etc/init.d/wmeshd").read_bytes(), self.service)
        self.assertEqual((self.root / "etc/config/wmesh").read_bytes(), self.config)
        self.assertFalse((self.root / "usr/sbin/cameshd").exists())

    def test_preflight_rejects_existing_new_binary(self):
        self.write("usr/sbin/cameshd", b"someone-else")
        self.run_guard("preflight", ok=False)
        self.assertEqual((self.root / "usr/sbin/cameshd").read_bytes(), b"someone-else")

    def test_killed_host_watchdog_restores(self):
        self.arm("2")
        watch = subprocess.Popen(["sh", str(GUARD), "watch", "relay", TOKEN],
                                 env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        self.addCleanup(lambda: watch.poll() is None and watch.kill())
        for _ in range(30):
            if (self.root / f"root/cameshd-rollout-{TOKEN}/watch.ready").exists():
                break
            time.sleep(.05)
        self.assertTrue((self.root / f"root/cameshd-rollout-{TOKEN}/watch.ready").exists())
        self.apply()
        # The initiating client is gone; only the detached watch remains.
        watch.wait(timeout=5)
        self.assert_old()
        self.assertFalse((self.root / "etc/cameshd-rollout.active").exists())

    def test_early_boot_restores_partial_install(self):
        self.arm()
        self.ready()
        self.write(f"root/cameshd-rollout-{TOKEN}/newbin.owned", b"")
        self.write("usr/sbin/cameshd.new." + TOKEN, self.new)
        self.write("etc/init.d/wmeshd", self.newservice, 0o755)
        self.run_guard("boot")
        self.assert_old()

    def test_failed_restart_rolls_back(self):
        self.arm()
        self.ready()
        self.write("tmp/fail.restart", b"")
        self.apply(ok=False)
        # Restart is still failing, so the marker stays for a later retry.
        self.assertTrue((self.root / "etc/cameshd-rollout.active").exists())
        (self.root / "tmp/fail.restart").unlink()
        self.run_guard("rollback")
        self.assert_old()

    def test_commit_preserves_new_install(self):
        self.arm()
        self.ready()
        self.apply()
        self.run_guard("commit")
        self.assertEqual((self.root / "usr/sbin/cameshd").read_bytes(), self.new)
        self.assertEqual((self.root / "etc/init.d/wmeshd").read_bytes(), self.newservice)
        self.assertFalse((self.root / "etc/cameshd-rollout.active").exists())
        self.assert_old_binary()

    def assert_old_binary(self):
        self.assertEqual((self.root / "usr/sbin/wmeshd").read_bytes(), self.old)

    def test_wrong_token_cannot_rollback(self):
        self.arm()
        p = subprocess.run(["sh", str(GUARD), "rollback", "relay", "0000000000000000"],
                           env=self.env, capture_output=True)
        self.assertNotEqual(p.returncode, 0)
        self.assertTrue((self.root / "etc/cameshd-rollout.active").exists())
        self.run_guard("rollback")


if __name__ == "__main__":
    unittest.main()
