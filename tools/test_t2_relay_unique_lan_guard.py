"""Mock the relay's exact LAN-only trial and its timed/boot rollback paths."""

import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import time
import unittest


GUARD = Path(__file__).with_name("t2-relay-unique-lan-guard.sh").resolve()


class RelayLANGuardTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="wmesh-lan-")
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name)
        self.root = self.base / "router"
        self.bin = self.root / "bin"
        self.bin.mkdir(parents=True)
        (self.root / "root").mkdir()
        self.write("etc/config/network", "network.lan.ipaddr=192.168.200.1\n")
        self.write("etc/config/dhcp", "dhcp.lan.start=2\ndhcp.lan.limit=250\ndhcp.lan.ignore=0\ndhcp.lan.dhcpv6=server\ndhcp.lan.ra=server\n")
        self.write("usr/sbin/wmeshd", "test daemon\n")
        self.write("proc/sys/kernel/random/boot_id", "relay-test-boot\n")
        self.write("proc/uptime", "100.00 100.00\n")
        self.write("sys/class/net/eth0/carrier", "1\n")
        self.write("sys/class/net/eth0/ifindex", "2\n")
        self.write("sys/class/net/wmbhsta0/ifindex", "116\n")
        self.write("sys/class/net/eth5/carrier", "0\n")
        self.write("brlan", "192.168.200.1/24\n")
        (self.root / "etc/init.d").mkdir(parents=True, exist_ok=True)
        (self.root / "etc/rc.d").mkdir(parents=True, exist_ok=True)
        self.install("etc/init.d/dnsmasq", "#!/bin/sh\nexit 0\n")
        self.install("etc/init.d/odhcpd", "#!/bin/sh\nexit 0\n")
        self.install("bin/ip", '''#!/usr/bin/env python3
import os,sys
from pathlib import Path
r=Path(os.environ['MOCK_ROUTER']); a=sys.argv[1:]
if a==['-o','-4','addr','show','dev','br-lan']:
    for x in (r/'brlan').read_text().splitlines(): print('33: br-lan    inet '+x+' scope global br-lan')
elif a==['-o','-4','addr','show','dev','wmbhsta0']:
    print('116: wmbhsta0    inet 10.98.98.2/30 scope global wmbhsta0')
elif a==['route','show','default']:
    print('default via 192.168.24.1 dev eth0')
elif a[:2]==['route','get'] and a[2]=='10.255.255.38':
    print('10.255.255.38 dev wantastic0 src 10.255.255.39')
elif a[:2]==['route','get'] and a[2]=='10.98.98.1':
    print('10.98.98.1 dev wmbhsta0 src 10.98.98.2')
elif a==['-o','link','show','dev','eth1']:
    print('2: eth1: <BROADCAST> state DOWN')
elif len(a)==6 and a[:3]==['-4','addr','add'] and a[4:]==['dev','br-lan']:
    xs=[x for x in (r/'brlan').read_text().splitlines() if x]; xs.append(a[3]); (r/'brlan').write_text('\\n'.join(xs)+'\\n')
elif len(a)==6 and a[:3]==['-4','addr','del'] and a[4:]==['dev','br-lan']:
    xs=(r/'brlan').read_text().splitlines()
    # Linux deletes same-prefix secondary IPv4 addresses with their primary.
    if xs and xs[0]==a[3]: xs=[]
    else: xs.remove(a[3])
    (r/'brlan').write_text('\\n'.join(xs)+'\\n' if xs else '')
else: raise SystemExit('unexpected ip '+repr(a))
''')
        self.install("bin/uci", '''#!/usr/bin/env python3
import os,sys
from pathlib import Path
r=Path(os.environ['MOCK_ROUTER']); a=[x for x in sys.argv[1:] if x!='-q']
if a[0]=='commit': raise SystemExit(0)
key=a[-1].split('=')[0]; p=r/'etc/config'/key.split('.')[0]
rows=dict(x.split('=',1) for x in p.read_text().splitlines())
if a[0]=='get': print(rows[key])
elif a[0]=='set':
    rows[key]=a[-1].split('=',1)[1]
    p.write_text(''.join(k+'='+v+'\\n' for k,v in rows.items()))
else: raise SystemExit(2)
''')
        self.install("bin/wpa_cli", "#!/bin/sh\nprintf 'wpa_state=COMPLETED\\nbssid=02:03:7f:12:dd:df\\n'\n")
        self.install("bin/hostapd_cli", "#!/bin/sh\n[ ! -e \"$MOCK_ROUTER/hostapd_fail\" ]\n")
        self.install("bin/ping", "#!/bin/sh\nexit 0\n")
        self.install("bin/start-stop-daemon", '''#!/bin/sh
while [ "$1" != -p ]; do shift; done
shift; pidfile=$1
while [ "$1" != -- ]; do shift; done
shift
/bin/sh "$@" >/dev/null 2>&1 &
echo $! > "$pidfile"
''')
        self.env = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ["PATH"],
                        MOCK_ROUTER=str(self.root), WMESH_LAN_TEST_ROOT=str(self.root),
                        WMESH_LAN_TEST_DAEMON_SHA=hashlib.sha256(b"test daemon\n").hexdigest())

    def write(self, path, content):
        p = self.root / path
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(content)
        return p

    def install(self, path, content):
        p = self.write(path, content)
        p.chmod(0o755)

    def guard(self, action, *args, env=None, check=True):
        return subprocess.run(["/bin/sh", str(GUARD), action, "sim", *args],
                              env=env or self.env, capture_output=True, text=True,
                              timeout=15, check=check)

    def start(self, profile="full"):
        env = dict(self.env, WMESH_LAN_APPLY="YES", WMESH_LAN_PROFILE=profile)
        self.guard("start", "30", env=env)
        state = self.root / "root/wmesh-lan-sim"
        self.assertTrue((state / "active").exists())
        return state

    def test_preflight_start_and_explicit_restore(self):
        self.assertIn("preflight=ok", self.guard("preflight").stdout)
        state = self.start()
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.2/24\n")
        self.assertTrue((self.root / "etc/rc.d/S14wmesh-relay-lan-rollback").is_symlink())
        self.assertIn("restored=sim", self.guard("restore").stdout)
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.1/24\n")
        self.assertTrue((state / "restored").exists())
        self.assertFalse((self.root / "etc/rc.d/S14wmesh-relay-lan-rollback").exists())

    def test_boot_restores_files_before_network_starts(self):
        state = self.start()
        self.write("proc/sys/kernel/random/boot_id", "new-boot\n")
        self.assertIn("boot_restored=sim", self.guard("boot").stdout)
        self.assertEqual((self.root / "etc/config/network").read_text(),
                         (state / "network").read_text())
        self.assertTrue((state / "boot_restored").exists())
        self.assertFalse((self.root / "etc/rc.d/S14wmesh-relay-lan-rollback").exists())

    def test_detached_deadline_restores_without_caller(self):
        state = self.start()
        self.write("proc/uptime", "131.00 131.00\n")
        deadline = time.monotonic() + 4
        while not (state / "restored").exists() and time.monotonic() < deadline:
            time.sleep(0.1)
        self.assertTrue((state / "restored").exists())
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.1/24\n")
        self.assertIn("watch_abort=deadline", (state / "events").read_text())

    def test_commit_requires_gate_and_keeps_unique_config(self):
        state = self.start()
        self.assertIn("commit_gate", self.guard("commit", check=False).stderr)
        self.assertIn("committed=sim", self.guard("commit", env=dict(self.env, WMESH_LAN_COMMIT="YES")).stdout)
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.2/24\n")
        self.assertTrue((state / "committed").exists())
        self.assertIn("active=no restored=no committed=yes", self.guard("status").stdout)
        self.assertFalse((self.root / "etc/rc.d/S14wmesh-relay-lan-rollback").exists())

    def test_address_only_preserves_dhcp_and_restores(self):
        before = (self.root / "etc/config/dhcp").read_bytes()
        state = self.start("address-only")
        self.assertEqual((state / "profile").read_text(), "address-only\n")
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.2/24\n")
        self.assertEqual((self.root / "etc/config/dhcp").read_bytes(), before)
        self.assertIn("active=yes", self.guard("status").stdout)
        self.assertIn("restored=sim", self.guard("restore").stdout)
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.1/24\n")
        self.assertEqual((self.root / "etc/config/dhcp").read_bytes(), before)
        self.assertIn("active=no restored=yes", self.guard("status").stdout)

    def test_local_dhcp_excludes_router_address_and_restores(self):
        before = (self.root / "etc/config/dhcp").read_bytes()
        state = self.start("local-dhcp")
        self.assertEqual((state / "profile").read_text(), "local-dhcp\n")
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.2/24\n")
        self.assertIn("dhcp.lan.start=3\n", (self.root / "etc/config/dhcp").read_text())
        self.assertIn("dhcp.lan.limit=249\n", (self.root / "etc/config/dhcp").read_text())
        self.assertIn("restored=sim", self.guard("restore").stdout)
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.1/24\n")
        self.assertEqual((self.root / "etc/config/dhcp").read_bytes(), before)

    def test_rejects_connected_client_and_apply_without_gate(self):
        self.write("sys/class/net/eth5/carrier", "1\n")
        self.assertIn("client_port_in_use", self.guard("preflight", check=False).stderr)
        self.write("sys/class/net/eth5/carrier", "0\n")
        self.assertIn("apply_gate", self.guard("start", "30", check=False).stderr)

    def test_rejects_unreadable_client_inventory(self):
        self.write("hostapd_fail", "1\n")
        self.assertIn("client_inventory_unavailable", self.guard("preflight", check=False).stderr)


if __name__ == "__main__":
    unittest.main()
