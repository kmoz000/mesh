#!/usr/bin/env python3
"""Pure target-shaped wired monitor checks; no SSH or device access."""

import importlib.util
from pathlib import Path
import types
import unittest


SOURCE = Path(__file__).with_name("t2-matched-clock-host-v1.py")
SPEC = importlib.util.spec_from_file_location("clock_host", SOURCE)
HOST = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(HOST)
BOOT = "93863bf9-8cc2-4707-9277-6dede153739b"


def relay_receipt() -> bytes:
    return (f"boot={BOOT}\n"
            "connection=192.168.24.250 47154 192.168.24.245 22001\n"
            "defaults:\n"
            "default via 10.98.99.1 dev wmbhsta0 metric 100 \n"
            "default via 10.99.99.1 dev wmbhsta1 metric 300 \n"
            "default via 192.168.24.1 dev eth5 proto static src 192.168.24.245 metric 500 \n"
            "route:\n"
            "192.168.24.250 from 192.168.24.245 dev eth5 uid 0 \n"
            "    cache \n"
            "carrier=1\n"
            "link:\n"
            "8: eth5: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc mq state UP mode DEFAULT group default qlen 1000\\    link/ether 00:03:7f:ba:db:af brd ff:ff:ff:ff:ff:ff\n"
            "address:\n"
            "8: eth5    inet 192.168.24.245/24 brd 192.168.24.255 scope global eth5\\       valid_lft forever preferred_lft forever\n").encode("ascii")


class DirectionalMonitor(unittest.TestCase):
    def test_target_shaped_relay_receipt(self):
        HOST.relay_wired_monitor(relay_receipt(), BOOT, 8)

    def test_wrong_route_source_interface_carrier_and_ssh_tuple_reject(self):
        baseline = relay_receipt()
        mutations = (
            (b"from 192.168.24.245 dev eth5", b"from 192.168.24.244 dev eth5"),
            (b"from 192.168.24.245 dev eth5", b"from 192.168.24.245 dev br-lan"),
            (b"carrier=1", b"carrier=0"),
            (b"connection=192.168.24.250", b"connection=192.168.24.251"),
            (b"192.168.24.245 22001", b"192.168.24.245 22"),
            (b"<BROADCAST,MULTICAST,UP,LOWER_UP>", b"<BROADCAST,MULTICAST,UP>"),
            (b"192.168.24.245/24", b"192.168.24.244/24"),
        )
        for old, new in mutations:
            with self.subTest(old=old, new=new):
                self.assertIn(old, baseline)
                with self.assertRaises(HOST.ClockError):
                    HOST.relay_wired_monitor(baseline.replace(old, new, 1), BOOT, 8)
        with self.assertRaises(HOST.ClockError):
            HOST.relay_wired_monitor(baseline, BOOT, 9)

    def test_root_to_relay_ping_failure_still_aborts(self):
        raw = ("boot=" + BOOT + "\n"
               "1 packets received\n"
               "0 packets received\n"
               "route=\n"
               "192.168.24.245 from 192.168.24.250 dev eth0 uid 0 \n"
               "    cache \n").encode("ascii")
        run = types.SimpleNamespace(boot={"root": BOOT}, call=lambda *_args, **_kwargs: raw)
        with self.assertRaisesRegex(HOST.ClockError, "monitor_root_ping"):
            HOST.HealthMonitor(run).probe("root")


if __name__ == "__main__":
    unittest.main()
