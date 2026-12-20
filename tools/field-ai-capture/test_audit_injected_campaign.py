#!/usr/bin/env python3
import importlib.util
import json
import tempfile
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

HERE = Path(__file__).parent
spec = importlib.util.spec_from_file_location("field_audit", HERE / "audit.py")
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)
spec = importlib.util.spec_from_file_location("campaign_audit", HERE / "audit_injected_campaign.py")
campaign = importlib.util.module_from_spec(spec)
import sys
sys.modules["audit"] = audit
spec.loader.exec_module(campaign)


class CampaignAuditTests(unittest.TestCase):
    def files(self, directory):
        start = datetime(2026, 11, 29, tzinfo=timezone.utc)
        header = {"kind": "header", "schema": 1, "source": "wmeshd-agent-status",
                  "kernel_boot_id": "relay-boot", "clock": "proc_uptime"}
        rows = []
        for i in range(15):
            at = i * 2000
            status = {"role": "agent", "node_id": "node", "boot": "agent-boot",
                      "link_telemetry": [{"peer_mac": "020000000001"}]}
            rows.append({"kind": "status", "sequence": i + 1,
                         "captured_uptime_ms": at,
                         "captured_at": (start + timedelta(milliseconds=at)).isoformat(),
                         "node_id": "node", "agent_boot": "agent-boot",
                         "status_sha256": "ab" * 32, "status": status})
        probe = {"boot_id": "relay-boot", "timing_valid": True,
                 "scheduler_misses": 0, "sent": 301, "transmitted": 300,
                 "received": 297, "samples": []}
        for i in range(301):
            at = i * 100
            sample = {"sequence": i + 1, "sent_uptime_ms": at,
                      "sent_at": (start + timedelta(milliseconds=at)).isoformat()}
            if at == 20100:
                sample["error"] = "sendto: network is unreachable"
            elif at not in (20000, 20200, 20300):
                sample["reply_uptime_ms"] = at + 5
            probe["samples"].append(sample)
        markers = []
        for trial in range(1, 11):
            at = 2 * trial - 1
            utc = (start + timedelta(seconds=at)).isoformat()
            for kind, offset in (("fault_command", 0), ("association_down", .1)):
                markers.append(f"root_trial_{trial}_{kind} boot=root-boot uptime_s={at+offset} utc={utc}")
        directory = Path(directory)
        paths = [directory / name for name in ("capture.jsonl", "probe.json", "root-events")]
        paths[0].write_text("\n".join(json.dumps(row) for row in [header, *rows]) + "\n")
        paths[1].write_text(json.dumps(probe))
        paths[2].write_text("\n".join(markers) + "\n")
        return paths

    def test_injected_precursors_are_withheld(self):
        with tempfile.TemporaryDirectory() as directory:
            paths = self.files(directory)
            report = campaign.campaign_audit(*paths)
            self.assertEqual(report["fault_commands"], 10)
            self.assertEqual(report["outages_matched_to_injections"], 1)
            self.assertEqual(report["local_send_errors_during_probe"], 1)
            self.assertGreater(report["precursor_rows_for_injected_outages"], 0)
            self.assertEqual(report["natural_positive_rows_qualified"], 0)
            self.assertFalse(report["field_model_accuracy_qualified"])

    def test_missing_fault_marker_fails_closed(self):
        with tempfile.TemporaryDirectory() as directory:
            paths = self.files(directory)
            lines = paths[2].read_text().splitlines()
            paths[2].write_text("\n".join(lines[:-1]) + "\n")
            with self.assertRaisesRegex(ValueError, "ten fault"):
                campaign.campaign_audit(*paths)


if __name__ == "__main__":
    unittest.main()
