#!/usr/bin/env python3
import importlib.util
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location("roam_watch", Path(__file__).parent / "watch.py")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class WatchParseTests(unittest.TestCase):
    def test_connected_and_disconnected(self):
        connected = "Connected to 02:03:7f:12:dd:df (on wlan0)\n\tsignal: -42 dBm\n\ttx bitrate: 1987.2 MBit/s\n\trx bitrate: 4211.2 MBit/s\n"
        result = module.parse_link(connected)
        self.assertEqual(result["bssid"], "02:03:7f:12:dd:df")
        self.assertEqual(result["signal_dbm"], -42)
        self.assertEqual(result["tx_mbps"], 1987.2)
        self.assertEqual(module.parse_link("Not connected.\n")["bssid"], None)

    def test_unknown_output_is_error_not_disconnect(self):
        with self.assertRaisesRegex(ValueError, "no association state"):
            module.parse_link("command failed")


if __name__ == "__main__":
    unittest.main()
