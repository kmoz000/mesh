#!/usr/bin/env python3
import importlib.util
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location("field_audit", Path(__file__).parent / "audit.py")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


def fixture():
    header = {"kind": "header", "schema": 1, "source": "wmeshd-agent-status",
              "kernel_boot_id": "boot-A", "clock": "proc_uptime", "interval_ms": 2000}
    rows = []
    for seq, at in enumerate(range(0, 30000, 2000), 1):
        status = {"schema": 1, "role": "agent", "node_id": "ab" * 16, "boot": "cd" * 16,
                  "link_telemetry": [{"peer_mac": "020000000001", "model_sample_complete": False,
                                      "tx_duration_available": False, "rx_duration_available": False}]}
        rows.append({"kind": "status", "sequence": seq, "captured_uptime_ms": at,
                     "node_id": status["node_id"], "agent_boot": status["boot"],
                     "status_sha256": "ef" * 32, "status": status})
    probe = {"boot_id": "boot-A", "timing_valid": True, "scheduler_misses": 0,
             "sent": 301, "transmitted": 301, "received": 298, "samples": []}
    for seq, at in enumerate(range(0, 30001, 100), 1):
        s = {"sequence": seq, "sent_uptime_ms": at}
        if at not in (20000, 20100, 20200):
            s["reply_uptime_ms"] = at + 20
        probe["samples"].append(s)
    return header, rows, probe


class FieldAuditTests(unittest.TestCase):
    def test_controller_capture_keeps_traffic_evidence_out_of_ai_labels(self):
        header, rows, probe = fixture()
        header["source"], header["role"] = "wmeshd-controller-status", "controller"
        for row in rows:
            row["status"] = {"role": "controller", "node_id": row["node_id"], "nodes": []}
            row.pop("agent_boot")
        report, labels = module.audit((header, rows), probe)
        self.assertEqual(report["status_role"], "controller")
        self.assertEqual(report["independent_probe_outage_events"], 1)
        self.assertEqual(report["local_ai_feature_rows"], 0)
        self.assertEqual(labels, [])

    def test_independent_probe_labels_missing_duration_capture(self):
        header, rows, probe = fixture()
        rows[3]["status"]["links"] = [{"anomaly": True, "degrading": True}]
        result, labels = module.audit((header, rows), probe)
        self.assertEqual(result["samples_with_missing_duration"], len(rows))
        self.assertEqual(result["samples_with_complete_v1_model_input"], 0)
        self.assertEqual(result["samples_with_anomaly_flag"], 1)
        self.assertEqual(result["samples_with_degrading_flag"], 1)
        self.assertEqual(result["independent_probe_outage_events"], 1)
        self.assertGreater(result["positive_rows"], 0)
        self.assertGreater(result["negative_rows"], 0)
        self.assertFalse(result["field_model_accuracy_qualified"])
        self.assertEqual(result["samples_with_uptime_error_bounds"], 0)
        self.assertTrue(all(r["status_sha256"] == "ef" * 32 for r in labels))

    def test_rejects_wrong_boot_and_uncensored_fault(self):
        header, rows, probe = fixture()
        probe["boot_id"] = "boot-B"
        with self.assertRaisesRegex(ValueError, "another boot"):
            module.audit((header, rows), probe)
        probe["boot_id"] = "boot-A"
        for s in probe["samples"][-3:]:
            s.pop("reply_uptime_ms", None)
        probe["received"] -= 3
        with self.assertRaisesRegex(ValueError, "uncensored"):
            module.audit((header, rows), probe)

    def test_local_send_errors_are_counted_but_not_invented_transmissions(self):
        header, rows, probe = fixture()
        probe["samples"][201]["error"] = "sendto: network is unreachable"
        probe["transmitted"] -= 1
        report, labels = module.audit((header, rows), probe)
        self.assertEqual(report["independent_probe_local_send_errors"], 1)
        self.assertGreater(report["positive_rows"], 0)
        self.assertFalse(report["field_model_accuracy_qualified"])
        probe["transmitted"] += 1
        with self.assertRaisesRegex(ValueError, "summary disagrees"):
            module.audit((header, rows), probe)

    def test_labels_use_status_time_and_uncertainty(self):
        header, rows, probe = fixture()
        baseline, labels = module.audit((header, rows), probe)
        self.assertTrue(any(x["capture_uptime_ms"] == 10000 for x in labels))
        rows[5]["status_age_ms"] = 2000
        rows[5]["captured_uptime_error_ms"] = 10
        changed, labels = module.audit((header, rows), probe)
        self.assertLess(changed["positive_rows"], baseline["positive_rows"])
        self.assertFalse(any(x["capture_uptime_ms"] == 10000 for x in labels))
        self.assertEqual(changed["samples_with_uptime_error_bounds"], 1)

    def test_both_clock_bounds_censor_lead_and_coverage_edges(self):
        header, rows, probe = fixture()
        rows[5]["captured_uptime_ms"] += 15  # 9985 ms before outage
        rows[5]["captured_uptime_error_ms"] = 10
        _, before = module.audit((header, rows), probe)
        self.assertIn(10015, [r["uptime_ms"] for r in before])
        probe["uptime_anchor_error_ms"] = 10
        _, after = module.audit((header, rows), probe)
        times = [r["uptime_ms"] for r in after]
        self.assertNotIn(10015, times)
        self.assertNotIn(0, times)
        self.assertNotIn(18000, times)
        self.assertIn(14000, times)
        self.assertTrue(all(r["probe_uptime_error_ms"] == 10 for r in after))
        probe["uptime_anchor_error_ms"] = float("nan")
        with self.assertRaisesRegex(ValueError, "probe uptime error"):
            module.audit((header, rows), probe)

    def test_capture_identity_and_sequence_are_checked(self):
        header, rows, _ = fixture()
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "capture.jsonl"
            rows[1]["sequence"] = 9
            path.write_text("\n".join(json.dumps(x) for x in [header, *rows]) + "\n")
            with self.assertRaisesRegex(ValueError, "sequence"):
                module.load_capture(path)
            rows[1]["sequence"] = 2
            rows[1]["node_id"] = "wrong"
            path.write_text("\n".join(json.dumps(x) for x in [header, *rows]) + "\n")
            with self.assertRaisesRegex(ValueError, "identity"):
                module.load_capture(path)

    def test_capture_rejects_invalid_uptime_uncertainty(self):
        header, rows, _ = fixture()
        rows[0]["captured_uptime_error_ms"] = -1
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "capture.jsonl"
            path.write_text("\n".join(json.dumps(x) for x in [header, *rows]) + "\n")
            with self.assertRaisesRegex(ValueError, "error bound"):
                module.load_capture(path)

    def test_positive_label_export_requires_no_injection_attestation(self):
        header, rows, probe = fixture()
        with tempfile.TemporaryDirectory() as d:
            base = Path(d)
            capture, traffic, labels = base / "capture.jsonl", base / "probe.json", base / "labels.jsonl"
            capture.write_text("\n".join(json.dumps(x) for x in [header, *rows]) + "\n")
            traffic.write_text(json.dumps(probe))
            command = [sys.executable, str(Path(__file__).parent / "audit.py"),
                       str(capture), "--probe", str(traffic), "--labels-output", str(labels)]
            denied = subprocess.run(command, capture_output=True, text=True)
            self.assertNotEqual(denied.returncode, 0)
            self.assertIn("natural-observation-attested", denied.stderr)
            self.assertFalse(labels.exists())
            allowed = subprocess.run(command + ["--natural-observation-attested"],
                                     capture_output=True, text=True)
            self.assertEqual(allowed.returncode, 0, allowed.stderr)
            self.assertTrue(labels.exists())


if __name__ == "__main__":
    unittest.main()
