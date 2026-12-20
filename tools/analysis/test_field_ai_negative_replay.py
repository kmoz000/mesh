import importlib.util
import json
from pathlib import Path
import tempfile
import unittest


spec = importlib.util.spec_from_file_location("negative_replay", Path(__file__).with_name("field-ai-negative-replay.py"))
replay = importlib.util.module_from_spec(spec)
spec.loader.exec_module(replay)


class NegativeReplayTest(unittest.TestCase):
    def test_probe_requires_exact_source_device_boot_and_replies(self):
        with tempfile.TemporaryDirectory() as d:
            path=Path(d)/"probe.json"
            probe={"source":"10.98.98.2","target":"10.98.98.1","interface":"wmbhsta0","boot_id":"boot",
                   "timing_valid":True,"scheduler_misses":0,"late_replies":0,"interval_ms":100,
                   "sent":10,"transmitted":10,"received":10,"lost":0,
                   "samples":[{"sequence":n+1,"sent_uptime_ms":n*100.0,
                               "reply_uptime_ms":n*100.0+2} for n in range(10)]}
            path.write_text(json.dumps(probe))
            self.assertEqual(len(replay.valid_probe(path,"10.98.98.2","10.98.98.1","wmbhsta0","boot")["samples"]),10)
            self.assertTrue(replay.covered_at(450,probe))
            with self.assertRaises(ValueError): replay.valid_probe(path,"10.98.98.2","10.98.98.1","wrong","boot")
            probe["samples"][3].pop("reply_uptime_ms")
            path.write_text(json.dumps(probe))
            with self.assertRaises(ValueError): replay.valid_probe(path,"10.98.98.2","10.98.98.1","wmbhsta0","boot")

    def test_missing_relay_counters_stay_missing(self):
        text=("SAMPLE 1 uptime=100.00\nUTC 2026-11-29T16:54:46Z\n"
              "channel 129 (6595 MHz), width: 160 MHz\n"
              "Connected to 02:03:7f:12:dd:df\n"
              "RX: 200 bytes (20 packets)\nTX: 100 bytes (10 packets)\n"
              "signal: -42 dBm\nrx bitrate: 6376.0 MBit/s\n"
              "tx bitrate: 1987.2 MBit/s\nEND_SAMPLE 1\n")
        with tempfile.TemporaryDirectory() as d:
            path=Path(d)/"host.txt";path.write_text(text)
            rows=replay.parse_host(path,"relay")
            self.assertEqual(len(rows),1)
            self.assertEqual(rows[0]["tx_mbps"],1987.2)
            self.assertIsNone(rows[0]["tx_retries"])
            self.assertIsNone(rows[0]["tx_failed"])

    def test_ap_inactive_counterfactual_is_not_live_alarm(self):
        base={"signal":-43,"tx_mbps":1987.2,"tx_packets":100,
              "tx_retries":2,"tx_failed":0,"inactive_ms":300000,
              "uptime_ms":1000}
        rows=[base,{**base,"tx_packets":120,"tx_retries":3,"uptime_ms":1500}]
        result=replay.root_rule_replay(rows)
        self.assertEqual(result["eligible_pairs"],1)
        self.assertEqual(result["trigger_rows"]["silence"],1)
        self.assertEqual(result["counterfactual_any_alert_rows"],1)


if __name__=="__main__": unittest.main()
