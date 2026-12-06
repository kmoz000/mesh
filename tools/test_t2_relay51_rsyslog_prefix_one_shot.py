#!/usr/bin/env python3
"""Pure one-shot claim tests; no SSH, log, or target access."""
from __future__ import annotations

import importlib.util
import json
import os
from pathlib import Path
import shutil
import stat
import sys
import tempfile
import time
import types
import unittest
from unittest import mock


def load_module():
    path = Path(__file__).with_name("t2-relay51-rsyslog-prefix-archive-v1.py")
    spec = importlib.util.spec_from_file_location("prefix_one_shot", path)
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    assert module.LIVE_ADMISSION is False and module.ONE_SHOT_TOKEN is None
    return module


class ClaimTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.parent = Path(self.temp.name)
        os.chmod(self.parent, 0o700)
        self.token = "a" * 32
        self.out = self.parent / ("prefix-" + self.token)
        self.boot = "93863bf9-8cc2-4707-9277-6dede153739b"
        self.pins = {"dev": 17, "ino": 15751, "pid": 1521, "start": 2057, "fd": 11}
        self.module = load_module()

    def test_durable_exact_claim_and_no_replay(self):
        claim = self.module.claim_one_shot(self.parent, self.out, self.token,
                                           self.boot, self.pins)
        info = claim.lstat()
        self.assertTrue(stat.S_ISREG(info.st_mode))
        self.assertEqual((info.st_uid, stat.S_IMODE(info.st_mode), info.st_nlink),
                         (os.getuid(), 0o600, 1))
        self.assertEqual(json.loads(claim.read_text()),
                         {"boot": self.boot, "out": self.out.name,
                          "pins": self.pins, "status": "attempted", "token": self.token})
        self.assertFalse(self.out.exists())
        with self.assertRaises(FileExistsError):
            self.module.claim_one_shot(self.parent, self.out, self.token,
                                       self.boot, self.pins)
        self.assertEqual(json.loads(claim.read_text())["status"], "attempted")

    def test_wrong_path_or_token_never_claims(self):
        for out, token in ((self.parent / "prefix-other", self.token),
                           (self.out, "g" * 32), (self.out, "b" * 32)):
            with self.assertRaises(RuntimeError):
                self.module.claim_one_shot(self.parent, out, token,
                                           self.boot, self.pins)
        self.assertEqual(list(self.parent.iterdir()), [])

    def test_existing_symlink_not_followed(self):
        victim = self.parent / "victim"
        victim.write_text("preserve\n")
        claim = self.parent / ("prefix-" + self.token + ".attempt")
        claim.symlink_to(victim)
        with self.assertRaises(FileExistsError):
            self.module.claim_one_shot(self.parent, self.out, self.token,
                                       self.boot, self.pins)
        self.assertEqual(victim.read_text(), "preserve\n")

    def test_parent_mode_and_symlink_rejected(self):
        os.chmod(self.parent, 0o755)
        try:
            with self.assertRaisesRegex(RuntimeError, "one_shot_parent_identity"):
                self.module.claim_one_shot(self.parent, self.out, self.token,
                                           self.boot, self.pins)
        finally:
            os.chmod(self.parent, 0o700)
        alias = self.parent / "alias"
        alias.symlink_to(self.parent, target_is_directory=True)
        with self.assertRaises(OSError):
            self.module.claim_one_shot(alias, alias / self.out.name, self.token,
                                       self.boot, self.pins)
        self.assertFalse((self.parent / ("prefix-" + self.token + ".attempt")).exists())

    def test_main_claims_before_first_ssh_and_refuses_retry(self):
        argv = ["prefix", "--key", str(self.parent / "key"),
                "--known-hosts", str(self.parent / "known"),
                "--known-hosts-sha256", "0" * 64,
                "--out", str(self.out), "--boot", self.boot]
        for name, value in self.pins.items():
            argv += ["--" + name, str(value)]
        calls = []

        def first_ssh(*_args, **_kwargs):
            calls.append("ssh")
            raise RuntimeError("injected_ssh_loss")

        fake_core = types.SimpleNamespace(validate_inputs=lambda *_: None)
        with (mock.patch.object(self.module, "LIVE_ADMISSION", True),
              mock.patch.object(self.module, "ONE_SHOT_TOKEN", self.token),
              mock.patch.object(self.module, "PRIVATE_PARENT", self.parent),
              mock.patch.object(self.module, "KEY_PATH", self.parent / "key"),
              mock.patch.object(self.module, "core_module", return_value=fake_core),
              mock.patch.object(self.module, "checked_preflight_command", return_value="read-only"),
              mock.patch.object(self.module, "ssh_stream", side_effect=first_ssh),
              mock.patch.object(sys, "argv", argv)):
            with self.assertRaisesRegex(RuntimeError, "injected_ssh_loss"):
                self.module.main()
            self.assertEqual(calls, ["ssh"])
            self.assertTrue((self.parent / ("prefix-" + self.token + ".attempt")).exists())
            shutil.rmtree(self.out)
            with self.assertRaises(FileExistsError):
                self.module.main()
            self.assertEqual(calls, ["ssh"])

    def test_shared_interrupt_rejects_success(self):
        try:
            self.module.HOST_ABORT.set()
            with self.assertRaisesRegex(RuntimeError, "host_interrupt"):
                self.module.require_not_aborted()
        finally:
            self.module.HOST_ABORT.clear()

    def test_interrupt_during_group_settle_rejects(self):
        calls = []

        def group_absent(_pid):
            calls.append(1)
            if len(calls) == 2:
                self.module.HOST_ABORT.set()
            return True

        try:
            with self.assertRaisesRegex(RuntimeError, "host_interrupt"):
                self.module.settle_group(types.SimpleNamespace(group_absent=group_absent),
                                         types.SimpleNamespace(pid=12345), time.monotonic() + 2)
            self.assertEqual(len(calls), 2)
        finally:
            self.module.HOST_ABORT.clear()

    def test_interrupt_after_durable_completion_is_inconclusive(self):
        receipt = self.parent / "complete.json"
        fd = os.open(self.parent, os.O_RDONLY | os.O_DIRECTORY)
        real_save = self.module.save_receipt

        def save_then_interrupt(path, payload):
            real_save(path, payload)
            self.module.HOST_ABORT.set()

        try:
            with mock.patch.object(self.module, "save_receipt", side_effect=save_then_interrupt):
                with self.assertRaisesRegex(RuntimeError, "host_interrupt"):
                    self.module.commit_complete(fd, receipt, b'{"status":"complete"}\n')
            self.assertEqual(receipt.read_bytes(), b'{"status":"complete"}\n')
        finally:
            self.module.HOST_ABORT.clear()
            os.close(fd)


if __name__ == "__main__":
    unittest.main()
