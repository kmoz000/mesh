#!/usr/bin/env python3
"""Local mock for root cross-band rearm rollback and ownership checks."""

import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("t2-root-crossband-rearm-guarded.sh")
BOOT = "f0761e75-1ffc-4f99-a8c3-dd2bc9c26e35"


class RearmGuardTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        for name in ("sys/class/net", "proc/sys/kernel/random", "tmp/run", "var/run", "bin"):
            (self.root / name).mkdir(parents=True)
        source = SCRIPT.read_text()
        paths = ("/proc/sys/kernel/random/boot_id", "/sys/class/net", "/tmp/run", "/var/run", "/etc/wmeshd")
        for i, old in enumerate(paths):
            source = source.replace(old, f"__MOCK_PATH_{i}__")
        for i, old in enumerate(paths):
            source = source.replace(f"__MOCK_PATH_{i}__", str(self.root) + old)
        self.script = self.root / "guard.sh"
        self.script.write_text(source)
        self.net = self.root / "sys/class/net"
        (self.root / "proc/sys/kernel/random/boot_id").write_text(BOOT)
        parent = self.net / "wmmld0"
        parent.mkdir()
        (parent / "ifindex").write_text("37\n")
        (parent / "address").write_text("02:03:7f:12:dd:d0\n")
        self.run_dir = self.root / "tmp/run/wmeshd-root-crossband-rearm"
        self.run_dir.mkdir()
        (self.run_dir / "active").write_text("trial\n")
        self.log = self.root / "actions"
        for name, body in {
            "hostapd_cli": ':',
            "wpa_cli": 'echo "REMOVE $*" >> "$MOCK_LOG"; echo OK',
            "iw": 'echo "mld_addr 02:03:7f:12:dd:d0"',
            "ip": 'echo "ip $*" >> "$MOCK_LOG"; '
                  'if [ "$*" = "link set wmmld0 nomaster" ]; then '
                  'rm -f "$MOCK_NET/wmmld0/master"; fi',
        }.items():
            p = self.root / "bin" / name
            p.write_text("#!/bin/sh\n" + body + "\n")
            p.chmod(0o755)
        self.env = os.environ | {
            "PATH": str(self.root / "bin") + ":" + os.environ["PATH"],
            "MOCK_LOG": str(self.log), "MOCK_NET": str(self.net),
        }

    def link(self, name, phy):
        d = self.net / name
        d.mkdir()
        (d / "address").write_text("02:03:7f:12:43:44\n")
        (d / "phy80211").symlink_to("../../ieee80211/" + phy)
        (d / "master").symlink_to("../wmmld0")
        (self.run_dir / (name + ".mac")).write_text("02:03:7f:12:43:44\n")

    def stop(self):
        return subprocess.run(["sh", str(self.script), "stop", "trial"], env=self.env,
                              text=True, capture_output=True)

    def prepare_start_mock(self):
        for name in ("eth0", "wmbh0", "wmbh1", "ath1", "ath3", "wifi1", "wifi3"):
            (self.net / name).mkdir()
        (self.net / "eth0/carrier").write_text("1\n")
        (self.net / "wmbh0/address").write_text("02:03:7f:12:dd:df\n")
        (self.net / "wmbh0/master").symlink_to("../br-lan")
        (self.net / "wmmld0/phy80211").symlink_to("../../ieee80211/mld-phy0")
        (self.net / "wifi1/mldphy_name").write_text("mld-phy0\n")
        (self.net / "wifi3/mldphy_name").write_text("mld-phy0\n")
        (self.root / "var/run/hostapd").mkdir()
        (self.root / "var/run/hostapd/global").touch()
        sae = self.root / "etc/wmeshd/backhaul.sae"
        sae.parent.mkdir(parents=True)
        sae.write_text("a" * 64 + "\n")  # synthetic fixture, not a device key
        for name in ("wmeshd-root-ap-wmbh1", "wmeshd-root-ap"):
            p = self.root / "tmp/run" / name
            p.mkdir()
            (p / "hostapd.conf").write_text("fixture\n")
        scripts = {
            "id": 'echo 0',
            "uci": 'case "$*" in "-q get wmesh.global.role") echo root;; '
                   '"show wireless") :;; esac',
            "stat": 'echo 0:600',
            "sha256sum": 'case "$1" in *wmbh1*) echo '
                        '24ed26d2ba1ca57319ff45f08483b1825ff3cd44261d0fa2ffb60735fd977b15;; '
                        '*) echo 9597e7f8864448d6751fed337a5b21e67b61b3a40378587dd383e1ff52942d10;; esac',
            "ping": ':',
            "hostapd_cli": 'name=$4; if [ -f "$MOCK_ROOT/tmp/run/state.$name" ]; then '
                           'echo state=ENABLED; exit; fi; case "$name" in '
                           'wmbh0) printf "state=ENABLED\\nfreq=6595\\n";; '
                           'wmbh1|ath1) printf "state=ENABLED\\nfreq=5745\\n";; '
                           'ath3) printf "state=ENABLED\\nfreq=5955\\n";; esac',
            "wpa_cli": 'case "$4" in ADD) name=${5#bss_config=}; name=${name%%:*}; '
                       'touch "$MOCK_ROOT/tmp/run/state.$name"; echo "ADD $name" >> "$MOCK_LOG";; '
                       'REMOVE) rm -f "$MOCK_ROOT/tmp/run/state.$5"; '
                       'echo "REMOVE $5" >> "$MOCK_LOG";; esac; echo OK',
            "iw": 'case "$1 $3 $4" in "phy interface add") '
                  'name=$5; phy=$2; mkdir "$MOCK_NET/$name"; '
                  'printf "02:03:7f:12:43:44\\n" > "$MOCK_NET/$name/address"; '
                  'ln -s "../../ieee80211/$phy" "$MOCK_NET/$name/phy80211"; '
                  'ln -s ../wmmld0 "$MOCK_NET/$name/master"; '
                  'echo "CREATE $name" >> "$MOCK_LOG";; '
                  '*) case "$2" in wmbh1) echo "channel 149 (5745 MHz), width: 80 MHz";; '
                  'ath3) echo "channel 1 (5955 MHz), width: 160 MHz";; '
                  '*) echo "mld_addr 02:03:7f:12:dd:d0";; esac;; esac',
            "ip": 'case "$*" in "route show default") echo "default via 192.168.24.1 dev eth0";; '
                  '"-4 addr show dev br-lan") echo "inet 10.98.98.1/30 ";; '
                  '"link set wmmld0 master br-lan") '
                  'ln -s ../br-lan "$MOCK_NET/wmmld0/master"; echo BRIDGE >> "$MOCK_LOG";; '
                  '"link set wmmld0 nomaster") '
                  'rm -f "$MOCK_NET/wmmld0/master"; echo NOMASTER >> "$MOCK_LOG";; '
                  '"link set "*) echo "DOWN $*" >> "$MOCK_LOG";; esac',
            "setsid": 'exec "$@"',
        }
        for name, body in scripts.items():
            p = self.root / "bin" / name
            p.write_text("#!/bin/sh\n" + body + "\n")
            p.chmod(0o755)
        self.env |= {"MOCK_ROOT": str(self.root), "SSH_CONNECTION":
                     "192.168.24.252 53211 192.168.24.250 22", "WATCHDOG_SECONDS": "30"}

    def test_cleanup_removes_bsses_and_restores_parent_bridge(self):
        self.link("wmml1", "phy2")
        self.link("wmml3", "phy4")
        (self.net / "wmmld0/master").symlink_to("../br-lan")
        (self.run_dir / "parent-bridge-attached").touch()
        r = self.stop()
        self.assertEqual(r.returncode, 0, r.stderr)
        actions = self.log.read_text().splitlines()
        self.assertTrue(any("REMOVE" in a and "wmml1" in a for a in actions))
        self.assertTrue(any("REMOVE" in a and "wmml3" in a for a in actions))
        self.assertIn("ip link set wmmld0 nomaster", actions)
        self.assertFalse((self.net / "wmmld0/master").exists())
        self.assertTrue((self.net / "wmmld0").exists())
        self.assertFalse((self.run_dir / "active").exists())
        self.assertFalse(any(" del" in a for a in actions))

    def test_foreign_link_quarantines_before_bss_mutation(self):
        self.link("wmml1", "phy3")
        r = self.stop()
        self.assertEqual(r.returncode, 2, r.stderr)
        self.assertTrue((self.run_dir / "quarantined").exists())
        self.assertFalse(self.log.exists())
        self.assertTrue((self.run_dir / "active").exists())

    def test_static_scope_and_syntax(self):
        subprocess.run(["sh", "-n", str(SCRIPT)], check=True)
        script = SCRIPT.read_text()
        self.assertIn("iw phy phy2 interface add wmml1", script)
        self.assertIn("iw phy phy4 interface add wmml3", script)
        self.assertNotIn("iw dev wmmld0 del", script)
        self.assertNotIn("iw dev wmml", script)

    def test_start_arms_watchdog_then_creates_links_and_stop_restores_bridge(self):
        self.prepare_start_mock()
        # start requires an absent trial directory; setUp's stop fixture is removed.
        for path in self.run_dir.iterdir():
            path.unlink()
        self.run_dir.rmdir()
        r = subprocess.run(["sh", str(self.script), "start", "trial"], env=self.env,
                           text=True, capture_output=True, timeout=15)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue((self.run_dir / "ready").exists())
        self.assertTrue((self.net / "wmml1").exists())
        self.assertTrue((self.net / "wmml3").exists())
        actions = self.log.read_text().splitlines()
        self.assertLess(actions.index("CREATE wmml1"), actions.index("BRIDGE"))
        self.assertLess(actions.index("BRIDGE"), actions.index("ADD wmml1"))
        pid = int((self.run_dir / "ready").read_text())
        try:
            done = self.stop()
            self.assertEqual(done.returncode, 0, done.stderr)
            self.assertFalse((self.net / "wmmld0/master").exists())
        finally:
            try:
                os.kill(pid, 15)
            except ProcessLookupError:
                pass

    def test_failed_second_bss_add_restores_bridge_and_clears_trial(self):
        self.prepare_start_mock()
        for path in self.run_dir.iterdir():
            path.unlink()
        self.run_dir.rmdir()
        cli = self.root / "bin/wpa_cli"
        cli.write_text('#!/bin/sh\nif [ "$4" = ADD ] && [ "${5#bss_config=}" != "$5" ]; then '
                       'case "$5" in *wmml3*) echo FAIL; exit 1;; esac; fi\n'
                       'case "$4" in ADD) name=${5#bss_config=}; name=${name%%:*}; '
                       'touch "$MOCK_ROOT/tmp/run/state.$name";; '
                       'REMOVE) rm -f "$MOCK_ROOT/tmp/run/state.$5";; esac; echo OK\n')
        r = subprocess.run(["sh", str(self.script), "start", "trial"], env=self.env,
                           text=True, capture_output=True, timeout=15)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("link3_bss", r.stderr)
        self.assertFalse((self.run_dir / "active").exists())
        self.assertFalse((self.net / "wmmld0/master").exists())
        self.assertTrue((self.net / "wmmld0").exists())
        pid = int((self.run_dir / "ready").read_text())
        try:
            os.kill(pid, 15)
        except ProcessLookupError:
            pass


if __name__ == "__main__":
    unittest.main()
