import importlib.util
import json
import unittest
from pathlib import Path
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("client_throughput_measure", Path(__file__).with_name("measure.py"))
measure = importlib.util.module_from_spec(spec)
spec.loader.exec_module(measure)


class ThroughputParsingTests(unittest.TestCase):
    def test_route_attestation_requires_assigned_wifi_source_and_device(self):
        class Result:
            def __init__(self, value):
                self.stdout = json.dumps(value)

        address = Result([{"ifname": "wlan0", "addr_info": [
            {"family": "inet", "local": "192.0.2.10"}]}])
        wifi = Result([{"dst": "198.51.100.1", "dev": "wlan0", "gateway": "192.0.2.1"}])
        overlay = Result([{"dst": "198.51.100.1", "dev": "tun0"}])
        with patch.object(measure.subprocess, "run", side_effect=[address, wifi]):
            got = measure.read_wifi_route("wlan0", "192.0.2.10", "198.51.100.1")
        self.assertEqual((got["dev"], got["gateway"]), ("wlan0", "192.0.2.1"))
        with patch.object(measure.subprocess, "run", side_effect=[address, overlay]):
            with self.assertRaisesRegex(ValueError, "does not use"):
                measure.read_wifi_route("wlan0", "192.0.2.10", "198.51.100.1")
        with patch.object(measure.subprocess, "run", return_value=Result([{"ifname": "wlan0"}])):
            with self.assertRaisesRegex(ValueError, "not assigned"):
                measure.read_wifi_route("wlan0", "192.0.2.10", "198.51.100.1")

    def test_route_identity_ignores_volatile_cache_fields(self):
        before = {"server": {"source": "192.0.2.10", "target": "198.51.100.1",
                             "dev": "wlan0", "gateway": "192.0.2.1",
                             "route": {"cache": "first"}}}
        after = {"server": {**before["server"], "route": {"cache": "second"}}}
        self.assertEqual(measure.route_identity(before), measure.route_identity(after))
        after["server"]["dev"] = "tun0"
        self.assertNotEqual(measure.route_identity(before), measure.route_identity(after))

    def test_receiver_goodput_and_retransmits_are_separate(self):
        result = measure.parse_iperf({"end": {"sum_received": {"bits_per_second": 2.25e9,
                                                                "seconds": 30.01},
                                              "sum_sent": {"retransmits": 3}}})
        self.assertEqual(result["receiver_gbps"], 2.25)
        self.assertEqual(result["sender_tcp_retransmits"], 3)
        with self.assertRaisesRegex(ValueError, "receiver goodput"):
            measure.parse_iperf({"end": {"sum_sent": {"bits_per_second": 3e9}}})

    def test_receiver_gate_uses_exact_goodput_and_requested_tcp_endpoint(self):
        data = {"start": {"connected": [{"remote_host": "192.0.2.2", "remote_port": 5201}],
                          "test_start": {"protocol": "TCP", "duration": 30}},
                "end": {"sum_received": {"seconds": 30.01, "bits_per_second": 1999999999}}}
        opts = dict(server="192.0.2.2", port=5201, minimum_seconds=30)
        self.assertLess(measure.parse_iperf(data, **opts)["receiver_gbps"], 2)
        for key, value in (("port", 5202), ("minimum_seconds", 31), ("server", "192.0.2.3")):
            with self.subTest(key=key), self.assertRaises(ValueError):
                measure.parse_iperf(data, **{**opts, key: value})
        data["start"]["test_start"]["protocol"] = "UDP"
        with self.assertRaises(ValueError):
            measure.parse_iperf(data, **opts)

    def test_physical_wds_receipts_match_each_requested_profile(self):
        evidence = Path(__file__).resolve().parents[2] / "docs/validation/evidence/t2-native4-relay-2026-11-29"
        opts = dict(source="198.18.88.3", server="198.18.88.1", port=5201,
                    minimum_seconds=10, streams=4)
        for reverse, suffix in [(False, ""), (True, "-reverse")]:
            data = json.loads((evidence / f"client-ath4-p4{suffix}.json").read_text())
            measure.parse_iperf(data, reverse=reverse, **opts)
            for mismatch in (dict(source="198.18.88.2"), dict(streams=1), dict(reverse=not reverse)):
                with self.subTest(mismatch=mismatch), self.assertRaises(ValueError):
                    measure.parse_iperf(data, **{**opts, "reverse": reverse, **mismatch})
            data["start"]["test_start"]["target_bitrate"] = 30000000
            with self.assertRaisesRegex(ValueError, "paced"):
                measure.parse_iperf(data, reverse=reverse, **opts)

    def test_probe_rejects_missing_timing_and_sequence(self):
        samples = [{"sequence": i, "sent_uptime_ms": 100 * i,
                    "reply_uptime_ms": 100 * i + 2, "rtt_ms": 2.0}
                   for i in range(1, 12)]
        probe = {"source": "192.0.2.10", "target": "192.0.2.20",
                 "timing_valid": True, "scheduler_misses": 0,
                 "interval_ms": 100, "boot_id": "abc", "samples": samples}
        got = measure.parse_probe(probe, "192.0.2.10", "192.0.2.20")
        self.assertEqual((got["probe_sent"], got["probe_lost"], got["rtt_p95_ms"]), (11, 0, 2.0))
        probe.update(sent=11, transmitted=11, received=11, lost=0)
        args = (probe, "192.0.2.10", "192.0.2.20")
        measure.parse_probe(*args, expected_slots=11)
        with self.assertRaisesRegex(ValueError, "full requested window"):
            measure.parse_probe(*args, expected_slots=340)
        probe["transmitted"] = 10
        with self.assertRaisesRegex(ValueError, "full requested window"):
            measure.parse_probe(*args, expected_slots=11)
        probe["scheduler_misses"] = 1
        with self.assertRaisesRegex(ValueError, "timing-invalid"):
            measure.parse_probe(probe, "192.0.2.10", "192.0.2.20")
        probe["scheduler_misses"] = 0
        samples[4]["sequence"] = 9
        with self.assertRaisesRegex(ValueError, "missing sequence"):
            measure.parse_probe(probe, "192.0.2.10", "192.0.2.20")


if __name__ == "__main__":
    unittest.main()
