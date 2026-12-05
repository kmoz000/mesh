"""Lightweight identity/read-error checks for the source-only rescue draft."""

import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("t2-root-eth0-rescue-51.sh")
BASE = """-N zone_wan_input
-A zone_wan_input -m comment --comment "!fw3: Custom wan input rule chain" -j input_wan_rule
-A zone_wan_input -s 192.168.24.252/32 -d 192.168.24.250/32 -p tcp -m tcp --dport 22 -m comment --comment "!fw3: wmesh_relay_underlay_ssh" -j ACCEPT
-A zone_wan_input -m conntrack --ctstate DNAT -m comment --comment "!fw3: Accept port redirections" -j ACCEPT
-A zone_wan_input -j MINIUPNPD
-A zone_wan_input -m comment --comment "!fw3" -j zone_wan_src_REJECT
"""
TAG = "wmesh-root-eth0-rescue-51-20261205"
OWNED = f'-A zone_wan_input -i eth0 -s 192.168.24.245/32 -m mac --mac-source 00:03:7f:ba:db:af -d 192.168.24.250/32 -p tcp -m tcp --dport 22001 -m conntrack --ctstate NEW -m comment --comment "{TAG}" -j ACCEPT\n'


class RescueChainTest(unittest.TestCase):
    def run_case(self, chain: str, action: str, check_ok: bool = True, read_error: bool = False):
        with tempfile.TemporaryDirectory() as root:
            root = Path(root)
            bindir = root / "bin"
            bindir.mkdir()
            mock = bindir / "iptables"
            mock.write_text("""#!/bin/sh
if [ "$1 $2 $3" = '-w 2 -S' ]; then
  [ "$MOCK_READ_ERROR" = no ] || exit 4
  cat "$MOCK_CHAIN"
elif [ "$1 $2 $3" = '-w 2 -C' ]; then
  [ "$MOCK_CHECK_OK" = yes ]
else
  exit 9
fi
""")
            mock.chmod(0o755)
            chain_path = root / "chain"
            chain_path.write_text(chain)
            prefix = SCRIPT.read_text().split('case "$action" in\n', 1)[0]
            prefix = prefix.replace('boot=$(cat /proc/sys/kernel/random/boot_id)', 'boot=mock-boot')
            source = prefix + f"\nchain_sha={hashlib.sha256(BASE.encode()).hexdigest()}\n{action}\n"
            env = os.environ | {
                "PATH": f"{bindir}:{os.environ['PATH']}",
                "MOCK_CHAIN": str(chain_path),
                "MOCK_CHECK_OK": "yes" if check_ok else "no",
                "MOCK_READ_ERROR": "yes" if read_error else "no",
            }
            return subprocess.run(["sh", "-c", source], env=env, text=True, capture_output=True)

    def test_exact_baseline_accepted(self):
        self.assertEqual(self.run_case(BASE, "chain_baseline").returncode, 0)

    def test_extra_wan_allow_rejected(self):
        changed = BASE.replace("-A zone_wan_input -j MINIUPNPD", "-A zone_wan_input -j ACCEPT\n-A zone_wan_input -j MINIUPNPD")
        self.assertNotEqual(self.run_case(changed, "chain_baseline").returncode, 0)

    def test_exact_owned_rule_proves_original_remainder(self):
        chain = BASE.replace("-A zone_wan_input -s 192.168.24.252", OWNED + "-A zone_wan_input -s 192.168.24.252")
        self.assertEqual(self.run_case(chain, "chain_owned").returncode, 0)
        self.assertNotEqual(self.run_case(chain.replace("-j MINIUPNPD", "-j ACCEPT"), "chain_owned").returncode, 0)

    def test_owned_rule_after_wan_reject_is_not_effective(self):
        self.assertNotEqual(self.run_case(BASE + OWNED, "chain_owned").returncode, 0)

    def test_ambiguous_tag_or_xtables_read_error_never_looks_absent(self):
        chain = BASE + OWNED
        self.assertNotEqual(self.run_case(chain, "[ \"$(rule_state)\" = absent ]", check_ok=False).returncode, 0)
        self.assertNotEqual(self.run_case(BASE, "[ \"$(rule_state)\" = absent ]", read_error=True).returncode, 0)


if __name__ == "__main__":
    unittest.main()
