import importlib.util
import unittest
from pathlib import Path


spec = importlib.util.spec_from_file_location("client_throughput_measure", Path(__file__).with_name("measure.py"))
measure = importlib.util.module_from_spec(spec)
spec.loader.exec_module(measure)


class ThroughputParsingTests(unittest.TestCase):
    def test_receiver_goodput_and_retransmits_are_separate(self):
        result = measure.parse_iperf({"end": {"sum_received": {"bits_per_second": 2.25e9,
                                                                "seconds": 30.01},
                                              "sum_sent": {"retransmits": 3}}})
        self.assertEqual(result["receiver_gbps"], 2.25)
        self.assertEqual(result["sender_tcp_retransmits"], 3)
        with self.assertRaisesRegex(ValueError, "receiver goodput"):
            measure.parse_iperf({"end": {"sum_sent": {"bits_per_second": 3e9}}})

    def test_probe_rejects_missing_timing_and_sequence(self):
        samples = [{"sequence": i, "sent_uptime_ms": 100 * i,
                    "reply_uptime_ms": 100 * i + 2, "rtt_ms": 2.0}
                   for i in range(1, 12)]
        probe = {"source": "192.0.2.10", "target": "192.0.2.20",
                 "timing_valid": True, "scheduler_misses": 0,
                 "interval_ms": 100, "boot_id": "abc", "samples": samples}
        got = measure.parse_probe(probe, "192.0.2.10", "192.0.2.20")
        self.assertEqual((got["probe_sent"], got["probe_lost"], got["rtt_p95_ms"]), (11, 0, 2.0))
        probe["scheduler_misses"] = 1
        with self.assertRaisesRegex(ValueError, "timing-invalid"):
            measure.parse_probe(probe, "192.0.2.10", "192.0.2.20")
        probe["scheduler_misses"] = 0
        samples[4]["sequence"] = 9
        with self.assertRaisesRegex(ValueError, "missing sequence"):
            measure.parse_probe(probe, "192.0.2.10", "192.0.2.20")


if __name__ == "__main__":
    unittest.main()
