#!/usr/bin/env python3
"""Mock the router paths and verify cross-band rollback order and identity."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("t2-relay-crossband-cleanup-guard.sh")
BOOT = "ca6c9a17-1b59-4e82-9844-dee69d2c5a70"


class CleanupGuardTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        for name in ("sys/class/net", "proc/sys/kernel/random", "tmp/run", "root", "var/run", "etc/init.d", "bin"):
            (self.root / name).mkdir(parents=True)
        source = SCRIPT.read_text()
        paths = ("/proc/sys/kernel/random/boot_id", "/sys/class/net", "/tmp/run", "/root", "/var/run", "/etc/init.d")
        for i, old in enumerate(paths):
            source = source.replace(old, f"__MOCK_PATH_{i}__")
        for i, old in enumerate(paths):
            source = source.replace(f"__MOCK_PATH_{i}__", str(self.root) + old)
        self.script = self.root / "guard.sh"
        self.script.write_text(source)
        self.net = self.root / "sys/class/net"
        (self.root / "proc/sys/kernel/random/boot_id").write_text(BOOT)
        mld = self.net / "wmbhmld0"
        mld.mkdir()
        (mld / "ifindex").write_text("34\n")
        (mld / "address").write_text("00:03:7f:12:1b:1b\n")
        (mld / "phy80211").symlink_to("../../ieee80211/mld-phy0")
        self.run_dir = self.root / "tmp/run/wmeshd-relay-crossband-cleanup-v1"
        self.run_dir.mkdir()
        (self.run_dir / "active").write_text("trial\n")
        self.save = self.root / "root/wmeshd-candidate12-trial"
        self.save.mkdir()
        (self.save / "guard.ready").touch()
        (self.run_dir / "daemon-save").write_text(str(self.save) + "\n")
        (self.run_dir / "ready").write_text(str(os.getpid()) + "\n")
        self.log = self.root / "actions"
        daemon = self.root / "etc/init.d/wmeshd"
        daemon.write_text('#!/bin/sh\necho "daemon $1" >> "$MOCK_LOG"\n')
        daemon.chmod(0o755)
        guard = self.root / "root/t2-candidate12-rollback-guard.sh"
        guard.write_text('#!/bin/sh\necho "rollback $1 $2 $3" >> "$MOCK_LOG"\n'
                         'printf "wifi2,wifi3" > "$MOCK_UCI/backhaul_mlo_radios"\n'
                         'printf "6595,5955" > "$MOCK_UCI/backhaul_mlo_freqs"\n'
                         'printf "10.98.98.2/30" > "$MOCK_UCI/backhaul_route_addr"\n')
        guard.chmod(0o755)
        self.uci = self.root / "uci"
        self.uci.mkdir()
        for name, value in {
            "backhaul_sta_if": "wmbhsta0", "backhaul_radio": "wifi2",
            "backhaul_freq": "6595", "backhaul_mlo_ssid": "wmesh-mlo",
            "backhaul_mlo_radios": "wifi2,wifi3", "backhaul_mlo_freqs": "6595,5955",
            "backhaul_route_addr": "10.98.98.2/30", "backhaul_route_gw": "10.98.98.1",
        }.items():
            (self.uci / name).write_text(value)
        for name, body in {
            "wpa_cli": 'if [ "$1" = -i ]; then printf "bssid=02:03:7f:12:dd:df\\nfreq=6595\\nwpa_state=COMPLETED\\n"; else echo "remove $5" >> "$MOCK_LOG"; fi',
            "ip": 'case "$*" in "-o -4 addr show") echo "111: wmbhsta0 inet 10.98.98.2/30";; "-o -4 addr show dev wmbhsta0") echo "111: wmbhsta0 inet 10.98.98.2/30";; "route get 10.98.98.1") echo "10.98.98.1 dev wmbhsta0 src 10.98.98.2";; esac',
            "ping": ':',
            "iw": 'if [ "$3" = info ]; then echo "mld_addr 00:03:7f:12:1b:1b"; else echo "del $2" >> "$MOCK_LOG"; rm -rf "$MOCK_NET/$2"; fi',
            "uci": 'shift; action=$1; shift; case "$action" in '
                   'get) key=${1##*.}; cat "$MOCK_UCI/$key" 2>/dev/null;; '
                   'changes) :;; '
                   'set) key=${1%%=*}; key=${key##*.}; value=${1#*=}; '
                   'printf "%s" "$value" > "$MOCK_UCI/$key"; echo "uci set $key" >> "$MOCK_LOG";; '
                   'delete) key=${1##*.}; rm -f "$MOCK_UCI/$key"; '
                   'echo "uci delete $key" >> "$MOCK_LOG";; '
                   'commit) echo "uci commit" >> "$MOCK_LOG";; esac',
        }.items():
            p = self.root / "bin" / name
            p.write_text("#!/bin/sh\n" + body + "\n")
            p.chmod(0o755)
        self.env = os.environ | {"PATH": str(self.root / "bin") + ":" + os.environ["PATH"], "MOCK_LOG": str(self.log), "MOCK_NET": str(self.net), "MOCK_UCI": str(self.uci)}

    def link(self, name, phy, master="wmbhmld0"):
        d = self.net / name
        d.mkdir()
        (d / "phy80211").symlink_to("../../ieee80211/" + phy)
        (d / "master").symlink_to("../" + master)

    def run_stop(self):
        return subprocess.run(["sh", str(self.script), "stop", "trial"], env=self.env, text=True, capture_output=True)

    def test_cleanup_orders_stop_links_before_daemon_rollback(self):
        self.link("wmbhml0", "phy2")
        self.link("wmbhml1", "phy4")
        r = self.run_stop()
        self.assertEqual(r.returncode, 0, r.stderr)
        actions = self.log.read_text().splitlines()
        self.assertEqual(actions[0], "daemon stop")
        self.assertLess(actions.index("del wmbhml0"), actions.index("rollback rollback relay " + str(self.save)))
        self.assertLess(actions.index("del wmbhml1"), actions.index("rollback rollback relay " + str(self.save)))
        self.assertFalse(any("del wmbhmld0" in a for a in actions))
        self.assertTrue((self.net / "wmbhmld0").exists())
        self.assertTrue((self.run_dir / "restored").exists())

    def test_foreign_link_quarantines_before_stop(self):
        self.link("wmbhml0", "phy3")
        r = self.run_stop()
        self.assertEqual(r.returncode, 2, r.stderr)
        self.assertTrue((self.run_dir / "quarantined").exists())
        self.assertFalse(self.log.exists())

    def test_missing_links_restores_snapshot(self):
        r = self.run_stop()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue((self.net / "wmbhmld0").exists())

    def test_activation_disables_route_handoff_before_restart(self):
        r = subprocess.run(["sh", str(self.script), "activate", "trial"], env=self.env,
                           text=True, capture_output=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue((self.run_dir / "activated").exists())
        actions = self.log.read_text().splitlines()
        self.assertLess(actions.index("uci delete backhaul_route_addr"), actions.index("daemon restart"))
        self.assertEqual((self.uci / "backhaul_mlo_radios").read_text(), "wifi1,wifi3")
        self.assertFalse((self.uci / "backhaul_route_addr").exists())
        r = self.run_stop()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual((self.uci / "backhaul_mlo_radios").read_text(), "wifi2,wifi3")
        self.assertEqual((self.uci / "backhaul_route_addr").read_text(), "10.98.98.2/30")

    def test_failed_link_delete_restores_daemon_and_quarantines(self):
        self.link("wmbhml0", "phy2")
        script = self.root / "bin/iw"
        script.write_text('#!/bin/sh\nif [ "$3" = info ]; then echo "mld_addr 00:03:7f:12:1b:1b"; '
                          'else echo "delete failed" >&2; exit 1; fi\n')
        r = self.run_stop()
        self.assertNotEqual(r.returncode, 0)
        actions = self.log.read_text().splitlines()
        self.assertIn("daemon stop", actions)
        self.assertIn("rollback rollback relay " + str(self.save), actions)
        self.assertTrue((self.run_dir / "quarantined").exists())

    def test_activation_refuses_changed_baseline_without_mutation(self):
        (self.uci / "backhaul_route_addr").write_text("10.98.98.3/30")
        r = subprocess.run(["sh", str(self.script), "activate", "trial"], env=self.env,
                           text=True, capture_output=True)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("baseline_changed", r.stderr)
        self.assertFalse(self.log.exists())

    def test_supplicant_autodelete_skips_redundant_iw_delete(self):
        self.link("wmbhml0", "phy2")
        script = self.root / "bin/wpa_cli"
        script.write_text('#!/bin/sh\nif [ "$1" = -i ]; then '
                          'printf "bssid=02:03:7f:12:dd:df\\nfreq=6595\\nwpa_state=COMPLETED\\n"; '
                          'else rm -rf "$MOCK_NET/wmbhml0"; echo "supplicant removed" >> "$MOCK_LOG"; fi\n')
        r = self.run_stop()
        self.assertEqual(r.returncode, 0, r.stderr)
        actions = self.log.read_text().splitlines()
        self.assertNotIn("del wmbhml0", actions)
        self.assertIn("rollback rollback relay " + str(self.save), actions)


if __name__ == "__main__":
    unittest.main()
