#!/usr/bin/env python3
"""Mock fault tests for the router-local cameshd trial guard."""
import hashlib
import os
import secrets
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest


GUARD = Path(__file__).with_name("t2-cameshd-rollout-guard.sh")
TOKEN = secrets.token_hex(8)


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
        self.service = b"#!/bin/sh\ncase \"$1\" in restart) if test -e \"$CAMESHD_GUARD_TEST_ROOT/tmp/slow.restart\" && tail -1 \"$0\" | grep -qx '# new version'; then sleep 6; fi; test ! -e \"$CAMESHD_GUARD_TEST_ROOT/tmp/fail.restart\";; status) exit 0;; stop|disable) exit 0;; *) exit 1;; esac\n"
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
        state = self.root / f"root/cameshd-rollout-{TOKEN}"
        self.assertTrue((state / "watch.ready").exists())
        self.addCleanup(self.stop_watch)

    def stop_watch(self):
        pidfile = self.root / f"root/cameshd-rollout-{TOKEN}/watch.pid"
        if pidfile.exists():
            try:
                os.kill(int(pidfile.read_text()), 15)
            except (OSError, ValueError):
                pass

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
        self.arm("5")
        self.apply()
        # The initiating client is gone; only the detached watch remains.
        for _ in range(60):
            if not (self.root / "etc/cameshd-rollout.active").exists():
                break
            time.sleep(.1)
        self.assert_old()
        self.assertFalse((self.root / "etc/cameshd-rollout.active").exists())

    def test_early_boot_restores_partial_install(self):
        self.arm()
        self.ready()
        self.write(f"root/cameshd-rollout-{TOKEN}/planned", f"{sha(self.new)} {sha(self.newservice)}\n".encode())
        self.write(f"root/cameshd-rollout-{TOKEN}/newbin.owned", f"{sha(self.new)}\n".encode())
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

    def test_hung_restart_cannot_hold_lock_past_deadline(self):
        self.arm("3")
        self.write("tmp/slow.restart", b"")
        started = time.monotonic()
        self.apply(ok=False)
        self.assertLess(time.monotonic() - started, 5)
        for _ in range(30):
            if not (self.root / "etc/cameshd-rollout.active").exists():
                break
            time.sleep(.1)
        self.assert_old()

    @unittest.skipUnless(sys.platform == "linux" and
                         os.environ.get("CAMESHD_GUARD_HELPER_BIN"),
                         "requires root Linux with the exact built guard helper")
    def test_timed_out_restart_cancels_delayed_child(self):
        helper = Path(os.environ["CAMESHD_GUARD_HELPER_BIN"])
        helper_bytes = helper.read_bytes()
        self.write(f"{self.stage}/bin/cameshd-guard-exec", helper_bytes, 0o755)
        late = self.root / "tmp/late.child"
        started_path = self.root / "tmp/restart.started"
        new_service = (f"#!/bin/sh\ncase \"$1\" in restart) echo started > {started_path}; (sleep 4; echo late > {late}) & sleep 10;; "
                       "status|stop|disable) exit 0;; esac\n").encode()
        self.newservice = new_service
        self.write(f"{self.stage}/files/etc/init.d/wmeshd", new_service, 0o755)
        self.arm("3")
        start_time = time.monotonic()
        self.run_guard("apply", sha(self.new), sha(new_service), sha(helper_bytes), ok=False)
        self.assertLess(time.monotonic() - start_time, 5)
        self.assertTrue(started_path.exists(), "service did not spawn delayed child")
        time.sleep(4.5)
        self.assertFalse(late.exists(), "delayed service child survived rollback")
        self.assert_old()

    @unittest.skipUnless(sys.platform == "linux" and
                         os.environ.get("CAMESHD_GUARD_HELPER_BIN"),
                         "requires Linux with the exact built guard helper")
    def test_procd_late_registration_keeps_rollback_armed(self):
        helper_bytes = Path(os.environ["CAMESHD_GUARD_HELPER_BIN"]).read_bytes()
        self.write(f"{self.stage}/bin/cameshd-guard-exec", helper_bytes, 0o755)
        proc = self.root / "tmp/fake-proc"
        (proc / "4242").mkdir(parents=True)
        (proc / "4242/exe").symlink_to("/usr/sbin/wmeshd")
        old_json = self.root / "tmp/procd-old.json"
        late_json = self.root / "tmp/procd-late.json"
        old_json.write_text('{"wmeshd":{"instances":{"instance1":{"running":true,"pid":4242,"command":["/usr/sbin/wmeshd"]}}}}')
        late_json.write_text('{"wmeshd":{"instances":{"instance1":{"running":true,"pid":4243,"command":["/usr/sbin/cameshd"]}}}}')
        count = self.root / "tmp/ubus-count"
        ubus = self.root / "tmp/dummy-ubus"
        self.write("tmp/dummy-ubus", (f"#!/bin/sh\nn=0; test ! -f {count} || n=$(cat {count}); "
                                      f"n=$((n+1)); echo $n > {count}; "
                                      f"if test $n -lt 3; then cat {old_json}; else cat {late_json}; fi\n").encode(), 0o755)
        self.env.update(CAMESHD_GUARD_TEST_PROCD_FENCE="1",
                        CAMESHD_GUARD_TEST_PROC_ROOT=str(proc),
                        CAMESHD_GUARD_TEST_UBUS_BIN=str(ubus))
        self.arm()
        self.run_guard("apply", sha(self.new), sha(self.newservice), sha(helper_bytes))
        result = self.run_guard("rollback", ok=False)
        self.assertTrue((self.root / "etc/cameshd-rollout.active").exists())
        self.assert_old()
        self.assertEqual(count.read_text().strip(), "3", result.stdout + result.stderr)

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

    def test_watcher_death_blocks_apply(self):
        self.arm()
        self.stop_watch()
        time.sleep(.1)
        self.apply(ok=False)
        self.assert_old()
        self.run_guard("boot")

    def test_killed_arm_after_marker_still_has_watchdog(self):
        env = dict(self.env, CAMESHD_GUARD_TEST_CUT="after_active")
        p = subprocess.run(["sh", str(GUARD), "arm", "relay", TOKEN, "2", sha(self.old)],
                           env=env, capture_output=True)
        self.assertNotEqual(p.returncode, 0)
        self.assertTrue((self.root / "etc/cameshd-rollout.active").exists())
        self.assertTrue((self.root / f"root/cameshd-rollout-{TOKEN}/watch.ready").exists())
        for _ in range(60):
            if not (self.root / "etc/cameshd-rollout.active").exists():
                break
            time.sleep(.1)
        self.assert_old()
        self.assertFalse((self.root / "etc/cameshd-rollout.active").exists())

    def test_foreign_replacement_is_preserved(self):
        self.arm()
        self.apply()
        self.write("usr/sbin/cameshd", b"foreign", 0o755)
        self.run_guard("rollback", ok=False)
        self.assertEqual((self.root / "usr/sbin/cameshd").read_bytes(), b"foreign")
        self.assertTrue((self.root / "etc/cameshd-rollout.active").exists())
        self.write("usr/sbin/cameshd", self.new, 0o755)
        self.run_guard("rollback")
        self.assert_old()

    def test_committed_marker_boot_cut_is_idempotent(self):
        self.arm()
        self.apply()
        self.write(f"root/cameshd-rollout-{TOKEN}/committed", b"")
        self.run_guard("boot")
        self.assertFalse((self.root / "etc/cameshd-rollout.active").exists())
        self.assertEqual((self.root / "usr/sbin/cameshd").read_bytes(), self.new)

    def test_rolled_back_marker_boot_cut_is_idempotent(self):
        self.arm()
        self.apply()
        self.run_guard("rollback")
        self.write("etc/cameshd-rollout.active", f"relay {TOKEN}\n".encode())
        self.run_guard("boot")
        self.assert_old()
        self.assertFalse((self.root / "etc/cameshd-rollout.active").exists())

    def test_dead_lock_owner_is_reclaimed(self):
        self.arm()
        state = self.root / f"root/cameshd-rollout-{TOKEN}"
        (state / "lock").mkdir()
        (state / "lock/owner").write_text("mock-boot 99999999\n")
        self.run_guard("rollback")
        self.assert_old()

    def test_truncated_lock_owner_is_reclaimed(self):
        self.arm()
        state = self.root / f"root/cameshd-rollout-{TOKEN}"
        (state / "lock").mkdir()
        (state / "lock/owner").write_bytes(b"")
        self.run_guard("boot")
        self.assert_old()

    def test_foreign_config_is_preserved(self):
        self.arm()
        self.apply()
        self.write("etc/config/wmesh", b"foreign-config")
        self.run_guard("rollback", ok=False)
        self.assertEqual((self.root / "etc/config/wmesh").read_bytes(), b"foreign-config")
        self.write("etc/config/wmesh", self.config)
        self.run_guard("rollback")

    def test_foreign_service_is_preserved(self):
        self.arm()
        self.apply()
        self.write("etc/init.d/wmeshd", b"foreign-service", 0o755)
        self.run_guard("rollback", ok=False)
        self.assertEqual((self.root / "etc/init.d/wmeshd").read_bytes(), b"foreign-service")
        self.write("etc/init.d/wmeshd", self.newservice, 0o755)
        self.run_guard("rollback")

    def test_dangling_new_binary_symlink_blocks_arm(self):
        (self.root / "usr/sbin/cameshd").symlink_to("missing")
        self.run_guard("preflight", ok=False)

    def test_root_ap_hash_is_observed_without_mutation(self):
        self.write("etc/init.d/wmeshd-root-ap", b"root-ap-service")
        self.write("usr/libexec/wmeshd-root-ap", b"root-ap-helper")
        for action, args in (("arm", ["240", sha(self.old)]),
                             ("apply", [sha(self.new), sha(self.newservice)])):
            p = subprocess.run(["sh", str(GUARD), action, "root", TOKEN, *args],
                               env=self.env, capture_output=True)
            self.assertEqual(p.returncode, 0, p.stderr)
        self.addCleanup(self.stop_watch)
        self.write("usr/libexec/wmeshd-root-ap", b"foreign-helper")
        p = subprocess.run(["sh", str(GUARD), "verify", "root", TOKEN],
                           env=self.env, capture_output=True)
        self.assertNotEqual(p.returncode, 0)
        self.assertEqual((self.root / "usr/libexec/wmeshd-root-ap").read_bytes(), b"foreign-helper")
        p = subprocess.run(["sh", str(GUARD), "rollback", "root", TOKEN],
                           env=self.env, capture_output=True)
        self.assertEqual(p.returncode, 0, p.stderr)


if __name__ == "__main__":
    unittest.main()
