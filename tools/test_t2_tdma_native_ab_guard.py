"""Fake-QSDK rollback tests; no router or debugfs access."""

import os
import pathlib
import subprocess
import tempfile
import time
import unittest


SCRIPT = pathlib.Path(__file__).with_name("t2-tdma-native-ab-guard.sh").resolve()
BASELINE = "1 0 5000 10 0 10"


def fake_exe(path: pathlib.Path, body: str) -> None:
    path.write_text("#!/bin/sh\nset -eu\n" + body)
    path.chmod(0o755)


class GuardTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="wmesh-tdma-test-")
        self.addCleanup(self.tmp.cleanup)
        self.base = pathlib.Path(self.tmp.name)
        self.bin = self.base / "bin"
        self.bin.mkdir()
        self.debug = self.base / "debug" / "wifi2"
        self.debug.mkdir(parents=True)
        self.cfg = self.debug / "cfg"
        self.stats = self.debug / "stats"
        self.cfg.write_text(self.render_cfg(1))
        self.stats.write_text(
            "vap count: 2\nround ms: 10\ngroup id map: 0x1\n"
            "--------------group 0----------------\n"
            "STA[00:03:7f:12:1b:1b] BSSID[02:03:7f:12:dd:df]:\nactive: 1\n"
        )
        self.wireless = self.base / "wireless"
        self.wireless.write_text("exact production wireless snapshot\n")
        self.assoc_fail = self.base / "assoc-fail"
        fake_exe(
            self.bin / "uci",
            "case \"$*\" in\n"
            " '-q get wireless.wifi2.tdma') echo '1 0 5000 10 0 10';;\n"
            " '-q get wmesh.global.role') echo root;;\n"
            " '-q changes wireless') :;;\n"
            " *) exit 1;;\n"
            "esac\n",
        )
        fake_exe(
            self.bin / "iw",
            "case \"$*\" in\n"
            " 'dev wifi2 info'|'dev wmbh0 info') printf '\\ttype AP\\n\\twiphy 3\\n\\tchannel 129 (6595 MHz), width: 160 MHz, center1: 6665 MHz\\n';;\n"
            " 'dev wmbh0 station get 00:03:7f:12:1b:1b')\n"
            "   if [ -e \"$MOCK_ASSOC_FAIL_FILE\" ]; then echo 'associated: no'; else echo 'associated: yes'; fi;;\n"
            " *) exit 1;;\n"
            "esac\n",
        )
        fake_exe(self.bin / "ip", "echo '10.255.255.1 via 192.168.24.1 dev eth0 src 192.168.24.250'\n")
        fake_exe(
            self.bin / "tee",
            "dest=$1; tuple=$(cat); set -- $tuple\n"
            "if [ \"${MOCK_REJECT_OFF:-0}\" = 1 ] && [ \"$1\" = 0 ]; then exit 1; fi\n"
            "cat > \"$dest\" <<EOF\n"
            "tdma switch[0/1]: $1\n"
            "group policy[0-1]: $2\n"
            "limit speed[1~10240]: $3 Mbps\n"
            "time slot[1~64]: $4 ms\n"
            "guard[0~10]: $5 ms\n"
            "time slot cnt[1~1000]: $6\n"
            "EOF\n",
        )
        daemon = self.bin / "start-stop-daemon"
        daemon.write_text(
            "#!/usr/bin/env python3\n"
            "import os, subprocess, sys\n"
            "args = sys.argv[1:]\n"
            "assert args[:3] == ['-S', '-b', '-m'] and args[3] == '-p'\n"
            "pidfile = args[4]\n"
            "assert args[5:8] == ['-x', '/bin/sh', '--']\n"
            "with open(os.devnull, 'rb') as stdin, open(os.devnull, 'wb') as stdout:\n"
            "    child = subprocess.Popen(['/bin/sh', *args[8:]], stdin=stdin, stdout=stdout, stderr=stdout, start_new_session=True)\n"
            "with open(pidfile, 'w') as out: out.write(str(child.pid) + '\\n')\n"
        )
        daemon.chmod(0o755)
        self.env = os.environ | {
            "PATH": str(self.bin) + os.pathsep + os.environ["PATH"],
            "WMESH_TDMA_DEBUG_ROOT": str(self.debug.parent),
            "WMESH_TDMA_STATE_ROOT": str(self.base),
            "WMESH_TDMA_WIRELESS_FILE": str(self.wireless),
            "WMESH_TDMA_APPLY": "1",
            "WMESH_TDMA_INDEPENDENT_OK": "1",
            "WMESH_TDMA_PROBES_READY": "1",
            "MOCK_ASSOC_FAIL_FILE": str(self.assoc_fail),
        }

    @staticmethod
    def render_cfg(enabled: int) -> str:
        return (
            f"tdma switch[0/1]: {enabled}\n"
            "group policy[0-1]: 0\nlimit speed[1~10240]: 5000 Mbps\n"
            "time slot[1~64]: 10 ms\nguard[0~10]: 0 ms\ntime slot cnt[1~1000]: 10\n"
        )

    def invoke(self, *args, env=None, success=True):
        result = subprocess.run(
            ["sh", str(SCRIPT), *args], env=env or self.env,
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, timeout=20,
        )
        if success and result.returncode:
            self.fail(f"guard {args} failed: {result.stdout}\n{result.stderr}")
        if not success and not result.returncode:
            self.fail(f"guard {args} unexpectedly passed")
        return result

    def test_preflight_and_manual_restore(self):
        result = self.invoke("preflight", "dry1", "wifi2", "wmbh0")
        self.assertIn("width_mhz=160", result.stdout)
        self.assertEqual(self.cfg.read_text(), self.render_cfg(1))
        self.invoke("start", "manual1", "wifi2", "wmbh0", "120")
        self.assertEqual(self.cfg.read_text(), self.render_cfg(0))
        self.invoke("restore", "manual1")
        self.assertEqual(self.cfg.read_text(), self.render_cfg(1))
        self.assertTrue((self.base / "wmesh-tdma-manual1" / "restored").exists())
        self.assertEqual(self.wireless.read_text(), "exact production wireless snapshot\n")

    def test_detached_watchdog_rolls_back_on_association_loss(self):
        self.invoke("start", "watch1", "wifi2", "wmbh0", "120")
        self.assoc_fail.touch()
        restored = self.base / "wmesh-tdma-watch1" / "restored"
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline and not restored.exists():
            time.sleep(0.1)
        self.assertTrue(restored.exists())
        self.assertEqual(self.cfg.read_text(), self.render_cfg(1))

    def test_failed_off_write_restores_before_exit(self):
        env = self.env | {"MOCK_REJECT_OFF": "1"}
        self.invoke("start", "reject1", "wifi2", "wmbh0", "120", env=env, success=False)
        self.assertEqual(self.cfg.read_text(), self.render_cfg(1))
        self.assertTrue((self.base / "wmesh-tdma-reject1" / "restored").exists())


if __name__ == "__main__":
    unittest.main()
