#!/usr/bin/env python3
"""No-device fault checks for the disabled load pilot host receipt parser."""

import importlib.util
import json
from pathlib import Path
import unittest


SOURCE = Path(__file__).with_name("t2-matched-service-pilot-host-v1.py")
SPEC = importlib.util.spec_from_file_location("pilot", SOURCE)
assert SPEC and SPEC.loader
pilot = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(pilot)

BOOT = "12345678-1234-1234-1234-123456789abc"
TRIAL = "0123456789abcdef0123456789abcdef"


def owner(pid, start):
    return f"{BOOT} {TRIAL} {pid} {start}\n".encode()


def proc(pid, start, state="S"):
    return f"{pid} (sh) {state} " + "0 " * 18 + f"{start}\n"


class FakeRun:
    capture_guard = pilot.Run.capture_guard

    def __init__(self, terminal=False):
        self.boots = {"root": BOOT}
        self.trial = TRIAL
        self.arm = "A"
        self.ledger_previous = {}
        self.terminal = terminal
        self.foreign = False
        self.ssh_loss = False
        self.live_child = False
        self.stopped_watcher = False
        self.history = [owner(41, 110), owner(42, 120)]
        self.files = {
            "watch.initial": self.history[0], "watch.ready": self.history[-1],
            "watch.gen.000001": f"{BOOT} {TRIAL} 000001 41 110\n".encode(),
            "watch.gen.000002": f"{BOOT} {TRIAL} 000002 42 120\n".encode(),
            "watch.pre-stop": self.history[-1], "watch.post-stop": self.history[-1],
            "child.0.owner": owner(51, 210), "child.rtt.owner": owner(52, 220),
            "exit.0.status": b"0\n", "exit.rtt.status": b"0\n",
            "active.remove.intent": f"{BOOT} {TRIAL}\n".encode(),
            "active.remove.owner": owner(53, 230),
            "active.remove.done": owner(53, 230),
        }

    def state(self, role):
        return f"/tmp/run/wmesh-matched-service-v1-{role}-{TRIAL}"

    def stage(self, role):
        return f"/tmp/wmesh-matched-service-v1-{role}-{TRIAL}"

    def service(self, role):
        return f"wmesh-matched-service-v1-{role}-{TRIAL}-watch"

    def checked_state_file(self, role, name, tag, *, cleanup=False):
        try:
            return self.files[name]
        except KeyError as exc:
            raise pilot.TrialError("missing_state_file:" + name) from exc

    def proc_receipt(self, role, tag, pid, start, *, cleanup=False):
        if self.live_child and pid == 51:
            return proc(pid, start, "T")
        if self.terminal or pid == 41:
            return "absent\n"
        if self.stopped_watcher and pid == 42:
            return proc(pid, start, "T")
        return proc(pid, start)

    def call(self, role, name, command, *, cleanup=False):
        if self.ssh_loss:
            raise pilot.TrialError("ssh_connection_lost")
        if name.endswith("ledger-names"):
            return "\n".join(sorted(x for x in self.files if x.startswith("watch.gen.")))
        if name.endswith("ubus"):
            if self.terminal:
                return json.dumps({"foreign": {}} if self.foreign else {})
            entry = {"instances": {"instance1": {
                "running": True, "pid": 42,
                "command": ["/bin/sh", self.stage(role) + "/guard.sh",
                            "watch", role, TRIAL]}}}
            value = {self.service(role): entry}
            if self.foreign:
                value["foreign"] = {}
            return json.dumps(value)
        if name.endswith("markers"):
            return ("active=absent\nquarantine=absent\nstopped=present\n"
                    "disarmed=present\nwatch.freeze=present")
        if name.endswith("child-namespace"):
            return "launch.0.intent\nlaunch.rtt.intent\nchild.0.owner\nchild.rtt.owner"
        raise AssertionError(name)

    def event(self, *args, **kwargs):
        pass


class SourceFaults(unittest.TestCase):
    def test_exact_active_and_terminal(self):
        FakeRun().capture_guard("root", "armed", terminal=False)
        FakeRun(terminal=True).capture_guard("root", "terminal", terminal=True)

    def test_missing_intermediate_generation(self):
        run = FakeRun()
        run.files.pop("watch.gen.000001")
        with self.assertRaisesRegex(pilot.TrialError, "ledger_gap"):
            run.capture_guard("root", "armed", terminal=False)

    def test_foreign_service(self):
        run = FakeRun()
        run.foreign = True
        with self.assertRaisesRegex(pilot.TrialError, "procd_identity"):
            run.capture_guard("root", "armed", terminal=False)

    def test_ssh_loss(self):
        run = FakeRun()
        run.ssh_loss = True
        with self.assertRaisesRegex(pilot.TrialError, "ssh_connection_lost"):
            run.capture_guard("root", "armed", terminal=False)

    def test_stopped_child_blocks_terminal(self):
        run = FakeRun(terminal=True)
        run.live_child = True
        with self.assertRaisesRegex(pilot.TrialError, "terminal_process_live"):
            run.capture_guard("root", "terminal", terminal=True)

    def test_stopped_watcher_blocks_active(self):
        run = FakeRun()
        run.stopped_watcher = True
        with self.assertRaisesRegex(pilot.TrialError, "watcher_not_alive"):
            run.capture_guard("root", "armed", terminal=False)

    def test_late_child_receipt_blocks_terminal(self):
        run = FakeRun(terminal=True)
        run.files.pop("child.0.owner")
        with self.assertRaisesRegex(pilot.TrialError, "missing_state_file"):
            run.capture_guard("root", "terminal", terminal=True)


if __name__ == "__main__":
    unittest.main()
