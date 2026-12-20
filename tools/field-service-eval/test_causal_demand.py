import json
from pathlib import Path
import tempfile
import unittest

from causal_demand import boundary, observations


def sample(seq, demand=20):
    f = [0] * 27
    for i in (17, 18, 22, 25, 26):
        f[i] = 256
    f[11] = demand
    return {"kernel_boot_id":"boot", "interface":"wmbh0", "ifindex":42, "uptime_ms":seq*2000,
            "rf":{"radio":3, "peer":"00:03:7f:12:1b:1b", "trace_sequence":seq,
                  "score_available":True, "features_q8_8":f}}


def read(rows):
    with tempfile.TemporaryDirectory() as d:
        p=Path(d)/"rf"
        p.write_text("".join(json.dumps(r)+"\n" for r in rows))
        return observations(p)


class CausalDemandTest(unittest.TestCase):
    def test_future_sample_does_not_affect_prior_prediction_inputs(self):
        rows=[sample(i) for i in range(1,5)]
        self.assertEqual(read(rows)[3],read(rows[:3]+[sample(4,100)])[3])

    def test_missing_features_reset_prior_demand(self):
        rows=[sample(i) for i in range(1,7)]
        rows[2]["rf"]["features_q8_8"][26]=0
        self.assertEqual(list(read(rows)),[6])

    def test_peer_change_is_a_hard_boundary(self):
        rows=[sample(i) for i in range(1,7)]
        rows[2]["rf"]["peer"]="02:00:00:00:00:07"
        self.assertEqual(list(read(rows)),[6])

    def test_tied_utility_prefers_fewer_false_alarms(self):
        threshold=boundary([1, 2],[1,0])
        self.assertGreater(threshold,2)
        self.assertEqual(boundary([1,2,8,10],[0,0,1,1]),8)
