#!/usr/bin/env python3
"""Local fault injection for SSH caller launch identity failure; no network."""
import importlib.util
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

SOURCE = Path(__file__).with_name("test_t2_matched_service_inert_stage_ssh_loss_host.py")
spec = importlib.util.spec_from_file_location("ssh_loss_host", SOURCE)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class CallerIdentityFailureTest(unittest.TestCase):
    @staticmethod
    def shell_env(root: Path):
        selected = shutil.which("gstat") or shutil.which("stat")
        assert selected
        bindir = root / "bin"
        bindir.mkdir()
        shim = bindir / "stat"
        binary = shlex.quote(selected)
        shim.write_text("#!/bin/sh\n"
                        "if [ \"$1\" = -c ] && [ \"$2\" = '%u:%a:%h' ]; then\n"
                        "  shift 2\n  exec " + binary + " -c '0:%a:%h' \"$@\"\n"
                        "fi\nexec " + binary + ' "$@"\n')
        shim.chmod(0o700)
        return {**os.environ, "PATH": str(bindir) + os.pathsep + os.environ["PATH"]}

    def test_release_and_finally_markers_are_private_and_exactly_cleaned(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            env = self.shell_env(root)
            names = {module.READY: root / "ready", module.RELEASE: root / "release",
                     module.COMPLETED: root / "completed"}
            release = module.release_command().replace(module.RELEASE, str(names[module.RELEASE]))
            made = subprocess.run(["sh", "-c", "umask 022; " + release],
                                  capture_output=True, text=True, env=env)
            self.assertEqual(made.returncode, 0, made.stderr)
            marker = names[module.RELEASE]
            self.assertFalse(marker.is_symlink())
            self.assertEqual(marker.stat().st_mode & 0o777, 0o600)
            self.assertEqual(marker.stat().st_nlink, 1)
            again = module.release_command(if_absent=True).replace(module.RELEASE, str(marker))
            self.assertEqual(subprocess.run(["sh", "-c", again], env=env).returncode, 0)
            for source, path in names.items():
                if source != module.RELEASE:
                    path.write_text("owned\n")
                    path.chmod(0o600)
            cleanup = module.marker_cleanup_command(require_all=True)
            for source, path in names.items():
                cleanup = cleanup.replace(source, str(path))
            checked = subprocess.run(["sh", "-c", cleanup], capture_output=True,
                                     text=True, env=env)
            self.assertEqual(checked.returncode, 0, checked.stderr)
            self.assertTrue(all(not path.exists() for path in names.values()))

    def test_marker_cleanup_refuses_symlink(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            env = self.shell_env(root)
            target = root / "foreign"
            target.write_text("keep\n")
            link = root / "ready"
            link.symlink_to(target)
            cleanup = module.marker_cleanup_command(require_all=True)
            cleanup = cleanup.replace(module.READY, str(link))
            cleanup = cleanup.replace(module.RELEASE, str(root / "release"))
            cleanup = cleanup.replace(module.COMPLETED, str(root / "completed"))
            checked = subprocess.run(["sh", "-c", cleanup], capture_output=True,
                                     text=True, env=env)
            self.assertNotEqual(checked.returncode, 0)
            self.assertTrue(link.is_symlink())
            self.assertEqual(target.read_text(), "keep\n")

    def test_qemu_admission_command_has_no_nul_and_shell_parses(self):
        command = module.qemu_admission_command()
        self.assertNotIn("\x00", command)
        self.assertIn("tr '\\000' '\\n'", command)
        parsed = subprocess.run(["sh", "-n"], input=command, text=True,
                                capture_output=True, check=False)
        self.assertEqual(parsed.returncode, 0, parsed.stderr)

    def test_nul_rejected_before_popen(self):
        with patch.object(module.subprocess, "Popen") as launched:
            with self.assertRaisesRegex(RuntimeError, "ssh_command_contains_nul"):
                module.checked_start(["ssh", "bad\x00command"],
                                     stdin=subprocess.DEVNULL,
                                     stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE)
            launched.assert_not_called()

    def test_unreadable_proc_after_popen_kills_and_reaps_exact_child(self):
        created = []
        real_popen = subprocess.Popen

        def record(*args, **kwargs):
            child = real_popen(*args, **kwargs)
            created.append(child)
            return child

        with patch.object(module.subprocess, "Popen", side_effect=record), \
             patch.object(module, "proc_pair", side_effect=OSError("injected_proc_read")):
            with self.assertRaisesRegex(OSError, "injected_proc_read"):
                module.checked_start(["/bin/sleep", "60"],
                                     stdin=subprocess.DEVNULL,
                                     stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE)
        self.assertEqual(len(created), 1)
        self.assertIsNotNone(created[0].poll())
        self.assertTrue(created[0].stdout.closed)
        self.assertTrue(created[0].stderr.closed)


if __name__ == "__main__":
    unittest.main()
