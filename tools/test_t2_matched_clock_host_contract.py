"""Inert host-to-guardian receipt contract and failure transcript; no SSH/T2."""
import importlib.util
from pathlib import Path
import unittest

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("clock_host", HERE / "t2-matched-clock-host-v1.py")
host = importlib.util.module_from_spec(spec)
spec.loader.exec_module(host)

NONCE = "0123456789abcdef0123456789abcdef"
BOOT = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

def live_stat(pid: int, start: int) -> bytes:
    return f"{pid} (fixture process) " .encode() + b"S " + b"0 " * 18 + str(start).encode() + b"\n"

class Transcript(host.Run):
    def __init__(self, fault: str = ""):
        self.nonce = NONCE
        self.boot = {"root": BOOT, "relay": BOOT}
        self.staged = set()
        self.armed = set()
        self.retired = set()
        self.deadline = {}
        self.raw = {"init": (HERE / "t2-matched-clock-guardian-target.init").read_bytes(),
                    "leaf": b"inert", "udp-clock": b"inert", "icmp-rtt": b"inert",
                    "guardian.sh": (HERE / "t2-matched-clock-guardian-target.sh").read_bytes()}
        self.fault = fault
        self.steps = []

    def event(self, name: str, **fields):
        self.steps.append(("event", name, fields))

    def call(self, role: str, label: str, command: str, payload: bytes = b"", **_kwargs) -> bytes:
        self.steps.append(("call", label, {"role": role, "command": command}))
        if label == self.fault:
            raise host.ClockError("injected_lost_reply:" + label)
        if label == "stage-create":
            self.assert_source(".host-owner", command)
            return b"stage=created\n"
        if label == "deadline":
            return b"123\n"
        if label == "launch-margin":
            return b"40\n"
        if label == "guard-transact":
            return f"transact_disarmed {BOOT} {NONCE} {role} 321 90123\n".encode()
        if label.startswith("poll-"):
            return b"present\n"
        if label == "active-watch":
            return live_stat(321, 90123)
        if label.startswith("terminal-") and label != "terminal-service":
            if self.fault == "live_child" and label.endswith("-udp"):
                return live_stat(401, 90200)
            if self.fault == "live_transact" and label == "terminal-transact":
                return live_stat(331, 90133)
            return b"absent\n"
        if label == "terminal-service":
            return b'{"foreign":{}}\n' if self.fault == "foreign_service" else b"{}\n"
        if label == "retire":
            if "rm -rf" in command or "find " not in command or "rmdir --" not in command:
                raise AssertionError("retire lacks exact allowlist")
            return b"retired=1\n"
        return b""

    @staticmethod
    def assert_source(needle: str, command: str) -> None:
        if needle not in command:
            raise AssertionError("missing source contract: " + needle)

    def upload(self, role: str, name: str, raw: bytes, expected: str) -> None:
        self.steps.append(("upload", name, {"role": role}))

    def receipt(self, role: str, name: str, limit: int = host.MAX_EVIDENCE_FILE) -> bytes:
        self.steps.append(("receipt", name, {"role": role}))
        pair = f"{BOOT} {NONCE}\n".encode()
        if name == "watch.ready":
            return f"{BOOT} {NONCE} 321 90123\n".encode()
        if name == "service.owned":
            return f"{BOOT} {NONCE} 321 90123 {self.service(role)}\n".encode()
        if name == "transact.owner":
            return f"{BOOT} {NONCE} 331 90133\n".encode()
        if name in {"complete", "stop.request", "stopped"}:
            return b"foreign\n" if self.fault == "bad_stop" and name == "stop.request" else pair
        if name == "transact.receipt":
            return b"foreign\n" if self.fault == "bad_transact_receipt" else f"{BOOT} {NONCE} {role} 321 90123\n".encode()
        if name == "disarmed":
            return b"foreign\n" if self.fault == "bad_disarmed" else f"{BOOT} {NONCE} 321 90123\n".encode()
        if name.startswith("child.") and name.endswith(".owner"):
            pid = 401 if "-udp." in name else 402
            return f"{BOOT} {NONCE} {pid} 90200\n".encode()
        if name.startswith("child.") and name.endswith(".exit"):
            return b"0\n"
        if name.startswith("child.") and name.endswith(".stdout"):
            return b"bad\n" if self.fault == "bad_stdout" else b"123456789\n"
        if name.startswith("child.") and name.endswith(".stderr"):
            return b""
        if name.startswith("terminal."):
            return b"{}\n"
        raise AssertionError("unknown receipt: " + name)

class HostContract(unittest.TestCase):
    def test_pins_and_live_admission(self):
        self.assertFalse(host.LIVE_ADMISSION)
        self.assertEqual(host.GUARD_SHA, host.digest((HERE / "t2-matched-clock-guardian-target.sh").read_bytes()))
        self.assertEqual(host.INIT_SHA, host.digest((HERE / "t2-matched-clock-guardian-target.init").read_bytes()))

    def test_root_then_relay_full_terminal_contract(self):
        run = Transcript()
        for role in ("root", "relay"):
            run.stage(role)
            run.start(role)
            run.complete_and_stop(role)
            run.retire(role)
        self.assertEqual(run.retired, {"root", "relay"})
        self.assertEqual(run.armed, set())
        names = [(kind, name) for kind, name, _ in run.steps]
        self.assertLess(names.index(("event", "stage_create_intent")), names.index(("call", "stage-create")))
        self.assertLess(names.index(("event", "init_start_intent")), names.index(("call", "init-start")))
        self.assertLess(names.index(("call", "guard-transact")), names.index(("receipt", "disarmed")))
        for name in ("terminal.service.json", "terminal.watch.proc", "terminal.stop-client.proc",
                     "terminal.child.root-udp.proc", "terminal.child.relay-rtt.proc"):
            self.assertIn(("receipt", name), names)
        self.assertIn(("receipt", "transact.owner"), names)

    def test_lost_replies_and_terminal_mismatch_quarantine(self):
        for fault in ("stage-create", "init-start", "guard-transact", "bad_transact_receipt",
                      "bad_stop", "bad_disarmed",
                      "foreign_service", "bad_stdout", "live_child", "live_transact"):
            with self.subTest(fault=fault):
                run = Transcript(fault)
                with self.assertRaises((host.ClockError, AssertionError)):
                    run.stage("root")
                    run.start("root")
                    run.complete_and_stop("root")
                    run.retire("root")
                self.assertNotIn("root", run.retired)
                self.assertIn("root", run.staged)
                if fault == "init-start":
                    self.assertIn("root", run.armed)
                if fault == "stage-create":
                    self.assertIn(("event", "stage_create_intent"), [(a, b) for a, b, _ in run.steps])

if __name__ == "__main__":
    unittest.main()
