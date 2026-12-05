#!/usr/bin/env python3
"""Pure transaction faults; never opens SSH or contacts a device."""
import importlib.util
from pathlib import Path
import tempfile
import unittest

SOURCE = Path(__file__).with_name("t2-matched-service-inert-stage-host.py")
spec = importlib.util.spec_from_file_location("inert_stage", SOURCE)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)

BOOT = "93863bf9-8cc2-4707-9277-6dede153739b"
APPROVED = {"root": {"boot": BOOT}, "relay": {"boot": BOOT}}


class Fake:
    def __init__(self, fault=""):
        self.fault = fault
        self.events = []
        self.stages = {}

    def snapshot(self, phase):
        self.events.append("snapshot:" + phase)
        if self.fault == "drift" and phase == "during":
            return {"root": {"boot": "changed"}, "relay": APPROVED["relay"]}
        return APPROVED

    def health(self, role, phase):
        self.events.append("health:" + role + ":" + phase)
        return ("root_wan_39_wired=ok" if role == "root"
                else "relay_primary_and_standbys=ok")

    def call(self, role, name, script, payload=None):
        self.events.append(role + ":" + name)
        if self.fault == "copy" and name == "copy-t2-matched-service-udp" and role == "relay":
            raise TimeoutError("partial_copy")
        if self.fault == "retire" and name == "retire" and role == "relay":
            raise TimeoutError("retire_ssh_loss")
        if name.endswith("-inventory"):
            if name == "during-inventory":
                assert self.stages[role] in script
            return "tmpfs=ok\nnetns=empty\nprior_stage=checked\nhistory="
        if name == "create":
            stage = module.stage_path("00112233445566778899aabb", role)
            self.stages[role] = stage
            if self.fault == "lost_create_receipt" and role == "relay":
                raise TimeoutError("ssh_lost_after_remote_mkdir")
            return stage
        if name.startswith("copy-"):
            assert payload is not None
            return "staged_inert=verified"
        if name == "inspect":
            return "stage_readback=verified"
        if name == "retire":
            return "retired_inert=verified"
        raise AssertionError(name)


class InertTransactionTest(unittest.TestCase):
    def transaction(self, fault=""):
        fake = Fake(fault)
        return fake, module.Transaction(fake.call, fake.snapshot, fake.health,
                                        APPROVED, "00112233445566778899aabb")

    def test_preflight_only_never_creates(self):
        fake, tx = self.transaction()
        self.assertEqual(tx.execute({}, False), "preflight_only")
        self.assertFalse(any(event.endswith(":create") for event in fake.events))

    def test_success_retire_both_roles(self):
        fake, tx = self.transaction()
        self.assertEqual(tx.execute({"t2-matched-service-udp": b"udp",
                                     "t2-matched-service-icmp-rtt": b"rtt"}, True),
                         "verified_inert_stage_retired")
        self.assertEqual([event for event in fake.events if event.endswith(":retire")],
                         ["relay:retire", "root:retire"])
        self.assertEqual(tx.stages, {})

    def test_partial_copy_still_retires(self):
        fake, tx = self.transaction("copy")
        with self.assertRaisesRegex(RuntimeError, "inconclusive"):
            tx.execute({"t2-matched-service-udp": b"udp",
                        "t2-matched-service-icmp-rtt": b"rtt"}, True)
        self.assertIn("relay:retire", fake.events)
        self.assertIn("root:retire", fake.events)

    def test_lost_create_receipt_reconciles_exact_owned_path(self):
        fake, tx = self.transaction("lost_create_receipt")
        with self.assertRaisesRegex(RuntimeError, "inconclusive"):
            tx.execute({"t2-matched-service-udp": b"udp",
                        "t2-matched-service-icmp-rtt": b"rtt"}, True)
        self.assertIn("relay:retire", fake.events)
        self.assertEqual(tx.stages, {})

    def test_baseline_drift_still_retires(self):
        fake, tx = self.transaction("drift")
        with self.assertRaisesRegex(RuntimeError, "baseline_changed"):
            tx.execute({"t2-matched-service-udp": b"udp",
                        "t2-matched-service-icmp-rtt": b"rtt"}, True)
        self.assertEqual(tx.stages, {})

    def test_retire_failure_is_not_success(self):
        fake, tx = self.transaction("retire")
        with self.assertRaisesRegex(RuntimeError, "inconclusive"):
            tx.execute({"t2-matched-service-udp": b"udp",
                        "t2-matched-service-icmp-rtt": b"rtt"}, True)
        self.assertIn("relay", tx.stages)
        self.assertNotIn("root", tx.stages)

    def test_local_pin_rejects_changed_file_and_symlink(self):
        with tempfile.TemporaryDirectory() as temp:
            file = Path(temp) / "binary"
            file.write_bytes(b"good")
            module.pinned(file, module.sha(b"good"))
            with self.assertRaisesRegex(RuntimeError, "local_pin_failed"):
                module.pinned(file, module.sha(b"bad"))
            link = Path(temp) / "link"
            link.symlink_to(file)
            with self.assertRaisesRegex(RuntimeError, "untrusted_local_file"):
                module.pinned(link, module.sha(b"good"))

    def test_inventory_rejects_unexpected_prior_stage(self):
        shell = module.inventory_script("/tmp/wmesh-matched-inert.00112233445566778899aabb.root")
        self.assertIn('test "$prior" = "$expected"', shell)
        self.assertIn("/tmp/wmesh-matched-inert.00112233445566778899aabb.root", shell)
        self.assertIn("ip netns list", shell)

    def test_role_scoped_retire_scripts(self):
        root = module.retire_script("/tmp/wmesh-matched-inert.ABC12345", "tx root " + BOOT,
                                    BOOT, tuple(x[0] for x in module.FILES["root"]))
        relay = module.retire_script("/tmp/wmesh-matched-inert.ABC12345", "tx relay " + BOOT,
                                     BOOT, tuple(x[0] for x in module.FILES["relay"]))
        self.assertIn("t2-matched-service-icmp-rtt", root)
        self.assertNotIn("t2-matched-service-icmp-rtt", relay)

    def test_retained_history_requires_separate_review(self):
        shell = module.inventory_script()
        self.assertIn('test -z "$history"', shell)
        self.assertIn("find /tmp/run", shell)


if __name__ == "__main__":
    unittest.main()
