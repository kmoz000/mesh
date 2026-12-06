#!/usr/bin/env python3
"""Pure prefix archive admission tests; no SSH or device access."""
import importlib.util
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

HERE = Path(__file__).parent
ARCHIVE = HERE / "t2-relay51-rsyslog-prefix-archive-v1.py"
spec = importlib.util.spec_from_file_location("prefix_archive", ARCHIVE)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
EVIDENCE = HERE / "t2-relay51-rsyslog-prefix-captured-receipt.txt"
BOOT = "93863bf9-8cc2-4707-9277-6dede153739b"
PINS = {"boot": BOOT, "dev": 17, "ino": 15751, "pid": 1521, "start": 2057, "fd": 11}


class PrefixArchive(unittest.TestCase):
    def test_inert_cli_before_output_or_ssh(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "absent"
            result = subprocess.run([sys.executable, str(ARCHIVE), "--out", str(out),
                                     "--key", "/absent/key", "--known-hosts", "/absent/hosts",
                                     "--known-hosts-sha256", "0" * 64, "--boot", BOOT,
                                     "--dev", "17", "--ino", "15751", "--pid", "1521",
                                     "--start", "2057", "--fd", "11"],
                                    capture_output=True, text=True, check=False)
            self.assertEqual(result.returncode, 2)
            self.assertIn("read_only_archive_not_admitted", result.stderr)
            self.assertFalse(out.exists())
            self.assertFalse(module.LIVE_ADMISSION)

    def test_captured_writer_inode_and_mutations(self):
        core = module.core_module()
        raw = EVIDENCE.read_bytes()
        receipt, size = module.pin_preflight(core, raw, **PINS)
        self.assertEqual(size, 768451236)
        self.assertEqual(receipt["writer_fd"], "11")
        for change in ({"ino": 15752}, {"start": 2058}, {"fd": 12}, {"boot": "00000000-0000-0000-0000-000000000000"}):
            with self.subTest(change=change), self.assertRaises(RuntimeError):
                module.pin_preflight(core, raw, **(PINS | change))

    def test_fd_open_and_shell_shape(self):
        checked = module.checked_preflight_command(module.core_module())
        self.assertIn("[ \"$rc\" -eq 1 ]", checked)
        self.assertNotIn("if pidof logrotate >/dev/null", checked)
        for digest in (False, True):
            command = module.remote_fd_command(**PINS, size=768451236, digest_only=digest)
            result = subprocess.run(["sh", "-n"], input=command, text=True,
                                    capture_output=True, check=False)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("exec 3</proc/1521/fd/11", command)
            self.assertIn("head -c 768451236 <&3", command)
            self.assertIn("command -v head", command)

    def test_decimal_pins(self):
        for bad in ("", "00", "-1", "1;touch /tmp/x", "1\n2", "0x10"):
            with self.subTest(bad=bad), self.assertRaises(RuntimeError):
                module.exact_int(bad)

    def test_health_floor_growth_and_command_shape(self):
        raw = b"free_kib=76404\nsize=788156607\n"
        self.assertEqual(module.parse_health(raw), (76404, 788156607))
        for bad in (b"free_kib=0x10\nsize=1\n", b"free_kib=1\nsize=1\nextra=1\n"):
            with self.assertRaises(RuntimeError):
                module.parse_health(bad)
        module.health_slope((0.0, 76404, 1000), (15.0, 76000, 61440),
                            min_free_kib=65536)
        for after in ((15.0, 49151, 1001), (15.0, 60000, 70000),
                      (15.0, 60000, 999)):
            with self.subTest(after=after), self.assertRaises(RuntimeError):
                module.health_slope((0.0, 76404, 1000), after,
                                    min_free_kib=49152)
        command = module.health_command(BOOT, 17, 15751)
        result = subprocess.run(["sh", "-n"], input=command, text=True,
                                capture_output=True, check=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("192.168.24.250", command)
        self.assertIn("17:15751", command)


if __name__ == "__main__":
    unittest.main()
