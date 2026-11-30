import unittest

from importlib.machinery import SourceFileLoader
from importlib.util import module_from_spec, spec_from_loader
from pathlib import Path


loader = SourceFileLoader("mlo_route_audit", str(Path(__file__).with_name("t2-mlo-host-route-audit.py")))
spec = spec_from_loader(loader.name, loader)
module = module_from_spec(spec)
loader.exec_module(module)


class MLOHostRouteAuditTest(unittest.TestCase):
    def test_macos_overlay_and_forward_are_tunnels(self):
        values = {"10.255.255.38": "interface: utun0\n",
                  "10.255.255.39": "interface: utun0\n",
                  "192.168.24.250": "interface: utun5\n"}
        report = module.audit((("root", "10.255.255.38"), ("relay", "10.255.255.39"),
                               ("ethernet_forward", "192.168.24.250")), "Darwin",
                              lambda cmd: values[cmd[-1]])
        self.assertEqual(report["result"], "blocked_tunnel_or_loopback")
        self.assertFalse(report["independent_management_proven"])
        self.assertEqual([r["interface"] for r in report["routes"]], ["utun0", "utun0", "utun5"])

    def test_route_candidate_never_proves_independence(self):
        report = module.audit((("root", "192.0.2.1"),), "Linux",
                              lambda _: "192.0.2.1 via 192.0.2.254 dev eth0 src 192.0.2.2\n")
        self.assertEqual(report["result"], "route_candidate_only")
        self.assertFalse(report["independent_management_proven"])

    def test_missing_or_ambiguous_interface_fails(self):
        for output in ("no route", "interface: utun0\ninterface: en0\n"):
            with self.assertRaises(ValueError):
                module.parse_interface(output, "Darwin")

    def test_linux_tunnel_and_invalid_target(self):
        report = module.audit((("root", "198.51.100.7"),), "Linux",
                              lambda _: "198.51.100.7 dev wg0 src 10.0.0.2\n")
        self.assertEqual(report["routes"][0]["classification"], "tunnel")
        with self.assertRaises(ValueError):
            module.audit((("root", "bad;host"),), "Linux", lambda _: "")


if __name__ == "__main__":
    unittest.main()
