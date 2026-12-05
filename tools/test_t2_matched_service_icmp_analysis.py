"""Pure schedule and loss-accounting tests; no socket, build, or device."""

import unittest

from t2_matched_service_icmp_analysis import band, summarize

LOAD_NS = 20_000_000_000


def receipt(arm="C", losses=(), overrides=None):
    overrides = overrides or {}
    lines = [
        f"# ready=1 arm={arm} epochs=600 rate_pps=20 payload_bytes=64 "
        f"ifindex=31 load_start_mono_ns={LOAD_NS}",
        "index,phase,path,planned_mono_ns,sent_mono_ns,reply_mono_ns,rtt_ns,status",
    ]
    for index in range(600):
        phase = ("idle", "load", "post")[index // 200]
        path = band(arm, index)
        planned = LOAD_NS - 10_000_000_000 + index * 50_000_000
        sent = planned + 1_000_000
        status = "loss" if index in losses else "ok"
        reply = -1 if status == "loss" else sent + 2_000_000
        rtt = -1 if status == "loss" else 2_000_000
        cells = [index, phase, path, planned, sent, reply, rtt, status]
        for field, value in overrides.get(index, {}).items():
            cells[("index", "phase", "path", "planned_mono_ns", "sent_mono_ns",
                   "reply_mono_ns", "rtt_ns", "status").index(field)] = value
        lines.append(",".join(map(str, cells)))
    return "\n".join(lines) + "\n"


class MatchedICMPAnalysis(unittest.TestCase):
    def test_c_has_exactly_200_per_phase_and_alternates(self):
        result = summarize(receipt(), process_exit=0)
        self.assertEqual(result["arm"], "C")
        for phase in ("idle", "load", "post"):
            bucket = result["phases"][phase]
            self.assertEqual((bucket["scheduled"], bucket["replies"],
                              bucket["band_5"], bucket["band_6"]),
                             (200, 200, 100, 100))
            self.assertEqual(bucket["p95_ns"], 2_000_000)
            self.assertTrue(bucket["eligible_199_of_200"])

    def test_a_and_b_each_keep_20_aggregate_per_second(self):
        for arm, path in (("A", "band_6"), ("B", "band_5")):
            result = summarize(receipt(arm), process_exit=0)
            self.assertEqual(result["phases"]["load"][path], 200)

    def test_missing_echo_is_loss_not_zero_latency(self):
        result = summarize(receipt(losses=(200,)), process_exit=0)
        load = result["phases"]["load"]
        self.assertEqual((load["replies"], load["loss"]), (199, 1))
        self.assertEqual(load["p95_ns"], 2_000_000)
        self.assertTrue(load["eligible_199_of_200"])
        two_losses = summarize(receipt(losses=(200, 201)), process_exit=0)
        self.assertFalse(two_losses["phases"]["load"]["eligible_199_of_200"])

    def test_wrong_band_epoch_or_clock_is_rejected(self):
        for mutation in (
            {200: {"path": 5}},
            {200: {"planned_mono_ns": LOAD_NS + 1}},
            {200: {"phase": "idle"}},
            {200: {"rtt_ns": 0}},
        ):
            with self.subTest(mutation=mutation):
                with self.assertRaises(ValueError):
                    summarize(receipt(overrides=mutation), process_exit=0)

    def test_missing_csv_row_is_rejected(self):
        lines = receipt().splitlines()
        del lines[300]
        with self.assertRaisesRegex(ValueError, "receipt_row_count"):
            summarize("\n".join(lines) + "\n", process_exit=0)

    def test_interrupted_or_nonzero_exit_invalidates_every_phase(self):
        interrupted = receipt(overrides={
            200: {"status": "interrupted", "reply_mono_ns": -1, "rtt_ns": -1}
        })
        result = summarize(interrupted, process_exit=2)
        self.assertFalse(result["complete"])
        self.assertEqual(result["interrupted_rows"], 1)
        for phase in ("idle", "load", "post"):
            self.assertFalse(result["phases"][phase]["eligible_199_of_200"])
        misreported_zero = summarize(interrupted, process_exit=0)
        self.assertFalse(misreported_zero["complete"])
        all_replies = summarize(receipt(), process_exit=2)
        self.assertEqual(all_replies["phases"]["load"]["replies"], 200)
        self.assertFalse(all_replies["phases"]["load"]["eligible_199_of_200"])
        with self.assertRaises(TypeError):
            summarize(receipt())

    def test_missed_epoch_is_terminal_inconclusive(self):
        missed = receipt(overrides={
            200: {"status": "missed_epoch", "sent_mono_ns": -1,
                  "reply_mono_ns": -1, "rtt_ns": -1}
        })
        result = summarize(missed, process_exit=3)
        self.assertFalse(result["complete"])
        self.assertEqual(result["missed_epoch_rows"], 1)
        self.assertFalse(result["phases"]["idle"]["eligible_199_of_200"])

    def test_actual_25ms_burst_is_rejected(self):
        scheduled = LOAD_NS - 10_000_000_000 + 201 * 50_000_000
        burst = receipt(overrides={
            201: {"sent_mono_ns": scheduled - 24_000_000,
                  "reply_mono_ns": scheduled - 22_000_000}
        })
        with self.assertRaisesRegex(ValueError, "send_pacing"):
            summarize(burst, process_exit=0)


if __name__ == "__main__":
    unittest.main()
