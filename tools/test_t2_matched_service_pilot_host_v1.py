"""Pure receipt mutations for the source-only matched-service host gate.

No Run constructor, SSH, process launch, or device access is used here.
"""

import importlib.util
from pathlib import Path
import tempfile
import threading
import time
import unittest


TOOLS = Path(__file__).resolve().parent


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


host = load("matched_pilot_host", TOOLS / "t2-matched-service-pilot-host-v1.py")
analysis = load("matched_rtt_analysis", TOOLS / "t2_matched_service_icmp_analysis.py")


class ReceiptTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.run = host.Run.__new__(host.Run)
        self.run.out = Path(self.temp.name)
        self.run.arm = "A"
        self.run.epochs = 100
        self.run.interval = 100_000_000
        self.run.target_root_mono_ns = 100_000_000_000
        self.run.indices = {"root": {"six": "31", "five": "32"},
                            "relay": {"six": "41", "five": "42"}}
        self.run.rtt_analyzer = analysis
        self.make_udp()
        self.make_rtt()

    def write(self, name, text):
        (self.run.out / name).write_text(text)

    def make_udp(self, lost=0):
        target = self.run.target_root_mono_ns
        stamps = [target + k * self.run.interval for k in range(100)]
        self.write("root-exit.0.status", "0\n")
        self.write("root-flow.0.csv",
                   "# ready=1 role=tx arm=A path=0 epochs=100 ifindex=31\n" +
                   "".join(f"tx,A,{k},6,{stamp},1200\n"
                           for k, stamp in enumerate(stamps)))
        self.write("root-flow.0.err",
                   "matched_udp_summary role=tx arm=A path=0 epochs=100 "
                   f"interval_ns={self.run.interval} target_ns={target} "
                   "sent5=0 sent6=100 bytes=120000 skipped=0 "
                   "duplicates=0 rejected=0 exit=0\n")
        self.write("relay-exit.6.status", "0\n")
        self.write("relay-flow.6.csv",
                   "# ready=1 role=rx arm=A path=6 epochs=100 ifindex=41\n" +
                   "".join(f"rx,A,{k},6,{stamp + 1_000_000},41,{stamp}\n"
                           for k, stamp in enumerate(stamps[:100-lost])))
        count = 100 - lost
        self.write("relay-flow.6.err",
                   "matched_udp_summary role=rx arm=A path=6 epochs=100 "
                   f"accepted={count} bytes={count * 1200} "
                   "duplicates=0 rejected=0 exit=0\n")

    def make_rtt(self, lost_load=0, lost_idle=0, lost_post=0):
        target = self.run.target_root_mono_ns
        self.write("root-exit.rtt.status", "0\n")
        rows = [f"# ready=1 arm=A epochs=600 rate_pps=20 payload_bytes=64 "
                f"ifindex=31 load_start_mono_ns={target}",
                "index,phase,path,planned_mono_ns,sent_mono_ns,reply_mono_ns,rtt_ns,status"]
        for k in range(600):
            phase = ("idle", "load", "post")[k // 200]
            planned = target - 10_000_000_000 + k * 50_000_000
            if (k < lost_idle or 200 <= k < 200 + lost_load or
                    400 <= k < 400 + lost_post):
                reply, rtt, status = -1, -1, "loss"
            else:
                reply, rtt, status = planned + 1_000_000, 1_000_000, "ok"
            rows.append(f"{k},{phase},6,{planned},{planned},{reply},{rtt},{status}")
        self.write("root-flow.rtt.csv", "\n".join(rows) + "\n")
        losses = lost_idle + lost_load + lost_post
        replies = 600 - losses
        self.write("root-flow.rtt.err",
                   f"icmp_rtt_summary arm=A scheduled=600 sent=600 replies={replies} "
                   f"lost={losses} missed_epoch=0 invalid=0 "
                   f"load_start_mono_ns={target} exit=0\n")

    def test_complete_and_eligibility_are_distinct(self):
        self.assertTrue(self.run.parse_udp()["comparison_delivery_eligible"])
        self.assertTrue(self.run.parse_rtt()["comparison_echo_eligible"])
        self.make_udp(lost=1)
        self.make_rtt(lost_load=1)
        self.assertFalse(self.run.parse_udp()["comparison_delivery_eligible"])
        self.assertTrue(self.run.parse_rtt()["comparison_echo_eligible"])
        self.make_rtt(lost_load=2)
        self.assertFalse(self.run.parse_rtt()["comparison_echo_eligible"])
        self.make_rtt(lost_idle=2)
        self.assertFalse(self.run.parse_rtt()["comparison_echo_eligible"])
        self.make_rtt(lost_post=2)
        self.assertFalse(self.run.parse_rtt()["comparison_echo_eligible"])
        self.make_udp(lost=6)
        with self.assertRaisesRegex(host.TrialError, "pilot_stop_receiver"):
            self.run.parse_udp()

    def test_rtt_wrong_ready_arm_ifindex_target(self):
        for old, new in (("arm=A", "arm=B"), ("ifindex=31", "ifindex=99"),
                         (f"load_start_mono_ns={self.run.target_root_mono_ns}",
                          f"load_start_mono_ns={self.run.target_root_mono_ns + 1}")):
            self.make_rtt()
            name = "root-flow.rtt.csv"
            self.write(name, (self.run.out / name).read_text().replace(old, new, 1))
            with self.assertRaises(host.TrialError):
                self.run.parse_rtt()

    def test_stale_shifted_rtt_and_nonzero_exit(self):
        self.make_rtt()
        name = "root-flow.rtt.csv"
        text = (self.run.out / name).read_text()
        self.write(name, text.replace(",90000000000,90000000000,", ",90050000000,90050000000,", 1))
        with self.assertRaises(host.TrialError):
            self.run.parse_rtt()
        self.make_rtt()
        self.write("root-exit.rtt.status", "3\n")
        with self.assertRaises(host.TrialError):
            self.run.parse_rtt()

    def test_udp_tuple_and_process_exit(self):
        self.make_udp()
        name = "relay-flow.6.csv"
        self.write(name, (self.run.out / name).read_text().replace(",41,", ",42,", 1))
        with self.assertRaises(host.TrialError):
            self.run.parse_udp()
        self.make_udp()
        self.write("root-exit.0.status", "3\n")
        with self.assertRaises(host.TrialError):
            self.run.parse_udp()

    def test_latched_monitor_alarm_rejects_recovery(self):
        monitor = host.Monitor.__new__(host.Monitor)
        monitor.lock = threading.Lock()
        monitor.good = 2
        monitor.last_good = time.monotonic()
        monitor.established = True
        monitor.alarm = True
        monitor.is_alive = lambda: True
        self.assertFalse(monitor.ready())
        monitor.alarm = False
        self.assertTrue(monitor.ready())


if __name__ == "__main__":
    unittest.main()
