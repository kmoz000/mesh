import json
import unittest

from t2_matched_pilot_guard_adapter import ProcSnapshot, bind_active_snapshot
from t2_matched_pilot_guard_contract import AdmissionError

BOOT = "12345678-1234-1234-1234-123456789abc"
NONCE = "a" * 32


def receipt(pid, start):
    return f"{BOOT} {NONCE} {pid} {start}\n"


def stat(pid, start, state="S"):
    return f"{pid} (guard) {state} " + " ".join(["0"] * 18 + [str(start)]) + "\n"


def snapshot(pid=43, start=501):
    name = f"wmesh-matched-service-v1-relay-{NONCE}-watch"
    service = {name: {"instances": {"instance1": {"running": True, "pid": pid,
        "command": ["/bin/sh", f"/tmp/wmesh-matched-service-v1-relay-{NONCE}/guard.sh",
                    "watch", "relay", NONCE]}}}}
    first, current = receipt(42, 500), receipt(pid, start)
    return dict(boot=BOOT, nonce=NONCE, role="relay", initial=first, ready=current,
                service_json=json.dumps(service),
                proc_snapshot=ProcSnapshot(stat(pid, start), True),
                watcher_history=(first, current), procd_generations=(first, current),
                prior_proc={(42, 500): ProcSnapshot("absent\n", False, True)})


class AdapterTest(unittest.TestCase):
    def test_two_generation_exact_binding(self):
        self.assertEqual(bind_active_snapshot(**snapshot()).pid, 43)

    def test_missing_middle_generation_rejected(self):
        args = snapshot(44, 502)
        args["procd_generations"] = (receipt(42, 500), receipt(43, 501), receipt(44, 502))
        with self.assertRaises(AdmissionError):
            bind_active_snapshot(**args)

    def test_unreadable_prior_and_foreign_procd_rejected(self):
        args = snapshot()
        for change in (dict(prior_proc={(42, 500): ProcSnapshot("garbage", False)}),
                       dict(prior_proc={(42, 500): ProcSnapshot("absent\n", False)}),
                       dict(prior_proc={(99, 999): ProcSnapshot("absent\n", False, True)}),
                       dict(proc_snapshot=ProcSnapshot(stat(43, 501, "Z"), True)),
                       dict(proc_snapshot=ProcSnapshot(stat(43, 501) + "junk\n", True)),
                       dict(proc_snapshot=ProcSnapshot(stat(43, 501), False))):
            with self.subTest(change=change), self.assertRaises(AdmissionError):
                bind_active_snapshot(**(args | change))


if __name__ == "__main__":
    unittest.main()
