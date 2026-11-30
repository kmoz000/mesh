import unittest
from native_demand import features


def frame(i,tx=4,rx=8,peer="peer"):
    elapsed=2_000_000_000
    return {"kernel_boot_id":"boot","ifindex":2,"interface":"ap","uptime_ms":i*2000,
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
        f=[frame(1),frame(2,peer="next"),frame(3,peer="next"),frame(4,peer="next"),frame(5,peer="next"),frame(6,peer="next")]
        del f[3]["station_traffic"]["rx"]
        self.assertEqual(set(features(f)),{3,6})
        with self.assertRaises(ValueError):
            f[0]["station_traffic"]["tx"]["bits_per_second"]+=1
            features(f)


if __name__=="__main__":
    unittest.main()
