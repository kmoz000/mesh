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
            for header in (data["start"], data["start"]["test_start"]):
                header["target_bitrate"] = 30000000
                with self.assertRaisesRegex(ValueError, "paced"):
                    measure.parse_iperf(data, reverse=reverse, **opts)
                del header["target_bitrate"]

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


class LoadedServiceTests(unittest.TestCase):
    def setUp(self):
        boot = "38ea2b48-9997-4634-93a9-aae6980d05af"
        bookend = {"id": boot, "offset_low_ns": 0, "offset_high_ns": 500}
        self.clock = {"before_probe": {**bookend, "boot_ns": 999000000},
                      "after_probe": {**bookend, "boot_ns": 16000000000},
                      "before_iperf_ns": 1500000000, "after_iperf_ns": 11700000000}
        self.probe = {"boot_id": boot, "started_uptime_ms": 1000, "uptime_anchor_error_ms": 10,
                      "interval_ms": 100, "reply_wait_ms": 1000, "samples": []}
        for i in range(140):
            sent = 1000 + i * 100
            rtt = 1.0 if 1800 <= sent <= 10400 else 990.0
            self.probe["samples"].append({"sequence": i + 1, "sent_uptime_ms": sent,
                                          "reply_uptime_ms": sent + rtt, "rtt_ms": rtt})
        self.tcp = {"start": {"test_start": {"duration": 10}},
                    "end": {name: {"start": 0, "end": 10.0, "seconds": 10.0}
                            for name in ("sum_sent", "sum_received")}}

    def load(self):
        return measure.loaded_probe(self.probe, self.tcp, self.clock)

    def test_idle_and_boundary_excluded_independently_of_outcome(self):
        for sent in (1700, 1800, 10400, 10500):
            sample = self.probe["samples"][(sent - 1000) // 100]
            del sample["reply_uptime_ms"], sample["rtt_ms"]
        got = self.load()
        self.assertEqual((got["first_send_ms"], got["last_send_ms"]), (1800, 10400))
        self.assertEqual((got["probe_sent"], got["probe_lost"], got["rtt_p95_ms"]), (87, 2, 1))
        self.assertGreater(measure.percentile([s["rtt_ms"] for s in self.probe["samples"]
                                              if "rtt_ms" in s], .95), 900)

    def test_joint_budgets_use_every_run_and_full_precision(self):
        for sample in self.probe["samples"][8:18]:
            sample["rtt_ms"] = 10.0001
            sample["reply_uptime_ms"] = sample["sent_uptime_ms"] + 10.0001
        loaded = self.load()
        self.assertGreater(loaded["rtt_p95_ms"], 10)
        runs = [{"receiver_gbps": 2, "loaded_probe": {**loaded, "rtt_p95_ms": 2}},
                {"receiver_gbps": 2.5, "loaded_probe": loaded}]
        for target, delay, loss, passed in [(2, 10, 0, False), (2, None, 0, True),
                                            (2, 10.001, None, True), (2.01, None, 0, False)]:
            with self.subTest(target=target, delay=delay):
                self.assertEqual(measure.service_summary(runs, target, delay, loss)
                                 ["all_runs_meet_service_budgets"], passed)
        runs[1]["loaded_probe"] = {**loaded, "loss_pct": 100 / 87}
        self.assertFalse(measure.service_summary(runs, 2, None, 1.149)
                         ["all_runs_meet_service_budgets"])
        legacy = [{"receiver_gbps": 2}]
        self.assertEqual(measure.service_summary(legacy, 2, None, None), {})
        self.assertEqual(legacy, [{"receiver_gbps": 2}])

    def test_rejects_invalid_boot_anchor_and_sparse_overlap(self):
        for key, value in (("boot_id", "abc"), ("boot_id_end", "different"),
                           ("uptime_anchor_error_ms", float("nan")), ("uptime_anchor_error_ms", 0),
                           ("uptime_anchor_error_ms", 51), ("started_uptime_ms", 30000)):
            with self.subTest(key=key), patch.dict(self.probe, {key: value}), self.assertRaises(ValueError):
                self.load()
        with patch.dict(self.clock["after_probe"], {"offset_high_ns": 1_000_000_000}), self.assertRaisesRegex(
                ValueError, "suspend"):
            self.load()
        with patch.dict(self.clock, {"after_iperf_ns": 14000000000}), self.assertRaisesRegex(
                ValueError, "coverage"):
            self.load()
        with patch.dict(self.probe, {"samples": self.probe["samples"][:14]}), self.assertRaisesRegex(
                ValueError, "coverage"):
            self.load()
        with patch.dict(self.probe["samples"][40], {"sent_uptime_ms": 5100}), self.assertRaisesRegex(
                ValueError, "slot"):
            self.load()
        with patch.dict(self.probe["samples"][40], {"reply_uptime_ms": 20000}), self.assertRaisesRegex(
                ValueError, "reply timing"):
            self.load()
        with patch.dict(self.tcp["end"]["sum_sent"], {"seconds": 30, "end": 30}), self.assertRaisesRegex(
                ValueError, "transfer interval"):
            self.load()

    def test_too_few_replies_cannot_pass_p95(self):
        for sample in self.probe["samples"][:100]:
            del sample["reply_uptime_ms"], sample["rtt_ms"]
        got = self.load()
        self.assertIsNone(got["rtt_p95_ms"])
        self.assertGreater(got["probe_lost"], 60)
        runs = [{"receiver_gbps": 2, "loaded_probe": got}]
        self.assertFalse(measure.service_summary(runs, 2, 1000, None)["all_runs_meet_service_budgets"])


if __name__ == "__main__":
    unittest.main()
