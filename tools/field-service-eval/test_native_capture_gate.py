"""Capability tests using the archived physical T2 capture, without refitting."""
import gzip
import json
import tarfile
import tempfile
import unittest
from pathlib import Path

from native_capture_gate import check


ROOT = Path(__file__).resolve().parents[2]
HOLDOUT = ROOT / "docs/validation/evidence/t2-native-demand-5g/holdout"
PEER = "06:03:7f:12:46:46"
SOURCE = "198.18.88.1"
DESTINATION = "198.18.88.2:5206"


class NativeCaptureGateTest(unittest.TestCase):
    def evaluate(self, rf=HOLDOUT / "rf.jsonl.gz", info=HOLDOUT / "before.gz"):
        return check(rf, HOLDOUT / "service.jsonl.gz", info, PEER, SOURCE, DESTINATION)

    def test_real_holdout_is_capable(self):
        result = self.evaluate()
        self.assertEqual(result["rf_rows"], 76)
        self.assertEqual(result["service_attempts"], 1500)
        self.assertGreater(result["covered_warmed_rows"], 0)

    def test_transfer_requires_readback_on_the_bridged_six_ghz_capture(self):
        capture = ROOT / "docs/validation/evidence/t2-native-demand-6ghz-transfer/capture.tgz"
        with tempfile.TemporaryDirectory() as directory, tarfile.open(capture) as archive:
            paths = []
            for name in ("rf.jsonl", "service.jsonl", "before"):
                p = Path(directory) / name
                p.write_bytes(archive.extractfile("raw/" + name).read())
                paths.append(p)
            args = (*paths, "00:03:7f:12:1b:1b", "10.98.98.1", "10.98.98.2:5206")
            with self.assertRaisesRegex(ValueError, "frozen 5745"):
                check(*args, service_interface="br-lan")
            result = check(*args, transfer=True, service_interface="br-lan")
            self.assertEqual((result["warmed_rows"], result["frequency_mhz"], result["width_mhz"],
                              result["local_scheduler_limit_mbps"]), (87, 6595, 160, 5000))
            with self.assertRaisesRegex(ValueError, "service identity"):
                check(*args, transfer=True)
            paths[-1].write_text(paths[-1].read_text().replace("5000 Mbps", "4999 Mbps"))
            with self.assertRaisesRegex(ValueError, "scheduler limit"):
                check(*args, transfer=True, service_interface="br-lan")

    def test_missing_ap_tx_cannot_be_substituted_by_phy_rate(self):
        rows = [json.loads(line) for line in gzip.decompress((HOLDOUT / "rf.jsonl.gz").read_bytes()).splitlines()]
        for row in rows:
            if "station_traffic" in row:
                row["station_traffic"].pop("tx", None)
                row["tx_bitrate_mbps"] = 2402  # Nominal PHY rate is not payload bytes.
        with tempfile.TemporaryDirectory() as d:
            rf = Path(d) / "rf.jsonl"
            rf.write_text("\n".join(json.dumps(r) for r in rows))
            with self.assertRaisesRegex(ValueError, "native AP tx byte counter missing"):
                self.evaluate(rf)

    def test_counter_inconsistency_fails_closed(self):
        rows = [json.loads(line) for line in gzip.decompress((HOLDOUT / "rf.jsonl.gz").read_bytes()).splitlines()]
        rows[2]["station_traffic"]["tx"]["counter_bytes"] += 1
        with tempfile.TemporaryDirectory() as d:
            rf = Path(d) / "rf.jsonl"
            rf.write_text("\n".join(json.dumps(r) for r in rows))
            with self.assertRaisesRegex(ValueError, "byte delta disagrees"):
                self.evaluate(rf)

    def test_ap_role_receipt_is_required(self):
        with tempfile.TemporaryDirectory() as d:
            receipt = Path(d) / "sta-info"
            receipt.write_text("Interface capgclplolg1\n\tifindex 259\n\ttype managed\n")
            with self.assertRaisesRegex(ValueError, "AP role"):
                self.evaluate(info=receipt)


if __name__ == "__main__":
    unittest.main()
