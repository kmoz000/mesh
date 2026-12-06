#!/usr/bin/env python3
"""Local SSH/ProxyCommand group lifecycle fixture; no network or T2."""

import importlib.util
import io
import os
from pathlib import Path
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock

SOURCE = Path(__file__).with_name("t2-matched-clock-host-v1.py")
SPEC = importlib.util.spec_from_file_location("clock_host", SOURCE)
HOST = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(HOST)


def local_run(directory: Path):
    run = HOST.Run.__new__(HOST.Run)
    run.out, run.seq = directory, 0
    run.io_lock = threading.Lock()
    run.active_lock = threading.Lock()
    run.spawn_lock = threading.Lock()
    run.active_processes = {}
    run.local_owners = {}
    run.unresolved_local = {}
    run.key = run.hosts = run.hosts39 = Path("/dev/null")
    run.event = mock.Mock()
    return run


def proxy_script(directory: Path, delay: float, append: bool = False, exit_code: int = 0) -> Path:
    script = directory / "local-proxy.py"
    child = (f"import time,sys;time.sleep({delay});sys.stdout.write('late_proxy_tail\\n')"
             if append else f"import time;time.sleep({delay})")
    output = "None" if append else "subprocess.DEVNULL"
    script.write_text(
        "import subprocess,sys\n"
        f"subprocess.Popen([sys.executable,'-c',{child!r}],"
        f" stdin=subprocess.DEVNULL,stdout={output},stderr=subprocess.DEVNULL)\n"
        "sys.stdout.write('local_proxy_reply\\n')\n"
        f"sys.exit({exit_code})\n")
    return script


class GroupGrace(unittest.TestCase):
    def test_transient_proxy_descendant_settles_before_success(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            run = local_run(base)
            script = proxy_script(base, 0.3, append=True)
            with mock.patch.object(HOST, "ssh_argv", return_value=[sys.executable, str(script)]):
                raw = run.call("relay", "before-boot", "true", timeout=5)
            self.assertEqual(raw, b"local_proxy_reply\nlate_proxy_tail\n")
            self.assertFalse(run.unresolved_local)
            self.assertFalse(run.active_processes)
            self.assertTrue(HOST.group_gone(next(iter(run.local_owners))))

    def test_nonzero_remote_ping_loss_settles_proxy_before_reporting_rc(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            run = local_run(base)
            script = proxy_script(base, 0.3, append=True, exit_code=1)
            with mock.patch.object(HOST, "ssh_argv", return_value=[sys.executable, str(script)]), \
                 mock.patch.object(HOST.os, "killpg", wraps=os.killpg) as kill:
                with self.assertRaisesRegex(HOST.ClockError, r"ssh_failed:001-relay-monitor-wired:1"):
                    run.call("relay", "monitor-wired", "true", timeout=5)
            self.assertEqual((base / "001-relay-monitor-wired.stdout").read_bytes(),
                             b"local_proxy_reply\nlate_proxy_tail\n")
            self.assertFalse(run.unresolved_local)
            self.assertTrue(HOST.group_gone(next(iter(run.local_owners))))
            self.assertFalse(any(call.args[1] == HOST.signal.SIGKILL for call in kill.call_args_list))

    def test_persistent_proxy_descendant_remains_inconclusive_without_signal(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            run = local_run(base)
            script = proxy_script(base, 4.0)
            with mock.patch.object(HOST, "ssh_argv", return_value=[sys.executable, str(script)]), \
                 mock.patch.object(HOST.os, "killpg", wraps=os.killpg) as kill:
                with self.assertRaisesRegex(HOST.ClockError, "ssh_local_unresolved"):
                    run.call("relay", "before-boot", "true", timeout=5)
                self.assertFalse(any(call.args[1] == HOST.signal.SIGKILL for call in kill.call_args_list))
            self.assertTrue(run.unresolved_local)
            pgid = next(iter(run.unresolved_local))
            end = time.monotonic() + 5
            while time.monotonic() < end and not HOST.group_gone(pgid):
                time.sleep(0.1)
            self.assertTrue(HOST.group_gone(pgid))

    def test_ps_failure_never_counts_as_clean(self):
        with mock.patch.object(HOST, "local_group_members", side_effect=HOST.ClockError("ps_unreadable")):
            with self.assertRaisesRegex(HOST.ClockError, "ps_unreadable"):
                HOST.wait_local_group_quiescent(999999, seconds=0.2)


if __name__ == "__main__":
    unittest.main()
