"""Prospective v3 terminal-tail tests against the retained, inconclusive v2 capture."""

import copy
import json
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from t2_qsdk_iperf_v3 import IperfEvidenceError, parse_t2_udp_3101

CAPTURE = (Path(__file__).resolve().parents[1] / "docs/validation/evidence" /
           "t2-qsdk-survey-full-v2-2026-12-05-run1")


class TerminalTailTests(unittest.TestCase):
    def setUp(self):
        self.client = json.loads((CAPTURE / "6g-client.json").read_text())
        self.receiver = json.loads((CAPTURE / "6g-server.json").read_text())

    def parse(self, sync=False):
        if sync:
            self.client["server_output_json"] = copy.deepcopy(self.receiver)
        return parse_t2_udp_3101(self.client, self.receiver, root_ip="10.98.99.1",
                                 relay_ip="10.98.99.2", port=5201,
                                 duration_s=5, offered_mbps=4)

    def test_capture_is_diagnostic_v3_compatible(self):
        result = self.parse()
        self.assertEqual(result["received_bytes"], 2499600)
        self.assertEqual(result["packets"], 2083)
        self.assertEqual(result["lost_packets"], 0)
        self.assertTrue(result["receiver_terminal_gap_tolerated"])
        self.assertAlmostEqual(result["receiver_terminal_gap_seconds"], 0.002097, places=6)
        self.assertTrue(result["aggregate_bytes_anomaly"])
        self.assertFalse(result["receiver_throughput_claim"])

    def test_five_ms_boundary_allowed(self):
        self.receiver["end"]["sum"]["end"] = 5.005074
        self.receiver["end"]["streams"][0]["udp"]["end"] = 5.005074
        self.assertAlmostEqual(self.parse(sync=True)["receiver_terminal_gap_seconds"],
                               0.005, places=6)

    def test_above_five_ms_rejected(self):
        self.receiver["end"]["sum"]["end"] = 5.005075
        self.receiver["end"]["streams"][0]["udp"]["end"] = 5.005075
        with self.assertRaisesRegex(IperfEvidenceError, "coverage incomplete"):
            self.parse(sync=True)

    def test_packet_mismatch_still_rejected(self):
        self.receiver["end"]["sum"]["packets"] += 1
        self.receiver["end"]["streams"][0]["udp"]["packets"] += 1
        with self.assertRaisesRegex(IperfEvidenceError, "packet/loss totals"):
            self.parse(sync=True)

    def test_client_final_time_mismatch_rejected(self):
        self.client["intervals"][-1]["sum"]["end"] += 0.01
        self.client["end"]["streams"][0]["udp"]["end"] += 0.01
        with self.assertRaisesRegex(IperfEvidenceError, "final times"):
            self.parse()

    def test_receiver_end_stream_time_conflict_rejected(self):
        self.receiver["end"]["sum"]["end"] = 5.005074
        with self.assertRaisesRegex(IperfEvidenceError, "receiver end stream time"):
            self.parse(sync=True)

    def test_client_end_stream_time_conflict_rejected(self):
        self.client["end"]["streams"][0]["udp"]["end"] += 0.01
        with self.assertRaisesRegex(IperfEvidenceError, "client end stream"):
            self.parse()


if __name__ == "__main__":
    unittest.main()
