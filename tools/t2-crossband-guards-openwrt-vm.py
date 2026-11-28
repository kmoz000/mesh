#!/usr/bin/env python3
"""Run mocked cross-band guard lifecycle under disposable OpenWrt ARM64 ash.

Requires the existing vlab VM SSH listener on 127.0.0.1:2222. The mocked
sysfs and command wrappers exercise shell/watchdog behavior, not QSDK radios.
"""

from pathlib import Path
import os
import shutil
import subprocess
import tarfile
import tempfile

from test_t2_root_crossband_rearm_guarded import RearmGuardTest
from test_t2_relay_crossband_cleanup_guard import CleanupGuardTest

ROOT = "/tmp/wmesh-mlo-root-vm"
RELAY = "/tmp/wmesh-mlo-relay-vm"
SSH = ["ssh", "-p", "2222", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
       "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
       "-o", "LogLevel=ERROR", "root@127.0.0.1"]
SCP = ["scp", "-O", "-P", "2222", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
       "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
       "-o", "LogLevel=ERROR"]


def remote(command):
    r = subprocess.run(SSH + [command], text=True, capture_output=True, timeout=60)
    if r.returncode:
        raise RuntimeError(f"VM command failed ({r.returncode}): {command}\n{r.stdout}\n{r.stderr}")
    return r.stdout.strip()


def fixture(test, dst, where):
    shutil.copytree(test.root, dst, symlinks=True)
    original = str(test.root)
    for p in dst.rglob("*"):
        if p.is_file() and not p.is_symlink():
            raw = p.read_bytes()
            if original.encode() in raw:
                p.write_bytes(raw.replace(original.encode(), where.encode()))
    return dst


def main():
    root = RearmGuardTest("test_static_scope_and_syntax")
    relay = CleanupGuardTest("test_missing_links_restores_snapshot")
    root.setUp()
    relay.setUp()
    try:
        root.prepare_start_mock()
        for p in root.run_dir.iterdir():
            p.unlink()
        root.run_dir.rmdir()
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp)
            fixture(root, folder / "root", ROOT)
            fixture(relay, folder / "relay", RELAY)
            archive = folder / "fixtures.tar.gz"
            with tarfile.open(archive, "w:gz") as tar:
                tar.add(folder / "root", arcname=Path(ROOT).name)
                tar.add(folder / "relay", arcname=Path(RELAY).name)
            remote(f"rm -rf {ROOT} {RELAY} /tmp/wmesh-mlo-guards-vm.tar.gz")
            subprocess.run(SCP + [str(archive), "root@127.0.0.1:/tmp/wmesh-mlo-guards-vm.tar.gz"],
                           check=True, capture_output=True, text=True, timeout=20)
            remote("tar -xzf /tmp/wmesh-mlo-guards-vm.tar.gz -C /tmp")
            root_env = (f"PATH={ROOT}/bin:$PATH MOCK_ROOT={ROOT} MOCK_NET={ROOT}/sys/class/net "
                        f"MOCK_LOG={ROOT}/actions SSH_CONNECTION='192.168.24.252 53211 192.168.24.250 22' "
                        "WATCHDOG_SECONDS=30")
            root_start = remote(root_env + f" sh {ROOT}/guard.sh start trial")
            if "result=both_bsses_enabled_association_unverified" not in root_start:
                raise RuntimeError(f"root start did not report enabled BSSes: {root_start}")
            root_stop = remote(root_env + f" sh {ROOT}/guard.sh stop trial")
            if "stop_result=bsses_removed_mld_netdevs_retained" not in root_stop:
                raise RuntimeError(f"root stop did not report restoration: {root_stop}")
            remote(f"test -f {ROOT}/tmp/run/wmeshd-root-crossband-rearm/stopped && "
                   f"test ! -e {ROOT}/sys/class/net/wmmld0/master && "
                   f"test -e {ROOT}/sys/class/net/wmml1 && test -e {ROOT}/sys/class/net/wmml3")
            remote(f"watch=$(cat {ROOT}/tmp/run/wmeshd-root-crossband-rearm/ready); "
                   f"kill \"$watch\" 2>/dev/null || :; rm -rf {ROOT} {RELAY}; "
                   "tar -xzf /tmp/wmesh-mlo-guards-vm.tar.gz -C /tmp")
            root_auto = remote(root_env + f" sh {ROOT}/guard.sh start trial")
            if "result=both_bsses_enabled_association_unverified" not in root_auto:
                raise RuntimeError(f"root automatic-watchdog start failed: {root_auto}")
            remote(f"sleep 33; test ! -e {ROOT}/tmp/run/wmeshd-root-crossband-rearm/active && "
                   f"test -f {ROOT}/tmp/run/wmeshd-root-crossband-rearm/stopped && "
                   f"test ! -e {ROOT}/sys/class/net/wmmld0/master")
            relay_env = (f"PATH={RELAY}/bin:$PATH MOCK_ROOT={RELAY} MOCK_NET={RELAY}/sys/class/net "
                         f"MOCK_LOG={RELAY}/actions MOCK_UCI={RELAY}/uci")
            relay_run = remote("echo $$ > " + RELAY + "/tmp/run/wmeshd-relay-crossband-cleanup-v1/ready; "
                               + relay_env + f" sh {RELAY}/guard.sh activate trial; "
                               + relay_env + f" sh {RELAY}/guard.sh stop trial")
            if "association_trial_active=yes route_handoff=disabled" not in relay_run or \
               "cleanup_result=links_removed_daemon_and_config_restored_fallback_verified" not in relay_run:
                raise RuntimeError(f"relay activation/rollback incomplete: {relay_run}")
            remote(f"test -f {RELAY}/tmp/run/wmeshd-relay-crossband-cleanup-v1/restored && "
                   f"test \"$(cat {RELAY}/uci/backhaul_route_addr)\" = 10.98.98.2/30")
            print("PASS OpenWrt ARM64 ash root watcher/start/stop, parent bridge restore")
            print("PASS OpenWrt ARM64 ash root automatic 30-second watchdog expiry/restore")
            print("PASS OpenWrt ARM64 ash relay route-disable activation and snapshot cleanup")
            remote(f"watch=$(cat {ROOT}/tmp/run/wmeshd-root-crossband-rearm/ready); "
                   f"kill \"$watch\" 2>/dev/null || :; "
                   f"rm -rf {ROOT} {RELAY} /tmp/wmesh-mlo-guards-vm.tar.gz")
    finally:
        root.temp.cleanup()
        relay.temp.cleanup()


if __name__ == "__main__":
    main()
