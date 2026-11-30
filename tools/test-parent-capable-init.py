#!/usr/bin/env python3
"""Exercise the actual OpenWrt init startup logic against the shipped UCI template.

Only /lib/functions.sh, the executable allowlist, and fixed filesystem paths
are substituted so the procd argument list can be captured off-device.
"""
import os
import re
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SERVICE = ROOT / 'install/files/etc/init.d/wmeshd'
TEMPLATE = ROOT / 'install/files/etc/config/wmesh'


def shipped_config():
    return dict(re.findall(r"^\s*option\s+(\w+)\s+'([^']*)'", TEMPLATE.read_text(), re.M))


class ParentCapableInitTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.base = Path(self.tmp.name)
        self.binary = self.base / 'cameshd'
        self.binary.write_text('#!/bin/sh\nexit 0\n')
        self.binary.chmod(0o755)
        self.agents = self.base / 'agents.txt'
        self.agents.write_text('a' * 32 + ' 1 ' + 'b' * 64 + '\n')
        self.control = self.base / 'control.key'
        self.control.write_text('c' * 64)
        self.wireless = self.base / 'net.key'
        self.wireless.write_text('d' * 64)
        self.bindings = self.base / 'stations.json'
        self.bindings.write_text('{"boot_id":"fixture","stations":[]}\n')
        self.bindings.chmod(0o600)
        self.argv = self.base / 'argv'

    def run_service(self, **changes):
        self.argv.unlink(missing_ok=True)
        cfg = shipped_config()
        cfg.update(enabled='1', daemon_bin=str(self.binary),
                   net='574d534801020304', id='c0000000000000000000000000000001',
                   controller_id='c0000000000000000000000000000001',
                   key_file=str(self.control), backhaul_key_file=str(self.wireless))
        cfg.update(changes)
        cfg = {k: v for k, v in cfg.items() if v is not None}
        service = SERVICE.read_text()
        replacements = {
            '. /lib/functions.sh': ':',
            'case "$BIN" in /usr/sbin/cameshd|/usr/sbin/wmeshd)': 'case "$BIN" in "$TEST_BIN")',
            '/etc/wmeshd/agents.txt': str(self.agents),
        }
        for old, new in replacements.items():
            self.assertIn(old, service)
            service = service.replace(old, new)
        wrapper = '''
config_load() { :; }
config_get() {
    eval "present=\\${CFG_$3+x}"
    if [ "$present" = x ]; then eval "value=\\${CFG_$3}"; else value=$4; fi
    eval "$1=\\$value"
}
config_get_bool() { config_get "$@"; }
procd_open_instance() { :; }
procd_close_instance() { :; }
procd_append_param() { :; }
procd_set_param() {
    if [ "$1" = command ]; then shift; printf '%s\\0' "$@" > "$TEST_ARGV"; fi
}
'''
        script = self.base / 'startup.sh'
        script.write_text(wrapper + '\n' + service + '\nstart_service\n')
        env = dict(os.environ, TEST_BIN=str(self.binary), TEST_ARGV=str(self.argv))
        env.update({f'CFG_{k}': v for k, v in cfg.items()})
        result = subprocess.run(['/bin/sh', str(script)], env=env, capture_output=True, text=True)
        argv = self.argv.read_bytes().rstrip(b'\0').decode().split('\0') if self.argv.exists() else []
        return result, argv

    def test_template_capable_is_inert_until_provisioned_relay(self):
        self.assertEqual(shipped_config()['parent_mode'], 'capable')
        result, argv = self.run_service()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(argv[:2], [str(self.binary), 'agent'])
        self.assertNotIn('-protocol-v3-experimental', argv)
        ready = dict(backhaul_ssid='wmesh-bh', backhaul_radio='wifi2',
                     parent_root_ip='10.77.0.1', parent_source_ip='10.77.0.3')
        result, argv = self.run_service(**ready)
        self.assertEqual(result.returncode, 0, result.stderr)
        for flag in ('-protocol-v3-experimental', '-parent-trial-experimental',
                     '-parent-trial-discovered-target-experimental', '-parent-trial-root-ip',
                     '-parent-trial-source-ip'):
            self.assertIn(flag, argv)
        self.assertEqual(argv[argv.index('-parent-trial-root-ip')+1], '10.77.0.1')
        for missing in ('backhaul_radio', 'parent_root_ip', 'parent_source_ip'):
            result, argv = self.run_service(**dict(ready, **{missing: ''}))
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn('-parent-trial-experimental', argv)
        self.wireless.unlink()
        result, argv = self.run_service(**ready)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-parent-trial-experimental', argv)
        self.wireless.write_text('d' * 64)
        result, argv = self.run_service(**dict(ready, backhaul_mlo_ssid='wmesh-mlo',
                                               backhaul_mlo_radios='wifi1 wifi2'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-parent-trial-experimental', argv)
        result, argv = self.run_service(**dict(ready, parent_mode='off'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-protocol-v3-experimental', argv)
        result, argv = self.run_service(**dict(ready, parent_mode='observe'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('-protocol-v3-experimental', argv)
        self.assertNotIn('-parent-trial-experimental', argv)

    def test_root_and_explicit_modes(self):
        root = dict(role='root', parent_station_bindings=str(self.bindings))
        result, argv = self.run_service(**root)
        self.assertEqual(result.returncode, 0, result.stderr)
        for flag in ('-protocol-v3-experimental', '-auto-parent-experimental',
                     '-remote-parent-proof-experimental', '-parent-stations-file'):
            self.assertIn(flag, argv)
        self.assertEqual(argv[argv.index('-parent-stations-file')+1], str(self.bindings))
        self.bindings.unlink()
        result, argv = self.run_service(**root)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-auto-parent-experimental', argv)
        self.bindings.write_text('{}')
        for mode, v3, auto in [('off', False, False), ('observe', True, False),
                               ('auto', True, True)]:
            result, argv = self.run_service(**dict(root, parent_mode=mode))
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual('-protocol-v3-experimental' in argv, v3)
            self.assertEqual('-auto-parent-experimental' in argv, auto)
        result, argv = self.run_service(role='root', parent_mode='auto')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(argv, [])
        # A pre-existing UCI config without the new option remains off.
        result, argv = self.run_service(**dict(root, parent_mode=None))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-protocol-v3-experimental', argv)


if __name__ == '__main__':
    unittest.main()
