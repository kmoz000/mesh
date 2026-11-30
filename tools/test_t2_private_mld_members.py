"""Disposable Linux sysfs/iw fixture for the T2 private MLD member guard."""

import os
import pathlib
import subprocess
import tempfile
import time
import unittest


SCRIPT = pathlib.Path(__file__).with_name("t2-private-mld-members.sh")


class PrivateMLDTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="private-mld-", dir="/tmp")
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name)
        self.sys = self.root / "sys"
        self.bin = self.root / "bin"
        self.bin.mkdir()
        for phy in ("mld-phy0", "phy2", "phy3", "phy4"):
            d = self.sys / "class/ieee80211" / phy
            d.mkdir(parents=True)
            (d / "name").write_text(phy)
        self._net("wmbhmld0", "mld-phy0", 34, "00:03:7f:12:1b:1b")
        self._net("wmbhsta0", "phy3", 121, "00:03:7f:12:1b:1b")
        self._net("ath1", "phy2", 27, "00:03:7f:12:46:46")
        self._net("ath3", "phy4", 122, "02:03:7f:12:0a:0a")
        self._net("wifi1", "phy2", 25, "00:03:7f:12:46:46")
        self._net("wifi3", "phy4", 30, "00:03:7f:12:0a:0a")
        for n in ("wifi1", "wifi3"):
            (self.sys / "class/net" / n / "mldphy_name").write_text("mld-phy0\n")
        self.stage = self.root / "stage"
        self.boot = self.root / "boot"
        self.boot.write_text("aa11bb22\n")
        self.up = self.root / "uptime"
        self.up.write_text("1000.00 1000.00\n")
        self.sae = self.root / "trial.sae"
        self.sae.write_text("a" * 64 + "\n")
        self.sae.chmod(0o600)
        (self.bin / "iw").write_text("""#!/bin/sh
set -eu
base=$WMESH_SYS_ROOT/class/net
echo "$*" >> "$WMESH_IW_LOG"
if [ "$1" = phy ]; then
 n=$5; p=$2; mkdir "$base/$n"
 echo 300 > "$base/$n/ifindex"
 echo 02:ca:fe:00:00:01 > "$base/$n/address"
 echo 0x1002 > "$base/$n/flags"
 ln -s ../../ieee80211/$p "$base/$n/phy80211"
 ln -s ../wmbhmld0 "$base/$n/master"
 ln -s ../$n "$base/wmbhmld0/lower_$n"
 exit 0
fi
n=$2
case "$3" in
 info)
  case "$n" in cml*) echo 'type managed';; foreignsta) echo 'type managed';; ath1|wifi1) echo 'type AP'; echo 'channel 116 (5580 MHz), width: 80 MHz';; ath3|wifi3) echo 'type AP'; echo 'channel 1 (5955 MHz), width: 320 MHz';; esac
  ;;
 link) echo 'Not connected.';;
 del) rm -f "$base/wmbhmld0/lower_$n"; rm -rf "$base/$n";;
esac
""")
        (self.bin / "wpa_cli").write_text("""#!/bin/sh
case "$*" in *INTERFACES*) echo wmbhsta0;; *STATUS*) printf 'wpa_state=COMPLETED\\nssid=wmesh-bh\\nbssid=02:03:7f:12:dd:df\\nfreq=6595\\n';; esac
""")
        (self.bin / "ip").write_text("""#!/bin/sh
case "$*" in *'route get'*) echo '10.98.98.1 from 10.98.98.2 dev wmbhsta0';; *'addr show'*) :;; esac
""")
        (self.bin / "ping").write_text("#!/bin/sh\nexit 0\n")
        for n in ("iw", "wpa_cli", "ip", "ping"):
            (self.bin / n).chmod(0o755)
        # Model the holder protocol only. The separate Linux hwsim test kills
        # a creator before any member receipt and exercises real kernel cleanup.
        self.holder = self.root / "fixture-holder"
        self.holder.write_text("""#!/bin/sh
set -eu
if [ "$1" = stop ]; then : > release; exit 0; fi
exec 8<>socket.lock; flock -x 8
[ ! -e stop-station ] || exit 0
echo "$$ $(awk '{print $22}' /proc/$$/stat)" >socket.pid
for pair in 'phy2 cml5' 'phy4 cml6'; do
 set -- $pair
 iw phy "$1" interface add "$2" type managed mld_iface wmbhmld0
 echo "300:02:ca:fe:00:00:01:$1" >"$2.identity"
done
echo 1 >socket.ready
while [ ! -e release ]; do sleep .1; done
for n in cml5 cml6; do
 d="$WMESH_SYS_ROOT/class/net/$n"
 [ ! -d "$d" ] || [ "$(cat "$d/address")" != 02:ca:fe:00:00:01 ] || iw dev "$n" del
done
""")
        self.holder.chmod(0o700)
        self.log = self.root / "iw.log"
        self.env = os.environ | {
            "PATH": str(self.bin) + ":" + os.environ["PATH"],
            "WMESH_SYS_ROOT": str(self.sys),
            "WMESH_MLD_STAGE": str(self.stage),
            "WMESH_BOOT_ID_FILE": str(self.boot),
            "WMESH_UPTIME_FILE": str(self.up),
            "WMESH_IW_LOG": str(self.log),
            "WMESH_MLD_HOLDER": str(self.holder),
        }

    def _net(self, name, phy, idx, mac):
        d = self.sys / "class/net" / name
        d.mkdir(parents=True)
        (d / "ifindex").write_text(str(idx))
        (d / "address").write_text(mac)
        (d / "flags").write_text("0x1002")
        (d / "phy80211").symlink_to("../../ieee80211/" + phy)

    def _run(self, *args, ok=True):
        out = subprocess.run(["sh", str(SCRIPT), *args], env=self.env, text=True, capture_output=True, timeout=20)
        if ok:
            self.assertEqual(out.returncode, 0, out.stderr + out.stdout)
        else:
            self.assertNotEqual(out.returncode, 0, out.stderr + out.stdout)
        return out

    def _arm(self, ok=True):
        return self._run("arm", str(self.sae), "camesh-trial-local", "5580", "02:03:7f:12:41:41", "5955", "02:03:7f:12:43:44", ok=ok)

    def test_arm_check_and_owned_cleanup(self):
        self._arm()
        self._run("check")
        self.assertTrue((self.stage / "station.json").exists())
        self._run("cleanup")
        self.assertTrue((self.sys / "class/net/wmbhmld0").exists())
        self.assertFalse((self.sys / "class/net/cml5").exists())
        self.assertFalse((self.sys / "class/net/cml6").exists())
        self.assertNotIn("dev wmbhmld0 del", self.log.read_text())

    def test_foreign_replacement_refuses_cleanup(self):
        self._arm()
        mac = self.sys / "class/net/cml5/address"
        mac.write_text("02:ca:fe:99:99:99")
        self._run("cleanup", ok=False)
        self.assertTrue((self.sys / "class/net/cml5").exists())
        mac.write_text("02:ca:fe:00:00:01")
        self._run("cleanup")

    def test_unrecorded_foreign_member_never_counts_as_restored(self):
        self._arm()
        (self.stage / "cml5.identity").unlink()
        mac = self.sys / "class/net/cml5/address"
        mac.write_text("02:ca:fe:99:99:99")
        self._run("cleanup", ok=False)
        self.assertFalse((self.stage / "restored").exists())
        self.assertTrue(mac.exists())
        self.assertTrue((self.sys / "class/net/wmbhmld0").exists())
        # Simulate the external owner releasing its own replacement.
        subprocess.run(["iw", "dev", "cml5", "del"], env=self.env, check=True)
        self._run("cleanup")

    def test_occupied_spare_phy_rejected_before_stage(self):
        self._net("foreignsta", "phy2", 200, "02:ca:fe:55:55:55")
        self._arm(ok=False)
        self.assertFalse(self.stage.exists())

    def test_watchdog_removes_owned_members_after_deadline(self):
        self._arm()
        self.up.write_text("1181.00 1181.00\n")
        for _ in range(30):
            if (self.stage / "restored").exists():
                break
            time.sleep(0.1)
        self.assertTrue((self.stage / "restored").exists())
        self.assertFalse((self.sys / "class/net/cml5").exists())
        self.assertFalse((self.sys / "class/net/cml6").exists())
        self.assertTrue((self.sys / "class/net/wmbhmld0").exists())

    def test_revoked_owner_blocks_manual_cleanup(self):
        self._arm()
        self.boot.write_text("changed-boot\n")
        self._run("cleanup", ok=False)
        self.assertTrue((self.sys / "class/net/cml5").exists())
        self.boot.write_text("aa11bb22\n")
        self._run("cleanup")


if __name__ == "__main__":
    unittest.main()
