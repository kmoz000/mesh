"""Disposable host-only process-group and signal fixture; never contacts T2."""
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest
import secrets

SOURCE = Path(__file__).with_name("t2-matched-clock-host-v1.py").resolve()

def receipt_owner(path: Path):
    if not path.exists():
        return None
    for line in path.read_text().splitlines():
        try:
            row = json.loads(line)
        except json.JSONDecodeError:
            continue
        if row.get("event") == "local_ssh_spawn":
            return row
    return None

def group_exists(pgid: int) -> bool:
    try:
        os.killpg(pgid, 0)
    except ProcessLookupError:
        return False
    return True

def proc_identity(pid: int):
    try:
        stat = Path(f"/proc/{pid}/stat").read_text()
        close = stat.rfind(")")
        if close < 0 or not stat.startswith(str(pid) + " ("):
            raise AssertionError("fixture proc stat shape")
        fields = stat[close + 1:].split()
        if len(fields) < 20 or not fields[19].isdecimal():
            raise AssertionError("fixture proc start shape")
        return int(fields[19]), Path(f"/proc/{pid}/cmdline").read_bytes()
    except FileNotFoundError:
        return None

def fixture_cmdline(token: str) -> bytes:
    return b"\0".join((os.fsencode(sys.executable), b"-c", b"import time; time.sleep(10)",
                         b"--clock-fixture", token.encode())) + b"\0"

def matching_fixture_pids(token: str) -> tuple[int, ...]:
    needle = token.encode()
    result = []
    for entry in Path("/proc").iterdir():
        if not entry.name.isdecimal():
            continue
        try:
            cmdline = (entry / "cmdline").read_bytes()
        except FileNotFoundError:
            continue
        if needle in cmdline:
            if cmdline != fixture_cmdline(token):
                raise AssertionError("fixture nonce in foreign cmdline")
            result.append(int(entry.name))
    return tuple(sorted(result))

def kill_exact_fixture(owner: dict, identity: tuple[int, bytes], token: str) -> None:
    pid, pgid = owner["pid"], owner["pgid"]
    if pid <= 1 or pgid != pid or identity[1] != fixture_cmdline(token):
        return
    if not hasattr(os, "pidfd_open") or not hasattr(signal, "pidfd_send_signal"):
        return
    try:
        fd = os.pidfd_open(pid)
    except ProcessLookupError:
        return
    try:
        if proc_identity(pid) != identity or os.getpgid(pid) != pgid:
            return
        signal.pidfd_send_signal(fd, signal.SIGKILL)
    except ProcessLookupError:
        pass
    finally:
        os.close(fd)

CHILD = r'''
import importlib.util, pathlib, signal, sys, threading
spec=importlib.util.spec_from_file_location("clock_host", __SOURCE__)
host=importlib.util.module_from_spec(spec); spec.loader.exec_module(host)
run=host.Run.__new__(host.Run)
run.out=pathlib.Path(__OUT__); run.seq=0
run.io_lock=threading.Lock(); run.event_lock=threading.Lock()
run.active_lock=threading.Lock(); run.spawn_lock=threading.Lock()
run.active_processes={}; run.local_owners={}; run.unresolved_local={}
run.key=run.hosts=run.hosts39=pathlib.Path("/dev/null")
host.ssh_argv=lambda *args: [sys.executable,"-c","import time; time.sleep(10)",
                              "--clock-fixture",__TOKEN__]
def abort(signum, frame):
    signal.signal(signal.SIGTERM, signal.SIG_IGN)
    raise host.SignalAbort("TERM")
signal.signal(signal.SIGTERM, abort)
try:
    run.call("root", "fault", "inert")
except host.SignalAbort:
    run.audit_local_terminal("fault")
    sys.exit(2)
sys.exit(3)
'''

class RealLocalGroup(unittest.TestCase):
    @unittest.skipUnless(sys.platform.startswith("linux"), "requires Linux /proc and pidfd")
    def test_sigterm_during_registered_ssh_drains_group(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)
            script = path / "child.py"
            token = secrets.token_hex(16)
            script.write_text(CHILD.replace("__SOURCE__", repr(str(SOURCE)))
                              .replace("__OUT__", repr(directory)).replace("__TOKEN__", repr(token)))
            child = subprocess.Popen([sys.executable, str(script)], start_new_session=True,
                                     stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
            owner = None
            identity = None
            try:
                deadline = time.monotonic() + 5
                while time.monotonic() < deadline and child.poll() is None:
                    owner = receipt_owner(path / "events.jsonl")
                    if owner:
                        break
                    time.sleep(0.05)
                self.assertIsNotNone(owner, "child never registered SSH")
                self.assertEqual(owner["pid"], owner["pgid"])
                identity = proc_identity(owner["pid"])
                self.assertIsNotNone(identity, "fixture process died before identity capture")
                self.assertGreater(identity[0], 0)
                self.assertEqual(identity[1], fixture_cmdline(token))
                child.send_signal(signal.SIGTERM)
                self.assertEqual(child.wait(timeout=8), 2)
                with self.assertRaises(ProcessLookupError):
                    os.killpg(owner["pgid"], 0)
            finally:
                if child.poll() is None:
                    child.kill()
                    child.wait(timeout=3)
                owner = owner or receipt_owner(path / "events.jsonl")
                if owner is not None and identity is not None:
                    kill_exact_fixture(owner, identity, token)
                # Missing owner/identity never authorizes a signal. Independently
                # scan the unique fixture cmdline until the finite 10s child exits.
                until = time.monotonic() + 12
                while time.monotonic() < until:
                    if not matching_fixture_pids(token) and (owner is None or not group_exists(owner["pgid"])):
                        break
                    time.sleep(0.1)
                self.assertEqual(matching_fixture_pids(token), (), "fixture child unresolved")
                if owner is not None:
                    self.assertFalse(group_exists(owner["pgid"]), "fixture SSH group unresolved")

if __name__ == "__main__":
    unittest.main()
