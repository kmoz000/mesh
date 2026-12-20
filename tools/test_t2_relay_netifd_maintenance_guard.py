"""Exercise relay LAN guard rollback across a transient missing bridge."""

import os
from pathlib import Path
import signal
import subprocess
import tempfile
import unittest


GUARD = Path(__file__).with_name("t2-relay-netifd-maintenance-guard.sh").resolve()


class NetifdMaintenanceGuardTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="wmesh-netifd-guard-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / "router"
        self.bin = self.root / "bin"
        self.bin.mkdir(parents=True)
        self.write("etc/config/network", "network.lan.ipaddr=192.168.200.2\n")
        self.write("etc/config/dhcp", "dhcp.lan.start=3\n")
        self.write("usr/sbin/wmeshd", "fixed daemon\n")
        self.write("proc/sys/kernel/random/boot_id", "boot-1\n")
        self.write("sys/class/net/eth0/carrier", "1\n")
        self.write("sys/class/net/eth0/ifindex", "2\n")
        self.write("sys/class/net/wmbhsta0/ifindex", "116\n")
        (self.root / "sys/class/net/br-lan").mkdir(parents=True)
        self.write("brlan", "192.168.200.2/24\n")
        (self.root / "root").mkdir()
        (self.root / "etc/init.d").mkdir(parents=True)
        (self.root / "etc/rc.d").mkdir(parents=True)
        self.install("bin/uci", '''#!/bin/sh
[ "$1" = -q ] && shift
[ "$1" = get ] && [ "$2" = network.lan.ipaddr ] && { echo 192.168.200.2; exit 0; }
exit 1
''')
        self.install("bin/ip", '''#!/usr/bin/env python3
import os,sys
from pathlib import Path
r=Path(os.environ['MOCK_ROUTER']); a=sys.argv[1:]
if a==['-o','-4','addr','show','dev','br-lan']:
    if not (r/'sys/class/net/br-lan').exists(): raise SystemExit(1)
    for x in (r/'brlan').read_text().splitlines():
        print('33: br-lan    inet '+x+' scope global br-lan')
elif a[:3]==['-4','route','get'] and a[3]=='10.98.98.1':
    print('10.98.98.1 dev wmbhsta0 src 10.98.98.2')
elif a[:3]==['-4','route','get'] and a[3]=='10.255.255.38':
    print('10.255.255.38 dev wantastic0 src 10.255.255.39')
elif len(a)==6 and a[:3] in (['-4','addr','add'],['-4','addr','del']) and a[4:]==['dev','br-lan']:
    if not (r/'sys/class/net/br-lan').exists(): raise SystemExit(1)
    rows=(r/'brlan').read_text().splitlines()
    if a[2]=='del':
        if rows and rows[0]==a[3]: rows=[]  # Linux primary deletes same-prefix secondary.
        else: rows.remove(a[3])
    elif a[3] not in rows: rows.append(a[3])
    (r/'brlan').write_text(''.join(x+'\\n' for x in rows))
else: raise SystemExit('unexpected ip '+repr(a))
''')
        self.install("bin/start-stop-daemon", '''#!/bin/sh
while [ "$1" != -p ]; do shift; done
shift; pidfile=$1
/bin/sleep 1000 &
echo $! > "$pidfile"
touch "$(dirname "$pidfile")/watch.ready"
''')
        self.install("bin/ubus", "#!/bin/sh\necho '{\"ipv4-address\":[{\"address\":\"192.168.200.2\"}]}'\n")
        self.install("bin/jsonfilter", "#!/bin/sh\necho 192.168.200.2\n")
        self.env = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ["PATH"],
                        WMESH_LAN_TEST_ROOT=str(self.root), MOCK_ROUTER=str(self.root))
        self.state = self.root / "root/wmesh-netifd-sim"
        self.addCleanup(self.stop_mock_watcher)

    def stop_mock_watcher(self):
        pidfile = self.state / "watch.pid"
        if pidfile.exists():
            try:
                os.kill(int(pidfile.read_text()), signal.SIGTERM)
            except (ValueError, ProcessLookupError):
                pass

    def write(self, name, content):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content)
        return path

    def install(self, name, content):
        path = self.write(name, content)
        path.chmod(0o755)

    def guard(self, action, *args, check=True):
        return subprocess.run(["/bin/sh", str(GUARD), action, "sim", *args], env=self.env,
                              capture_output=True, text=True, timeout=10, check=check)

    def arm(self):
        self.guard("arm", "30")
        self.assertTrue((self.root / "root/wmesh-netifd.active").exists())

    def test_missing_bridge_moves_to_pending_then_restores_and_cleans(self):
        self.arm()
        (self.root / "sys/class/net/br-lan").rmdir()
        self.assertIn("rollback=pending", self.guard("rollback").stdout)
        self.assertFalse((self.root / "root/wmesh-netifd.active").exists())
        self.assertTrue((self.root / "root/wmesh-netifd.pending").exists())
        self.assertTrue((self.root / "etc/rc.d/S14wmesh-netifd-rollback").is_symlink())
        (self.root / "sys/class/net/br-lan").mkdir()
        self.write("brlan", "192.168.200.1/24\n192.168.200.2/24\n")
        self.assertIn("rollback=restored", self.guard("rollback").stdout)
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.2/24\n")
        self.assertFalse((self.root / "root/wmesh-netifd.pending").exists())
        self.assertFalse((self.root / "etc/rc.d/S14wmesh-netifd-rollback").exists())
        self.assertIn("bridge_absent", (self.state / "events").read_text())

    def test_watcher_retries_after_transient_bridge_loss(self):
        self.arm()
        (self.root / "sys/class/net/br-lan").rmdir()
        self.write("brlan", "192.168.200.1/24\n192.168.200.2/24\n")
        self.install("bin/sleep", '''#!/bin/sh
mkdir -p "$MOCK_ROUTER/sys/class/net/br-lan"
exit 0
''')
        self.guard("watch")
        self.assertTrue((self.state / "restored").exists())
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.2/24\n")
        self.assertFalse((self.root / "root/wmesh-netifd.active").exists())
        self.assertFalse((self.root / "root/wmesh-netifd.pending").exists())

    def test_commit_requires_netifd_and_exact_baseline(self):
        self.arm()
        self.assertIn("guard_verified=sim", self.guard("verify").stdout)
        self.assertIn("guard_committed=sim", self.guard("commit").stdout)
        self.assertFalse((self.root / "root/wmesh-netifd.active").exists())
        self.assertFalse((self.root / "etc/rc.d/S14wmesh-netifd-rollback").exists())
        self.assertIn("phase=committed", self.guard("status").stdout)

    def test_boot_rearms_pending_even_if_bridge_absent(self):
        self.arm()
        (self.root / "sys/class/net/br-lan").rmdir()
        self.assertIn("boot_rollback_pending=sim", self.guard("boot").stdout)
        self.assertFalse((self.root / "root/wmesh-netifd.active").exists())
        self.assertTrue((self.root / "root/wmesh-netifd.pending").exists())
        (self.root / "sys/class/net/br-lan").mkdir()
        self.assertIn("rollback=restored", self.guard("rollback").stdout)

    def test_drift_keeps_pending_and_boot_hook(self):
        self.arm()
        self.write("etc/config/dhcp", "changed outside trial\n")
        self.assertIn("rollback=pending", self.guard("rollback").stdout)
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.2/24\n")
        self.assertTrue((self.root / "root/wmesh-netifd.pending").exists())
        self.assertTrue((self.root / "etc/rc.d/S14wmesh-netifd-rollback").exists())
        self.assertIn("config_drift", (self.state / "events").read_text())
        self.guard("rollback", check=False)  # idempotent while unresolved

    def test_unexpected_address_is_not_overwritten(self):
        self.arm()
        self.write("brlan", "192.168.200.9/24\n")
        self.assertIn("rollback=pending", self.guard("rollback").stdout)
        self.assertEqual((self.root / "brlan").read_text(), "192.168.200.9/24\n")
        self.assertFalse((self.root / "root/wmesh-netifd.active").exists())
        self.assertTrue((self.root / "root/wmesh-netifd.pending").exists())
        self.assertIn("address_drift", (self.state / "events").read_text())


if __name__ == "__main__":
    unittest.main()
