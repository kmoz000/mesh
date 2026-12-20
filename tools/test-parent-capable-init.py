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
        self.binary.write_text('''#!/usr/bin/env python3
import ipaddress, json, os, stat, sys
if len(sys.argv) > 1 and sys.argv[1] == 'parent-capable':
    role, args = sys.argv[2], sys.argv[3:]
    flags = dict(zip(args[::2], args[1::2]))
    discovered = None
    try:
        if role == 'root':
            path = flags['-bindings'] or flags['-admin-bindings']
            if bool(flags['-bindings']) == bool(flags['-admin-bindings']):
                raise ValueError('choose exactly one binding source')
            st = os.lstat(path)
            if not stat.S_ISREG(st.st_mode) or stat.S_IMODE(st.st_mode) != 0o600:
                raise ValueError('binding is not private regular file')
            doc = json.load(open(path))
            if flags['-bindings']:
                if doc['boot_id'] != os.environ['TEST_BOOT_ID'] or not doc['stations']:
                    raise ValueError('stale or empty binding')
            else:
                if doc['schema'] != 'wmesh.admin-stations.v1' or doc['network_id'] != flags['-net'] or doc['root_id'] != flags['-id'] or not doc['stations']:
                    raise ValueError('invalid administrative identity')
                agents = open(flags['-agents']).read()
                if any(row['node_id'] not in agents for row in doc['stations']):
                    raise ValueError('revoked agent')
        elif role == 'source':
            root = ipaddress.ip_address(flags['-root-ip'])
            discovered = os.environ.get('TEST_DISCOVER_SOURCE', '')
            source = ipaddress.ip_address(discovered)
            if not flags['-station-if'] or root == source or root.version != 4 or source.version != 4:
                raise ValueError('unowned root route')
        elif role == 'relay':
            source = ipaddress.ip_address(flags['-source-ip']) if flags['-source-ip'] else None
            root = ipaddress.ip_address(flags['-root-ip'])
            if (source and (source == root or source.version != root.version)) or (not source and (root.version != 4 or not flags['-station-if'])):
                raise ValueError('invalid source/root')
            if flags['-measure-ip']:
                measure = ipaddress.ip_address(flags['-measure-ip'])
                if measure.version != root.version or measure == source or not 1 <= int(flags['-measure-port']) <= 65535 or not flags['-measure-path'].startswith('/') or not 1048576 <= int(flags['-measure-bytes']) <= 67108864:
                    raise ValueError('invalid measurement')
        else:
            raise ValueError('invalid role')
    except (KeyError, ValueError, OSError) as exc:
        print('preflight:', exc, file=sys.stderr)
        sys.exit(1)
    if discovered:
        print(discovered)
sys.exit(0)
''')
        self.binary.chmod(0o755)
        self.agents = self.base / 'agents.txt'
        self.agents.write_text('a' * 32 + ' 1 ' + 'b' * 64 + '\n')
        self.agents.chmod(0o600)
        self.control = self.base / 'control.key'
        self.control.write_text('c' * 64)
        self.wireless = self.base / 'net.key'
        self.wireless.write_text('d' * 64)
        self.bindings = self.base / 'stations.json'
        self.bindings.write_text('{"boot_id":"fixture","stations":[{"node_id":"' +
                                 'a' * 32 + '","station_mac":"02:00:00:00:00:01"}]}\n')
        self.bindings.chmod(0o600)
        self.admin_bindings = self.base / 'admin-stations.json'
        self.admin_bindings.write_text('{"schema":"wmesh.admin-stations.v1","network_id":"574d534801020304","root_id":"' +
                                       'c0000000000000000000000000000001' + '","stations":[{"node_id":"' +
                                       'a' * 32 + '","station_mac":"02:00:00:00:00:01"}]}\n')
        self.admin_bindings.chmod(0o600)
        self.argv = self.base / 'argv'
        self.env_file = self.base / 'env'

    def run_service(self, **changes):
        self.argv.unlink(missing_ok=True)
        self.env_file.unlink(missing_ok=True)
        companion = self.base / 'argv.native_demand'
        companion.unlink(missing_ok=True)
        test_boot = changes.pop('_test_boot', 'fixture')
        discovered_source = changes.pop('_discovered_source', '')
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
            '/etc/wmeshd/admin-stations.json': str(self.base / 'commissioned.json'),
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
procd_open_instance() { test_instance=$1; }
procd_close_instance() { :; }
procd_append_param() {
    if [ "$1" = env ]; then shift; printf '%s\\n' "$@" >> "$TEST_ENV"; fi
}
procd_set_param() {
    if [ "$1" = command ]; then shift; printf '%s\\0' "$@" > "$TEST_ARGV${test_instance:+.$test_instance}"; fi
}
'''
        script = self.base / 'startup.sh'
        script.write_text(wrapper + '\n' + service + '\nstart_service\n')
        env = dict(os.environ, TEST_BIN=str(self.binary), TEST_ARGV=str(self.argv), TEST_ENV=str(self.env_file), TEST_BOOT_ID=test_boot,
                   TEST_DISCOVER_SOURCE=discovered_source)
        env.update({f'CFG_{k}': v for k, v in cfg.items()})
        result = subprocess.run(['/bin/sh', str(script)], env=env, capture_output=True, text=True)
        argv = self.argv.read_bytes().rstrip(b'\0').decode().split('\0') if self.argv.exists() else []
        return result, argv

    def test_native_demand_companion_is_scoped_and_optional_on_both_roles(self):
        companion = self.base / 'argv.native_demand'
        opts = dict(native_demand_enabled='1', native_demand_interface='private0',
                    native_demand_peer='02:11:22:33:44:55')
        for role, primary in [('root', 'controller'), ('relay', 'agent')]:
            result, argv = self.run_service(role=role)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(argv[1], primary)
            self.assertFalse(companion.exists())
            result, argv = self.run_service(role=role, **opts)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(argv[1], primary)
            self.assertEqual(companion.read_bytes().rstrip(b'\0').decode().split('\0'),
                             [str(self.binary), 'predict-sample', '-native-service-demand',
                              '-publish-native-status', '-continue-on-missing', '-interface',
                              'private0', '-peer', opts['native_demand_peer'], '-samples', '0'])
            for bad in [dict(native_demand_interface='private0 wifi0'),
                        dict(native_demand_peer='ff:ff:ff:ff:ff:ff')]:
                result, argv = self.run_service(role=role, **dict(opts, **bad))
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(argv[1], primary)
                self.assertFalse(companion.exists())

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
        for missing in ('backhaul_radio', 'parent_root_ip'):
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
        self.assertIn('-parent-trial-experimental', argv)
        result, argv = self.run_service(**dict(ready, parent_mode='auto',
                                               backhaul_mlo_ssid='wmesh-mlo',
                                               backhaul_mlo_radios='wifi1 wifi2'))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(argv, [])
        result, argv = self.run_service(**dict(ready, parent_mode='off'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-protocol-v3-experimental', argv)
        result, argv = self.run_service(**dict(ready, parent_mode='observe'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('-protocol-v3-experimental', argv)
        self.assertNotIn('-parent-trial-experimental', argv)

    def test_capable_discovers_only_omitted_source_for_explicit_root(self):
        ready = dict(backhaul_ssid='wmesh-bh', backhaul_radio='wifi2',
                     parent_root_ip='10.77.0.1', parent_source_ip='')
        result, argv = self.run_service(**ready)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('-parent-trial-experimental', argv)
        self.assertIn('-parent-trial-discover-source', argv)
        self.assertNotIn('-parent-trial-source-ip', argv)
        # An explicit source bypasses discovery; explicit auto remains strict.
        result, argv = self.run_service(**dict(ready, parent_source_ip='10.77.0.4',
                                               _discovered_source='10.77.0.3'))
        self.assertEqual(argv[argv.index('-parent-trial-source-ip')+1], '10.77.0.4')
        result, argv = self.run_service(**dict(ready, parent_mode='auto',
                                               _discovered_source='10.77.0.3'))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(argv, [])

    def test_wired_service_exports_ethernet_primary_and_station(self):
        wired = dict(backhaul_route_service='1', backhaul_route_scope='service',
                     backhaul_route_wired_if='eth0.120', backhaul_route_single_if='private-sta',
                     backhaul_route_addr='198.18.80.2/30', backhaul_route_gw='198.18.80.1',
                     backhaul_route_service_target='198.18.88.1:8080',
                     backhaul_route_standby_source='198.18.82.2',
                     backhaul_route_primary_source='198.18.81.2')
        result, argv = self.run_service(**wired)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(argv[1], 'agent')
        env = self.env_file.read_text().splitlines()
        self.assertIn('WMESH_BACKHAUL_ROUTE_WIRED_IF=eth0.120', env)
        self.assertIn('WMESH_BACKHAUL_ROUTE_SINGLE_IF=private-sta', env)
        self.assertIn('WMESH_BACKHAUL_ROUTE_PRIMARY_SOURCE=198.18.81.2', env)
        opt_in = 'WMESH_BACKHAUL_ROUTE_MARKED_RETURN=1'
        self.assertNotIn(opt_in, env)
        enabled = dict(wired, backhaul_route_marked_return='1')
        result, argv = self.run_service(**enabled)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(opt_in, self.env_file.read_text().splitlines())
        for missing in ('backhaul_route_service', 'backhaul_route_wired_if',
                        'backhaul_route_primary_source'):
            with self.subTest(missing=missing):
                result, argv = self.run_service(**dict(enabled, **{missing: ''}))
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(argv, [])
        for conflict in (dict(backhaul_route_scope='default'),
                         dict(backhaul_route_mlo_if='private-mld'),
                         dict(backhaul_route_same_phy='1')):
            with self.subTest(conflict=conflict):
                result, argv = self.run_service(**dict(wired, **conflict))
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(argv, [])

    def test_capable_defers_to_exclusive_route_service(self):
        service = dict(backhaul_route_service='1',
                       backhaul_route_addr='198.18.80.2/30',
                       backhaul_route_gw='198.18.80.1',
                       backhaul_route_mlo_if='private-mld',
                       backhaul_route_single_if='private-sta',
                       backhaul_route_service_target='198.18.80.1:5202',
                       backhaul_route_standby_source='198.18.81.2',
                       parent_root_ip='10.77.0.1', parent_source_ip='10.77.0.3')
        result, argv = self.run_service(**service)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(argv[1], 'agent')
        self.assertNotIn('-parent-trial-experimental', argv)
        self.assertNotIn('-protocol-v3-experimental', argv)
        self.assertIn('WMESH_BACKHAUL_ROUTE_SERVICE=1', self.env_file.read_text().splitlines())
        result, argv = self.run_service(**dict(service, backhaul_route_scope='service'))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('WMESH_BACKHAUL_ROUTE_SCOPE=service', self.env_file.read_text().splitlines())
        repair = dict(service, backhaul_route_scope='service',
                      backhaul_route_primary_source='198.18.82.2',
                      backhaul_route_primary_control='/var/run/private/private-mld',
                      backhaul_route_primary_ssid='my mesh',
                      backhaul_route_primary_mld_address='02:00:00:00:01:00')
        result, argv = self.run_service(**repair)
        self.assertEqual(result.returncode, 0, result.stderr)
        expected = {'WMESH_BACKHAUL_ROUTE_PRIMARY_CONTROL=/var/run/private/private-mld',
                    'WMESH_BACKHAUL_ROUTE_PRIMARY_SSID=my mesh',
                    'WMESH_BACKHAUL_ROUTE_PRIMARY_MLD_ADDRESS=02:00:00:00:01:00'}
        self.assertTrue(expected.issubset(self.env_file.read_text().splitlines()))
        for invalid in (dict(backhaul_route_primary_ssid=''),
                        dict(backhaul_route_primary_source=''),
                        dict(backhaul_route_same_phy='1'),
                        dict(backhaul_route_service='0')):
            result, argv = self.run_service(**dict(repair, **invalid))
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(argv, [])
        result, argv = self.run_service(**dict(service, backhaul_route_scope='typo'))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(argv, [])
        result, argv = self.run_service(**dict(service, parent_mode='auto'))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(argv, [])
        self.assertIn('cannot share route ownership', result.stderr)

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
        self.bindings.write_text('{"boot_id":"fixture","stations":[{"node_id":"' +
                                 'a' * 32 + '","station_mac":"02:00:00:00:00:01"}]}\n')
        self.bindings.chmod(0o600)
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

    def test_malformed_stale_and_insecure_root_binding_fall_back(self):
        root = dict(role='root', parent_station_bindings=str(self.bindings))
        for payload, mode in [('{', 0o600),
                              ('{"boot_id":"previous-boot","stations":[{}]}', 0o600),
                              (self.bindings.read_text(), 0o644)]:
            self.bindings.write_text(payload)
            self.bindings.chmod(mode)
            result, argv = self.run_service(**root)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn('-auto-parent-experimental', argv)
            self.assertIn('preflight failed', result.stderr)

    def test_invalid_relay_witness_or_measurement_falls_back(self):
        ready = dict(backhaul_ssid='wmesh-bh', backhaul_radio='wifi2',
                     parent_root_ip='10.77.0.1', parent_source_ip='10.77.0.3')
        for changed in (dict(parent_source_ip='not-an-ip'),
                        dict(parent_source_ip='10.77.0.1'),
                        dict(parent_measure_ip='10.77.0.2', parent_measure_bytes='8')):
            result, argv = self.run_service(**dict(ready, **changed))
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn('-parent-trial-experimental', argv)
            self.assertIn('preflight failed', result.stderr)

    def test_capable_discovers_commissioned_mapping(self):
        commissioned = self.base / 'commissioned.json'
        commissioned.write_bytes(self.admin_bindings.read_bytes())
        commissioned.chmod(0o600)
        result, argv = self.run_service(role='root')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(argv[argv.index('-parent-admin-stations-file') + 1], str(commissioned))
        result, argv = self.run_service(role='root', parent_station_bindings=str(self.bindings))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('-parent-stations-file', argv)
        self.assertNotIn('-parent-admin-stations-file', argv)
        for mode in ('off', 'observe', None):
            result, argv = self.run_service(role='root', parent_mode=mode)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn('-auto-parent-experimental', argv)
        commissioned.chmod(0o644)
        result, argv = self.run_service(role='root')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-auto-parent-experimental', argv)

    def test_durable_admin_mapping_across_boots_and_revocation(self):
        root = dict(role='root', parent_admin_station_bindings=str(self.admin_bindings))
        for boot in ('first-boot', 'second-boot'):
            result, argv = self.run_service(**dict(root, _test_boot=boot))
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn('-parent-admin-stations-file', argv)
            self.assertNotIn('-parent-stations-file', argv)
        self.agents.write_text('e' * 32 + ' 1 ' + 'b' * 64 + '\n')
        result, argv = self.run_service(**root)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-auto-parent-experimental', argv)
        self.assertIn('preflight failed', result.stderr)
        self.agents.write_text('a' * 32 + ' 1 ' + 'b' * 64 + '\n')
        result, argv = self.run_service(**dict(root, parent_station_bindings=str(self.bindings)))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn('-auto-parent-experimental', argv)
        result, argv = self.run_service(**dict(root, parent_mode='auto', parent_station_bindings=str(self.bindings)))
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(argv, [])


if __name__ == '__main__':
    unittest.main()
