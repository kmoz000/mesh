#!/usr/bin/env python3
"""Exercise bridge-only guard ordering, ownership, and local rollback."""

import os
from pathlib import Path
import subprocess
import unittest

from test_t2_root_crossband_rearm_guarded import RearmGuardTest

SOURCE = Path(__file__).with_name("t2-root-mld-bridge-only-guard.sh")


class BridgeOnlyGuardTest(unittest.TestCase):
    def setUp(self):
        self.fixture = RearmGuardTest("test_static_scope_and_syntax")
        self.fixture.setUp()
        self.addCleanup(self.fixture.temp.cleanup)
        f = self.fixture
        f.prepare_start_mock()
        f.link("wmml1", "phy2")
        f.link("wmml3", "phy4")
        (f.net / "wmml1/address").write_text("0a:03:7f:12:41:41\n")
        (f.net / "wmml1/ifindex").write_text("52\n")
        (f.net / "wmml3/ifindex").write_text("53\n")
        for p in f.run_dir.iterdir():
            p.unlink()
        f.run_dir.rmdir()
        ip = f.root / "bin/ip"
        ip.write_text("""#!/bin/sh
echo "ip $*" >> "$MOCK_LOG"
case "$*" in
  'route show default') echo 'default via 192.168.24.1 dev eth0';;
  '-4 addr show dev br-lan') echo 'inet 10.98.98.1/30 ';;
  '-o link show dev wmml1') if [ -f "$MOCK_NET/wmml1/up" ]; then echo 'state UP'; else echo 'state DOWN'; fi;;
  '-o link show dev wmml3') echo 'state DOWN';;
  '-o -4 addr show dev wmml1'|'-o -4 addr show dev wmml3') :;;
  'link set wmmld0 master br-lan')
    test -f "$MOCK_ROOT/tmp/run/wmeshd-root-mld-bridge-only/watch.ready" || exit 1
    ln -s ../br-lan "$MOCK_NET/wmmld0/master"
    if [ "${MOCK_UP_ON_ATTACH:-0}" = 1 ]; then touch "$MOCK_NET/wmml1/up"; fi;;
  'link set wmmld0 nomaster') rm -f "$MOCK_NET/wmmld0/master";;
esac
""")
        ip.chmod(0o755)
        source = SOURCE.read_text()
        paths = ("/root/t2-root-mld-bridge-only-guard.sh", "/proc/sys/kernel/random/boot_id",
                 "/sys/class/net", "/tmp/run")
        for i, old in enumerate(paths):
            source = source.replace(old, f"__BRIDGE_PATH_{i}__")
        self.script = f.root / "bridge-guard.sh"
        for i, old in enumerate(paths):
            value = str(self.script) if i == 0 else str(f.root) + old
            source = source.replace(f"__BRIDGE_PATH_{i}__", value)
        self.script.write_text(source)
        self.script.chmod(0o700)
        self.dir = f.root / "tmp/run/wmeshd-root-mld-bridge-only"
        self.env = f.env | {"WATCHDOG_SECONDS": "30"}

    def run_guard(self, *args, timeout=12):
        return subprocess.run(["sh", str(self.script), *args], env=self.env,
                              capture_output=True, text=True, timeout=timeout)

    def kill_watcher(self):
        ready = self.dir / "watch.ready"
        if ready.exists():
            try:
                os.kill(int(ready.read_text()), 15)
            except ProcessLookupError:
                pass

    def test_start_arms_before_attach_and_explicit_stop(self):
        result = self.run_guard("start", "trial")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("bridge_only_start=attached", result.stdout)
        actions = self.fixture.log.read_text().splitlines()
        self.assertTrue((self.dir / "watch.ready").exists())
        self.assertIn("ip link set wmmld0 master br-lan", actions)
        self.assertFalse(any("CREATE" in line or "ADD" in line for line in actions))
        try:
            stop = self.run_guard("stop", "trial")
            self.assertEqual(stop.returncode, 0, stop.stderr)
            self.assertIn("bridge_only_stop=restored", stop.stdout)
            self.assertFalse((self.fixture.net / "wmmld0/master").exists())
            self.assertFalse((self.dir / "active").exists())
            self.assertTrue((self.dir / "stopped").exists())
        finally:
            self.kill_watcher()

    def test_foreign_parent_quarantines_without_detach(self):
        result = self.run_guard("start", "trial")
        self.assertEqual(result.returncode, 0, result.stderr)
        try:
            (self.fixture.net / "wmmld0/master").unlink()
            (self.fixture.net / "wmmld0/master").symlink_to("../other-bridge")
            stop = self.run_guard("stop", "trial")
            self.assertEqual(stop.returncode, 2)
            self.assertTrue((self.dir / "quarantined").exists())
            self.assertTrue((self.dir / "active").exists())
            self.assertFalse(any("ip link set wmmld0 nomaster" in line
                                 for line in self.fixture.log.read_text().splitlines()))
        finally:
            self.kill_watcher()

    def test_attach_changes_link_state_detaches_before_quarantine(self):
        self.env["MOCK_UP_ON_ATTACH"] = "1"
        result = self.run_guard("start", "trial")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("post_attach_baseline_failed", result.stderr)
        self.assertFalse((self.fixture.net / "wmmld0/master").exists())
        self.assertTrue((self.dir / "quarantined").exists())
        self.assertIn("ip link set wmmld0 nomaster", self.fixture.log.read_text())
        self.kill_watcher()

    def test_missing_watchdog_refuses_attach(self):
        setsid = self.fixture.root / "bin/setsid"
        setsid.write_text("#!/bin/sh\nexit 1\n")
        result = self.run_guard("start", "trial", timeout=9)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.fixture.net / "wmmld0/master").exists())

    def test_static_scope_and_syntax(self):
        subprocess.run(["sh", "-n", str(SOURCE)], check=True)
        source = SOURCE.read_text()
        self.assertNotIn("interface add", source)
        self.assertNotIn("raw ADD", source)
        self.assertNotIn("iw dev", source)
        self.assertNotIn("network reload", source)


if __name__ == "__main__":
    unittest.main()
