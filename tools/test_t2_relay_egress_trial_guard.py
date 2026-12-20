#!/usr/bin/env python3
"""Mock-router state transitions for the temporary qdisc guard."""
import os
import pathlib
import subprocess
import tempfile
import unittest

SCRIPT = pathlib.Path(__file__).with_name('t2-relay-egress-trial-guard.sh').resolve()


class Trial(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.base = pathlib.Path(self.tmp.name)
        self.bin = self.base / 'bin'
        self.bin.mkdir()
        self.sys = self.base / 'sys/class/net'
        (self.sys / 'wmbhsta0').mkdir(parents=True)
        (self.sys / 'eth0').mkdir(parents=True)
        (self.base / 'proc/sys/kernel/random').mkdir(parents=True)
        self.write('sys/class/net/wmbhsta0/ifindex', '116\n')
        self.write('sys/class/net/wmbhsta0/address', '00:03:7f:12:1b:1b\n')
        self.write('sys/class/net/eth0/carrier', '1\n')
        self.write('proc/sys/kernel/random/boot_id', 'boot-1\n')
        self.write('proc/uptime', '1000.00 0.00\n')
        self.write('qdisc', 'qdisc noqueue 0: root refcnt 2 \n')
        self.mock('id', 'echo 0')
        self.mock('ip', '''case "$*" in
          *"addr show"*) echo '116: wmbhsta0    inet 10.98.98.2/30 scope global wmbhsta0' ;;
          *"10.98.98.1"*) echo '10.98.98.1 from 10.98.98.2 dev wmbhsta0' ;;
          *"10.255.255.38"*) echo '10.255.255.38 dev wantastic0' ;;
        esac''')
        self.mock('wpa_cli', "echo 'wpa_state=COMPLETED'; echo 'bssid=02:03:7f:12:dd:df'")
        self.mock('ping', 'exit 0')
        self.mock('tc', '''case "$*" in
          *"qdisc show"*) cat "$MOCK_ROOT/qdisc" ;;
          *"filter show"*|*"class show"*) : ;;
          *"qdisc replace"*) [ ! -e "$MOCK_ROOT/reject" ] || exit 1
              echo 'qdisc tbf 8001: root refcnt 2 rate 750Mbit burst 512Kb lat 20ms' > "$MOCK_ROOT/qdisc" ;;
          *"qdisc del"*) echo 'qdisc noqueue 0: root refcnt 2 ' > "$MOCK_ROOT/qdisc" ;;
          *) exit 3 ;;
        esac''')
        self.mock('start-stop-daemon', '''while [ "$1" != -p ]; do shift; done
          shift; pidfile=$1; state=${pidfile%/watch.pid}
          sleep 1000 </dev/null >/dev/null 2>&1 & echo $! > "$pidfile"
          : > "$state/watch.ready"''')
        self.mock('sleep', '''s=$(awk '{print int($1)}' "$WMESH_QDISC_PROC_ROOT/uptime")
          echo "$((s+1)).00 0.00" > "$WMESH_QDISC_PROC_ROOT/uptime"''')
        self.env = dict(os.environ, PATH=f'{self.bin}:' + os.environ['PATH'],
                        MOCK_ROOT=str(self.base), WMESH_QDISC_STATE_ROOT=str(self.base),
                        WMESH_QDISC_SYS_ROOT=str(self.base / 'sys'),
                        WMESH_QDISC_PROC_ROOT=str(self.base / 'proc'),
                        WMESH_QDISC_APPLY='YES')

    def write(self, path, content):
        (self.base / path).write_text(content)

    def mock(self, name, body):
        p = self.bin / name
        p.write_text('#!/bin/sh\n' + body + '\n')
        p.chmod(0o755)

    def run_guard(self, *args):
        return subprocess.run(['/bin/sh', str(SCRIPT), *args], env=self.env,
                              text=True, capture_output=True)

    def tearDown(self):
        pidfile = self.base / 'wmesh-qdisc-sim/watch.pid'
        if pidfile.exists():
            try:
                os.kill(int(pidfile.read_text()), 15)
            except ProcessLookupError:
                pass

    def test_attach_and_deadline_restore(self):
        self.assertEqual(self.run_guard('preflight', 'sim').returncode, 0)
        start = self.run_guard('start', 'sim', '750', '30')
        self.assertEqual(start.returncode, 0, start.stderr)
        self.assertIn('qdisc tbf', (self.base / 'qdisc').read_text())
        watch = self.run_guard('watch', 'sim')
        self.assertEqual(watch.returncode, 0, watch.stderr)
        self.assertEqual((self.base / 'qdisc').read_bytes(),
                         (self.base / 'wmesh-qdisc-sim/baseline').read_bytes())

    def test_attach_failure_restores(self):
        self.write('reject', '')
        start = self.run_guard('start', 'sim', '750', '30')
        self.assertNotEqual(start.returncode, 0)
        self.assertIn('attach_failed', start.stderr)
        self.assertEqual((self.base / 'qdisc').read_bytes(),
                         (self.base / 'wmesh-qdisc-sim/baseline').read_bytes())

    def test_association_drift_restores(self):
        start = self.run_guard('start', 'sim', '750', '30')
        self.assertEqual(start.returncode, 0, start.stderr)
        self.mock('wpa_cli', "echo 'wpa_state=DISCONNECTED'")
        watch = self.run_guard('watch', 'sim')
        self.assertEqual(watch.returncode, 0, watch.stderr)
        self.assertEqual((self.base / 'qdisc').read_bytes(),
                         (self.base / 'wmesh-qdisc-sim/baseline').read_bytes())


if __name__ == '__main__':
    unittest.main()
