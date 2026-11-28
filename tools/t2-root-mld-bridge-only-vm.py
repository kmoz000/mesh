#!/usr/bin/env python3
"""Rehearse bridge-only guard and detached timeout under OpenWrt ARM64 ash."""

from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile

from test_t2_root_mld_bridge_only_guard import BridgeOnlyGuardTest

ROOT = "/tmp/wmesh-bridge-only-vm"
ARCHIVE = "/tmp/wmesh-bridge-only-vm.tar.gz"
SSH = ["ssh", "-p", "2222", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
       "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
       "-o", "LogLevel=ERROR", "root@127.0.0.1"]
SCP = ["scp", "-O", "-P", "2222", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5",
       "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
       "-o", "LogLevel=ERROR"]


def remote(command, timeout=60):
    r = subprocess.run(SSH + [command], text=True, capture_output=True, timeout=timeout)
    if r.returncode:
        raise RuntimeError(f"VM command failed ({r.returncode}): {command}\n{r.stdout}\n{r.stderr}")
    return r.stdout.strip()


def main():
    fixture = BridgeOnlyGuardTest("test_static_scope_and_syntax")
    fixture.setUp()
    try:
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp)
            dst = folder / Path(ROOT).name
            shutil.copytree(fixture.fixture.root, dst, symlinks=True)
            old = str(fixture.fixture.root).encode()
            for p in dst.rglob("*"):
                if p.is_file() and not p.is_symlink():
                    data = p.read_bytes()
                    if old in data:
                        p.write_bytes(data.replace(old, ROOT.encode()))
            archive = folder / "fixture.tar.gz"
            with tarfile.open(archive, "w:gz") as out:
                out.add(dst, arcname=dst.name)
            remote(f"rm -rf {ROOT} {ARCHIVE}")
            subprocess.run(SCP + [str(archive), f"root@127.0.0.1:{ARCHIVE}"],
                           check=True, capture_output=True, text=True, timeout=20)
            env = (f"PATH={ROOT}/bin:$PATH MOCK_ROOT={ROOT} MOCK_NET={ROOT}/sys/class/net "
                   f"MOCK_LOG={ROOT}/actions SSH_CONNECTION='192.168.24.252 45438 192.168.24.250 22' "
                   "WATCHDOG_SECONDS=30")
            remote(f"tar -xzf {ARCHIVE} -C /tmp")
            started = remote(env + f" sh {ROOT}/bridge-guard.sh start trial")
            if "bridge_only_start=attached" not in started:
                raise RuntimeError(f"start failed: {started}")
            stopped = remote(env + f" sh {ROOT}/bridge-guard.sh stop trial")
            if "bridge_only_stop=restored" not in stopped:
                raise RuntimeError(f"explicit stop failed: {stopped}")
            remote(f"test ! -e {ROOT}/sys/class/net/wmmld0/master && "
                   f"test ! -e {ROOT}/tmp/run/wmeshd-root-mld-bridge-only/active")
            print("PASS OpenWrt ARM64 bridge-only explicit attach/detach")
            remote(f"watch=$(cat {ROOT}/tmp/run/wmeshd-root-mld-bridge-only/watch.ready); "
                   f"kill \"$watch\" 2>/dev/null || :; rm -rf {ROOT}; tar -xzf {ARCHIVE} -C /tmp")
            started = remote(env + f" sh {ROOT}/bridge-guard.sh start trial")
            if "bridge_only_start=attached" not in started:
                raise RuntimeError(f"automatic start failed: {started}")
            remote(f"sleep 33; test ! -e {ROOT}/sys/class/net/wmmld0/master && "
                   f"test ! -e {ROOT}/tmp/run/wmeshd-root-mld-bridge-only/active && "
                   f"test -f {ROOT}/tmp/run/wmeshd-root-mld-bridge-only/stopped", timeout=45)
            print("PASS OpenWrt ARM64 bridge-only detached 30-second watchdog restore")
            remote(f"rm -rf {ROOT} {ARCHIVE}")
    finally:
        fixture.fixture.temp.cleanup()


if __name__ == "__main__":
    main()
