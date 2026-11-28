"""Focused checks for the retained-netdev root BSS resume guard."""

from pathlib import Path
import subprocess
import unittest


BASE = Path(__file__).resolve().parent
GUARD = BASE / "t2-root-crossband-bss-resume-guarded.sh"
INITIAL = BASE / "t2-root-crossband-ap-guarded.sh"


class CrossbandBSSResumeGuardTest(unittest.TestCase):
    def test_shell_syntax(self):
        for script in (GUARD, INITIAL):
            subprocess.run(["sh", "-n", str(script)], check=True)

    def test_render_inserts_ht40_only_for_5ghz(self):
        source = "ieee80211be=1\neht_oper_chwidth=1\neht_oper_centr_freq_seg0_idx=155\n"
        rendered = subprocess.run(
            ["awk", '/^eht_oper_chwidth=1$/ { print "ht_capab=[HT40+]" } { print }'],
            input=source, text=True, capture_output=True, check=True,
        ).stdout
        self.assertEqual(
            rendered,
            "ieee80211be=1\nht_capab=[HT40+]\neht_oper_chwidth=1\n"
            "eht_oper_centr_freq_seg0_idx=155\n",
        )
        self.assertIn("ht_capab=[HT40+]", INITIAL.read_text())
        self.assertIn("cp \"$prior/wmml3.conf\"", GUARD.read_text())

    def test_resume_never_mutates_netdevs(self):
        script = GUARD.read_text()
        for forbidden in ("iw phy", "ip link set", "ip link del", "iw dev wmml1 del"):
            self.assertNotIn(forbidden, script)
        self.assertIn("[ \"$(cat /sys/class/net/wmml1/ifindex)\" = 42 ]", script)
        self.assertIn("wpa_cli -g \"$global\" raw REMOVE", script)


if __name__ == "__main__":
    unittest.main()
