#!/usr/bin/env python3
"""Exercise exact-root BSS cleanup, including partial ADD failure."""
import os
from pathlib import Path
import subprocess
import unittest
from test_t2_root_mld_bridge_only_guard import BridgeOnlyGuardTest

SOURCE = Path(__file__).with_name('t2-root-bss-only-guard.sh')

class BSSOnlyGuardTest(unittest.TestCase):
    def setUp(self):
        self.fixture = BridgeOnlyGuardTest('test_static_scope_and_syntax')
        self.fixture.setUp()
        self.addCleanup(self.fixture.fixture.temp.cleanup)
        f = self.fixture.fixture
        self.root, self.net, self.log, self.env = f.root, f.net, f.log, self.fixture.env.copy()
        prior = self.root / 'tmp/run/wmeshd-root-crossband-ap'
        prior.mkdir()
        (prior / 'wmml1.conf').write_text('eht_oper_chwidth=1\n')
        (prior / 'wmml3.conf').write_text('fixture\n')
        source = SOURCE.read_text()
        paths = ('/root/t2-root-bss-only-guard.sh','/proc/sys/kernel/random/boot_id','/sys/class/net','/tmp/run','/var/run')
        for i,p in enumerate(paths): source=source.replace(p, f'__PATH_{i}__')
        self.script=self.root/'bss-guard.sh'
        for i,p in enumerate(paths): source=source.replace(f'__PATH_{i}__',str(self.script) if i==0 else str(self.root)+p)
        self.script.write_text(source); self.script.chmod(0o700)
        self.dir=self.root/'tmp/run/wmeshd-root-bss-only'
        (self.root/'bin/sha256sum').write_text('''#!/bin/sh
case "$1" in
 *wmml1.conf) echo 37c063bb492292f531d29df80a55a435ec7942ad217da3821b26bef9eed62ebc;;
 *wmml3.conf) echo 8f46401092c04fe5c3db9dd1231fa94f07dc85fd2f7363db9b0e98b620d69695;;
 *wmbh1*) echo 24ed26d2ba1ca57319ff45f08483b1825ff3cd44261d0fa2ffb60735fd977b15;;
 *) echo 9597e7f8864448d6751fed337a5b21e67b61b3a40378587dd383e1ff52942d10;; esac
''')
        (self.root/'bin/sha256sum').chmod(0o755)
        (self.root/'bin/wpa_cli').write_text('''#!/bin/sh
case "$4" in
 ADD) name=${5#bss_config=}; name=${name%%:*}; echo "ADD $name" >> "$MOCK_LOG";
      if [ "${MOCK_FAIL_ADD:-}" = "$name" ]; then echo FAIL; exit 1; fi
      touch "$MOCK_ROOT/tmp/run/state.$name";;
 REMOVE) echo "REMOVE $5" >> "$MOCK_LOG";
      if [ "${MOCK_FAIL_REMOVE:-}" != "$5" ]; then rm -f "$MOCK_ROOT/tmp/run/state.$5"; fi;;
esac
echo OK
''')
        (self.root/'bin/wpa_cli').chmod(0o755)
        ip=self.root/'bin/ip'
        ip.write_text('''#!/bin/sh
echo "ip $*" >> "$MOCK_LOG"
case "$*" in
 'route show default') echo 'default via 192.168.24.1 dev eth0';;
 '-4 addr show dev br-lan') echo 'inet 10.98.98.1/30 ';;
 '-o link show dev wmml1'|'-o link show dev wmml3') echo 'state DOWN';;
 '-o -4 addr show dev wmml1'|'-o -4 addr show dev wmml3') :;;
 'link set wmmld0 master br-lan')
   test -f "$MOCK_ROOT/tmp/run/wmeshd-root-bss-only/watch.ready" || exit 1
   ln -s ../br-lan "$MOCK_NET/wmmld0/master";;
 'link set wmmld0 nomaster') rm -f "$MOCK_NET/wmmld0/master";;
esac
'''); ip.chmod(0o755)
    def call(self,*args):
        return subprocess.run(['sh',str(self.script),*args],env=self.env,text=True,capture_output=True,timeout=25)
    def kill(self):
        p=self.dir/'watch.ready'
        if p.exists():
            try: os.kill(int(p.read_text()),15)
            except ProcessLookupError: pass
    def test_explicit_stop(self):
        try:
            r=self.call('start','trial'); self.assertEqual(r.returncode,0,r.stderr)
            actions=self.log.read_text().splitlines()
            self.assertLess(actions.index('ip link set wmmld0 master br-lan'),actions.index('ADD wmml1'))
            self.assertLess(actions.index('ADD wmml1'),actions.index('ADD wmml3'))
            r=self.call('stop','trial'); self.assertEqual(r.returncode,0,r.stderr)
            self.assertFalse((self.net/'wmmld0/master').exists()); self.assertFalse((self.dir/'active').exists())
        finally: self.kill()
    def test_second_add_failure_rolls_back(self):
        self.env['MOCK_FAIL_ADD']='wmml3'
        try:
            r=self.call('start','trial'); self.assertNotEqual(r.returncode,0); self.assertIn('link3_add_failed',r.stderr)
            actions=self.log.read_text().splitlines()
            self.assertLess(actions.index('REMOVE wmml3'),actions.index('REMOVE wmml1'))
            self.assertLess(actions.index('REMOVE wmml1'),actions.index('ip link set wmmld0 nomaster'))
            self.assertFalse((self.net/'wmmld0/master').exists()); self.assertFalse((self.dir/'active').exists())
        finally: self.kill()
    def test_remove_failure_detaches_and_keeps_watchdog(self):
        self.env['MOCK_FAIL_REMOVE']='wmml3'
        try:
            r=self.call('start','trial'); self.assertEqual(r.returncode,0,r.stderr)
            r=self.call('stop','trial'); self.assertNotEqual(r.returncode,0)
            self.assertFalse((self.net/'wmmld0/master').exists()); self.assertTrue((self.dir/'active').exists())
            self.assertTrue((self.root/'tmp/run/state.wmml3').exists())
            self.env.pop('MOCK_FAIL_REMOVE')
            r=self.call('stop','trial'); self.assertEqual(r.returncode,0,r.stderr)
        finally: self.kill()
    def test_static_scope_and_syntax(self):
        subprocess.run(['sh','-n',str(SOURCE)],check=True)
        s=SOURCE.read_text()
        self.assertNotIn('interface add',s); self.assertNotIn('iw dev',s); self.assertNotIn('network reload',s)

if __name__=='__main__': unittest.main()
