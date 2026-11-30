import unittest
from unittest.mock import patch
from native_demand import features, score, verify_emitted


def frame(i,tx=4,rx=8,peer="02:00:00:00:00:01"):
    elapsed=2_000_000_000
    return {"kernel_boot_id":"boot","ifindex":2,"interface":"ap","uptime_ms":i*2000,"sample_index":i,
            "native_context":{"ap":True,"window_ready":True,"frequency_mhz":5745,"width_mhz":80},
            "rf":{"trace_sequence":i,"radio":1,"peer":peer,"score_available":True},
            "station_traffic":{"interval_ns":elapsed, "tx":{"counter_bits":32,"delta_bytes":tx,"bits_per_second":tx*4},
                              "rx":{"counter_bits":64,"delta_bytes":rx,"bits_per_second":rx*4}}}


class NativeFeaturesTest(unittest.TestCase):
    def test_no_future_or_workload_feature(self):
        f=[frame(1),frame(2),frame(3,tx=1234)]
        past=features(f[:2])
        self.assertEqual(past[2],features(f)[2])
        self.assertEqual(len(past[2][0]),4)
        self.assertEqual(past[2][1],48/1e6)
        self.assertAlmostEqual(past[2][0][-1],0)

    def test_identity_and_missing_coverage(self):
        f=[frame(1),frame(2,peer="02:00:00:00:00:02"),frame(3,peer="02:00:00:00:00:02"),frame(4,peer="02:00:00:00:00:02"),frame(5,peer="02:00:00:00:00:02"),frame(6,peer="02:00:00:00:00:02")]
        del f[3]["station_traffic"]["rx"]
        self.assertEqual(set(features(f)),{3,6})
        with self.assertRaises(ValueError):
            f[0]["station_traffic"]["tx"]["bits_per_second"]+=1
            features(f, strict=True)


    def test_independent_warmth_geometry_and_bad_lag(self):
        rows = [frame(i) for i in range(1, 13)]
        for row in rows:
            row["rf"]["score_available"] = False
        for row in rows[3:]:
            row["native_context"]["width_mhz"] = 40
        for row in rows[5:]:
            row["native_context"]["frequency_mhz"] = 5580
        # The result is keyed by trace_sequence; a missing sampler step breaks lag.
        for row in rows[8:]:
            row["sample_index"] += 1
        rows[6]["station_traffic"]["tx"]["bits_per_second"] = float("nan")
        rows[10]["native_context"]["window_ready"] = False
        self.assertEqual(set(features(rows)), {2, 3, 5, 10, 12})
        del rows[1]["native_context"]
        self.assertNotIn(3, features(rows))

    def test_verify_device_decision_and_rule_abstention(self):
        model = {"threshold": 1, "native_load_threshold_mbps": 9}
        live = {"model_sha256": "abcd", "decision_score": 2, "warning_threshold": 1,
                "warning": True, "profile": "unvalidated_shadow"}
        row = {"native_service_congestion_advisory": live}
        verify_emitted(row, model, "abcd", 2, 11)
        with self.assertRaisesRegex(ValueError, "without comparable inputs"):
            verify_emitted(row, model, "abcd", None, None)
        with self.assertRaisesRegex(ValueError, "different native model"):
            verify_emitted(row, model, "ffff", 2, 11)
        live["warning"] = False
        with self.assertRaisesRegex(ValueError, "warning differs"):
            verify_emitted(row, model, "abcd", 2, 11)
        live["warning"] = True
        row["native_total_rate_rule"] = {
            "source_model_sha256": "abcd", "warning": True, "observed_native_total_mbps": 11,
            "warning_threshold_mbps": 9, "profile": "matched_local_scheduler_profile_shadow"}
        with self.assertRaisesRegex(ValueError, "rule differs"):
            verify_emitted(row, model, "abcd", 2, 11)
        live["profile"] = row["native_total_rate_rule"]["profile"]
        verify_emitted(row, model, "abcd", 2, 11)

    def test_comparator_missingness_does_not_change_native_denominator(self):
        rows = [frame(i) for i in range(1, 5)]
        for row in rows:
            row["rf"]["features_q8_8"] = [0] * 27
        rows[1]["service_congestion_advisory"] = {"warning": False}
        rows[2]["service_congestion_advisory"] = {"warning": True}
        del rows[2]["station_traffic"]["rx"]
        labels = [{"sequence": i, "uptime_ms": 2000*i, "outcome":"negative"} for i in (2, 3, 4)]
        oracle = dict(window_rows=labels[1:], unscored_service_windows=labels[:1], role="holdout", rf_sha256="rf", service_sha256="service",
                      service_onset_uptime_ms=[], service_outage_onset_uptime_ms=[], windows={},service_attempts=0)
        model = dict(development_rf_sha256="develop",development_service_sha256="old",intercept=1,
                     coefficients=[0]*4,threshold=0,native_load_threshold_mbps=1)
        with patch("native_demand.inputs",return_value=(rows,oracle,features(rows))), patch("native_demand.older_scores",return_value=[0]*4):
            result=score(model,None,None)
        self.assertEqual(result["results"]["native"]["quiet_windows"],1)
        self.assertEqual(result["results"]["seven_feature"]["quiet_windows"],2)
        self.assertEqual(result["results"]["earlier_head"]["quiet_windows"],3)
        self.assertEqual(result["model_coverage"]["native"]["oracle_rows_without_prediction"],2)
        del rows[1]["service_congestion_advisory"]
        with patch("native_demand.inputs",return_value=(rows,oracle,features(rows))), patch("native_demand.older_scores",return_value=[0]*4):
            after=score(model,None,None)
        self.assertEqual(after["results"]["native"],result["results"]["native"])
        self.assertEqual(after["results"]["seven_feature"]["quiet_windows"],1)

if __name__=="__main__":
    unittest.main()
